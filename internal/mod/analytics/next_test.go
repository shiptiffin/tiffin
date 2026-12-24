package analytics

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

func TestNextPartition(t *testing.T) {
	ctx := t.Context()
	st, err := openTestStore(t, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	start := time.Date(2026, 1, 17, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	var hits []Event
	add := func(session int64, sec int, names ...string) {
		for _, name := range names {
			e := Event{TS: start.Add(time.Duration(sec) * time.Second), Project: "shop", App: "web", Session: session, Visitor: 17, Kind: "event", Name: name, Props: `{"secret":"never-return"}`}
			if strings.HasPrefix(name, "/") {
				e.Path, e.Kind, e.Name = name, "pageview", "pageview"
			}
			hits = append(hits, e)
		}
	}
	for i := int64(1); i <= 10; i++ {
		add(i, 0, "/")
		if i == 1 {
			hits[len(hits)-1].UTMSource = "ads"
		}
		if i == 2 {
			hits[len(hits)-1].RefHost = "example.org"
		}
		if i != 10 {
			add(i, 1, "Start")
		}
	}
	add(1, 2, "Start", "paid_Start")
	add(1, 3, "paid_action") // Only the explicitly declared duplicate is excluded.
	add(1, 4, "Buy")
	add(2, 2, "/pricing")
	add(2, 3, "Buy")
	add(3, 2, "/orders/never-return")
	add(3, 3, "Buy")
	add(4, 1, "Buy")
	add(5, 2, "Buy", "Cancel")
	add(6, 1500, "paid_Start")
	add(6, 2700, "paid_Start") // Later activity affects closure even when excluded.
	add(6, 3600, "Buy")        // exactly outside
	add(7, 2, "Start")
	add(8, 2, "page:/pricing") // forged page event
	add(9, 2, "Buy", "Buy")
	add(10, 10, "Other", "Start") // tied before origin
	add(11, 1, "Start", "Buy")    // no recorded page
	add(0, 1, "/")
	add(12, 1, "/app")
	hits[len(hits)-1].App = "mobile"
	add(1, 1, "/private")
	hits[len(hits)-1].Project = "outside"
	if err := st.Insert(ctx, hits); err != nil {
		t.Fatal(err)
	}
	q := Query{Project: "shop", From: start, To: end}
	run := func(now time.Time, selected ...string) NextView {
		t.Helper()
		v := NextView{After: "Start", Events: selected, ExcludedEvents: []string{"paid_Start"}}
		if err := st.Next(ctx, q, &v, now); err != nil {
			t.Fatal(err)
		}
		var total int64
		for _, o := range v.Outcomes {
			total += o.Sessions
		}
		if total != v.Reached || v.Sources.Tagged+v.Sources.Referred+v.Sources.Unknown != total {
			t.Fatal(v)
		}
		data, _ := json.Marshal(v)
		if strings.Contains(string(data), "never-return") {
			t.Fatal(string(data))
		}
		return v
	}
	v := run(end.Add(time.Hour))
	want := []NextOutcome{{"event", "Buy", 1}, {"page", "page:/pricing", 1}, {"event", "paid_action", 1}, {"ambiguous", "", 3}, {"none", "", 1}, {"truncated", "", 1}, {"unclassified", "", 2}}
	if v.Eligible != 11 || v.Reached != 10 || v.WithoutPage != 1 || v.Sources != (NextSources{1, 1, 8}) || !slices.Equal(v.Outcomes, want) {
		t.Fatalf("%+v", v)
	}
	q.Filters.Entry = "/"
	v = run(end.Add(-time.Minute), "Buy")
	if v.Eligible != 10 || v.WithoutPage != 0 || !slices.Contains(v.Outcomes, NextOutcome{"open", "", 1}) || !slices.Contains(v.Outcomes, NextOutcome{"event", "Buy", 3}) {
		t.Fatalf("filtered %+v", v)
	}
}

func TestNextTail(t *testing.T) {
	ctx := t.Context()
	st, err := openTestStore(t, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	var hits []Event
	for i := int64(1); i <= 25; i++ {
		hits = append(hits, Event{TS: now, Project: "x", App: "web", Session: i, Kind: "pageview", Path: "/"}, Event{TS: now.Add(time.Millisecond), Project: "x", App: "web", Session: i, Kind: "event", Name: fmt.Sprintf("B%d", i)})
	}
	if err := st.Insert(ctx, hits); err != nil {
		t.Fatal(err)
	}
	v := NextView{After: "page:/"}
	if err := st.Next(ctx, Query{Project: "x", From: now, To: now.Add(time.Minute)}, &v, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if v.Reached != 25 || len(v.Outcomes) != 21 || v.Outcomes[20] != (NextOutcome{"other", "", 5}) {
		t.Fatal(v)
	}
}

func TestNextEndpoint(t *testing.T) {
	ctx := t.Context()
	_, p, owner, _ := filterFixture(t)
	applyManifest(t, p.DB, `{"project":"shop","apps":{"web":{"routes":["shop"]}},"services":{"analytics":{"excludedEvents":["paid_signup"]}}}`)
	auth, _ := p.Tokens.Authenticate(ctx, owner)
	key, _, err := p.Tokens.Create(ctx, auth, tokens.CreateRequest{Name: "read", Scopes: []tokens.Scope{tokens.ScopeRead}, Projects: []string{"shop"}})
	if err != nil {
		t.Fatal(err)
	}
	handler := api.New(api.Deps{DB: p.DB, Engine: p.Engine, Tokens: p.Tokens, Platform: p}).Handler()
	get := func(project, params string, status int) NextView {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/v1/analytics/next?project="+project+"&from=2026-03-10&to=2026-03-10&after="+params, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%v %d %s", params, rec.Code, rec.Body)
		}
		var v NextView
		if status == 200 {
			if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
				t.Fatal(err)
			}
			if v.Events == nil || v.Outcomes == nil || !slices.Equal(v.ExcludedEvents, []string{"paid_signup"}) {
				t.Fatal(rec.Body)
			}
		}
		return v
	}
	v := get("shop", "page:/pricing&entry=/&app=web", 200)
	if v.Version != 1 || v.Reached != 1 || v.Eligible != 1 || !slices.Equal(v.Outcomes, []NextOutcome{{"page", "page:/signup", 1}}) {
		t.Fatal(v)
	}
	if v = get("shop", "absent", 200); v.Reached != 0 || len(v.Outcomes) != 0 || v.Eligible != 3 {
		t.Fatal(v)
	}
	get("another", "page:/", 403)
	for _, p := range []string{"pageview", "page:/host/ticket", "page:/return/link", "page:/parcel/plot", "page:/a%3Fkey=x", "page:/auth/abc", "page:/p/aa123456", "page:/reset/link", "page:/a//b", "page:/share/b", "page:/a%40b.com", "page:/&page=/", "page:/&entry=/profile/name", "paid_signup", "page:/&events=paid_signup", "page:/&events=a,,b"} {
		get("shop", p, 422)
	}
	for _, p := range []string{"/", "/practice-test/wastewater-treatment/grade-1/", "/pass/welcome/", "/practice/drill/", "/questions/revenue-by-category/"} {
		if !safePage(p) {
			t.Error(p)
		}
	}
}
