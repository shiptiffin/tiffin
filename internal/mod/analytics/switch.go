package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/mod/hooks"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// The switch to Postgres: once per box, analytics, people and sales move out of
// analytics.db and attribution.db. It happens before anything is written in
// this start (page views wait in the access log, clicks at the collector,
// Stripe events in the inbox), so both sides hold the same and are asked every
// question the dashboard and the CLI ask. One different answer, and the box
// stays on the files until the next start, with an error in the log.

const switchNS = "analytics-postgres"

// postgresWait is how long a start waits for Postgres before it goes on: on
// the files when the data has not moved yet, else without it.
var postgresWait = 2 * time.Minute

// Switch is how the move went.
type Switch struct {
	Version     string         `json:"version"`
	At          time.Time      `json:"at"`
	Seconds     int            `json:"seconds"`
	Projects    int            `json:"projects"`
	Questions   int            `json:"questions"`
	Different   int            `json:"different"`
	Differences []string       `json:"differences,omitempty"`
	Rows        map[string]int `json:"rows,omitempty"`
	Error       string         `json:"error,omitempty"`
}

func (r Switch) detail() string {
	switch {
	case r.At.IsZero():
		return ""
	case r.Error != "":
		return "still on the old files, the move to Postgres failed: " + r.Error
	case r.Different > 0:
		return fmt.Sprintf("still on the old files, %d of %d answers differ on Postgres: %s", r.Different, r.Questions, strings.Join(r.Differences, "; "))
	}
	return fmt.Sprintf("on Postgres since %s: all %d answers for %d projects were the same", r.At.Format("Jan 2 15:04"), r.Questions, r.Projects)
}

// open picks where analytics is kept and opens it, moving it first when it
// has not been. moved: it was moved just now.
func (m *Module) open(ctx context.Context, root string, db *platdb.DB) (st Store, attr records, moved bool, err error) {
	if db == nil {
		st, attr, err = openFiles(root)
		return st, attr, false, err
	}
	mv := analyticsMove(m.stripeLive)
	done, err := db.Moved(ctx, mv)
	if err != nil {
		return nil, nil, false, err
	}
	fresh := true // a new box, or the files are gone since
	for _, f := range []string{mv.File, mv.Attach["stats"]} {
		if _, err := os.Stat(filepath.Join(root, f)); err == nil {
			fresh = false
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, false, err
		}
	}
	pg := func() (Store, records) { return newPGStore(db, m.p.DB), newPGRecords(db, m.stripeLive) }

	if !done && !fresh { // the files as this version writes them, with nothing left waiting in them
		s, a, err := openFiles(root)
		if err != nil {
			return nil, nil, false, err
		}
		if err := a.(*attrStore).handOver(ctx, hooks.Again); err != nil {
			m.p.Log.Error("analytics: handing waiting Stripe events back to the inbox", "err", err)
		}
		err = splitVisits(ctx, s.(*sqliteStore))
		s.Close()
		a.close()
		if err != nil {
			return nil, nil, false, err
		}
	}

	var r Switch
	began := time.Now()
	select {
	case <-ctx.Done():
		return nil, nil, false, ctx.Err()
	case <-db.Ready():
		// Also when done: a Postgres restored to before the move has it again.
		moved, err = db.Bring(ctx, mv, func(rows map[string]int) error { return m.compare(ctx, root, db, rows, &r) })
		if errors.Is(err, platform.ErrDatabaseStarting) && done {
			err = nil
		}
	case <-time.After(postgresWait):
		if !done && !fresh {
			//lint:ignore ST1005 Postgres is a name
			err = errors.New("Postgres did not start")
		}
	}
	if err == nil && !moved {
		st, attr = pg()
		return st, attr, false, nil
	}
	if err != nil && r.Different == 0 {
		r.Error = err.Error()
	}
	_ = m.p.DB.KVDelete(ctx, "analytics-rehearsal", "last") // v0.43 tried the move on a copy
	r.Version, r.At, r.Seconds = m.p.Version, time.Now().UTC(), int(time.Since(began).Seconds()+0.5)
	b, _ := json.Marshal(r)
	if err := m.p.DB.KVPut(ctx, switchNS, "last", b); err != nil {
		m.p.Log.Error("analytics: keeping how the move went", "err", err)
	}
	if err == nil {
		m.p.Log.Info("analytics: " + r.detail())
		st, attr = pg()
		return st, attr, true, nil
	}
	if ctx.Err() != nil {
		return nil, nil, false, ctx.Err()
	}
	m.p.Log.Error("analytics: " + r.detail())
	st, attr, err = openFiles(root)
	return st, attr, false, err
}

