package analytics

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/state"
)

// pgStore is Store on the platform database, schema analytics
// (internal/mod/platdb/sql). The day's visitor salt and the apps' keys stay in
// the platform state: a visit is told from another, and a server's event let
// in, while Postgres is down.
type pgStore struct {
	db *platdb.DB
	kv keyValues

	mu    sync.Mutex // salts and keys
	keys  map[string][2]string
	selMu sync.Mutex
	sel   map[string]pgSelection
}

type pgSelection struct {
	at  time.Time
	ids []int64
}

// keyValues is the platform state's key-value table.
type keyValues interface {
	KVGet(ctx context.Context, ns, key string) ([]byte, bool, error)
	KVPut(ctx context.Context, ns, key string, value []byte) error
	KVDelete(ctx context.Context, ns, key string) error
	KVList(ctx context.Context, ns string) (map[string][]byte, error)
}

const (
	saltNS = "analytics-salts" // day: salt
	keyNS  = "analytics-keys"  // key: ["project", "app"]
)

func newPGStore(db *platdb.DB, kv keyValues) *pgStore { return &pgStore{db: db, kv: kv} }

func (s *pgStore) Close() error { return nil } // the database is platdb's

// ---- writing ----

// eventID gives events rising ids of the platform's own making, so that a
// batch written twice, after an answer that got lost, counts once.
var eventID struct {
	sync.Mutex
	last int64
}

func nextEventIDs(n int) int64 {
	eventID.Lock()
	defer eventID.Unlock()
	first := max(eventID.last+1, time.Now().UnixNano())
	eventID.last = first + int64(n) - 1
	return first
}

// columns collects a batch's values by column, for unnest.
type columns struct {
	id, visit, visitor                                          []int64
	at                                                          []time.Time
	kind, name, host, path, source, refHost, uSource, uMedium   []string
	uCampaign, props, sentBy, app, cookie, country, browser, os []string
	device                                                      []string
}

func (s *pgStore) Insert(ctx context.Context, evs []Event) error {
	first := nextEventIDs(len(evs))
	by := map[string][]*Event{}
	var projects []string
	for i := range evs {
		e := &evs[i]
		if e.id == 0 {
			e.id = first + int64(i)
		}
		if by[e.Project] == nil {
			projects = append(projects, e.Project)
		}
		by[e.Project] = append(by[e.Project], e)
	}
	sort.Strings(projects)
	if len(projects) == 0 {
		return nil
	}
	return s.db.Each(ctx, projects, func(tx platdb.Tx, project string) error { return insertEvents(ctx, tx, by[project]) })
}

