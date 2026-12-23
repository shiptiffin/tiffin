package analytics

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/platform"
)

const (
	ann = "AAAAAAAAAAAAAAAAAAAAAA"
	bob = "BBBBBBBBBBBBBBBBBBBBBA"
)

func getJSON(t *testing.T, p *platform.Platform, token, path string, out any) {
	t.Helper()
	h := api.New(api.Deps{DB: p.DB, Engine: p.Engine, Tokens: p.Tokens, Platform: p, PublicURL: p.PublicURL}).Handler()
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
		t.Fatal(err)
	}
}

// Ann bought last week and is back; Bob is new; a third visitor isn't remembered.
func TestReturningPeople(t *testing.T) {
	m, p, owner, _ := filterFixture(t)
	ctx := context.Background()
	now := time.Now().UTC().Add(-2 * time.Hour)
	ev := func(at time.Time, sess int64, kind, name, path, person, props string) Event {
		return Event{TS: at, Project: "shop", App: "web", Kind: kind, Name: name, Path: path, Session: sess, Visitor: sess, Person: person, Props: props, RefSource: "Google", UTMCamp: "spring"}
	}
	old := now.AddDate(0, 0, -5)
	if err := m.store.Insert(ctx, []Event{
		ev(old, 501, "pageview", "pageview", "/", ann, ""),
		ev(old.Add(time.Minute), 501, "event", "purchase", "/", "", `{"plan":"pro"}`),
		ev(now, 502, "pageview", "pageview", "/", ann, ""),
		ev(now.Add(20*time.Second), 502, kindAuto, "$leave", "/", "", `{"seconds":20,"scroll":50}`),
		ev(now.Add(30*time.Second), 502, "pageview", "pageview", "/", ann, ""),
		ev(now.Add(40*time.Second), 502, kindAuto, "$leave", "/", "", `{"seconds":10,"scroll":80}`),
		ev(now.Add(time.Minute), 503, "pageview", "pageview", "/pricing", bob, ""),
		ev(now.Add(2*time.Minute), 503, "event", "plan_chosen", "/pricing", "", `{"plan":"team"}`),
		ev(now.Add(3*time.Minute), 504, "pageview", "pageview", "/", "", ""),
		ev(now.Add(4*time.Minute), 504, kindAuto, "$leave", "/", "", `{"seconds":4}`),
	}); err != nil {
		t.Fatal(err)
	}
	// Bob's cookie is older than anything kept of his visits.
	if err := m.attr.putFirstVisit(ctx, "shop", bob, Touch{At: now.AddDate(0, 0, -20)}); err != nil {
		t.Fatal(err)
	}

	var j Journeys
	getJSON(t, p, owner, "/v1/analytics/journeys?project=shop&period=7d", &j)
	by := map[string]*Visit{}
	for _, v := range j.Visits {
		by[v.ID] = v
	}
	if v := by["1f6"]; v == nil || v.Before == nil || v.Before.Visits != 1 || !v.Before.Bought || v.Outcome != "bounced" || v.Pages != 1 || v.Seconds != 30 || v.Steps[0].Loads != 2 || v.Steps[0].Scroll != 80 {
		t.Errorf("customer who came back: %+v", v)
	}
	if v := by["1f7"]; v == nil || v.Before == nil || v.Before.Visits != 0 || v.Before.FirstAt.IsZero() || v.Steps[1].Props["plan"] != "team" {
		t.Errorf("known from before journeys: %+v", v)
	}
	if v := by["1f8"]; v == nil || v.Person != "" || v.Before != nil {
		t.Errorf("not remembered: %+v", v)
	}
	if v := by["1f5"]; v == nil || v.Before != nil || v.Outcome != "bought" || v.Goal != "purchase" {
		t.Errorf("first visit: %+v", v)
	}

	for query, want := range map[string]int{"who=customers": 1, "who=returning": 2, "who=new": 1, "person=" + ann: 2, "visit=1f7": 1, "source=direct": 0, "source=Google": 4, "outcome=bought": 1} {
		var got Journeys
		getJSON(t, p, owner, "/v1/analytics/journeys?project=shop&"+query, &got)
		if got.Total != want || len(got.Visits) != want {
			t.Errorf("%s: %d, want %d", query, got.Total, want)
		}
	}

	// A page at a time, each visit once.
	seen, cursor := map[string]bool{}, ""
	for range 10 {
		var got Journeys
		getJSON(t, p, owner, "/v1/analytics/journeys?project=shop&period=7d&limit=1&cursor="+cursor, &got)
		if got.Total != 4 || len(got.Visits) != 1 || seen[got.Visits[0].ID] {
			t.Fatalf("page: %+v", got)
		}
		seen[got.Visits[0].ID] = true
		if cursor = got.NextCursor; cursor == "" {
			break
		}
	}
	if len(seen) != 4 {
		t.Errorf("paged through %d of 4", len(seen))
	}

	var paths Paths
	getJSON(t, p, owner, "/v1/analytics/paths?project=shop&period=7d", &paths)
	if paths.People != (PeopleCount{New: 1, Returning: 2, Customers: 1, Unknown: 1}) || paths.Bought != 1 || paths.Bounced != 2 || paths.Left != 1 {
		t.Errorf("paths: %+v %+v", paths.People, paths.Outcomes)
	}
	if len(paths.Campaigns) != 1 || paths.Campaigns[0].Campaign != "spring" || paths.Campaigns[0].Visits != 4 || paths.Campaigns[0].Bought != 1 {
		t.Errorf("campaigns: %+v", paths.Campaigns)
	}

	var all Rollup
	getJSON(t, p, owner, "/v1/analytics/box/journeys?period=7d", &all)
	if len(all.Projects) != 1 || all.Projects[0].Visits != 4 || all.Projects[0].Returning != 2 || all.Projects[0].LostAt != "/" || all.Projects[0].Lost != 2 || all.Bought != 1 {
		t.Errorf("rollup: %+v", all)
	}

	// Opting out unlinks what was kept.
	if err := m.store.ForgetPeople(ctx, "shop", ann, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if left, _ := m.store.People(ctx, "shop"); len(left) != 1 || left[0].Person != bob {
		t.Errorf("after opting out: %+v", left)
	}
}

// A sale Stripe confirms makes the visit that came back from its checkout one that bought.
func TestAPaidCheckoutIsASale(t *testing.T) {
	m, p, owner, _ := filterFixture(t)
	ctx := context.Background()
	at := time.Now().UTC().Add(-time.Hour)
	if err := m.store.Insert(ctx, []Event{{TS: at, Project: "shop", App: "web", Kind: "pageview", Name: "pageview", Path: "/thanks", Session: 77, Visitor: 77}}); err != nil {
		t.Fatal(err)
	}
	if err := m.attr.putCheckout(ctx, "shop", "cs_live_1", Touch{Session: 77}, at); err != nil {
		t.Fatal(err)
	}
	if _, err := m.attr.db.Exec(`INSERT INTO payments(project, id, provider, kind, at, amount, currency, account_amount, account_currency, checkout) VALUES ('shop', 'pi_1', 'stripe', 'payment', ?, 2900, 'usd', 2900, 'usd', 'cs_live_1')`, at.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	var j Journeys
	getJSON(t, p, owner, "/v1/analytics/journeys?project=shop&period=24h", &j)
	if len(j.Visits) != 1 || j.Visits[0].Outcome != "bought" || j.Visits[0].Paid != 2900 || j.Visits[0].Currency != "usd" {
		t.Fatalf("%+v", j.Visits)
	}
	// The link outlives the 30 days an unpaid checkout is kept.
	if err := m.attr.purge(ctx, at.AddDate(0, 0, 60)); err != nil {
		t.Fatal(err)
	}
	if s, _ := m.attr.sales(ctx, "shop"); s[77].amount != 2900 {
		t.Fatalf("forgot the sale: %+v", s)
	}
}

// The edge and the script telling the same page view is one; a person
// loading the page again is not.
func TestOnePageToldTwice(t *testing.T) {
	m, _, _, _ := filterFixture(t)
	at := time.Now().UTC().Truncate(24 * time.Hour).Add(12 * time.Hour)
	const ua = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
	hit := func(ms int, path, src string) {
		m.pipe.Add(context.Background(), Hit{At: at.Add(time.Duration(ms) * time.Millisecond), Project: "shop", App: "web", Kind: "pageview", URL: "https://shop.box.test" + path,
			IP: "203.0.113.9", UA: ua, Lang: true, Src: src})
	}
	hit(0, "/", "edge")
	hit(5000, "/learn/", "script")
	hit(5400, "/learn/", "edge")
	hit(9000, "/learn/", "edge")
	hit(12000, "/a", "script")
	hit(12100, "/b", "edge")
	var got []string
	for _, e := range m.pipe.buf {
		got = append(got, e.Path)
	}
	if s := strings.Join(got, " "); s != "/ /learn/ /learn/ /a /b" {
		t.Fatal(s)
	}
}

func TestOlderStoreIsUpgraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "analytics.db")
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	const secret = "/m/8T_GorHXzyWg12KwqMlIwg2kzXtg4yXtCKYMfPzDBSo"
	for _, q := range []string{
		strings.Replace(sqliteSchema[0], ", person TEXT NOT NULL DEFAULT ''", "", 1),
		`INSERT INTO events VALUES (1, 1, '2026-12-20', 'shop', 'web', 'pageview', 'pageview', '', '` + secret + `', 'google', '', '', '', '', '', '', '', '', 1, 1, '', 'edge')`,
		`INSERT INTO events VALUES (2, 2, '2026-12-20', 'shop', 'web', 'auto', '$click', '', '/', '', '', '', '', '', '', '', '', '', 1, 1, '{"text":"Mine","to":"` + secret + `"}', 'script')`,
		`INSERT INTO events VALUES (3, 3, '2026-12-20', 'shop', 'web', 'event', 'File Download', '', '/', '', '', '', '', '', '', '', '', '', 1, 1, '{"url":"https://x.test` + secret + `"}', 'script')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	for range 2 { // and again: nothing left to do
		st, err := OpenSQLite(path)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := st.(*sqliteStore).db.Query(`SELECT path || ref_source || props || person FROM events ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			all = append(all, s)
		}
		rows.Close()
		st.Close()
		if s := strings.Join(all, "\n"); s != `/m/[private]Google
/{"text":"Mine","to":"/m/[private]"}
/{"url":"https://x.test/m/[private]"}` {
			t.Fatal(s)
		}
	}
}

