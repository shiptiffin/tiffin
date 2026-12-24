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
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/mod/analytics/enrich"
	"github.com/shiptiffin/tiffin/internal/mod/observe"
	"github.com/shiptiffin/tiffin/internal/page"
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

// askedEvent is a question to the front desk (NoteVisit). Browsers can't send it.
const askedEvent = "$ask"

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
		Detail: clip(str("stack"), 2000), Tags: map[string]string{"page": enrich.RedactPath(u.Path), "browser": ag.Browser, "os": ag.OS, "file": clip(str("file"), 200)}})
}

// ---- reading journeys back ----

// Visit is one visit from its first page to its last.
type Visit struct {
	ID        string    `json:"id" doc:"The visit's ID"`
	Person    string    `json:"person,omitempty" doc:"The same on every visit from one browser, for 90 days. Empty when the visitor isn't remembered: no first-visit cookie on this project, or a visitor in the EU, EEA or UK."`
	Before    *Before   `json:"before,omitempty" doc:"What this person did on the site before; absent on a first visit and when they aren't remembered"`
	App       string    `json:"app"`
	StartedAt time.Time `json:"startedAt"`
	Seconds   int64     `json:"seconds" doc:"Time spent with the site in view"`
	Source    string    `json:"source,omitempty" doc:"Where the visit came from; empty for direct"`
	Medium    string    `json:"medium,omitempty" doc:"The link's utm_medium"`
	Campaign  string    `json:"campaign,omitempty" doc:"The ad or link's utm_campaign"`
	Country   string    `json:"country,omitempty"`
	Device    string    `json:"device,omitempty"`
	Browser   string    `json:"browser,omitempty"`
	Landing   string    `json:"landing" doc:"First page"`
	Exit      string    `json:"exit" doc:"Last page"`
	Pages     int       `json:"pages"`
	Clicks    int       `json:"clicks"`
	Outcome   string    `json:"outcome" enum:"bounced,left,goal,signed_up,bought" doc:"The furthest it got. bounced: one page and nothing done on it. left: looked around. goal: reached the end of the project's funnel. signed_up: made an account, subscribed or left their details. bought: paid."`
	Goal      string    `json:"goal,omitempty" doc:"The event or page that got it there"`
	Paid      int64     `json:"paid,omitempty" doc:"What it paid, in the currency's smallest unit, when Stripe is connected"`
	Currency  string    `json:"currency,omitempty"`
	Asked     int       `json:"asked,omitempty" doc:"Questions to the front desk"`
	Steps     []Step    `json:"steps,omitempty" doc:"In order; at most 100"`
	// seen: a browser said what happened on a page. A scraper that calls
	// itself Chrome loads pages and says nothing.
	seen    bool
	session int64
}

// Step is one thing a visit did.
type Step struct {
	At      int64  `json:"at" doc:"Seconds since the visit began"`
	Kind    string `json:"kind" enum:"page,click,form_start,form_submit,form_invalid,error,event,question"`
	Page    string `json:"page"`
	Text    string `json:"text,omitempty" doc:"The button or link's words, the form's name, the error, the event's name or what was asked about"`
	To      string `json:"to,omitempty" doc:"Where a clicked link goes"`
	Rage    bool   `json:"rage,omitempty" doc:"Clicked four times within a second each: it did not do what they expected"`
	Seconds int64  `json:"seconds,omitempty" doc:"How long the page was in view"`
	Scroll  int64  `json:"scroll,omitempty" doc:"How far down it was seen, percent"`
	Loads   int    `json:"loads,omitempty" doc:"Times the page was loaded, when more than once in a row"`
	Field   string `json:"field,omitempty" doc:"The field a form was begun with"`
	Shown   bool   `json:"shown,omitempty" doc:"The page sent this event by itself: something appeared, the visitor did nothing"`
	Chat    string `json:"chat,omitempty" doc:"The front desk conversation the question is in (desk chat)"`
	// Props are the event's own details: which plan, which exam.
	Props map[string]any `json:"props,omitempty" doc:"What the site said about the event, such as the plan or exam chosen"`
}

const maxVisitSteps = 100