func insertEvents(ctx context.Context, tx platdb.Tx, evs []*Event) error {
	var v, c columns
	visits := map[int64]int{} // id: its place in v
	type seen struct {
		visit  int64
		cookie string
	}
	people := map[seen]time.Time{}
	type seenVersion struct {
		visit int64
		Given
	}
	given := map[seenVersion]bool{}
	for _, e := range evs {
		at := platdb.MS(e.TS)
		i, ok := visits[e.Session]
		if !ok {
			i = len(v.id)
			visits[e.Session] = i
			v.id, v.at, v.app = append(v.id, e.Session), append(v.at, at), append(v.app, platdb.Text(e.App))
			v.country, v.browser = append(v.country, platdb.Text(e.Country)), append(v.browser, platdb.Text(e.Browser))
			v.os, v.device = append(v.os, platdb.Text(e.OS)), append(v.device, platdb.Text(e.Device))
		}
		if at.Before(v.at[i]) {
			v.at[i] = at
		}
		if who := (seen{e.Session, platdb.Text(e.Person)}); who.cookie != "" {
			if t, ok := people[who]; !ok || at.Before(t) {
				people[who] = at
			}
		}
		for _, g := range e.Given {
			given[seenVersion{e.Session, g}] = true
		}
		c.id, c.visit, c.visitor, c.at = append(c.id, e.id), append(c.visit, e.Session), append(c.visitor, e.Visitor), append(c.at, at)
		c.kind, c.name = append(c.kind, e.Kind), append(c.name, platdb.Text(e.Name))
		c.host, c.path = append(c.host, platdb.Text(e.Host)), append(c.path, platdb.Text(e.Path))
		c.source, c.refHost = append(c.source, platdb.Text(e.RefSource)), append(c.refHost, platdb.Text(e.RefHost))
		c.uSource, c.uMedium = append(c.uSource, platdb.Text(e.UTMSource)), append(c.uMedium, platdb.Text(e.UTMMedium))
		c.uCampaign, c.props, c.sentBy = append(c.uCampaign, platdb.Text(e.UTMCamp)), append(c.props, jsonText(e.Props)), append(c.sentBy, e.Src)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO analytics.visits AS v (project_id, id, app, started_at, country, browser, os, device)
		SELECT $1, * FROM unnest($2::bigint[], $3::text[], $4::timestamptz[], $5::text[], $6::text[], $7::text[], $8::text[])
		ON CONFLICT (project_id, id) DO UPDATE SET started_at = excluded.started_at WHERE excluded.started_at < v.started_at`,
		tx.Project, v.id, v.app, v.at, v.country, v.browser, v.os, v.device); err != nil {
		return err
	}
	if len(given) > 0 {
		var visit, round []int64
		var version []string
		for g := range given {
			visit, round, version = append(visit, g.visit), append(round, g.Round), append(version, g.Version)
		}
		// Rounds deleted since are passed over.
		if _, err := tx.Exec(ctx, `INSERT INTO experiments.assignments (project_id, round_id, visit_id, version)
			SELECT $1, u.round, u.visit, u.version FROM unnest($2::bigint[], $3::bigint[], $4::text[]) AS u (visit, round, version)
			JOIN experiments.versions v ON v.project_id = $1 AND v.round_id = u.round AND v.key = u.version
			ON CONFLICT DO NOTHING`, tx.Project, visit, round, version); err != nil {
			return err
		}
	}
	if len(people) > 0 {
		var visit []int64
		var cookie []string
		var at []time.Time
		for who, t := range people {
			visit, cookie, at = append(visit, who.visit), append(cookie, who.cookie), append(at, t)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO people.people (project_id, cookie) SELECT DISTINCT $1::uuid, c FROM unnest($2::text[]) AS c
			ORDER BY c ON CONFLICT (project_id, cookie) DO NOTHING`, tx.Project, cookie); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO analytics.visit_people AS v (project_id, visit_id, person_id, first_at)
			SELECT $1, u.visit, p.id, u.at FROM unnest($2::bigint[], $3::text[], $4::timestamptz[]) AS u (visit, cookie, at)
			JOIN people.people p ON p.project_id = $1 AND p.cookie = u.cookie
			ON CONFLICT (project_id, visit_id, person_id) DO UPDATE SET first_at = excluded.first_at WHERE excluded.first_at < v.first_at`,
			tx.Project, visit, cookie, at); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO analytics.events (project_id, id, visit_id, at, kind, name, host, path, source, ref_host,
			utm_source, utm_medium, utm_campaign, visitor, props, sent_by)
		SELECT $1, id, visit_id, at, kind, name, host, path, source, ref_host, utm_source, utm_medium, utm_campaign, visitor, nullif(props, '')::jsonb, sent_by
		FROM unnest($2::bigint[], $3::bigint[], $4::timestamptz[], $5::text[], $6::text[], $7::text[], $8::text[], $9::text[], $10::text[],
			$11::text[], $12::text[], $13::text[], $14::bigint[], $15::text[], $16::text[])
			AS u (id, visit_id, at, kind, name, host, path, source, ref_host, utm_source, utm_medium, utm_campaign, visitor, props, sent_by)
		ON CONFLICT (project_id, id) DO NOTHING`,
		tx.Project, c.id, c.visit, c.at, c.kind, c.name, c.host, c.path, c.source, c.refHost, c.uSource, c.uMedium, c.uCampaign, c.visitor, c.props, c.sentBy)
	return err
}

// jsonText makes a JSON object storable: jsonb takes no zero character.
func jsonText(s string) string {
	s = platdb.Text(s)
	if !strings.Contains(s, `\u0000`) {
		return s
	}
	m := map[string]any{}
	if json.Unmarshal([]byte(s), &m) != nil {
		return ""
	}
	out := map[string]any{}
	for k, v := range m {
		if t, ok := v.(string); ok {
			v = platdb.Text(t)
		}
		out[platdb.Text(k)] = v
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func (s *pgStore) Rollup(ctx context.Context, project, app, day string) error {
	err := s.db.In(ctx, project, func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `WITH e AS (
				SELECT e.kind, e.visitor, e.visit_id, e.at FROM analytics.events e JOIN analytics.visits v ON v.project_id = e.project_id AND v.id = e.visit_id
				WHERE e.project_id = $1 AND v.app = $2 AND e.at >= $3::date AND e.at < $3::date + 1 AND e.kind <> 'auto'),
			v AS (SELECT count(*) AS pages, max(at) - min(at) AS lasted FROM e WHERE kind = 'pageview' GROUP BY visit_id)
			INSERT INTO analytics.daily (project_id, app, day, visitors, pageviews, visits, bounces, duration_ms, events)
			SELECT $1, $2, $3::date,
				(SELECT count(DISTINCT visitor) FROM e WHERE kind = 'pageview'), (SELECT count(*) FROM e WHERE kind = 'pageview'),
				count(*), count(*) FILTER (WHERE pages = 1), coalesce(sum(`+msOf("lasted")+`), 0), (SELECT count(*) FROM e WHERE kind = 'event')
			FROM v
			ON CONFLICT (project_id, app, day) DO UPDATE SET visitors = excluded.visitors, pageviews = excluded.pageviews, visits = excluded.visits,
				bounces = excluded.bounces, duration_ms = excluded.duration_ms, events = excluded.events, updated_at = now()`, tx.Project, app, day)
		return err
	})
	if errors.Is(err, state.ErrNoProject) {
		return nil // deleted since its last visit
	}
	return err
}

