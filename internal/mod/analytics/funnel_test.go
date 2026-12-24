package analytics

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/mcp"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

func TestPrimaryFunnelOverCoreMCP(t *testing.T) {
	ctx := t.Context()
	_, p, owner, _ := filterFixture(t)
	applyManifest(t, p.DB, `{"project":"shop","apps":{"web":{"routes":["shop"]}},"services":{"analytics":{"funnel":{"name":"Signup","steps":["page:/","Signup"]}}}}`)
	auth, _ := p.Tokens.Authenticate(ctx, owner)
	key, _, err := p.Tokens.Create(ctx, auth, tokens.CreateRequest{Name: "agent", Scopes: []tokens.Scope{tokens.ScopeRead}, Projects: []string{"shop"}})
	if err != nil {
		t.Fatal(err)
	}
	a := api.New(api.Deps{DB: p.DB, Engine: p.Engine, Tokens: p.Tokens, Platform: p})
	server := mcp.NewServer(a, a.Handler(), "test", mcp.Static(key), mcp.GroupCore)
	st, ct := sdk.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	list, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(list.Tools, func(tool *sdk.Tool) bool {
		return tool.Name == "analytics_funnel" && tool.Annotations != nil && tool.Annotations.ReadOnlyHint
	}) {
		t.Fatal("expected a read-only funnel in the default tool set")
	}
	args := map[string]any{"project": "shop", "from": "2026-03-10", "to": "2026-03-10"}
	res, err := client.CallTool(ctx, &sdk.CallToolParams{Name: "analytics_funnel", Arguments: args})
	if err != nil || res.IsError || res.StructuredContent != nil || len(res.Content) != 1 {
		t.Fatalf("expected one protected result, got %+v, %v", res, err)
	}
	body := res.Content[0].(*sdk.TextContent).Text
	_, fenced, ok := strings.Cut(body, "<untrusted-data>\n")
	raw, _, closed := strings.Cut(fenced, "\n</untrusted-data>")
	var view FunnelView
	if !ok || !closed || json.Unmarshal([]byte(raw), &view) != nil || view.Name != "Signup" || view.Summary.Started != 2 || view.Summary.Completed != 1 {
		t.Fatalf("unexpected primary funnel: %s", body)
	}
	args["after"] = "page:/pricing"
	res, err = client.CallTool(ctx, &sdk.CallToolParams{Name: "analytics_next", Arguments: args})
	if err != nil || res.IsError || res.StructuredContent != nil || len(res.Content) != 1 {
		t.Fatalf("expected a protected next-step response, got %+v, %v", res, err)
	}
	_, fenced, ok = strings.Cut(res.Content[0].(*sdk.TextContent).Text, "<untrusted-data>\n")
	raw, _, closed = strings.Cut(fenced, "\n</untrusted-data>")
	var next NextView
	if !ok || !closed || json.Unmarshal([]byte(raw), &next) != nil || next.Reached != 2 || next.Eligible != 3 {
		t.Fatalf("unexpected next-step result: %s", raw)
	}
}