// boughtNames and signedUpNames are events that mean a visit paid, or left
// its details. Everything else a site counts is a goal only at the end of
// its funnel.
var (
	boughtNames   = regexp.MustCompile(`(?i)^(?:purchased?|paid|payment|order(?:ed)?|order[ _-]?(?:paid|complete|completed)|checkout[ _-]?(?:complete|completed|success)|subscription[ _-]?started)$`)
	signedUpNames = regexp.MustCompile(`(?i)^(?:subscribed?|sign(?:ed)?[ _-]?up|account[ _-]?created|lead)$`)
)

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
	rows, err := s.db.QueryContext(ctx, `SELECT ts, app, kind, name, path, ref_source, utm_medium, utm_campaign, country, device, browser, session, props
		FROM events WHERE `+where+` AND session != 0 ORDER BY app, session, ts, id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	return eachVisit(rows, goal, fn)
}

// eachVisit builds visits from their events, visit by visit and in order.
func eachVisit(rows resultRows, goal string, fn func(*Visit)) error {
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
		if err := rows.Scan(&ts, &e.App, &e.Kind, &e.Name, &e.Path, &e.RefSource, &e.UTMMedium, &e.UTMCamp, &e.Country, &e.Device, &e.Browser, &e.Session, &e.Props); err != nil {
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
	v := &Visit{ID: fmt.Sprintf("%x", f.Session), session: f.Session, App: f.App, StartedAt: start, Source: f.RefSource, Medium: f.UTMMedium, Campaign: f.UTMCamp, Country: f.Country,
		Device: f.Device, Browser: f.Browser, Landing: f.Path, Exit: f.Path, Outcome: "left"}
	did := false
	opened := f.TS
	var on, readBefore int64 = -1, 0 // the page step the visit is on; seconds read before it was loaded again
	rank := map[string]int{"left": 0, "goal": 1, "signed_up": 2, "bought": 3}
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
			Text, To, Form, Message, Field, Chat string
			Seconds, Scroll                      float64
			Rage                                 bool
		}
		if e.Kind == kindAuto && e.Props != "" {
			_ = json.Unmarshal([]byte(e.Props), &p)
		}
		later := e.TS.Sub(opened) >= byItself
		if e.Kind == kindAuto || e.Kind == "event" && later {
			v.seen = true
		}
		outcome := ""
		switch {
		case e.Kind == "pageview":
			opened = e.TS
			if on >= 0 && v.Exit == e.Path {
				// Loaded again: still the page they were on.
				p := &v.Steps[on]
				p.Loads, readBefore = max(p.Loads, 1)+1, p.Seconds
				break
			}
			v.Pages++
			v.Exit = e.Path
			on, readBefore = -1, 0
			if len(v.Steps) < maxVisitSteps {
				on = int64(len(v.Steps))
				lastPage[e.Path] = len(v.Steps)
			}
			step(Step{At: at, Kind: "page", Page: e.Path})
			if goal == "page:"+e.Path {
				outcome = "goal"
			}
		case e.Kind == kindAuto && e.Name == "$leave":
			// Sent again when a page is left again: the last one counts.
			if j, ok := lastPage[e.Path]; ok {
				n := int64(p.Seconds)
				if int64(j) == on {
					n += readBefore
				}
				if n > v.Steps[j].Seconds {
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
			step(Step{At: at, Kind: e.Name[1:], Page: e.Path, Text: p.Form, Field: p.Field})
		case e.Kind == kindAuto && e.Name == askedEvent:
			v.Asked++
			did = true
			step(Step{At: at, Kind: "question", Page: e.Path, Text: p.Text, Chat: p.Chat})
		case e.Kind == "event":
			shown := !later || shownNames.MatchString(e.Name)
			st := Step{At: at, Kind: "event", Page: e.Path, Text: e.Name}
			if e.Props != "" {
				_ = json.Unmarshal([]byte(e.Props), &st.Props)
			}
			switch {
			case boughtNames.MatchString(e.Name):
				outcome = "bought"
			case signedUpNames.MatchString(e.Name):
				outcome = "signed_up"
			case e.Name == goal:
				outcome = "goal"
			}
			st.Shown = shown && outcome == ""
			did = did || !shown
			step(st)
		}
		if outcome != "" {
			v.seen = true
			if v.Goal == "" || rank[outcome] > rank[v.Outcome] {
				v.Outcome, v.Goal = outcome, e.Name
				if e.Kind == "pageview" {
					v.Goal = goal
				}
			}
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
	Project string    `json:"project"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Visits  int64     `json:"visits" doc:"Visits where a browser said what happened"`
	Silent  int64     `json:"silent" doc:"Left out of everything here: visits that loaded pages and said nothing. Mostly scrapers, with the few people who asked not to be tracked"`
	Outcomes
	GoalName  string        `json:"goalName,omitempty" doc:"What counts as the goal: the last step of the project's funnel, page:/path or an event"`
	Seconds   int64         `json:"seconds" doc:"Median seconds a visit had the site in view, of the visits that measured it"`
	Asked     int64         `json:"asked" doc:"Visits that asked the front desk something"`
	People    PeopleCount   `json:"people" doc:"Who the visits were by"`
	Landings  []LandingPage `json:"landings" doc:"The pages visits began on, busiest first"`
	Exits     []ExitPage    `json:"exits" doc:"The pages visits ended on, most exits first"`
	Moves     []Move        `json:"moves" doc:"From one page to the next, most taken first"`
	Clicks    []ClickCount  `json:"clicks" doc:"What was clicked, most visits first"`
	Forms     []FormCount   `json:"forms" doc:"Forms begun and sent"`
	Sources   []SourceCount `json:"sources" doc:"What became of the visits from each source"`
	Campaigns []SourceCount `json:"campaigns" doc:"The same for each ad or tagged link (utm_campaign)"`
	secs      []int64
}