// msOf is a time or interval as whole milliseconds.
func msOf(expr string) string { return `(extract(epoch FROM ` + expr + `) * 1000)::bigint` }

// ---- reading ----

// args numbers a statement's parameters as they are added.
type args []any

func (a *args) add(v any) string {
	*a = append(*a, v)
	return "$" + strconv.Itoa(len(*a))
}

// pgEvents is what every question about events reads.
const pgEvents = ` FROM analytics.events e JOIN analytics.visits v ON v.project_id = e.project_id AND v.id = e.visit_id WHERE `

func scopeOf(tx platdb.Tx, q Query, a *args) string {
	where := `e.project_id = ` + a.add(tx.Project)
	if q.App != "" {
		where += ` AND v.app = ` + a.add(q.App)
	}
	return where + ` AND e.at >= ` + a.add(platdb.MS(q.From)) + ` AND e.at < ` + a.add(platdb.MS(q.To))
}

// scope is the WHERE clause for a query's events; see sqliteStore.scope.
func (s *pgStore) scope(ctx context.Context, tx platdb.Tx, q Query, a *args, visits bool) (string, error) {
	where := scopeOf(tx, q, a)
	if !q.Filters.Any() {
		return where, nil
	}
	ids, err := s.visits(ctx, tx, q)
	if err != nil {
		return "", err
	}
	where += ` AND e.visit_id = ANY(` + a.add(ids) + `)`
	if q.Filters.Page != "" && !visits {
		where += ` AND e.path = ` + a.add(q.Filters.Page)
	}
	return where, nil
}

// visits are the visits a query's filters select, reused for a few seconds.
func (s *pgStore) visits(ctx context.Context, tx platdb.Tx, q Query) ([]int64, error) {
	key := fmt.Sprintf("%s|%s|%d|%d|%+v", q.Project, q.App, q.From.UnixMilli(), q.To.UnixMilli(), q.Filters)
	s.selMu.Lock()
	e, ok := s.sel[key]
	s.selMu.Unlock()
	if ok && time.Since(e.at) < selectionFresh {
		return e.ids, nil
	}
	var a args
	where := scopeOf(tx, q, &a)
	f := q.Filters
	for _, c := range [][2]string{{"country", f.Country}, {"browser", f.Browser}, {"os", f.OS}, {"device", f.Device}} {
		if c[1] != "" {
			where += ` AND v.` + c[0] + ` = ` + a.add(c[1])
		}
	}
	if key, version, ok := strings.Cut(f.Version, ":"); ok {
		where += ` AND EXISTS (SELECT 1 FROM experiments.assignments g WHERE g.project_id = v.project_id AND g.visit_id = v.id AND g.version = ` + a.add(version) + `
			AND g.round_id = (SELECT r.id FROM experiments.rounds r JOIN experiments.experiments x ON x.project_id = r.project_id AND x.id = r.experiment_id
				WHERE r.project_id = v.project_id AND x.key = ` + a.add(key) + ` AND r.started_at IS NOT NULL ORDER BY r.number DESC LIMIT 1))`
	}
	var conds []string
	first := func(col string) string { return `(array_agg(e.` + col + ` ORDER BY e.at, e.id))[1]` }
	for _, c := range [][2]string{{first("path"), f.Entry}, {`(array_agg(e.path ORDER BY e.at DESC, e.id DESC))[1]`, f.Exit}, {first("source"), f.Source},
		{first("utm_source"), f.UTMSource}, {first("utm_medium"), f.UTMMedium}, {first("utm_campaign"), f.UTMCampaign}} {
		if c[1] != "" {
			conds = append(conds, c[0]+` = `+a.add(c[1]))
		}
	}
	if f.Page != "" {
		conds = append(conds, `bool_or(e.path = `+a.add(f.Page)+`)`)
	}
	having := ""
	if len(conds) > 0 {
		having = ` HAVING ` + strings.Join(conds, ` AND `)
	}
	rows, err := tx.Query(ctx, `SELECT e.visit_id`+pgEvents+where+` AND e.visit_id <> 0 AND e.kind = 'pageview' GROUP BY e.visit_id`+having, a...)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	s.selMu.Lock()
	if s.sel == nil || len(s.sel) > 64 {
		s.sel = map[string]pgSelection{}
	}
	s.sel[key] = pgSelection{time.Now(), ids}
	s.selMu.Unlock()
	return ids, nil
}

