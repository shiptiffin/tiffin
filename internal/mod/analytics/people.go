package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/analytics/enrich"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// People: with the first-visit cookie (firstvisit.go) a visit can be known
// as one by somebody who was here before, and bought then or not. Marketing
// attribution asks the same cookie where a buyer first came from; journeys
// ask it which visits are one person's.

// PersonVisit is one visit of a person the cookie remembers.
type PersonVisit struct {
	Person  string
	Session int64
	At      time.Time
}

// upgradeEvents brings a store from before v0.42 up to date: page views say
// whose they are, and the codes in private links stored until then go.
func upgradeEvents(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('events') WHERE name = 'person'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := db.Exec(`ALTER TABLE events ADD COLUMN person TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS events_person ON events(project, person, ts) WHERE person != ''`); err != nil {
		return err
	}
	if err := once(db, 1, func(tx *sql.Tx) error {
		if err := rewriteColumn(tx, "events", "path", enrich.RedactPath); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT id, props FROM events WHERE props LIKE '%/%' AND name IN ('$click', 'Outbound Link: Click', 'File Download')`)
		if err != nil {
			return err
		}
		clean := map[int64]string{}
		for rows.Next() {
			var id int64
			var props string
			if err := rows.Scan(&id, &props); err != nil {
				rows.Close()
				return err
			}
			p := map[string]any{}
			if json.Unmarshal([]byte(props), &p) != nil {
				continue
			}
			changed := false
			for k, tidy := range map[string]func(string) string{"to": enrich.RedactPath, "url": enrich.StripQuery} {
				if v, ok := p[k].(string); ok && tidy(v) != v {
					p[k], changed = tidy(v), true
				}
			}
			if changed {
				b, _ := json.Marshal(p)
				clean[id] = string(b)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for id, props := range clean {
			if _, err := tx.Exec(`UPDATE events SET props = ? WHERE id = ?`, props, id); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return once(db, 2, func(tx *sql.Tx) error { return rewriteColumn(tx, "events", "ref_source", enrich.SourceName) })
}

// upgradeAttribution does the same for the landing pages and sources
// attribution keeps.
func upgradeAttribution(db *sql.DB) error {
	if err := once(db, 1, func(tx *sql.Tx) error {
		for _, c := range [][2]string{{"signups", "landing"}, {"signups", "first_landing"}, {"checkouts", "landing"}, {"first_visits", "landing"},
			{"payments", "first_landing"}, {"payments", "last_landing"}} {
			if err := rewriteColumn(tx, c[0], c[1], enrich.RedactPath); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := once(db, 2, func(tx *sql.Tx) error {
		for _, c := range [][2]string{{"signups", "source"}, {"signups", "first_source"}, {"checkouts", "source"}, {"first_visits", "source"},
			{"payments", "first_source"}, {"payments", "last_source"}} {
			if err := rewriteColumn(tx, c[0], c[1], enrich.SourceName); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	// Until v0.43 everything after a customer's first payment was a renewal,
	// buying again too.
	return once(db, 3, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE payments SET kind = 'payment' WHERE kind = 'renewal' AND renewal = 0 AND subscription = ''
			AND billing_reason NOT IN ('subscription_cycle', 'subscription_update', 'subscription_threshold')`)
		return err
	})
}

// once runs work in a transaction unless the file already had it done, by
// the version SQLite keeps in its header.
func once(db *sql.DB, version int, work func(*sql.Tx) error) error {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v >= version {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := work(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
		return err
	}
	return tx.Commit()
}

// rewriteColumn puts each value of a column through to.
func rewriteColumn(tx *sql.Tx, table, col string, to func(string) string) error {
	rows, err := tx.Query(`SELECT DISTINCT ` + col + ` FROM ` + table + ` WHERE ` + col + ` != ''`)
	if err != nil {
		return err
	}
	var old []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return err
		}
		if to(v) != v {
			old = append(old, v)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, v := range old {
		if _, err := tx.Exec(`UPDATE `+table+` SET `+col+` = ? WHERE `+col+` = ?`, to(v), v); err != nil {
			return err
		}
	}
	return nil
}

func (s *sqliteStore) People(ctx context.Context, project string) ([]PersonVisit, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT person, session, MIN(ts) FROM events WHERE project = ? AND person != '' GROUP BY person, session`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PersonVisit
	for rows.Next() {
		var v PersonVisit
		var ts int64
		if err := rows.Scan(&v.Person, &v.Session, &ts); err != nil {
			return nil, err
		}
		v.At = time.UnixMilli(ts).UTC()
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *sqliteStore) Named(ctx context.Context, project string, match func(string) bool) (map[int64]bool, error) {
	out := map[int64]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT name, session FROM events WHERE project = ? AND kind = 'event' AND session != 0`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var session int64
		if err := rows.Scan(&name, &session); err != nil {
			return nil, err
		}
		if match(name) {
			out[session] = true
		}
	}
	return out, rows.Err()
}

func (s *sqliteStore) ForgetPeople(ctx context.Context, project, id string, before time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	q, args := `UPDATE events SET person = '' WHERE project = ? AND person != ''`, []any{project}
	if id != "" {
		q, args = q+` AND person = ?`, append(args, id)
	}
	if !before.IsZero() {
		q, args = q+` AND ts < ?`, append(args, before.UnixMilli())
	}
	_, err := s.db.ExecContext(ctx, q, args...)
	return err
}

