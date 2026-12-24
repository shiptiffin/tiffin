package experiments

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/mod/platdb/pgtest"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

type fixture struct {
	t     *testing.T
	m     *Module
	p     *platform.Platform
	api   http.Handler
	owner string
	at    time.Time // the module's now
	visit int64
}

func setup(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	db, err := state.Open(filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tm := tokens.NewManager(db)
	owner, _, err := tm.Bootstrap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := &platform.Platform{DB: db, Tokens: tm, Engine: change.NewEngine(db), Home: root, DataRoot: root, Domain: "box.test",
		PublicURL: "https://dashboard.box.test", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, c := range []string{`{"project":"shop","apps":{"web":{"routes":["shop.test"]}}}`} {
		man, err := manifest.Parse([]byte(c))
		if err != nil {
			t.Fatal(err)
		}
		res, err := change.Resources(man)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := p.Engine.Plan(ctx, man.Project, res)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Engine.Apply(ctx, change.ApplyRequest{Plan: plan, Confirm: plan.Hash, Actor: change.Actor{Kind: "system", ID: "test"}, Authorize: func(*change.Plan) error { return nil }}); err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{t: t, p: p, owner: owner, at: time.Date(2027, 1, 4, 12, 0, 0, 0, time.UTC)}
	for _, x := range platform.Modules() {
		if m, ok := x.(*Module); ok {
			f.m = m
		}
	}
	f.m.setup(p, &store{pgtest.Open(t, db)})
	f.m.now = func() time.Time { return f.at }
	f.api = api.New(api.Deps{DB: db, Engine: p.Engine, Tokens: tm, Platform: p}).Handler()
	return f
}

func (f *fixture) call(method, path string, body any) (int, map[string]any) {
	f.t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "/v1/projects/"+path, strings.NewReader(string(b)))
	r.Header.Set("Authorization", "Bearer "+f.owner)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (f *fixture) must(method, path string, body any) map[string]any {
	f.t.Helper()
	c, out := f.call(method, path, body)
	if c >= 300 {
		f.t.Fatalf("%s %s: %d %v", method, path, c, out)
	}
	return out
}

func latest(e map[string]any) map[string]any { return e["rounds"].([]any)[0].(map[string]any) }

func (f *fixture) sql(q string, args ...any) {
	f.t.Helper()
	if err := f.m.store.db.In(context.Background(), "shop", func(tx platdb.Tx) error {
		_, err := tx.Exec(context.Background(), strings.ReplaceAll(q, "$P", "'"+tx.Project+"'"), args...)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
}

// visits makes n visits, spread over the days before to, that saw /pricing; reached of
// them went on to /start, half of those by way of a click on "plan".
func (f *fixture) visits(n, reached int, to time.Time, days int, round int64, version string) {
	first := f.visit + 1
	f.visit += int64(n)
	f.sql(`INSERT INTO analytics.visits (project_id, id, app, started_at) SELECT $P, i, 'web', $3::timestamptz - (i - $1::bigint) * ($4::int * interval '1 day' - interval '1 hour') / ($2::bigint - $1::bigint + 1) - interval '30 minutes'
		FROM generate_series($1::bigint, $2::bigint) i`, first, f.visit, to, days)
	ev := func(kind, name, path string, after string, k int) {
		f.sql(`INSERT INTO analytics.events (project_id, id, visit_id, at, kind, name, path, visitor) SELECT $P, (SELECT coalesce(max(id), 0) FROM analytics.events) + row_number() OVER (), id, started_at + $3::text::interval, $4, $5, $6, 1
			FROM analytics.visits WHERE id BETWEEN $1::bigint AND $2::bigint AND ((id - $1::bigint) * $7::bigint) % ($2::bigint - $1::bigint + 1) < $7::bigint`, first, f.visit, after, kind, name, path, k)
	}
	ev("pageview", "pageview", "/pricing", "0", n)
	ev("auto", "$leave", "/pricing", "20 seconds", n)
	ev("event", "plan", "/pricing", "10 seconds", reached/2)
	ev("pageview", "pageview", "/start", "15 seconds", reached)
	if round != 0 {
		f.sql(`INSERT INTO experiments.assignments (project_id, round_id, visit_id, version) SELECT $P, $1, id, $2 FROM analytics.visits WHERE id BETWEEN $3::bigint AND $4::bigint`, round, version, first, f.visit)
	}
}

func (f *fixture) served() []edge.Experiment { return f.m.hosts()["shop.test"] }

func draft() map[string]any {
	return map[string]any{"key": "price", "question": "Does showing the price send more people on?", "versions": []string{"Price hidden", "Price shown"},
		"pages": []string{"/pricing"}, "goal": "page:/start", "guard": "outcome:bought", "steps": []string{"plan"}}
}

// A question from its draft to its lesson, and asked again.
func TestAnExperiment(t *testing.T) {
	f := setup(t)
	ctx := context.Background()

	// Nobody came yet: it can be written down, not started.
	e := f.must("POST", "shop/experiments", draft())
	if est := latest(e)["estimate"].(map[string]any); est["possible"] != false || est["why"] != "No visits have been counted yet." {
		t.Fatalf("estimate: %v", est)
	}
	if c, out := f.call("POST", "shop/experiments/price/start", nil); c != 409 {
		t.Fatalf("started with no visits: %d %v", c, out)
	}

	// Four weeks of 40 visitors a day, one in five going on. Scrapers, which
	// load the page and say nothing, don't count.
	f.visits(1120, 224, f.at, 28, 0, "")
	f.sql(`INSERT INTO analytics.visits (project_id, id, app, started_at) SELECT $P, 900000 + i, 'web', $1::timestamptz - interval '3 days' FROM generate_series(1, 500) i`, f.at)
	f.sql(`INSERT INTO analytics.events (project_id, id, visit_id, at, kind, name, path, visitor) SELECT $P, 900000 + i, 900000 + i, $1::timestamptz - interval '3 days', 'pageview', 'pageview', '/pricing', 1 FROM generate_series(1, 500) i`, f.at)
	d := draft()
	e = f.must("POST", "shop/experiments", d)
	est := latest(e)["estimate"].(map[string]any)
	if est["perDay"].(float64) < 40 || est["perDay"].(float64) > 40.5 || est["rate"] != 0.2 || est["possible"] != true || est["weeks"] != 3.0 {
		t.Fatalf("estimate: %v", est)
	}
	// Until it starts everyone gets today's version, and either can be looked at.
	if s := f.served(); len(s) != 1 || s[0].Everyone != "a" || s[0].Key != "price" || len(s[0].Seed) != 32 {
		t.Fatalf("served in draft: %+v", s)
	}
	v := latest(e)["versions"].([]any)[1].(map[string]any)
	if v["look"] != "https://shop.test/pricing?tiffin-version=price%3Ab" {
		t.Fatalf("look: %v", v)
	}

	e = f.must("POST", "shop/experiments/price/start", nil)
	start := f.at
	if s := f.served(); s[0].Everyone != "" || latest(e)["state"] != "running" || latest(e)["endsAt"] != start.Add(5*week).Format(time.RFC3339) {
		t.Fatalf("running: %+v, %v", s, latest(e))
	}
	if c, _ := f.call("POST", "shop/experiments", draft()); c != 409 {
		t.Fatal("a second round began beside the first")
	}
	round := f.served()[0].Round

	// Three weeks later, enough came. Before the week is full there is no
	// verdict and no hint of who leads.
	f.visits(420, 84, start.Add(3*week), 21, round, "a")
	f.visits(420, 134, start.Add(3*week), 21, round, "b")
	f.at = start.Add(5 * 24 * time.Hour)
	if err := f.m.look(ctx); err != nil {
		t.Fatal(err)
	}
	e = f.must("GET", "shop/experiments/price", nil)
	r := latest(e)
	if r["state"] != "running" || r["reached"].(float64) == 0 || strings.Contains(string(asJSON(e)), `"results"`) {
		t.Fatalf("while it runs: %s", asJSON(e))
	}
	f.at = start.Add(3*week + 2*time.Hour)
	if err := f.m.look(ctx); err != nil {
		t.Fatal(err)
	}
	e = f.must("GET", "shop/experiments/price", nil)
	r = latest(e)
	if r["verdict"] != "won" || r["winner"] != "b" || r["countedTo"] != start.Add(3*week).Format(time.RFC3339) || !strings.Contains(r["why"].(string), "32% of 420 visitors reached /start, against 20% of 420") {
		t.Fatalf("verdict: %s", asJSON(r))
	}
	res := r["versions"].([]any)[1].(map[string]any)["results"].([]any)
	if step := res[2].(map[string]any); len(res) != 3 || step["measure"] != "plan" || step["kind"] != "step" || step["reached"] != 67.0 {
		t.Fatalf("results: %s", asJSON(res))
	}
	if s := f.served(); s[0].Everyone != "b" {
		t.Fatalf("after the verdict: %+v", s)
	}

	// The verdict stands whatever comes later.
	f.visits(400, 0, f.at, 1, round, "b")
	if err := f.m.look(ctx); err != nil {
		t.Fatal(err)
	}
	if again := latest(f.must("GET", "shop/experiments/price", nil)); again["why"] != r["why"] {
		t.Fatalf("the verdict changed: %v", again["why"])
	}
	e = f.must("POST", "shop/experiments/price/finish", map[string]any{"lesson": "People go on when they know what it costs."})
	if latest(e)["state"] != "closed" || len(f.served()) != 0 {
		t.Fatalf("finished: %v, %v", latest(e), f.served())
	}

	// Asked again: a new round beside the old one.
	d["change"] = "The price with the yearly saving"
	e = f.must("POST", "shop/experiments", d)
	if rs := e["rounds"].([]any); len(rs) != 2 || rs[0].(map[string]any)["number"] != 2.0 || rs[1].(map[string]any)["lesson"] == nil {
		t.Fatalf("round 2: %s", asJSON(e))
	}
	if c, _ := f.call("DELETE", "shop/experiments/price", nil); c != 204 || len(f.served()) != 0 {
		t.Fatalf("delete: %d", c)
	}
	if c, _ := f.call("GET", "shop/experiments/price", nil); c != 404 {
		t.Fatal("still there")
	}
}

func asJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// Too few visitors end a round when its time is up, a harmful version at
// once, and people given two versions are left out.
func TestRoundsThatDontGoWell(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	begin := func() (int64, time.Time) {
		t.Helper()
		d := draft()
		delete(d, "guard")
		f.must("POST", "shop/experiments", d)
		f.must("POST", "shop/experiments/price/start", nil)
		return f.served()[0].Round, f.at
	}
	look := func() map[string]any {
		t.Helper()
		if err := f.m.look(ctx); err != nil {
			t.Fatal(err)
		}
		return latest(f.must("GET", "shop/experiments/price", nil))
	}
	f.visits(1120, 224, f.at, 28, 0, "")

	round, start := begin()
	f.visits(100, 20, start.Add(4*week), 28, round, "a")
	f.visits(100, 24, start.Add(4*week), 28, round, "b")
	f.at = start.Add(4*week + time.Hour)
	if r := look(); r["state"] != "running" {
		t.Fatalf("decided too soon: %s", asJSON(r))
	}
	f.at = start.Add(5*week + time.Hour)
	if r := look(); r["verdict"] != "none" || r["winner"] != "a" || !strings.Contains(r["why"].(string), "Fewer visitors came") {
		t.Fatalf("out of time: %s", asJSON(r))
	}
	f.must("POST", "shop/experiments/price/finish", map[string]any{"lesson": "Too quiet to tell on this page."})

	f.visits(1120, 224, f.at, 28, 0, "")
	round, start = begin()
	f.visits(90, 30, start.Add(48*time.Hour), 2, round, "a")
	f.visits(90, 3, start.Add(48*time.Hour), 2, round, "b")
	f.at = start.Add(48 * time.Hour)
	if r := look(); r["verdict"] != "lost" || !strings.HasPrefix(r["why"].(string), "Ended early") {
		t.Fatalf("harm: %s", asJSON(r))
	}
	f.must("POST", "shop/experiments/price/finish", map[string]any{"lesson": "The new form does not open."})

	// One person's two visits count once, and with both versions not at all.
	f.visits(1120, 224, f.at, 28, 0, "")
	round, start = begin()
	at := f.visit
	f.visits(4, 0, start.Add(24*time.Hour), 1, round, "a")
	f.visits(1, 1, start.Add(24*time.Hour), 1, round, "b")
	f.sql(`INSERT INTO people.people (project_id, cookie) VALUES ($P, 'one'), ($P, 'two')`)
	f.sql(`INSERT INTO analytics.visit_people (project_id, visit_id, person_id, first_at) SELECT $P, v.id, p.id, now() FROM people.people p
		JOIN analytics.visits v ON v.id = ANY(CASE p.cookie WHEN 'one' THEN ARRAY[$1::bigint, $1::bigint + 1] ELSE ARRAY[$1::bigint + 2, $1::bigint + 4] END)`, at+1)
	f.at = start.Add(25 * time.Hour)
	r := look()
	if vs := r["versions"].([]any); vs[0].(map[string]any)["visitors"] != 2.0 || vs[1].(map[string]any)["visitors"] != nil && vs[1].(map[string]any)["visitors"] != 0.0 || r["mixed"] != 1.0 {
		t.Fatalf("people: %s", asJSON(r))
	}
	if r := latest(f.must("POST", "shop/experiments/price/stop", map[string]any{"why": "The page was down."})); r["verdict"] != "stopped" || r["winner"] != "a" {
		t.Fatalf("stopped: %s", asJSON(r))
	}
}

// Sign-ups and payments made in, or credited to, a visit count for its version.
func TestOutcomes(t *testing.T) {
	f := setup(t)
	f.visits(3, 0, f.at, 2, 0, "")
	f.sql(`INSERT INTO people.touches (project_id, visit_id) VALUES ($P, 1), ($P, 2), ($P, 3)`)
	f.sql(`INSERT INTO people.signups (project_id, user_id, at, matched, touch_id) SELECT $P, 'u', $1, 'visit', id FROM people.touches WHERE visit_id = 1`, f.at.Add(-time.Minute))
	f.sql(`INSERT INTO core.connections (project_id, provider) VALUES ($P, 'stripe')`)
	pay := `INSERT INTO sales.payments (project_id, connection_id, external_id, at, kind, amount, currency, account_amount, account_currency, checkout, last_touch_id)
		SELECT $P, (SELECT id FROM core.connections), $1, $2::timestamptz, $3, 100, 'usd', 100, 'usd', $4, (SELECT id FROM people.touches WHERE visit_id = $5::bigint)`
	f.sql(pay, "ch_1", f.at.Add(-time.Minute), "payment", "", 1)
	f.sql(pay, "ch_2", f.at.Add(-time.Minute), "payment", "cs_2", nil)
	f.sql(pay, "ch_3", f.at.Add(-time.Minute), "renewal", "", 3)
	f.sql(`INSERT INTO sales.checkouts (project_id, external_id, returned_at, touch_id) SELECT $P, 'cs_2', now(), id FROM people.touches WHERE visit_id = 2`)
	tally, _, err := f.m.store.count(context.Background(), "shop", &Round{Goal: signedUp, Guard: bought, Steps: []string{}}, f.at.Add(-4*week), f.at)
	if err != nil {
		t.Fatal(err)
	}
	if tally[0][0] != (Count{3, 1}) || tally[0][1] != (Count{3, 2}) {
		t.Fatalf("sign-ups, payments: %v", tally)
	}
}

func TestDraftsAreChecked(t *testing.T) {
	f := setup(t)
	for name, change := range map[string]func(map[string]any){
		"one version":         func(d map[string]any) { d["versions"] = []string{"Only"} },
		"a goal of the wrong": func(d map[string]any) { d["goal"] = "outcome:happy" },
		"a goal not a path":   func(d map[string]any) { d["goal"] = "page:pricing" },
		"the guard is goal":   func(d map[string]any) { d["guard"] = "page:/start" },
		"a star inside":       func(d map[string]any) { d["pages"] = []string{"/a/*/b"} },
		"a key for code":      func(d map[string]any) { d["key"] = "Price Test" },
	} {
		d := draft()
		change(d)
		if c, out := f.call("POST", "shop/experiments", d); c != 422 {
			t.Errorf("%s: %d %v", name, c, out)
		}
	}
	d := draft()
	d["pages"] = []string{"/guides/*"}
	f.visits(10, 2, f.at, 2, 0, "")
	f.sql(`UPDATE analytics.events SET path = '/guides/a_b' WHERE path = '/pricing' AND visit_id <= 4`)
	f.sql(`UPDATE analytics.events SET path = '/guidesx' WHERE path = '/pricing'`)
	if est := latest(f.must("POST", "shop/experiments", d))["estimate"].(map[string]any); est["rate"] != 0.25 {
		t.Errorf("below a path: %v", est)
	}
	// A server that comes up without Postgres still knows what to serve.
	if err := f.p.DB.KVPut(context.Background(), kvNS, "shop", asJSON([]edge.Experiment{{Round: 1, Key: "price", Versions: []string{"a", "b"}, Seed: "00"}})); err != nil {
		t.Fatal(err)
	}
	f.m.store = &store{platdb.New(f.p.DB, slog.New(slog.NewTextHandler(io.Discard, nil)))}
	if err := f.m.look(context.Background()); err == nil || len(f.served()) != 1 || f.served()[0].Everyone != "" {
		t.Errorf("without Postgres: %v, %v", err, f.served())
	}
}

// A busy site's rows, just moved in and unknown to the planner, are counted in
// about a second; joins it took for tiny ones once took half a minute.
func TestCountingIsQuick(t *testing.T) {
	f := setup(t)
	f.visits(20000, 4000, f.at, 28, 0, "")
	began := time.Now()
	tally, _, err := f.m.store.count(context.Background(), "shop", &Round{Goal: "page:/start", Guard: bought, Steps: []string{"plan"}}, f.at.Add(-4*week), f.at)
	if err != nil || tally[0][0] != (Count{20000, 4000}) || tally[0][2] != (Count{20000, 2000}) {
		t.Fatalf("%v %v", tally, err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("counting took %s", took)
	}
}