// ask runs fn with a query's WHERE clause and its parameters. A project
// nothing is known about has no answers.
func (s *pgStore) ask(ctx context.Context, q Query, visits bool, fn func(tx platdb.Tx, where string, a args) error) error {
	return s.in(ctx, q.Project, func(tx platdb.Tx) error {
		var a args
		where, err := s.scope(ctx, tx, q, &a, visits)
		if err != nil {
			return err
		}
		return fn(tx, where, a)
	})
}

func (s *pgStore) in(ctx context.Context, project string, fn func(platdb.Tx) error) error {
	if err := s.db.In(ctx, project, fn); !errors.Is(err, state.ErrNoProject) {
		return err
	}
	return nil
}

func (s *pgStore) Daily(ctx context.Context, q Query) ([]DayRow, error) {
	var out []DayRow
	err := s.in(ctx, q.Project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT to_char(day, 'YYYY-MM-DD'), sum(visitors)::bigint, sum(pageviews)::bigint, sum(visits)::bigint, sum(bounces)::bigint,
				sum(duration_ms)::bigint, sum(events)::bigint
			FROM analytics.daily WHERE project_id = $1 AND ($2 = '' OR app = $2) AND day >= $3::date AND day <= $4::date GROUP BY day ORDER BY day`,
			tx.Project, q.App, dayOf(q.From), dayOf(q.To.Add(-time.Millisecond)))
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (d DayRow, err error) {
			err = r.Scan(&d.Day, &d.Visitors, &d.Pageviews, &d.Sessions, &d.Bounces, &d.DurationMS, &d.Events)
			return d, err
		})
		return err
	})
	return out, err
}

func (s *pgStore) Series(ctx context.Context, q Query, step time.Duration) ([]Point, error) {
	byT := map[int64]*Point{}
	at := func(t time.Time) *Point {
		if byT[t.UnixMilli()] == nil {
			byT[t.UnixMilli()] = &Point{T: t.UTC()}
		}
		return byT[t.UnixMilli()]
	}
	bin := func(col string, a *args) string {
		return `date_bin(` + a.add(step) + `::interval, ` + col + `, timestamptz 'epoch')`
	}
	// Visitors are distinct within the step (and the day: hashes rotate daily).
	if err := s.ask(ctx, q, false, func(tx platdb.Tx, where string, a args) error {
		rows, err := tx.Query(ctx, `SELECT `+bin("e.at", &a)+` AS b, count(DISTINCT e.visitor), count(*)`+pgEvents+where+` AND e.kind = 'pageview' GROUP BY b`, a...)
		if err != nil {
			return err
		}
		var t time.Time
		var v, pv int64
		_, err = pgx.ForEachRow(rows, []any{&t, &v, &pv}, func() error {
			p := at(t)
			p.Visitors, p.Pageviews = v, pv
			return nil
		})
		return err
	}); err != nil {
		return nil, err
	}
	if err := s.ask(ctx, q, true, func(tx platdb.Tx, where string, a args) error {
		rows, err := tx.Query(ctx, `SELECT `+bin("start", &a)+` AS b, count(*), count(*) FILTER (WHERE pages = 1), coalesce(sum(`+msOf("lasted")+`), 0)::bigint
			FROM (SELECT min(e.at) AS start, count(*) AS pages, max(e.at) - min(e.at) AS lasted`+pgEvents+where+` AND e.kind = 'pageview' GROUP BY e.visit_id) AS x GROUP BY b`, a...)
		if err != nil {
			return err
		}
		var t time.Time
		var n, bounces, dur int64
		_, err = pgx.ForEachRow(rows, []any{&t, &n, &bounces, &dur}, func() error {
			p := at(t)
			p.Sessions, p.Bounces, p.DurationMS = n, bounces, dur
			return nil
		})
		return err
	}); err != nil {
		return nil, err
	}
	out := make([]Point, 0, len(byT))
	for _, p := range byT {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].T.Before(out[j].T) })
	return out, nil
}

// dayVisitor tells visitors apart over more than a day.
const dayVisitor = `count(DISTINCT (e.at::date, e.visitor))`

// pgDims are the columns of dims.
var pgDims = map[string]string{
	"page": "e.path", "entry": "e.path", "exit": "e.path", "referrer": "e.source", "country": "v.country", "browser": "v.browser", "os": "v.os",
	"device": "v.device", "utm_source": "e.utm_source", "utm_medium": "e.utm_medium", "utm_campaign": "e.utm_campaign", "host": "e.host",
}

func (s *pgStore) Top(ctx context.Context, q Query, dim string, limit int) ([]Count, error) {
	col, ok := pgDims[dim]
	if !ok {
		return nil, fmt.Errorf("unknown dimension %q", dim)
	}
	ends := dim == "entry" || dim == "exit"
	out := []Count{}
	err := s.ask(ctx, q, ends, func(tx platdb.Tx, where string, a args) error {
		sql := `SELECT ` + col + `, ` + dayVisitor + `, count(*)` + pgEvents + where + ` AND e.kind = 'pageview' AND ` + col + ` <> ''
			GROUP BY 1 ORDER BY 2 DESC, 3 DESC, ` + col + ` COLLATE "C"`
		if ends {
			// The first (or last) page of each visit; Count.Pageviews is visits.
			order := "e.at, e.id"
			if dim == "exit" {
				order = "e.at DESC, e.id DESC"
			}
			sql = `SELECT e.path, ` + dayVisitor + `, count(*) FROM (SELECT DISTINCT ON (e.visit_id) e.path, e.at, e.visitor` + pgEvents + where + ` AND e.kind = 'pageview'
				ORDER BY e.visit_id, ` + order + `) AS e GROUP BY 1 ORDER BY 3 DESC, e.path COLLATE "C"`
		}
		rows, err := tx.Query(ctx, sql+` LIMIT `+a.add(limit), a...)
		if err != nil {
			return err
		}
		var c Count
		_, err = pgx.ForEachRow(rows, []any{&c.Value, &c.Visitors, &c.Pageviews}, func() error { out = append(out, c); return nil })
		return err
	})
	return out, err
}

func (s *pgStore) Sessions(ctx context.Context, q Query) (st SessionStats, err error) {
	err = s.ask(ctx, q, true, func(tx platdb.Tx, where string, a args) error {
		return tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE pages = 1), coalesce(sum(`+msOf("lasted")+`), 0)::bigint
			FROM (SELECT count(*) AS pages, max(e.at) - min(e.at) AS lasted`+pgEvents+where+` AND e.kind = 'pageview' GROUP BY e.visit_id) AS x`, a...).
			Scan(&st.Sessions, &st.Bounces, &st.DurationMS)
	})
	return st, err
}