// sale is what a visit paid.
type sale struct {
	amount   int64
	currency string
}

// sales are the visits payments were made in: the ones that came back from
// a checkout that was paid.
func (s *attrStore) sales(ctx context.Context, project string) (map[int64]sale, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.session, SUM(p.amount), MAX(p.currency) FROM checkouts c
		JOIN payments p ON p.project = c.project AND p.checkout = c.checkout_id
		WHERE c.project = ? AND c.session != 0 AND p.kind = ? AND p.status = 'succeeded' GROUP BY c.session`, project, kindPayment)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]sale{}
	for rows.Next() {
		var id int64
		var v sale
		if err := rows.Scan(&id, &v.amount, &v.currency); err != nil {
			return nil, err
		}
		out[id] = v
	}
	return out, rows.Err()
}

// firstSeen is when each remembered person first came.
func (s *attrStore) firstSeen(ctx context.Context, project string) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, at FROM first_visits WHERE project = ?`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = fromMS(at)
	}
	return out, rows.Err()
}

// Before is what a visitor did on the site before a visit.
type Before struct {
	Visits   int       `json:"visits" doc:"Earlier visits kept. 0 with a firstAt: they came before visits were linked (v0.42)."`
	FirstAt  time.Time `json:"firstAt" doc:"Their first visit"`
	Bought   bool      `json:"bought,omitempty" doc:"They bought in an earlier visit: a customer"`
	SignedUp bool      `json:"signedUp,omitempty" doc:"They signed up in an earlier visit"`
}

// memory is what a project knows about the people behind its visits.
type memory struct {
	person   map[int64]string // visit -> person
	visits   map[string][]PersonVisit
	first    map[string]time.Time
	sales    map[int64]sale
	bought   map[int64]bool
	signedUp map[int64]bool
}

func (m *Module) memory(ctx context.Context, project string) (*memory, error) {
	k := &memory{person: map[int64]string{}, visits: map[string][]PersonVisit{}}
	var err error
	if k.sales, err = m.attr.sales(ctx, project); err != nil {
		return nil, err
	}
	people, err := m.store.People(ctx, project)
	if err != nil {
		return nil, err
	}
	if len(people) == 0 {
		return k, nil
	}
	for _, v := range people {
		k.visits[v.Person] = append(k.visits[v.Person], v)
	}
	for _, v := range people { // of two people in one visit, the one better known
		was := k.person[v.Session]
		if a, b := len(k.visits[v.Person]), len(k.visits[was]); was == "" || a > b || a == b && v.Person < was {
			k.person[v.Session] = v.Person
		}
	}
	for _, vs := range k.visits {
		sort.Slice(vs, func(i, j int) bool { return vs[i].At.Before(vs[j].At) })
	}
	if k.first, err = m.attr.firstSeen(ctx, project); err != nil {
		return nil, err
	}
	if k.bought, err = m.store.Named(ctx, project, boughtNames.MatchString); err != nil {
		return nil, err
	}
	k.signedUp, err = m.store.Named(ctx, project, signedUpNames.MatchString)
	return k, err
}

// add puts what is known about its visitor, and what it paid, on a visit.
func (k *memory) add(v *Visit, session int64) {
	if s, ok := k.sales[session]; ok {
		v.Outcome, v.Paid, v.Currency, v.seen = "bought", s.amount, s.currency, true
	}
	v.Person = k.person[session]
	if v.Person == "" {
		return
	}
	b := Before{}
	for _, e := range k.visits[v.Person] {
		if e.Session == session || !e.At.Before(v.StartedAt) {
			continue
		}
		if b.Visits == 0 {
			b.FirstAt = e.At
		}
		b.Visits++
		_, paid := k.sales[e.Session]
		b.Bought = b.Bought || paid || k.bought[e.Session]
		b.SignedUp = b.SignedUp || k.signedUp[e.Session]
	}
	// The cookie outlives what journeys knew: a first visit from before
	// this one, by more than one visit's length, is an earlier visit.
	if at, ok := k.first[v.Person]; ok && at.Before(v.StartedAt.Add(-SessionIdle)) && (b.Visits == 0 || at.Before(b.FirstAt)) {
		b.FirstAt = at
	}
	if !b.FirstAt.IsZero() {
		v.Before = &b
	}
}

// CurrentVisit is the visit going on now for the person behind ip and ua
// (platform.VisitRecorder).
func (m *Module) CurrentVisit(ctx context.Context, project, ip, ua string) string {
	if !m.started.Load() {
		return ""
	}
	if id, _, ok := m.pipe.going(ctx, project, ip, ua, time.Time{}); ok {
		return fmt.Sprintf("%x", id)
	}
	return ""
}

// NoteVisit adds to a visit what another module saw it do.
func (m *Module) NoteVisit(ctx context.Context, n platform.VisitNote) {
	if !m.started.Load() || !m.sites.AnalyticsEnabled(ctx, n.Project) {
		return
	}
	kind := kindAuto
	if !strings.HasPrefix(n.Event, "$") {
		kind = "event" // a step the site itself would have named: checkout, purchase
	}
	m.pipe.Add(ctx, Hit{Project: n.Project, App: n.App, Kind: kind, Name: n.Event, URL: n.URL, IP: n.IP, UA: n.UA, Props: n.Props, Src: "server"})
}