// Outcomes is how many visits got how far, each counted once at the furthest.
type Outcomes struct {
	Bounced  int64 `json:"bounced" doc:"One page and nothing done on it"`
	Left     int64 `json:"left" doc:"Looked around and left"`
	Goal     int64 `json:"goal" doc:"Reached the end of the project's funnel and went no further"`
	SignedUp int64 `json:"signedUp" doc:"Made an account, subscribed or left their details"`
	Bought   int64 `json:"bought" doc:"Paid"`
}

func (o *Outcomes) count(outcome string) {
	switch outcome {
	case "bounced":
		o.Bounced++
	case "goal":
		o.Goal++
	case "signed_up":
		o.SignedUp++
	case "bought":
		o.Bought++
	default:
		o.Left++
	}
}

// PeopleCount is who a range's visits were by.
type PeopleCount struct {
	New       int64 `json:"new" doc:"Visits by someone who had not been here"`
	Returning int64 `json:"returning" doc:"Visits by someone who had, customers included"`
	Customers int64 `json:"customers" doc:"Visits by someone who had bought before"`
	Unknown   int64 `json:"unknown" doc:"Visits by people who aren't remembered: no first-visit cookie"`
}

func (c *PeopleCount) count(v *Visit) {
	switch {
	case v.Person == "":
		c.Unknown++
	case v.Before == nil:
		c.New++
	default:
		c.Returning++
		if v.Before.Bought {
			c.Customers++
		}
	}
}

// LandingPage is what became of the visits that began on a page.
type LandingPage struct {
	Page   string `json:"page"`
	Visits int64  `json:"visits"`
	Outcomes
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
	Source   string `json:"source" doc:"direct when unknown"`
	Campaign string `json:"campaign,omitempty"`
	Visits   int64  `json:"visits"`
	Outcomes
}

type pathsBuilder struct {
	out      Paths
	landings map[string]*LandingPage
	exits    map[string]*ExitPage
	moves    map[[2]string]int64
	clicks   map[[3]string]*ClickCount
	forms    map[[2]string]*FormCount
	sources  map[string]*SourceCount
	ads      map[[2]string]*SourceCount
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
		clicks: map[[3]string]*ClickCount{}, forms: map[[2]string]*FormCount{}, sources: map[string]*SourceCount{}, ads: map[[2]string]*SourceCount{}}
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
	b.out.Outcomes.count(v.Outcome)
	l.Outcomes.count(v.Outcome)
	s.Outcomes.count(v.Outcome)
	if v.Campaign != "" {
		ad := entry(b.ads, [2]string{src, v.Campaign}, SourceCount{Source: src, Campaign: v.Campaign})
		ad.Visits++
		ad.Outcomes.count(v.Outcome)
	}
	b.out.People.count(v)
	if v.Asked > 0 {
		b.out.Asked++
	}
	if v.Seconds > 0 {
		b.out.secs = append(b.out.secs, v.Seconds)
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
	o.Seconds = median(o.secs)
	o.Campaigns = top(b.ads, limit, func(s *SourceCount) int64 { return s.Visits }, func(s *SourceCount) string { return s.Source + s.Campaign })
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
	f := in.filters()
	direct := f.Source == "direct" // how paths lists visits without a source
	if direct {
		f.Source = ""
	}
	known, err := m.memory(ctx, in.Project)
	if err != nil {
		return
	}
	err = m.store.EachVisit(ctx, Query{Project: in.Project, App: in.App, From: from, To: to, Filters: f}, m.goal(ctx, in.Project), func(v *Visit) {
		if direct && v.Source != "" {
			return
		}
		known.add(v, v.session)
		if v.seen {
			fn(v)
		} else {
			silent++
		}
	})
	return
}

// goal is what the project's funnel ends with: page:/path, an event or "".
func (m *Module) goal(ctx context.Context, project string) string {
	if spec, ok := m.spec(ctx, project); ok && spec.Funnel != nil && len(spec.Funnel.Steps) > 0 {
		return spec.Funnel.Steps[len(spec.Funnel.Steps)-1]
	}
	return ""
}

// Journeys is one page of visits.
type Journeys struct {
	Project    string    `json:"project"`
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	Total      int       `json:"total" doc:"Visits that match, on every page"`
	Silent     int64     `json:"silent" doc:"Visits left out because the browser said nothing: mostly scrapers"`
	Visits     []*Visit  `json:"visits" nullable:"false"`
	NextCursor string    `json:"nextCursor,omitempty" doc:"Set when more follow: pass it as cursor"`
}

