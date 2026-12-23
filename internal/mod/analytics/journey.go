package analytics

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/mod/observe"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// Journeys: what each visit did, page by page. The edge already counts the
// first load of every page; the box also adds a small script to the pages it
// serves (edge.PageScriptsHandler) that says what was clicked, which forms
// were begun and sent, how long a page was read and how far down, and what
// broke in the browser. These automatic events have a kind of their own
// ("auto"), so custom events and funnels count what they always did.

const (
	kindAuto = "auto"

	// SiteScriptPath is the tracker and the journey script, and SiteBeacon
	// where they report, on every app host.
	SiteScriptPath = "/_tiffin/site.js"
	SiteBeacon     = "/_tiffin/e"
)

//go:embed journey.js
var journeyJS []byte

// autoEvents are the events the journey script sends.
var autoEvents = map[string]bool{"$click": true, "$leave": true, "$form_start": true, "$form_submit": true, "$form_invalid": true, "$error": true}

func init() {
	appPaths = append(appPaths, SiteScriptPath, SiteBeacon)
	collectorRoutes = append(collectorRoutes, func(m *Module, mux *http.ServeMux) {
		js := append(append(append([]byte{}, trackerJS...), '\n'), journeyJS...)
		mux.HandleFunc(SiteScriptPath, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write(js)
		})
		mux.HandleFunc(SiteBeacon, m.beacon)
	})
}

// pageScriptHosts is what the edge asks for: every app host of the projects
// with analytics gets the script.
func (m *Module) pageScriptHosts() map[string][]string {
	if m.p == nil || m.p.DB == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.sites.Invalidate()
	projects, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		return nil
	}
	out := map[string][]string{}
	for _, pr := range projects {
		if !m.sites.AnalyticsEnabled(ctx, pr) {
			continue
		}
		for _, h := range m.sites.Hosts(ctx, pr, "") {
			out[h] = []string{SiteScriptPath}
		}
	}
	return out
}

// browserError files an error in a visitor's browser as a problem of the
// app. Bots' are dropped: they run pages in ways no visitor does.
func (m *Module) browserError(ctx context.Context, h Hit) {
	if h.GPC || m.pipe.bot(h) != "" {
		return
	}
	str := func(k string) string { s, _ := h.Props[k].(string); return s }
	msg := strings.TrimSpace(str("message"))
	if msg == "" {
		return
	}
	u, err := url.Parse(h.URL)
	if err != nil {
		return
	}
	ag := m.pipe.Agents.Parse(h.UA)
	m.p.Report(ctx, platform.Problem{Project: h.Project, App: h.App, Source: "browser", Title: clip(msg, 300), Where: observe.RoutePattern(u.Path),
		Detail: clip(str("stack"), 2000), Tags: map[string]string{"page": u.Path, "browser": ag.Browser, "os": ag.OS, "file": clip(str("file"), 200)}})
}

// ---- reading journeys back ----

// Visit is one visit from its first page to its last.
type Visit struct {
	ID        string    `json:"id" doc:"The visit's ID. Visits on different days can't be linked to one person."`
	App       string    `json:"app"`
	StartedAt time.Time `json:"startedAt"`
	Seconds   int64     `json:"seconds" doc:"Time spent with the site in view"`
	Source    string    `json:"source,omitempty" doc:"Where the visit came from; empty for direct"`
	Campaign  string    `json:"campaign,omitempty"`
	Country   string    `json:"country,omitempty"`
	Device    string    `json:"device,omitempty"`
	Browser   string    `json:"browser,omitempty"`
	Landing   string    `json:"landing" doc:"First page"`
	Exit      string    `json:"exit" doc:"Last page"`
	Pages     int       `json:"pages"`
	Clicks    int       `json:"clicks"`
	Outcome   string    `json:"outcome" enum:"bounced,left,converted" doc:"bounced: one page and nothing done on it. converted: it reached a sign-up or purchase event, or the end of the project's funnel. left: everything else."`
	Goal      string    `json:"goal,omitempty" doc:"The event that converted it"`
	Steps     []Step    `json:"steps,omitempty" doc:"In order; at most 100"`
	// seen: a browser said what happened on a page. A scraper that calls
	// itself Chrome loads pages and says nothing.
	seen bool
}