// splitVisits gives visits of two apps under one number, from before v0.20,
// a number each.
func splitVisits(ctx context.Context, s *sqliteStore) error {
	rows, err := s.db.QueryContext(ctx, `SELECT e.id, e.project, e.session, e.app FROM events e
		JOIN (SELECT project, session, min(app) AS first FROM events WHERE session != 0 GROUP BY 1, 2 HAVING min(app) != max(app)) AS x
		ON x.project = e.project AND x.session = e.session AND e.app != x.first`)
	if err != nil {
		return err
	}
	defer rows.Close()
	own, events := map[visitKey]int64{}, map[int64]int64{}
	for rows.Next() {
		var id int64
		var k visitKey
		if err := rows.Scan(&id, &k.project, &k.session, &k.app); err != nil {
			return err
		}
		if own[k] == 0 {
			own[k] = randID()
		}
		events[id] = own[k]
	}
	if err := rows.Err(); err != nil || len(events) == 0 {
		return err
	}
	rows.Close()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, visit := range events {
		if _, err := tx.ExecContext(ctx, `UPDATE events SET session = ? WHERE id = ?`, visit, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func openFiles(root string) (Store, records, error) {
	st, err := OpenSQLite(filepath.Join(root, "analytics", "analytics.db"))
	if err != nil {
		return nil, nil, err
	}
	attr, err := openAttrStore(filepath.Join(root, "analytics", "attribution.db"))
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	return st, attr, nil
}

// compare asks the files and Postgres the same questions; an error when an
// answer differs.
func (m *Module) compare(ctx context.Context, root string, db *platdb.DB, rows map[string]int, r *Switch) error {
	r.Rows = rows
	lite, attr, err := openFiles(root)
	if err != nil {
		return err
	}
	defer lite.Close()
	defer attr.close()
	was, is := m.shadow(lite, attr), m.shadow(newPGStore(db, m.p.DB), newPGRecords(db, m.stripeLive))
	defer revStates.Delete(was)
	defer revStates.Delete(is)

	projects, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		return err
	}
	sort.Strings(projects)
	c := newComparison(was, is, r)
	for _, p := range projects {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.project(ctx, p)
	}
	for _, period := range []string{"7d", "30d"} {
		c.ask(ctx, "/v1/analytics/box", url.Values{"period": {period}})
		c.ask(ctx, "/v1/analytics/box/journeys", url.Values{"period": {period}})
	}
	r.Projects = len(projects)
	if r.Different > 0 {
		return fmt.Errorf("%d answers differ", r.Different)
	}
	return nil
}

// shadow is a module that answers questions from st and does nothing else.
func (m *Module) shadow(st Store, attr records) *Module {
	s := &Module{attr: attr}
	s.setup(m.p, st, m.geo)
	s.rev().lastSweep = time.Now().Add(24 * time.Hour) // the real one sweeps
	return s
}

func (m *Module) registerReads(a huma.API) { m.RegisterAPI(a, m.p) }

type comparison struct {
	was, is *Module
	a, b    http.Handler
	r       *Switch
	now     time.Time
}

func newComparison(was, is *Module, r *Switch) *comparison {
	return &comparison{was: was, is: is, a: api.Inside(was.registerReads), b: api.Inside(is.registerReads), r: r, now: time.Now()}
}

func (c *comparison) differ(what string) {
	c.r.Different++
	if len(c.r.Differences) < 25 {
		c.r.Differences = append(c.r.Differences, what)
	}
}

func get(ctx context.Context, h http.Handler, path string, q url.Values) (int, any) {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, path+"?"+q.Encode(), nil))
	d := json.NewDecoder(w.Body)
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return w.Code, err.Error()
	}
	return w.Code, v
}