func (s *pgStore) Counts(ctx context.Context, q Query) (visitors, pageviews, events int64, err error) {
	err = s.ask(ctx, q, false, func(tx platdb.Tx, where string, a args) error {
		return tx.QueryRow(ctx, `SELECT `+dayVisitor+` FILTER (WHERE e.kind = 'pageview'), count(*) FILTER (WHERE e.kind = 'pageview'),
			count(*) FILTER (WHERE e.kind = 'event')`+pgEvents+where, a...).Scan(&visitors, &pageviews, &events)
	})
	return
}

func (s *pgStore) CustomEvents(ctx context.Context, q Query, limit int) ([]EventSummary, error) {
	out := []EventSummary{}
	err := s.ask(ctx, q, false, func(tx platdb.Tx, where string, a args) error {
		where += ` AND e.kind = 'event'`
		n := len(a)
		rows, err := tx.Query(ctx, `SELECT e.name, count(*), `+dayVisitor+pgEvents+where+` GROUP BY e.name ORDER BY 2 DESC, e.name COLLATE "C" LIMIT `+a.add(limit), a...)
		if err != nil {
			return err
		}
		at := map[string]int{}
		var name string
		var count, visitors int64
		if _, err := pgx.ForEachRow(rows, []any{&name, &count, &visitors}, func() error {
			at[name] = len(out)
			out = append(out, EventSummary{Name: name, Count: count, Visitors: visitors, Props: map[string][]PropCount{}})
			return nil
		}); err != nil || len(out) == 0 {
			return err
		}
		a = a[:n]
		names := make([]string, 0, len(out))
		for _, e := range out {
			names = append(names, e.Name)
		}
		rows, err = tx.Query(ctx, `SELECT name, key, value, n FROM (
				SELECT e.name, j.key, coalesce(j.value, '') AS value, count(*) AS n,
					row_number() OVER (PARTITION BY e.name, j.key ORDER BY count(*) DESC, coalesce(j.value, '') COLLATE "C") AS place
				FROM analytics.events e JOIN analytics.visits v ON v.project_id = e.project_id AND v.id = e.visit_id CROSS JOIN LATERAL jsonb_each_text(e.props) AS j
				WHERE `+where+` AND e.name = ANY(`+a.add(names)+`) GROUP BY e.name, j.key, coalesce(j.value, '')) AS x
			WHERE place <= 10 ORDER BY name, key, place`, a...)
		if err != nil {
			return err
		}
		var key string
		var p PropCount
		_, err = pgx.ForEachRow(rows, []any{&name, &key, &p.Value, &p.Count}, func() error {
			props := out[at[name]].Props
			props[key] = append(props[key], p)
			return nil
		})
		return err
	})
	return out, err
}