func TestFunnelOrder(t *testing.T) {
	ctx := context.Background()
	st, err := openTestStore(t, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	start := time.Date(2026, 3, 11, 23, 55, 0, 0, time.UTC)
	var hits []Event
	add := func(project, app string, session int64, minute int, names ...string) {
		for _, name := range names {
			hits = append(hits, Event{TS: start.Add(time.Duration(minute) * time.Minute), Project: project, App: app, Session: session, Visitor: 9, Kind: "event", Name: name, Path: "/"})
		}
	}
	// Events tied to the same millisecond keep their recorded order. Visiting
	// twice, even with the same visitor number, must not fill gaps in a visit.
	add("shop", "web", 1, 1, "Buy", "Start", "Start", "Buy", "Other", "Offer", "Offer", "Buy")
	add("shop", "web", 2, 1, "Offer", "Buy", "Start")
	add("shop", "web", 3, 1, "Start", "Offer")
	add("shop", "web", 3, 10, "Buy")
	add("shop", "web", 4, -1, "Start")
	add("shop", "web", 4, 1, "Offer", "Buy")
	add("shop", "web", 5, 2, "Start", "Buy")
	add("shop", "web", 5, 1, "Offer")
	add("shop", "web", 6, 8, "Offer", "Buy")
	add("shop", "web", 6, 0, "Start")
	add("shop", "mobile", 12, 2, "Offer", "Buy")
	add("shop", "mobile", 7, 2, "Start", "Offer", "Buy")
	add("another", "web", 2, 2, "Offer", "Buy")
	add("another", "web", 8, 2, "Start", "Offer", "Buy")
	add("shop", "web", 0, 2, "Start", "Offer", "Buy")
	add("shop", "web", 9, 1, "Start")
	hits[len(hits)-1].Kind = "pageview"
	add("shop", "web", 10, 2, "page:/pricing", "Offer")
	if err := st.Insert(ctx, hits); err != nil {
		t.Fatal(err)
	}
	q := Query{Project: "shop", From: start, To: start.Add(10 * time.Minute)}
	check := func(names []string, want []FunnelStep) {
		t.Helper()
		got, err := st.Funnel(ctx, q, names)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("app %q, %v: got %+v, want %+v, err %v", q.App, names, got, want, err)
		}
	}
	names := []string{"Start", "Offer", "Buy"}
	// Visit 4 saw Offer and Buy in range, but Start was before the range.
	check(names, []FunnelStep{{"Start", 6, 0, 1, 1, 6}, {"Offer", 4, 2, .667, .667, 9}, {"Buy", 3, 1, .75, .5, 7}})
	q.App = "web"
	check(names, []FunnelStep{{"Start", 5, 0, 1, 1, 5}, {"Offer", 3, 2, .6, .6, 7}, {"Buy", 2, 1, .667, .4, 5}})
	check([]string{"Start", "Start"}, []FunnelStep{{"Start", 5, 0, 1, 1, 5}, {"Start", 1, 4, .2, .2, 5}})
	check([]string{"' OR 1=1 --", "Offer"}, []FunnelStep{{Name: "' OR 1=1 --"}, {Name: "Offer", ObservedSessions: 7}})
	check([]string{"page:/pricing", "Offer"}, []FunnelStep{{Name: "page:/pricing"}, {Name: "Offer", ObservedSessions: 7}})
}