// Step is one thing a visit did.
type Step struct {
	At      int64  `json:"at" doc:"Seconds since the visit began"`
	Kind    string `json:"kind" enum:"page,click,form_start,form_submit,form_invalid,error,event"`
	Page    string `json:"page"`
	Text    string `json:"text,omitempty" doc:"The button or link's words, the form's name, the error or the event's name"`
	To      string `json:"to,omitempty" doc:"Where a clicked link goes"`
	Rage    bool   `json:"rage,omitempty" doc:"Clicked four times within a second each: it did not do what they expected"`
	Seconds int64  `json:"seconds,omitempty" doc:"How long the page was in view"`
	Scroll  int64  `json:"scroll,omitempty" doc:"How far down it was seen, percent"`
}

const maxVisitSteps = 100

// goalNames are events that mean a visit did what the site is for.
var goalNames = regexp.MustCompile(`(?i)^(?:purchase|purchased|paid|payment|order|subscribe|subscribed|sign[ _-]?up|signed[ _-]?up|account[ _-]?created|checkout[ _-]?(?:complete|completed|success)|lead)$`)

// shownNames are events a page sends when something is shown, not done.
var shownNames = regexp.MustCompile(`(?i)(?:^|[ _-])(?:seen|views?|viewed|shown|loaded|landing|landed|impressions?)$`)

// byItself is how soon after a page opens an event is the page's own doing:
// nobody reads and acts that fast, and scrapers that run scripts send them.
const byItself = 3 * time.Second