func TestQuestionsJoinTheVisit(t *testing.T) {
	m, p, owner, _ := filterFixture(t)
	ctx := context.Background()
	const ip, ua = "203.0.113.9", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
	if id := m.CurrentVisit(ctx, "shop", ip, ua); id != "" {
		t.Fatalf("a visit before any page: %s", id)
	}
	m.pipe.Add(ctx, Hit{Project: "shop", App: "web", Kind: "pageview", URL: "https://shop.box.test/pricing", IP: ip, UA: ua, Lang: true, Src: "edge"})
	id := m.CurrentVisit(ctx, "shop", ip, ua)
	m.NoteVisit(ctx, platform.VisitNote{Project: "shop", App: "web", URL: "https://shop.box.test/pricing", IP: ip, UA: ua, Event: askedEvent, Props: map[string]any{"text": "refunds", "chat": "c1"}})
	var j Journeys
	getJSON(t, p, owner, "/v1/analytics/journeys?project=shop&period=24h&visit="+id, &j)
	if id == "" || len(j.Visits) != 1 || j.Visits[0].Asked != 1 || j.Visits[0].Outcome != "left" {
		t.Fatalf("%q %+v", id, j)
	}
	if s := j.Visits[0].Steps[1]; s.Kind != "question" || s.Text != "refunds" || s.Chat != "c1" {
		t.Fatalf("%+v", s)
	}
}