func (s *pgStore) Next(ctx context.Context, q Query, view *NextView, now time.Time) error {
	c := newNextCounts(view, q.To, now)
	if err := s.ask(ctx, q, true, func(tx platdb.Tx, where string, a args) error {
		rows, err := tx.Query(ctx, `SELECT v.app, e.visit_id, `+msOf("e.at")+`, e.kind, CASE WHEN e.kind = 'pageview' THEN e.path ELSE e.name END,
				CASE WHEN e.utm_source <> '' OR e.utm_medium <> '' OR e.utm_campaign <> '' THEN 'tagged' WHEN e.ref_host <> '' OR e.source <> '' THEN 'referred' ELSE 'unknown' END
			`+pgEvents+where+` AND e.visit_id <> 0 AND e.kind <> 'auto' ORDER BY e.visit_id, e.at, e.id`, a...)
		if err != nil {
			return err
		}
		defer rows.Close()
		return c.scan(rows)
	}); err != nil {
		return err
	}
	c.done()
	return nil
}

func (s *pgStore) Funnel(ctx context.Context, q Query, names []string) (steps []FunnelStep, err error) {
	pages, events := funnelHits(names)
	err = s.ask(ctx, q, false, func(tx platdb.Tx, where string, a args) error {
		rows, err := tx.Query(ctx, `SELECT v.app, e.visit_id, CASE WHEN e.kind = 'pageview' THEN 'page:' || e.path ELSE e.name END`+pgEvents+where+`
			AND e.visit_id <> 0 AND (e.kind = 'event' AND e.name = ANY(`+a.add(events)+`) OR e.kind = 'pageview' AND e.path = ANY(`+a.add(pages)+`))
			ORDER BY e.visit_id, e.at, e.id`, a...)
		if err != nil {
			return err
		}
		defer rows.Close()
		steps, err = funnelSteps(rows, names)
		return err
	})
	if steps == nil && err == nil {
		steps, err = funnelSteps(noRows{}, names)
	}
	return steps, err
}

// noRows is an answer with nothing in it.
type noRows struct{}

func (noRows) Next() bool        { return false }
func (noRows) Scan(...any) error { return nil }
func (noRows) Err() error        { return nil }

func (s *pgStore) EachVisit(ctx context.Context, q Query, goal string, fn func(*Visit)) error {
	return s.ask(ctx, q, true, func(tx platdb.Tx, where string, a args) error {
		rows, err := tx.Query(ctx, `SELECT `+msOf("e.at")+`, v.app, e.kind, e.name, e.path, e.source, e.utm_medium, e.utm_campaign, v.country, v.device, v.browser,
			e.visit_id, coalesce(e.props::text, '')`+pgEvents+where+` AND e.visit_id <> 0 ORDER BY e.visit_id, e.at, e.id`, a...)
		if err != nil {
			return err
		}
		defer rows.Close()
		return eachVisit(rows, goal, fn)
	})
}

func (s *pgStore) People(ctx context.Context, project string) (out []PersonVisit, err error) {
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT p.cookie, v.visit_id, v.first_at FROM analytics.visit_people v JOIN people.people p ON p.project_id = v.project_id AND p.id = v.person_id
			WHERE v.project_id = $1`, tx.Project)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (v PersonVisit, err error) {
			err = r.Scan(&v.Person, &v.Session, &v.At)
			v.At = v.At.UTC()
			return v, err
		})
		return err
	})
	return out, err
}

func (s *pgStore) Named(ctx context.Context, project string, match func(string) bool) (map[int64]bool, error) {
	out := map[int64]bool{}
	err := s.in(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT DISTINCT name, visit_id FROM analytics.events WHERE project_id = $1 AND visit_id <> 0 AND kind = 'event'`, tx.Project)
		if err != nil {
			return err
		}
		var name string
		var visit int64
		_, err = pgx.ForEachRow(rows, []any{&name, &visit}, func() error {
			if match(name) {
				out[visit] = true
			}
			return nil
		})
		return err
	})
	return out, err
}