func laterVisit(a, b *Visit) bool {
	x, y := a.StartedAt.UnixMilli(), b.StartedAt.UnixMilli()
	return x > y || x == y && a.ID > b.ID
}

func isWho(v *Visit, who string) bool {
	switch who {
	case "new":
		return v.Person != "" && v.Before == nil
	case "returning":
		return v.Before != nil
	case "customers":
		return v.Before != nil && v.Before.Bought
	}
	return true
}

func (m *Module) registerJourneyAPI(a huma.API) {
	huma.Register(a, api.Untrusted(api.Op("analytics-journeys", http.MethodGet, "/v1/analytics/journeys", "analytics journeys", api.RiskRead,
		"Follow single visits from page to page",
		"Visits, latest first and a page at a time, each from where it came from to where it ended: pages in order with the time in view and how far down each was seen, "+
			"clicks with the words clicked, forms begun and sent, errors in the browser, questions to the front desk, and custom events with their details; how far it got (outcome); "+
			"and, when the visitor is remembered, what they did here before (before) and their other visits (person). "+
			"Visits whose browser said nothing (mostly scrapers) are left out and counted in silent. "+
			"Filter like analytics overview, by outcome, or by who. For the totals read analytics paths."+untrusted, "analytics")),
		api.Wrap(func(ctx context.Context, in *struct {
			JourneyQuery
			Outcome string `query:"outcome" enum:"bounced,left,goal,signed_up,bought" doc:"Only visits that got this far and no further"`
			Who     string `query:"who" enum:"new,returning,customers" doc:"Only visits by people who had not been here, who had, or who had bought before"`
			Person  string `query:"person" maxLength:"64" doc:"Only this person's visits (person of another visit)"`
			Visit   string `query:"visit" maxLength:"32" doc:"Only this visit"`
			Limit   int    `query:"limit" minimum:"1" maximum:"200" default:"20" doc:"Visits per page, latest first"`
			Cursor  string `query:"cursor" maxLength:"512" doc:"nextCursor of the page before, with the same filters"`
		}) (*struct{ Body *Journeys }, error) {
			limit := in.Limit
			if limit <= 0 {
				limit = 20
			}
			after, err := page.Decode(in.Cursor, 2)
			var cut int64
			if err == nil && after != nil {
				cut, err = strconv.ParseInt(after[0], 10, 64)
			}
			if err != nil {
				return nil, api.NewProblem(422, "validation", page.ErrBadCursor.Error())
			}
			q := in.JourneyQuery
			if (in.Visit != "" || in.Person != "") && q.Period == "" && q.From == "" {
				q.Period = "90d" // as long as people are remembered
			}
			out := &Journeys{Project: in.Project, Visits: []*Visit{}}
			keep := func(n int) {
				sort.Slice(out.Visits, func(i, j int) bool { return laterVisit(out.Visits[i], out.Visits[j]) })
				if len(out.Visits) > n {
					clear(out.Visits[n:])
					out.Visits = out.Visits[:n]
				}
			}
			out.From, out.To, out.Silent, err = m.visits(ctx, &q, func(v *Visit) {
				if in.Outcome != "" && v.Outcome != in.Outcome || in.Person != "" && v.Person != in.Person || in.Visit != "" && v.ID != in.Visit || !isWho(v, in.Who) {
					return
				}
				out.Total++
				if after != nil {
					if at := v.StartedAt.UnixMilli(); at > cut || at == cut && v.ID >= after[1] {
						return
					}
				}
				if out.Visits = append(out.Visits, v); len(out.Visits) > 4*limit+100 {
					keep(limit + 1)
				}
			})
			if err != nil {
				return nil, err
			}
			keep(limit + 1)
			if len(out.Visits) > limit {
				out.Visits = out.Visits[:limit]
				last := out.Visits[limit-1]
				out.NextCursor = page.Encode(strconv.FormatInt(last.StartedAt.UnixMilli(), 10), last.ID)
			}
			return &struct{ Body *Journeys }{out}, nil
		}))

	huma.Register(a, api.Untrusted(api.Op("analytics-paths", http.MethodGet, "/v1/analytics/paths", "analytics paths", api.RiskRead,
		"See how visits move through a site",
		"All visits in the range added up: how far visits got (bounced, left, goal, signedUp, bought) and whether they were by new or returning people; the same per landing page, source and campaign, how long and how far it was read and where people went next; "+
			"the pages visits end on; the moves between pages; what is clicked (and clicked in vain); and which forms are begun and not sent. "+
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
			p.Project, p.From, p.To, p.Silent, p.GoalName = in.Project, from, to, silent, m.goal(ctx, in.Project)
			return &struct{ Body *Paths }{p}, nil
		}))
}