// EachVisit calls fn with every visit in q's range, in no useful order.
// goal is the event or page:/path that ends the project's funnel.
func (s *sqliteStore) EachVisit(ctx context.Context, q Query, goal string, fn func(*Visit)) error {
	where, args, err := s.scope(ctx, q, true)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ts, app, kind, name, path, ref_source, utm_campaign, country, device, browser, session, props
		FROM events WHERE `+where+` AND session != 0 ORDER BY app, session, ts, id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var cur []Event
	flush := func() {
		if v := buildVisit(cur, goal); v != nil {
			fn(v)
		}
		cur = cur[:0]
	}
	for rows.Next() {
		var e Event
		var ts int64
		if err := rows.Scan(&ts, &e.App, &e.Kind, &e.Name, &e.Path, &e.RefSource, &e.UTMCamp, &e.Country, &e.Device, &e.Browser, &e.Session, &e.Props); err != nil {
			return err
		}
		e.TS = time.UnixMilli(ts).UTC()
		if len(cur) > 0 && (cur[0].Session != e.Session || cur[0].App != e.App) {
			flush()
		}
		if len(cur) < 2000 {
			cur = append(cur, e)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	flush()
	return nil
}

// buildVisit turns a visit's events, in order, into its journey. nil when
// it never opened a page (a server event alone).
func buildVisit(evs []Event, goal string) *Visit {
	first := -1
	for i := range evs {
		if evs[i].Kind == "pageview" {
			first = i
			break
		}
	}
	if first < 0 {
		return nil
	}
	f := &evs[first]
	start := evs[0].TS
	v := &Visit{ID: fmt.Sprintf("%x", f.Session), App: f.App, StartedAt: start, Source: f.RefSource, Campaign: f.UTMCamp, Country: f.Country,
		Device: f.Device, Browser: f.Browser, Landing: f.Path, Exit: f.Path, Outcome: "left"}
	did := false
	opened := f.TS
	lastPage := map[string]int{} // path -> its last page step
	step := func(s Step) {
		if len(v.Steps) < maxVisitSteps {
			v.Steps = append(v.Steps, s)
		}
	}
	for i := range evs {
		e := &evs[i]
		at := int64(e.TS.Sub(start).Seconds())
		var p struct {
			Text, To, Form, Message, Field string
			Seconds, Scroll                float64
			Rage                           bool
		}
		if e.Kind == kindAuto && e.Props != "" {
			_ = json.Unmarshal([]byte(e.Props), &p)
		}
		later := e.TS.Sub(opened) >= byItself
		if e.Kind == kindAuto || e.Kind == "event" && later {
			v.seen = true
		}
		reached := ""
		switch {
		case e.Kind == "pageview":
			v.Pages++
			opened = e.TS
			v.Exit = e.Path
			if len(v.Steps) < maxVisitSteps {
				lastPage[e.Path] = len(v.Steps)
			}
			step(Step{At: at, Kind: "page", Page: e.Path})
			if goal == "page:"+e.Path {
				reached = goal
			}
		case e.Kind == kindAuto && e.Name == "$leave":
			// Sent again when a page is left again: the last one counts.
			if j, ok := lastPage[e.Path]; ok {
				if n := int64(p.Seconds); n > v.Steps[j].Seconds {
					v.Steps[j].Seconds = min(n, 24*3600)
				}
				v.Steps[j].Scroll = max(v.Steps[j].Scroll, int64(p.Scroll))
			}
		case e.Kind == kindAuto && e.Name == "$click":
			v.Clicks++
			did = true
			step(Step{At: at, Kind: "click", Page: e.Path, Text: p.Text, To: p.To, Rage: p.Rage})
		case e.Kind == kindAuto && e.Name == "$error":
			step(Step{At: at, Kind: "error", Page: e.Path, Text: p.Message})
		case e.Kind == kindAuto && strings.HasPrefix(e.Name, "$form_"):
			did = true
			step(Step{At: at, Kind: e.Name[1:], Page: e.Path, Text: p.Form})
		case e.Kind == "event":
			did = did || later && !shownNames.MatchString(e.Name)
			step(Step{At: at, Kind: "event", Page: e.Path, Text: e.Name})
			if e.Name == goal || goalNames.MatchString(e.Name) {
				reached = e.Name
			}
		}
		if reached != "" {
			v.Outcome, v.Goal, v.seen = "converted", reached, true
		}
	}
	for _, s := range v.Steps {
		v.Seconds += s.Seconds
	}
	if v.Seconds == 0 {
		v.Seconds = int64(evs[len(evs)-1].TS.Sub(start).Seconds())
	}
	if v.Outcome == "left" && v.Pages == 1 && !did {
		v.Outcome = "bounced"
	}
	return v
}

// Paths is how visits move through a site, added up.
type Paths struct {
	Project   string        `json:"project"`
	From      time.Time     `json:"from"`
	To        time.Time     `json:"to"`
	Visits    int64         `json:"visits" doc:"Visits where a browser said what happened"`
	Silent    int64         `json:"silent" doc:"Left out of everything here: visits that loaded pages and said nothing. Mostly scrapers, with the few people who asked not to be tracked"`
	Bounced   int64         `json:"bounced" doc:"One page and nothing done on it"`
	Converted int64         `json:"converted" doc:"Reached a sign-up or purchase event, or the end of the project's funnel"`
	Landings  []LandingPage `json:"landings" doc:"The pages visits began on, busiest first"`
	Exits     []ExitPage    `json:"exits" doc:"The pages visits ended on, most exits first"`
	Moves     []Move        `json:"moves" doc:"From one page to the next, most taken first"`
	Clicks    []ClickCount  `json:"clicks" doc:"What was clicked, most visits first"`
	Forms     []FormCount   `json:"forms" doc:"Forms begun and sent"`
	Sources   []SourceCount `json:"sources" doc:"What became of the visits from each source"`
}

// LandingPage is what became of the visits that began on a page.
type LandingPage struct {
	Page       string   `json:"page"`
	Visits     int64    `json:"visits"`
	Bounced    int64    `json:"bounced"`
	Converted  int64    `json:"converted"`
	BounceRate float64  `json:"bounceRate" doc:"0 to 1"`
	Seconds    int64    `json:"seconds" doc:"Median seconds the page was in view, of the visits that measured it"`
	Scroll     int64    `json:"scroll" doc:"Median depth it was seen to, percent"`
	Next       []Target `json:"next" doc:"The pages they went to from it"`
	secs, deep []int64
	next       map[string]int64
}

// Target is a page and how many visits went there.
type Target struct {
	Page   string `json:"page"`
	Visits int64  `json:"visits"`
}

// ExitPage is how often a page is where a visit ends.
type ExitPage struct {
	Page     string  `json:"page"`
	Views    int64   `json:"views" doc:"Visits that saw the page"`
	Exits    int64   `json:"exits"`
	ExitRate float64 `json:"exitRate" doc:"0 to 1"`
}

// Move is one page followed by another.
type Move struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Visits int64  `json:"visits"`
}

// ClickCount is one button or link of a page.
type ClickCount struct {
	Page   string `json:"page"`
	Text   string `json:"text"`
	To     string `json:"to,omitempty"`
	Visits int64  `json:"visits" doc:"Visits that clicked it"`
	Rage   int64  `json:"rage,omitempty" doc:"Visits that clicked it again and again"`
}

// FormCount is how far a form gets.
type FormCount struct {
	Page    string `json:"page"`
	Form    string `json:"form"`
	Started int64  `json:"started" doc:"Visits that began to fill it in"`
	Sent    int64  `json:"sent" doc:"Visits that sent it"`
	Invalid int64  `json:"invalid,omitempty" doc:"Visits the browser stopped for a missing or wrong field"`
}

// SourceCount is a source of visits and what became of them.
type SourceCount struct {
	Source    string `json:"source" doc:"direct when unknown"`
	Visits    int64  `json:"visits"`
	Bounced   int64  `json:"bounced"`
	Converted int64  `json:"converted"`
}

type pathsBuilder struct {
	out      Paths
	landings map[string]*LandingPage
	exits    map[string]*ExitPage
	moves    map[[2]string]int64
	clicks   map[[3]string]*ClickCount
	forms    map[[2]string]*FormCount
	sources  map[string]*SourceCount
}

func entry[K comparable, V any](m map[K]*V, k K, v V) *V {
	if p := m[k]; p != nil {
		return p
	}
	m[k] = &v
	return &v
}

func newPathsBuilder() *pathsBuilder {
	return &pathsBuilder{landings: map[string]*LandingPage{}, exits: map[string]*ExitPage{}, moves: map[[2]string]int64{},
		clicks: map[[3]string]*ClickCount{}, forms: map[[2]string]*FormCount{}, sources: map[string]*SourceCount{}}
}

func (b *pathsBuilder) add(v *Visit) {
	src := v.Source
	if src == "" {
		src = "direct"
	}
	l := entry(b.landings, v.Landing, LandingPage{Page: v.Landing, next: map[string]int64{}})
	s := entry(b.sources, src, SourceCount{Source: src})
	b.out.Visits++
	l.Visits++
	s.Visits++
	switch v.Outcome {
	case "bounced":
		b.out.Bounced++
		l.Bounced++
		s.Bounced++
	case "converted":
		b.out.Converted++
		l.Converted++
		s.Converted++
	}
	entry(b.exits, v.Exit, ExitPage{Page: v.Exit}).Exits++
	seen := map[string]bool{} // once per visit
	once := func(k string) bool { was := seen[k]; seen[k] = true; return !was }
	prev, landed := "", false
	for _, st := range v.Steps {
		switch st.Kind {
		case "page":
			if once("view " + st.Page) {
				entry(b.exits, st.Page, ExitPage{Page: st.Page}).Views++
			}
			if !landed {
				landed = true
				if st.Seconds > 0 || st.Scroll > 0 {
					l.secs, l.deep = append(l.secs, st.Seconds), append(l.deep, st.Scroll)
				}
			} else if st.Page != prev && once("move "+prev+" "+st.Page) {
				b.moves[[2]string{prev, st.Page}]++
				if prev == v.Landing {
					l.next[st.Page]++
				}
			}
			prev = st.Page
		case "click":
			c := entry(b.clicks, [3]string{st.Page, st.Text, st.To}, ClickCount{Page: st.Page, Text: st.Text, To: st.To})
			if once("click " + st.Page + st.Text + st.To) {
				c.Visits++
			}
			if st.Rage && once("rage "+st.Page+st.Text+st.To) {
				c.Rage++
			}
		case "form_start", "form_submit", "form_invalid":
			f := entry(b.forms, [2]string{st.Page, st.Text}, FormCount{Page: st.Page, Form: st.Text})
			if once(st.Kind + st.Page + " " + st.Text) {
				switch st.Kind {
				case "form_start":
					f.Started++
				case "form_submit":
					f.Sent++
				default:
					f.Invalid++
				}
			}
		}
	}
}

func median(xs []int64) int64 {
	if len(xs) == 0 {
		return 0
	}
	sort.Slice(xs, func(i, j int) bool { return xs[i] < xs[j] })
	return xs[len(xs)/2]
}

// top copies a map's values, biggest first (ties by name), at most n.
func top[K comparable, V any](m map[K]*V, n int, size func(*V) int64, name func(*V) string) []V {
	all := make([]*V, 0, len(m))
	for _, v := range m {
		all = append(all, v)
	}
	sort.Slice(all, func(i, j int) bool {
		if a, b := size(all[i]), size(all[j]); a != b {
			return a > b
		}
		return name(all[i]) < name(all[j])
	})
	out := make([]V, 0, min(n, len(all)))
	for _, v := range all[:min(n, len(all))] {
		out = append(out, *v)
	}
	return out
}

func (b *pathsBuilder) done(limit int) *Paths {
	for _, l := range b.landings {
		l.BounceRate, l.Seconds, l.Scroll = ratio(l.Bounced, l.Visits), median(l.secs), median(l.deep)
		next := map[string]*Target{}
		for p, n := range l.next {
			next[p] = &Target{p, n}
		}
		l.Next = top(next, 5, func(t *Target) int64 { return t.Visits }, func(t *Target) string { return t.Page })
	}
	for _, e := range b.exits {
		e.Views = max(e.Views, e.Exits)
		e.ExitRate = ratio(e.Exits, e.Views)
	}
	moves := map[[2]string]*Move{}
	for k, n := range b.moves {
		moves[k] = &Move{k[0], k[1], n}
	}
	o := &b.out
	o.Landings = top(b.landings, limit, func(l *LandingPage) int64 { return l.Visits }, func(l *LandingPage) string { return l.Page })
	o.Exits = top(b.exits, limit, func(e *ExitPage) int64 { return e.Exits }, func(e *ExitPage) string { return e.Page })
	o.Moves = top(moves, limit, func(m *Move) int64 { return m.Visits }, func(m *Move) string { return m.From + m.To })
	o.Clicks = top(b.clicks, limit, func(c *ClickCount) int64 { return c.Visits }, func(c *ClickCount) string { return c.Page + c.Text })
	o.Forms = top(b.forms, limit, func(f *FormCount) int64 { return max(f.Started, f.Sent) }, func(f *FormCount) string { return f.Page + f.Form })
	o.Sources = top(b.sources, limit, func(s *SourceCount) int64 { return s.Visits }, func(s *SourceCount) string { return s.Source })
	return o
}

type JourneyQuery struct {
	Project string `query:"project" required:"true" doc:"Project"`
	App     string `query:"app" doc:"One app (default all apps)"`
	Period  string `query:"period" enum:"today,yesterday,24h,7d,30d,90d,12mo" doc:"Default 7d. Days are UTC. Ignored when from is set."`
	From    string `query:"from" pattern:"^\\d{4}-\\d{2}-\\d{2}$" doc:"First day, YYYY-MM-DD (UTC)"`
	To      string `query:"to" pattern:"^\\d{4}-\\d{2}-\\d{2}$" doc:"Last day, YYYY-MM-DD (UTC, inclusive)"`
	FilterQuery
}

// visits walks a query's visits after writing what is still buffered, and
// counts the silent ones: a page most scrapers leave at once is not a page
// people leave.
func (m *Module) visits(ctx context.Context, in *JourneyQuery, fn func(*Visit)) (from, to time.Time, silent int64, err error) {
	if err = m.ready(ctx, in.Project); err != nil {
		return
	}
	if err = m.enabledHint(ctx, in.Project); err != nil {
		return
	}
	if from, to, _, _, err = resolve(in.Period, in.From, in.To, time.Now()); err != nil {
		return
	}
	if err = m.pipe.Flush(ctx); err != nil {
		return
	}
	goal := ""
	if spec, ok := m.spec(ctx, in.Project); ok && spec.Funnel != nil && len(spec.Funnel.Steps) > 0 {
		goal = spec.Funnel.Steps[len(spec.Funnel.Steps)-1]
	}
	err = m.store.EachVisit(ctx, Query{Project: in.Project, App: in.App, From: from, To: to, Filters: in.filters()}, goal, func(v *Visit) {
		if v.seen {
			fn(v)
		} else {
			silent++
		}
	})
	return
}

func (m *Module) registerJourneyAPI(a huma.API) {
	huma.Register(a, api.Untrusted(api.Op("analytics-journeys", http.MethodGet, "/v1/analytics/journeys", "analytics journeys", api.RiskRead,
		"Follow single visits from page to page",
		"The latest visits, each from where it came from to where it ended: pages in order with the time in view and how far down each was seen, "+
			"clicks with the words clicked, forms begun and sent, errors in the browser and custom events, and whether it bounced, left or converted. "+
			"Visits whose browser said nothing (mostly scrapers) are left out and counted in silent. "+
			"Filter like analytics overview, or by outcome. For the totals read analytics paths."+untrusted, "analytics")),
		api.Wrap(func(ctx context.Context, in *struct {
			JourneyQuery
			Outcome string `query:"outcome" enum:"bounced,left,converted" doc:"Only visits that ended this way"`
			Limit   int    `query:"limit" minimum:"1" maximum:"200" default:"20" doc:"Visits to return, latest first"`
		}) (*struct {
			Body struct {
				Project string    `json:"project"`
				From    time.Time `json:"from"`
				To      time.Time `json:"to"`
				Total   int       `json:"total" doc:"Visits that match"`
				Silent  int64     `json:"silent" doc:"Visits left out because the browser said nothing: mostly scrapers"`
				Visits  []*Visit  `json:"visits"`
			}
		}, error) {
			limit := in.Limit
			if limit <= 0 {
				limit = 20
			}
			total := 0
			keep := []*Visit{}
			latest := func() {
				sort.Slice(keep, func(i, j int) bool { return keep[i].StartedAt.After(keep[j].StartedAt) })
				keep = keep[:min(limit, len(keep))]
			}
			from, to, silent, err := m.visits(ctx, &in.JourneyQuery, func(v *Visit) {
				if in.Outcome != "" && v.Outcome != in.Outcome {
					return
				}
				total++
				if keep = append(keep, v); len(keep) > 4*limit+100 {
					latest()
				}
			})
			if err != nil {
				return nil, err
			}
			latest()
			out := &struct {
				Body struct {
					Project string    `json:"project"`
					From    time.Time `json:"from"`
					To      time.Time `json:"to"`
					Total   int       `json:"total" doc:"Visits that match"`
					Silent  int64     `json:"silent" doc:"Visits left out because the browser said nothing: mostly scrapers"`
					Visits  []*Visit  `json:"visits"`
				}
			}{}
			out.Body.Project, out.Body.From, out.Body.To, out.Body.Total, out.Body.Silent, out.Body.Visits = in.Project, from, to, total, silent, keep
			return out, nil
		}))

	huma.Register(a, api.Untrusted(api.Op("analytics-paths", http.MethodGet, "/v1/analytics/paths", "analytics paths", api.RiskRead,
		"See how visits move through a site",
		"All visits in the range added up: per landing page how many bounced or converted, how long and how far it was read and where people went next; "+
			"the pages visits end on; the moves between pages; what is clicked (and clicked in vain); which forms are begun and not sent; and what each source's visits come to. "+
			"This is where a site loses people. Filter like analytics overview."+untrusted, "analytics")),
		api.Wrap(func(ctx context.Context, in *struct {
			JourneyQuery
			Limit int `query:"limit" minimum:"1" maximum:"100" default:"15" doc:"Rows per table"`
		}) (*struct{ Body *Paths }, error) {
			b := newPathsBuilder()
			from, to, silent, err := m.visits(ctx, &in.JourneyQuery, b.add)
			if err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit <= 0 {
				limit = 15
			}
			p := b.done(limit)
			p.Project, p.From, p.To, p.Silent = in.Project, from, to, silent
			return &struct{ Body *Paths }{p}, nil
		}))
}
