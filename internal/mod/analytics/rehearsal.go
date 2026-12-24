package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/mod/datakit"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// The rehearsal of the move to Postgres: a copy of the SQLite files is moved
// into a database of its own, and both are asked every question the dashboard
// and the CLI ask. What differs is logged as an error. Nothing it does touches
// the data that is served, and it cleans up after itself.

const (
	rehearsalDB = "tiffin_rehearsal"
	rehearsalNS = "analytics-rehearsal"
)

// practice is how the last rehearsal went.
type practice struct {
	mu sync.Mutex
	r  Rehearsal
}

// Rehearsal is one rehearsal's outcome.
type Rehearsal struct {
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

func (r Rehearsal) good() bool { return r.Error == "" && r.Different == 0 && !r.At.IsZero() }

func (p *practice) detail() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.r
	switch {
	case r.At.IsZero():
		return ""
	case r.Error != "":
		return "rehearsal of the move to Postgres failed: " + r.Error
	case r.Different > 0:
		return fmt.Sprintf("rehearsal of the move to Postgres: %d of %d answers differ: %s", r.Different, r.Questions, strings.Join(r.Differences, "; "))
	}
	return fmt.Sprintf("rehearsal of the move to Postgres: all %d answers for %d projects are the same (%s, %d s)", r.Questions, r.Projects, r.At.Format("Jan 2 15:04"), r.Seconds)
}

// systemDatabases is the postgres module (it imports nothing of ours).
type systemDatabases interface {
	SystemDatabase(ctx context.Context, p *platform.Platform, name string) (string, error)
	DropSystemDatabase(ctx context.Context, p *platform.Platform, name string) error
}

// rehearse runs it once per version, and again at the next start when it did
// not go well.
func (m *Module) rehearse(ctx context.Context, root string) {
	if b, ok, err := m.p.DB.KVGet(ctx, rehearsalNS, "last"); err == nil && ok {
		var last Rehearsal
		if json.Unmarshal(b, &last) == nil && last.Version == m.p.Version && last.good() {
			m.practice.mu.Lock()
			m.practice.r = last
			m.practice.mu.Unlock()
			return
		}
	}
	db := platdb.Of()
	if db == nil {
		return
	}
	select { // Postgres is up, and the box has had time to settle
	case <-ctx.Done():
		return
	case <-db.Ready():
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Minute):
	}
	var pg systemDatabases
	for _, x := range platform.Modules() {
		if s, ok := x.(systemDatabases); ok {
			pg = s
		}
	}
	if pg == nil {
		return
	}
	drop := func() error {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return pg.DropSystemDatabase(c, m.p, rehearsalDB)
	}
	r := func() Rehearsal {
		if err := drop(); err != nil { // one that was cut short
			return Rehearsal{Error: err.Error()}
		}
		dsn, err := pg.SystemDatabase(ctx, m.p, rehearsalDB)
		if err != nil {
			return Rehearsal{Error: err.Error()}
		}
		r := m.rehearsal(ctx, root, dsn)
		if err := drop(); err != nil && r.Error == "" {
			r.Error = "cleaning up: " + err.Error()
		}
		return r
	}()
	if ctx.Err() != nil {
		return
	}
	r.Version, r.At = m.p.Version, time.Now().UTC()
	m.practice.mu.Lock()
	m.practice.r = r
	m.practice.mu.Unlock()
	b, _ := json.Marshal(r)
	if err := m.p.DB.KVPut(ctx, rehearsalNS, "last", b); err != nil {
		m.p.Log.Error("analytics: keeping the rehearsal's outcome", "err", err)
	}
	if r.good() {
		m.p.Log.Info("analytics: " + m.practice.detail())
	} else {
		m.p.Log.Error("analytics: " + m.practice.detail())
	}
}