func (s *pgStore) ForgetPeople(ctx context.Context, project, id string, before time.Time) error {
	return s.in(ctx, project, func(tx platdb.Tx) error {
		if before.IsZero() {
			// Their visits stay, as nobody's.
			_, err := tx.Exec(ctx, `DELETE FROM people.people WHERE project_id = $1 AND ($2 = '' OR cookie = $2)`, tx.Project, id)
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM analytics.visit_people v WHERE project_id = $1 AND first_at < $3
			AND ($2 = '' OR EXISTS (SELECT 1 FROM people.people p WHERE p.project_id = $1 AND p.id = v.person_id AND p.cookie = $2))`, tx.Project, id, platdb.MS(before))
		return err
	})
}

func (s *pgStore) Recent(ctx context.Context, since time.Time) (out []Event, err error) {
	err = s.db.Every(ctx, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT e.at, p.name, v.app, e.kind, e.name, e.path, e.source, e.ref_host, e.utm_source, e.utm_medium, e.utm_campaign, v.country, e.visitor, e.visit_id
			FROM analytics.events e JOIN analytics.visits v ON v.project_id = e.project_id AND v.id = e.visit_id JOIN core.projects p ON p.id = e.project_id
			WHERE e.at >= $1 AND e.kind <> 'auto' ORDER BY e.at, e.id`, platdb.MS(since))
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (e Event, err error) {
			err = r.Scan(&e.TS, &e.Project, &e.App, &e.Kind, &e.Name, &e.Path, &e.RefSource, &e.RefHost, &e.UTMSource, &e.UTMMedium, &e.UTMCamp, &e.Country, &e.Visitor, &e.Session)
			e.TS = e.TS.UTC()
			return e, err
		})
		return err
	})
	return out, err
}

