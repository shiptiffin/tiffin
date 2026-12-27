package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/edge"
)

func journeyStore(t *testing.T) (Store, time.Time) {
	t.Helper()
	st, err := openTestStore(t, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	at := time.Date(2026, 3, 10, 10, 0, 0, 0, time.UTC)
	ev := func(sess int64, sec int, kind, name, path, props string) Event {
		return Event{TS: at.Add(time.Duration(sec) * time.Second), Project: "shop", App: "web", Kind: kind, Name: name, Path: path, Props: props,
			Session: sess, Visitor: sess, RefSource: map[int64]string{1: "Google", 2: "Google"}[sess], Device: "desktop", Country: "US"}
	}
	err = st.Insert(context.Background(), []Event{
		// Lands, reads for 4 seconds, goes.
		ev(1, 0, "pageview", "pageview", "/", ""),
		ev(1, 4, kindAuto, "$leave", "/", `{"seconds":4,"scroll":30}`),
		// Lands, looks at pricing, signs up.
		ev(2, 0, "pageview", "pageview", "/", ""),
		ev(2, 20, kindAuto, "$click", "/", `{"text":"See pricing","to":"/pricing","tag":"a"}`),
		ev(2, 20, kindAuto, "$leave", "/", `{"seconds":20,"scroll":90}`),
		ev(2, 21, "pageview", "pageview", "/pricing", ""),
		ev(2, 30, kindAuto, "$form_start", "/pricing", `{"form":"signup","field":"email"}`),
		ev(2, 40, kindAuto, "$form_submit", "/pricing", `{"form":"signup"}`),
		ev(2, 41, "event", "Signup", "/pricing", `{"plan":"pro"}`),
		ev(2, 50, kindAuto, "$leave", "/pricing", `{"seconds":29,"scroll":100}`),
		// Clicks a dead button and gives up on the form.
		ev(3, 0, "pageview", "pageview", "/pricing", ""),
		ev(3, 5, kindAuto, "$click", "/pricing", `{"text":"Buy","tag":"button","rage":true}`),
		ev(3, 6, kindAuto, "$error", "/pricing", `{"message":"TypeError: x"}`),
		ev(3, 9, kindAuto, "$form_start", "/pricing", `{"form":"signup"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, at
}

func TestJourneys(t *testing.T) {
	st, at := journeyStore(t)
	got := map[string]*Visit{}
	b := newPathsBuilder()
	q := Query{Project: "shop", From: at.Add(-time.Hour), To: at.Add(time.Hour)}
	if err := st.EachVisit(context.Background(), q, "", func(v *Visit) { got[v.ID] = v; b.add(v) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("%d visits", len(got))
	}
	if v := got["1"]; v.Outcome != "bounced" || v.Seconds != 4 || v.Steps[0].Scroll != 30 {
		t.Errorf("bounce: %+v", v)
	}
	if v := got["2"]; v.Outcome != "signed_up" || v.Goal != "Signup" || v.Landing != "/" || v.Exit != "/pricing" || v.Pages != 2 || v.Seconds != 49 || len(v.Steps) != 6 {
		t.Errorf("conversion: %+v", v)
	}
	if v := got["3"]; v.Outcome != "left" || v.Clicks != 1 || !v.Steps[1].Rage || v.Steps[2].Kind != "error" {
		t.Errorf("gave up: %+v", v)
	}
	p := b.done(10)
	if p.Visits != 3 || p.Bounced != 1 || p.SignedUp != 1 || p.Left != 1 {
		t.Errorf("totals: %+v", p)
	}
	if l := p.Landings[0]; l.Page != "/" || l.Visits != 2 || l.BounceRate != 0.5 || len(l.Next) != 1 || l.Next[0] != (Target{"/pricing", 1}) {
		t.Errorf("landing: %+v", l)
	}
	if f := p.Forms[0]; f.Started != 2 || f.Sent != 1 {
		t.Errorf("form: %+v", f)
	}
	if len(p.Moves) != 1 || p.Moves[0] != (Move{"/", "/pricing", 1}) {
		t.Errorf("moves: %+v", p.Moves)
	}
	// What was counted before counts the same.
	v, pv, ev, err := st.Counts(context.Background(), q)
	if err != nil || v != 3 || pv != 4 || ev != 1 {
		t.Errorf("counts %d %d %d %v", v, pv, ev, err)
	}
	evs, err := st.CustomEvents(context.Background(), q, 10)
	if err != nil || len(evs) != 1 || evs[0].Name != "Signup" {
		t.Errorf("custom events: %+v %v", evs, err)
	}
	if ss, err := st.Sessions(context.Background(), q); err != nil || ss.Bounces != 2 {
		t.Errorf("sessions: %+v %v", ss, err)
	}
}

func TestSiteScriptAndBeacon(t *testing.T) {
	m, p, _, _ := filterFixture(t)
	h := m.collectorHandler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", SiteScriptPath, nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "/_tiffin/e") || !strings.Contains(w.Body.String(), "$click") {
		t.Fatalf("script: %d", w.Code)
	}
	host := p.Host("shop")
	post := func(name string, props map[string]any, ua string, header ...string) int {
		b, _ := json.Marshal(map[string]any{"n": name, "u": "https://" + host + "/pricing", "p": props})
		r := httptest.NewRequest("POST", "https://"+host+SiteBeacon, strings.NewReader(string(b)))
		r.Header.Set("User-Agent", ua)
		r.Header.Set("Accept-Language", "en")
		r.Header.Set("X-Forwarded-For", "203.0.113.9")
		if len(header) == 2 {
			r.Header.Set(header[0], header[1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	const chrome = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
	if c := post("$click", map[string]any{"text": "Buy"}, chrome); c != http.StatusAccepted {
		t.Fatalf("click: %d", c)
	}
	if c := post("$made_up", nil, chrome); c != http.StatusBadRequest {
		t.Fatalf("made up: %d", c)
	}
	// Do Not Track, and the site's own opt-out link.
	post("$click", map[string]any{"text": "Secretly"}, chrome, "DNT", "1")
	post("$click", map[string]any{"text": "Secretly"}, chrome, "Cookie", edge.ConsentCookie+"=no")
	m.pipe.mu.Lock()
	defer m.pipe.mu.Unlock()
	last := m.pipe.buf[len(m.pipe.buf)-1]
	if strings.Contains(fmt.Sprintf("%+v", m.pipe.buf), "Secretly") {
		t.Fatal("recorded a visitor who opted out")
	}
	if last.Kind != kindAuto || last.Name != "$click" || last.Path != "/pricing" {
		t.Fatalf("%+v", last)
	}
	if hosts := m.pageScriptHosts(); len(hosts[host]) != 1 {
		t.Fatalf("hosts with the script: %v", hosts)
	}
}

// A scraper that calls itself Chrome loads pages and says nothing. It must
// not make a page look like one people leave.
func TestSilentVisitsAreLeftOut(t *testing.T) {
	m, p, owner, _ := filterFixture(t)
	at := time.Now().UTC().Add(-time.Hour)
	ev := func(sess int64, sec int, kind, name, props string) Event {
		return Event{TS: at.Add(time.Duration(sec) * time.Second), Project: "shop", App: "web", Kind: kind, Name: name, Path: "/", Props: props, Session: sess, Visitor: sess}
	}
	if err := m.store.Insert(context.Background(), []Event{
		ev(901, 0, "pageview", "pageview", ""),
		ev(902, 0, "pageview", "pageview", ""),
		ev(903, 0, "pageview", "pageview", ""),
		ev(903, 9, kindAuto, "$leave", `{"seconds":9,"scroll":40}`),
	}); err != nil {
		t.Fatal(err)
	}
	h := api.New(api.Deps{DB: p.DB, Engine: p.Engine, Tokens: p.Tokens, Platform: p, PublicURL: p.PublicURL}).Handler()
	for _, what := range []string{"paths", "journeys"} {
		r := httptest.NewRequest("GET", "/v1/analytics/"+what+"?project=shop&period=24h", nil)
		r.Header.Set("Authorization", "Bearer "+owner)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var got struct {
			Visits        any
			Total, Silent int
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		n := got.Total
		if v, ok := got.Visits.(float64); ok {
			n = int(v)
		}
		if w.Code != 200 || n != 1 || got.Silent != 2 {
			t.Fatalf("%s: %d %s", what, w.Code, w.Body)
		}
	}
}

// What a page sends by itself is not something its visitor did: it neither
// saves a visit from having bounced nor makes a scraper a visitor.
func TestAPagesOwnEventsAreNotActs(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	ev := func(sec int, kind, name string) Event {
		return Event{TS: at.Add(time.Duration(sec) * time.Second), Session: 1, Kind: kind, Name: name, Path: "/"}
	}
	open := ev(0, "pageview", "pageview")
	next := ev(30, "pageview", "pageview")
	next.Path = "/next"
	for name, c := range map[string]struct {
		evs     []Event
		outcome string
		seen    bool
	}{
		"read and left":     {[]Event{open, ev(1, "event", "funnel_landing"), ev(20, "event", "offer_seen"), ev(60, kindAuto, "$leave")}, "bounced", true},
		"scraper":           {[]Event{open, ev(1, "event", "study_start")}, "bounced", false},
		"did something":     {[]Event{open, ev(1, "event", "funnel_landing"), ev(12, "event", "calculated")}, "left", true},
		"bought at once":    {[]Event{open, ev(1, "event", "Purchase")}, "bought", true},
		"soon on a 2nd one": {[]Event{open, next, ev(31, "event", "study_start")}, "left", false},
	} {
		if v := buildVisit(c.evs, ""); v.Outcome != c.outcome || v.seen != c.seen {
			t.Errorf("%s: %s, seen %t", name, v.Outcome, v.seen)
		}
	}
}