// rehearsal moves a copy of root's files into dsn and compares.
func (m *Module) rehearsal(ctx context.Context, root, dsn string) (r Rehearsal) {
	began := time.Now()
	defer func() { r.Seconds = int(time.Since(began).Seconds() + 0.5) }()
	fail := func(err error) Rehearsal { r.Error = err.Error(); return r }

	dir := filepath.Join(root, "analytics", "rehearsal")
	if err := os.RemoveAll(dir); err != nil {
		return fail(err)
	}
	defer os.RemoveAll(dir)
	if err := os.MkdirAll(filepath.Join(dir, "analytics"), 0o700); err != nil {
		return fail(err)
	}
	for _, f := range []string{"analytics", "attribution"} {
		f += ".db"
		if err := datakit.SQLiteSnapshot(ctx, filepath.Join(root, "analytics", f), filepath.Join(dir, "analytics", f)); err != nil {
			return fail(fmt.Errorf("copying %s: %w", f, err))
		}
	}

	st := &rehearsalState{State: m.p.DB, kv: map[string]map[string][]byte{}}
	db := platdb.New(st, m.p.Log)
	mv := analyticsMove(m.stripeLive)
	db.Root, db.Moves = dir, []platdb.Move{mv}
	if err := db.Open(ctx, dsn); err != nil {
		return fail(err)
	}
	defer db.Close()
	if b := st.kv["platdb"]["moved/"+mv.Name]; b != nil {
		_ = json.Unmarshal(b, &r.Rows)
	}

	lite, err := OpenSQLite(filepath.Join(dir, mv.Attach["stats"]))
	if err != nil {
		return fail(err)
	}
	defer lite.Close()
	attr, err := openAttrStore(filepath.Join(dir, mv.File))
	if err != nil {
		return fail(err)
	}
	defer attr.close()
	was, is := m.shadow(lite, attr), m.shadow(newPGStore(db, st), nil)
	defer was.queue.close()
	defer is.queue.close()
	defer revStates.Delete(was)
	defer revStates.Delete(is)

	projects, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		return fail(err)
	}
	sort.Strings(projects)
	c := newComparison(was, is, &r)
	for _, p := range projects {
		if ctx.Err() != nil {
			return fail(ctx.Err())
		}
		c.project(ctx, p)
	}
	for _, period := range []string{"7d", "30d"} {
		c.ask(ctx, "/v1/analytics/box", url.Values{"period": {period}})
		c.ask(ctx, "/v1/analytics/box/journeys", url.Values{"period": {period}})
	}
	r.Projects = len(projects)
	return r
}

// shadow is a module that answers questions from st and does nothing else.
func (m *Module) shadow(st Store, attr records) *Module {
	s := &Module{attr: attr}
	s.setup(m.p, st, m.geo)
	s.started.Store(true)
	s.rev().lastSweep = time.Now().Add(24 * time.Hour) // the real one sweeps
	return s
}

func (m *Module) registerReads(a huma.API) { m.RegisterAPI(a, m.p) }

type comparison struct {
	was, is *Module
	a, b    http.Handler
	r       *Rehearsal
	now     time.Time
}

func newComparison(was, is *Module, r *Rehearsal) *comparison {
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

// rehearsalState reads the platform's state and keeps what the rehearsal
// writes to itself.
type rehearsalState struct {
	platdb.State
	mu sync.Mutex
	kv map[string]map[string][]byte
}

func (*rehearsalState) AdoptProjectUID(context.Context, string, string) error { return nil }
func (*rehearsalState) RetireProject(context.Context, string) error           { return nil }
func (*rehearsalState) GoneProjects(context.Context) ([]string, error)        { return nil, nil }
func (*rehearsalState) ForgetGone(context.Context, string) error              { return nil }

func (s *rehearsalState) KVGet(_ context.Context, ns, k string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.kv[ns][k]
	return v, ok, nil
}

func (s *rehearsalState) KVPut(_ context.Context, ns, k string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kv[ns] == nil {
		s.kv[ns] = map[string][]byte{}
	}
	s.kv[ns][k] = v
	return nil
}

func (s *rehearsalState) KVDelete(_ context.Context, ns, k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.kv[ns], k)
	return nil
}

func (s *rehearsalState) KVList(_ context.Context, ns string) (map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]byte{}
	for k, v := range s.kv[ns] {
		out[k] = v
	}
	return out, nil
}