func (s *pgStore) Apps(ctx context.Context, project string) (out []string, err error) {
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT app FROM (SELECT app FROM analytics.daily WHERE project_id = $1 UNION SELECT app FROM analytics.visits WHERE project_id = $1) AS x
			ORDER BY app COLLATE "C"`, tx.Project)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return out, err
}

func (s *pgStore) Purge(ctx context.Context, project string, before time.Time) (n int64, err error) {
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM analytics.events WHERE project_id = $1 AND at < $2`, tx.Project, platdb.MS(before))
		if err != nil {
			return err
		}
		n = tag.RowsAffected()
		for _, q := range []string{
			`DELETE FROM analytics.visits v WHERE project_id = $1 AND started_at < $2::date + 1
				AND NOT EXISTS (SELECT 1 FROM analytics.events e WHERE e.project_id = v.project_id AND e.visit_id = v.id)`,
			`DELETE FROM analytics.daily WHERE project_id = $1 AND day < $2::date`,
			`DELETE FROM analytics.vitals WHERE project_id = $1 AND day < $2::date`} {
			if _, err := tx.Exec(ctx, q, tx.Project, dayOf(before)); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

func (s *pgStore) Footprint(ctx context.Context, project string, before time.Time) (events, bytes int64, err error) {
	err = s.in(ctx, project, func(tx platdb.Tx) error {
		var to *time.Time
		if !before.IsZero() {
			to = &before
		}
		// 96 bytes: the row's header and its share of the four indexes.
		return tx.QueryRow(ctx, `SELECT count(*), coalesce(sum(pg_column_size(e.*) + 96), 0)::bigint FROM analytics.events e WHERE project_id = $1 AND ($2::timestamptz IS NULL OR at < $2)`,
			tx.Project, to).Scan(&events, &bytes)
	})
	return
}

func (s *pgStore) DeleteProject(ctx context.Context, project string) error {
	s.mu.Lock()
	keys, err := s.loadKeys(ctx)
	if err == nil {
		for k, of := range keys {
			if of[0] == project {
				if err = s.kv.KVDelete(ctx, keyNS, k); err != nil {
					break
				}
				delete(keys, k)
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.in(ctx, project, func(tx platdb.Tx) error {
		for _, t := range []string{"events", "visits", "daily", "vitals"} {
			if _, err := tx.Exec(ctx, `DELETE FROM analytics.`+t+` WHERE project_id = $1`, tx.Project); err != nil {
				return err
			}
		}
		return nil
	})
}

// ---- page speed ----

func (s *pgStore) AddVitals(ctx context.Context, rows []VitalCount) error {
	by := map[string][]VitalCount{}
	var projects []string
	for _, r := range rows {
		if by[r.Project] == nil {
			projects = append(projects, r.Project)
		}
		by[r.Project] = append(by[r.Project], r)
	}
	sort.Strings(projects)
	return s.db.Each(ctx, projects, func(tx platdb.Tx, project string) error {
		type appDay struct{ app, day string }
		pages := map[appDay]map[string]bool{} // the pages counted, at most maxVitalPaths an app and day
		sums := map[VitalCount]int64{}
		for _, r := range by[project] {
			k := appDay{r.App, r.Day}
			if pages[k] == nil {
				pages[k] = map[string]bool{}
				q, err := tx.Query(ctx, `SELECT DISTINCT path FROM analytics.vitals WHERE project_id = $1 AND app = $2 AND day = $3::date`, tx.Project, r.App, r.Day)
				if err != nil {
					return err
				}
				have, err := pgx.CollectRows(q, pgx.RowTo[string])
				if err != nil {
					return err
				}
				for _, p := range have {
					pages[k][p] = true
				}
			}
			r.Path = platdb.Text(r.Path)
			if !pages[k][r.Path] {
				if len(pages[k]) < maxVitalPaths {
					pages[k][r.Path] = true
				} else {
					r.Path = "(other)"
				}
			}
			n := r.N
			r.N = 0
			sums[r] += n
		}
		var app, day, path, metric []string
		var bucket []int32
		var n []int64
		for r, c := range sums {
			app, day, path, metric = append(app, r.App), append(day, r.Day), append(path, r.Path), append(metric, r.Metric)
			bucket, n = append(bucket, int32(r.Bucket)), append(n, c)
		}
		_, err := tx.Exec(ctx, `INSERT INTO analytics.vitals AS v (project_id, app, day, path, metric, bucket, samples)
			SELECT $1, app, day::date, path, metric, bucket, n FROM unnest($2::text[], $3::text[], $4::text[], $5::text[], $6::integer[], $7::bigint[]) AS u (app, day, path, metric, bucket, n)
			ON CONFLICT (project_id, app, day, path, metric, bucket) DO UPDATE SET samples = v.samples + excluded.samples`, tx.Project, app, day, path, metric, bucket, n)
		return err
	})
}

func (s *pgStore) Vitals(ctx context.Context, q Query) (out []VitalCount, err error) {
	err = s.in(ctx, q.Project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT app, to_char(day, 'YYYY-MM-DD'), path, metric, bucket, samples FROM analytics.vitals
			WHERE project_id = $1 AND ($2 = '' OR app = $2) AND ($3 = '' OR path = $3) AND day >= $4::date AND day <= $5::date`,
			tx.Project, q.App, q.Filters.Page, dayOf(q.From), dayOf(q.To.Add(-time.Millisecond)))
		if err != nil {
			return err
		}
		r := VitalCount{Project: q.Project}
		_, err = pgx.ForEachRow(rows, []any{&r.App, &r.Day, &r.Path, &r.Metric, &r.Bucket, &r.N}, func() error { out = append(out, r); return nil })
		return err
	})
	return out, err
}

// ---- salts and keys, in the platform state ----

// Salt is the day's visitor salt, made on first use; those older than two
// days go, so yesterday's visitors can't be linked to today's.
func (s *pgStore) Salt(ctx context.Context, day string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, ok, err := s.kv.KVGet(ctx, saltNS, day); err != nil || ok {
		return b, err
	}
	salt := make([]byte, 32)
	_, _ = rand.Read(salt)
	if err := s.kv.KVPut(ctx, saltNS, day, salt); err != nil {
		return nil, err
	}
	t, _ := time.Parse("2006-01-02", day)
	return salt, s.forgetSalts(ctx, t.Add(-48*time.Hour))
}

func (s *pgStore) ForgetSalts(ctx context.Context, before time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.forgetSalts(ctx, before)
}

func (s *pgStore) forgetSalts(ctx context.Context, before time.Time) error {
	all, err := s.kv.KVList(ctx, saltNS)
	if err != nil {
		return err
	}
	for day := range all {
		if day < dayOf(before) {
			if err := s.kv.KVDelete(ctx, saltNS, day); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *pgStore) loadKeys(ctx context.Context) (map[string][2]string, error) {
	if s.keys != nil {
		return s.keys, nil
	}
	all, err := s.kv.KVList(ctx, keyNS)
	if err != nil {
		return nil, err
	}
	keys := map[string][2]string{}
	for k, b := range all {
		var of [2]string
		if err := json.Unmarshal(b, &of); err != nil {
			return nil, err
		}
		keys[k] = of
	}
	s.keys = keys
	return keys, nil
}

func (s *pgStore) Key(ctx context.Context, project, app string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys, err := s.loadKeys(ctx)
	if err != nil {
		return "", err
	}
	of := [2]string{project, app}
	for k, v := range keys {
		if v == of {
			return k, nil
		}
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	k := "tak_" + hex.EncodeToString(b[:])
	v, _ := json.Marshal(of)
	if err := s.kv.KVPut(ctx, keyNS, k, v); err != nil {
		return "", err
	}
	keys[k] = of
	return k, nil
}

func (s *pgStore) LookupKey(ctx context.Context, key string) (string, string, bool) {
	if !strings.HasPrefix(key, "tak_") {
		return "", "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	keys, err := s.loadKeys(ctx)
	of, ok := keys[key]
	return of[0], of[1], ok && err == nil
}