// ask puts one question to both and returns the old answer.
func (c *comparison) ask(ctx context.Context, path string, q url.Values) map[string]any {
	c.r.Questions++
	was, a := get(ctx, c.a, path, q)
	is, b := get(ctx, c.b, path, q)
	name := strings.TrimPrefix(path, "/v1/analytics/") + "?" + q.Encode()
	if was != is {
		c.differ(fmt.Sprintf("%s: answered %d, now %d", name, was, is))
	} else if was >= 500 {
		c.differ(fmt.Sprintf("%s: both fail with %d", name, was))
	} else if d := difference("", a, b); d != "" {
		c.differ(name + ": " + d)
	}
	o, _ := a.(map[string]any)
	return o
}

// difference is the first place where two answers are not the same. Only
// numbers are shown: the rest may be about someone.
func difference(at string, a, b any) string {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok {
			return at + " is of another kind"
		}
		keys := map[string]bool{}
		for k := range x {
			keys[k] = true
		}
		for k := range y {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			if d := difference(at+"."+k, x[k], y[k]); d != "" {
				return d
			}
		}
		return ""
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return fmt.Sprintf("%s has %d entries, now %d", at, len(x), len(y))
		}
		for i := range x {
			if d := difference(fmt.Sprintf("%s[%d]", at, i), x[i], y[i]); d != "" {
				return d
			}
		}
		return ""
	case json.Number:
		if y, ok := b.(json.Number); ok {
			if x == y {
				return ""
			}
			return fmt.Sprintf("%s was %s, now %s", at, x, y)
		}
	}
	if reflect.DeepEqual(a, b) {
		return ""
	}
	return at + " differs"
}

// firstName is the first name of one of an answer's lists.
func firstName(answer map[string]any, list string) string {
	l, _ := answer[list].([]any)
	if len(l) == 0 {
		return ""
	}
	o, _ := l[0].(map[string]any)
	s, _ := o["name"].(string)
	return s
}

func (c *comparison) project(ctx context.Context, project string) {
	q := func(kv ...string) url.Values {
		v := url.Values{"project": {project}}
		for i := 0; i < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}
	var month map[string]any
	for _, period := range []string{"7d", "30d", "90d", "12mo"} {
		o := c.ask(ctx, "/v1/analytics/overview", q("period", period, "limit", "100"))
		if period == "30d" {
			month = o
		}
		c.ask(ctx, "/v1/analytics/events", q("period", period, "limit", "100"))
		c.ask(ctx, "/v1/analytics/vitals", q("period", period))
		c.ask(ctx, "/v1/analytics/paths", q("period", period, "limit", "100"))
		c.ask(ctx, "/v1/analytics/funnel", q("period", period))
		c.ask(ctx, "/v1/analytics/next", q("period", period, "after", "page:/"))
		for _, touch := range []string{"first", "last"} {
			c.ask(ctx, "/v1/analytics/revenue", q("period", period, "touch", touch, "limit", "100"))
		}
	}
	c.ask(ctx, "/v1/analytics/overview", q("period", "7d", "interval", "hour"))
	for list, filter := range map[string]string{"pages": "page", "entryPages": "entry", "exitPages": "exit", "sources": "source", "countries": "country", "browsers": "browser",
		"os": "os", "devices": "device", "utmSources": "utmSource", "utmMediums": "utmMedium", "utmCampaigns": "utmCampaign"} {
		if v := firstName(month, list); v != "" {
			c.ask(ctx, "/v1/analytics/overview", q("period", "30d", filter, v))
			if filter == "page" && v != "/" {
				c.ask(ctx, "/v1/analytics/funnel", q("period", "30d", "steps", "page:/,page:"+v))
			}
		}
	}
	seen := c.ask(ctx, "/v1/analytics/journeys", q("period", "30d", "limit", "200"))
	for _, o := range []string{"bounced", "left", "goal", "signed_up", "bought"} {
		c.ask(ctx, "/v1/analytics/journeys", q("period", "90d", "limit", "50", "outcome", o))
	}
	for _, w := range []string{"new", "returning", "customers"} {
		c.ask(ctx, "/v1/analytics/journeys", q("period", "90d", "limit", "50", "who", w))
	}
	if next, _ := seen["nextCursor"].(string); next != "" {
		c.ask(ctx, "/v1/analytics/journeys", q("period", "30d", "limit", "200", "cursor", next))
	}
	if conn, ok := c.was.stripeConn(ctx, project); ok {
		c.r.Questions++
		a, err1 := c.was.stripeProducts(ctx, project, conn)
		b, err2 := c.is.stripeProducts(ctx, project, conn)
		if err := errors.Join(err1, err2); err != nil {
			c.differ(project + ": products: " + err.Error())
		} else if !reflect.DeepEqual(a, b) {
			c.differ(project + ": products differ")
		}
	}
	c.kept(ctx, project)
}