func TestFunnelOverHTTP(t *testing.T) {
	ctx := context.Background()
	m, p, owner, now := filterFixture(t)
	day := now.Add(-3 * time.Hour)
	// Visit 1 reached Signup on /signup. Visit 2 only viewed /pricing.
	var hits []Event
	for i, minute := range []int{2, 72} {
		visit := int64(i + 1)
		hits = append(hits, Event{TS: day.Add(time.Duration(minute) * time.Minute), Project: "shop", App: "web", Session: visit, Visitor: visit * 100, Kind: "event", Name: "Plan shown", Path: "/pricing", Props: `{"secret":"never-return-this"}`})
	}
	if err := m.store.Insert(ctx, hits); err != nil {
		t.Fatal(err)
	}
	auth, _ := p.Tokens.Authenticate(ctx, owner)
	key, _, err := p.Tokens.Create(ctx, auth, tokens.CreateRequest{Name: "shop read", Scopes: []tokens.Scope{tokens.ScopeRead}, Projects: []string{"shop"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.New(api.Deps{DB: p.DB, Engine: p.Engine, Tokens: p.Tokens, Platform: p}).Handler())
	defer srv.Close()
	get := func(project, steps, extra string, status int) FunnelView {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, srv.URL+"/v1/analytics/funnel?project="+project+"&steps="+url.QueryEscape(steps)+extra, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("expected %d, got %d, %v, %s", status, res.StatusCode, err, raw)
		}
		var v FunnelView
		if status == http.StatusOK {
			if err = json.Unmarshal(raw, &v); err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{`"visitor"`, `"session"`, `"props"`, `"path"`, `"never-return-this"`} {
				if strings.Contains(string(raw), bad) {
					t.Fatalf("unexpected field %q in %s", bad, raw)
				}
			}
		}
		return v
	}
	const steps = "Plan shown, Signup"
	const days = "&from=2026-03-10&to=2026-03-10"
	for _, c := range []struct {
		filters       string
		first, second int64
	}{
		{"", 2, 1}, {"&app=web&country=DE&source=Google&entry=%2F&exit=%2Fsignup", 1, 1},
		{"&page=%2Fpricing", 2, 0}, {"&country=US&device=mobile", 1, 0}, {"&app=other", 0, 0}, {"&utmSource=newsletter", 0, 0},
	} {
		v := get("shop", steps, days+c.filters, 200)
		if v.Project != "shop" || v.Period != "2026-03-10..2026-03-10" || len(v.Steps) != 2 || v.Steps[0].Sessions != c.first || v.Steps[1].Sessions != c.second || v.Steps[1].Name != "Signup" {
			t.Fatalf("filters %q: %+v", c.filters, v)
		}
	}
	for _, c := range []struct {
		steps, filters string
		want           []int64
	}{
		{"page:/,page:/pricing,page:/signup", "", []int64{2, 1, 1}},
		{"page:/pricing,Signup", "", []int64{2, 1}},
		{"page:/pricing,Plan shown,page:/signup,Signup", "&entry=%2F", []int64{1, 1, 1, 1}},
		{"page:/,page:/pricing", "&source=Google", []int64{1, 1}},
		{"page:/pricing,page:/signup", "&device=mobile", []int64{1, 0}},
		{"page:/pricing,page:/pricing", "", []int64{2, 0}},
		{"page:/pricing/,Signup", "", []int64{0, 0}},
		{"page:/signup,page:/pricing", "", []int64{1, 0}},
		{"page:/pricing,Signup", "&page=%2Fpricing", []int64{2, 0}},
	} {
		v := get("shop", c.steps, days+c.filters, 200)
		var got []int64
		for _, step := range v.Steps {
			got = append(got, step.Sessions)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s %s: got %v, want %v", c.steps, c.filters, got, c.want)
		}
	}
	get("another", steps, days, 403)
	for _, bad := range []string{"page:", "page:pricing", "page://example.org", "page:/a b", "page:/a?code=x", "page:/a#key"} {
		get("shop", bad+",Signup", days, 422)
	}
	for _, invalid := range []string{"", "Start", " ,End", "Start,,End", "Start,", "Start,pageview", "Start,A\nB", strings.Repeat("a", 121) + ",End", strings.Repeat("A,", maxFunnelSteps) + "B"} {
		get("shop", invalid, days, 422)
	}
	get("shop", steps, "&from=2026-03-10&to=2026-03-09", 422)
	get("shop", steps, "&country=germany", 422)
	get("shop", strings.Repeat("A,", maxFunnelSteps-1)+"B", days, 200)
	// Read the same project definition from Overview and the standalone tool.
	// The prior week includes March 1. It had one home visit and no signups.
	applyManifest(t, p.DB, `{"project":"shop","apps":{"web":{"routes":["shop"]}},"services":{"analytics":{"funnel":{"name":"Signups","steps":["page:/","page:/pricing","Signup"]}}}}`)
	saved := get("shop", "", "&from=2026-03-04&to=2026-03-10", 200)
	drop := saved.Summary.LargestDrop
	if saved.Name != "Signups" || saved.Summary.Started != 2 || saved.Summary.Completed != 1 ||
		saved.Summary.ConversionRate != .5 || drop == nil || *drop != (FunnelDrop{"page:/", "page:/pricing", 1}) ||
		saved.Previous.Started != 1 || saved.Previous.Completed != 0 || saved.Steps[1].ObservedSessions != 2 {
		t.Fatalf("primary funnel: %+v", saved)
	}
	o, err := m.Overview(ctx, rangeQuery{Project: "shop", From: "2026-03-04", To: "2026-03-10"}, now)
	if err != nil || o.Funnel == nil || o.Funnel.Name != saved.Name || !slices.Equal(saved.Steps, o.Funnel.Steps) || o.Funnel.Previous.Started != saved.Previous.Started {
		t.Fatalf("expected primary funnel in Overview: %+v, %v", o, err)
	}
	oneOff := get("shop", "page:/pricing,unseen", days, 200)
	if oneOff.Name != "" || oneOff.Summary.Started != 2 || oneOff.Steps[1].ObservedSessions != 0 || get("shop", "", days, 200).Name != saved.Name {
		t.Fatal("one-off query must not change the primary funnel")
	}
	filtered := get("shop", "", days+"&source=Google", 200)
	if filtered.Summary.Started != 1 || filtered.Summary.Completed != 1 || filtered.Summary.LargestDrop != nil {
		t.Fatalf("filtered primary funnel: %+v", filtered)
	}
	// The report includes newly buffered events and uses the same default
	// time window as the other analytics commands.
	for _, name := range []string{"Start", "Buy"} {
		if ok, why := m.pipe.Add(ctx, Hit{Project: "shop", App: "web", Kind: "event", Name: name, URL: "https://shop.box.test/", IP: "8.8.4.4", UA: human(9), Src: "script", Lang: true}); !ok {
			t.Fatal(why)
		}
	}
	v := get("shop", "Start,Buy", "", 200)
	if v.Period != "7d" || len(v.Steps) != 2 || v.Steps[1].Sessions != 1 {
		t.Fatalf("buffered events: %+v", v)
	}
}