// kept compares what no report shows whole: every payment, sign-up and person.
func (c *comparison) kept(ctx context.Context, project string) {
	type part struct {
		name string
		of   func(m *Module) (any, error)
	}
	for _, p := range []part{
		{"payments", func(m *Module) (any, error) {
			l, err := m.attr.payments(ctx, project, payQuery{Refunds: true})
			for i := range l {
				l[i].Lines = nil                     // the old store keeps them apart
				if p := l[i]; p.Kind == kindRefund { // which now has these from its payment
					p.Customer, p.PaymentIntent, p.Invoice, p.Subscription, p.Checkout, p.RefUser, p.BillingReason = "", "", "", "", "", "", ""
				}
			}
			sort.SliceStable(l, func(i, j int) bool { return l[i].ID < l[j].ID })
			return l, err
		}},
		{"people", func(m *Module) (any, error) {
			l, err := m.store.People(ctx, project)
			sort.Slice(l, func(i, j int) bool {
				a, b := l[i], l[j]
				if !a.At.Equal(b.At) {
					return a.At.Before(b.At)
				}
				return a.Session < b.Session
			})
			return l, err
		}},
		{"sign-ups", func(m *Module) (any, error) {
			return each(ctx, c.old(), `SELECT user_id FROM signups WHERE project = ? ORDER BY user_id`, project, func(id string) (any, error) { return m.attr.signup(ctx, project, id) })
		}},
		{"first visits", func(m *Module) (any, error) {
			return each(ctx, c.old(), `SELECT id FROM first_visits WHERE project = ? ORDER BY id`, project, func(id string) (any, error) { return m.attr.firstVisit(ctx, project, id) })
		}},
		{"checkouts", func(m *Module) (any, error) {
			return each(ctx, c.old(), `SELECT checkout_id FROM checkouts WHERE project = ? ORDER BY checkout_id`, project, func(id string) (any, error) {
				t, ok, err := m.attr.checkout(ctx, project, id)
				return []any{t, ok}, err
			})
		}},
		{"subscriptions", func(m *Module) (any, error) {
			l, rates, err := m.attr.activeSubscriptions(ctx, project, c.now)
			sort.Slice(l, func(i, j int) bool { return l[i].ID < l[j].ID })
			return []any{l, rates}, err
		}},
	} {
		c.r.Questions++
		a, err1 := p.of(c.was)
		b, err2 := p.of(c.is)
		if err := errors.Join(err1, err2); err != nil {
			c.differ(project + ": " + p.name + ": " + err.Error())
			continue
		}
		var x, y any
		for v, into := range map[any]*any{0: &x, 1: &y} {
			j, _ := json.Marshal([]any{a, b}[v.(int)])
			_ = json.Unmarshal(j, into)
			if *into == nil { // none, not an empty list: no report shows this as it is
				*into = []any{}
			}
		}
		if d := difference(p.name, x, y); d != "" {
			c.differ(project + ": " + d)
		}
	}
}

// old is the file the customer records are moved from.
func (c *comparison) old() *sql.DB { return c.was.attr.(*attrStore).db }

// each asks for every id that query lists.
func each(ctx context.Context, db *sql.DB, query, project string, ask func(id string) (any, error)) (any, error) {
	rows, err := db.QueryContext(ctx, query, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	out := make([]any, 0, len(ids))
	for _, id := range ids {
		v, err := ask(id)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
