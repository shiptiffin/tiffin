package analytics

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/shiptiffin/tiffin/internal/api"
)

type nextQuery struct {
	Project string `query:"project" required:"true" doc:"Project"`
	App     string `query:"app" doc:"One app. Visits on different apps always stay separate."`
	After   string `query:"after" required:"true" maxLength:"120" doc:"First occurrence of a public page such as page:/pricing or a custom event such as trial_started"`
	Events  string `query:"events" maxLength:"2429" doc:"Up to 30 comma-separated event names. Omit for all. Pages and the origin always count. Project exclusions apply."`
	Period  string `query:"period" enum:"today,yesterday,24h,7d,30d,90d,12mo" doc:"Default 7d. Days are UTC. Ignored when from is set."`
	From    string `query:"from" pattern:"^\\d{4}-\\d{2}-\\d{2}$" doc:"First day, YYYY-MM-DD (UTC)"`
	To      string `query:"to" pattern:"^\\d{4}-\\d{2}-\\d{2}$" doc:"Last day, YYYY-MM-DD (UTC, inclusive)"`
	FilterQuery
}

// NextView is a partition of the visits that reached the origin. It contains
// no visitor identifiers, referrer values, payloads, or individual timelines.
type NextView struct {
	Version        int           `json:"version" doc:"Counting rule version"`
	Project        string        `json:"project"`
	App            string        `json:"app,omitempty"`
	Period         string        `json:"period"`
	From           time.Time     `json:"from"`
	To             time.Time     `json:"to" doc:"Exclusive end"`
	Filters        Filters       `json:"filters"`
	After          string        `json:"after"`
	Events         []string      `json:"events" doc:"Selected event names. Empty means all except excludedEvents. Page views always count."`
	ExcludedEvents []string      `json:"excludedEvents"`
	Eligible       int64         `json:"eligible" doc:"Visits with a page view in this window, counted separately per app"`
	Reached        int64         `json:"reached" doc:"Eligible visits with the origin. Denominator for outcomes and source coverage."`
	WithoutPage    int64         `json:"withoutPage" doc:"Session groups with no recorded page in scope, e.g. unlinked server events. Excluded from eligible."`
	Outcomes       []NextOutcome `json:"outcomes" doc:"Exactly one outcome per reached visit, in recorded time order. Absence of further evidence does not prove an exit."`
	Sources        NextSources   `json:"sources" doc:"Coverage of the first page in reached visits. A tag or referrer does not prove an ad click."`
	RepeatCoverage string        `json:"repeatCoverage"`
}

type NextSources struct {
	Tagged   int64 `json:"tagged" doc:"First page carried at least one retained campaign tag"`
	Referred int64 `json:"referred" doc:"A referrer was recorded without campaign tags"`
	Unknown  int64 `json:"unknown" doc:"Neither recorded, including direct and privacy-limited arrivals"`
}
type NextOutcome struct {
	Kind     string `json:"kind" doc:"page, event, other (long tail), unclassified (withheld), ambiguous (timestamp tie), open (recent), truncated (range boundary), or none (idle)"`
	Name     string `json:"name,omitempty" doc:"Public page:/path or event for named outcomes only"`
	Sessions int64  `json:"sessions"`
}

var (
	nextEvent   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 _.-]{0,79}$`)
	nextSegment = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*([._-][A-Za-z0-9]+)*$`)
	opaquePart  = regexp.MustCompile(`(?i)[0-9]{6}|[a-f0-9]{20}|[a-z0-9]{41}|[0-9a-f]{8}-[0-9a-f]{4}-`)
)

func safeEvent(name string) bool {
	if name == "Outbound Link: Click" {
		return true
	}
	return name != "pageview" && strings.TrimSpace(name) == name && nextEvent.MatchString(name) && !opaquePart.MatchString(name)
}

func safePage(path string) bool {
	if path == "/" {
		return true
	}
	if len(path) < 2 || len(path) > 115 || path[0] != '/' || strings.Contains(path, "//") || opaquePart.MatchString(path) {
		return false
	}
	parts := strings.Split(strings.TrimSuffix(path[1:], "/"), "/")
	if len(parts) > 5 {
		return false
	}
	for i, p := range parts {
		if !nextSegment.MatchString(p) {
			return false
		}
		if i == len(parts)-1 {
			continue
		}
		switch strings.ToLower(p) {
		case "user", "users", "account", "reset", "invite", "order", "orders", "checkout", "auth", "token", "receipt", "password", "sign-in", "verify", "magic", "session", "payment", "profile", "share", "callback", "recover", "login", "download", "access", "admin", "api", "private", "customer", "customers", "billing", "secret", "link", "email", "unsubscribe", "confirm", "oauth", "reset-password", "host", "play", "make", "proof", "gift", "return", "studio", "parcel", "edit", "party", "members", "subscriber", "unsubscribe-token", "c":
			return false
		case "pass":
			return i+2 == len(parts) && parts[i+1] == "welcome"
		}
	}
	return true
}

func nextSelection(after, events string, excluded []string) ([]string, error) {
	invalid := func(msg string) ([]string, error) { return nil, api.NewProblem(422, "validation", msg) }
	if path, page := strings.CutPrefix(after, "page:"); page {
		if !safePage(path) {
			return invalid("use a fixed public page such as page:/pricing without private segments, IDs, queries or fragments")
		}
	} else if !safeEvent(after) || slices.Contains(excluded, after) {
		return invalid("choose a named event not excluded by services.analytics.excludedEvents or a page:/path")
	}
	names := []string{}
	if events != "" {
		for _, raw := range strings.Split(events, ",") {
			name := strings.TrimSpace(raw)
			if !safeEvent(name) || slices.Contains(excluded, name) {
				return invalid("events must be custom event names not excluded by services.analytics.excludedEvents")
			}
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
			if len(names) > 30 {
				return invalid("choose at most 30 events")
			}
		}
	}
	return names, nil
}

func (m *Module) registerNextAPI(a huma.API) {
	huma.Register(a, api.Untrusted(api.Op("analytics-next", http.MethodGet, "/v1/analytics/next", "analytics next", api.RiskRead,
		"What happened next?",
		"See the next different recorded page or selected event after the first occurrence in each eligible visit. Other observations can be missing or out of order. Report counts with denominators. Use analytics funnel for eventual reach."+untrusted, "analytics")),
		api.Wrap(func(ctx context.Context, in *nextQuery) (*struct{ Body NextView }, error) {
			if err := m.ready(ctx, in.Project); err != nil {
				return nil, err
			}
			if err := m.enabledHint(ctx, in.Project); err != nil {
				return nil, err
			}
			if in.Page != "" {
				return nil, api.NewProblem(422, "validation", "a page filter would hide later steps; use entry for a landing audience or after=page:/path for the starting page")
			}
			if (in.Entry != "" && !safePage(in.Entry)) || (in.Exit != "" && !safePage(in.Exit)) {
				return nil, api.NewProblem(422, "validation", "use fixed public paths for entry and exit")
			}
			now := time.Now().UTC()
			from, to, label, _, err := resolve(in.Period, in.From, in.To, now)
			if err != nil {
				return nil, err
			}
			spec, ok := m.spec(ctx, in.Project)
			if !ok {
				return nil, api.NewProblem(404, "not_found", "analytics settings unavailable")
			}
			events, err := nextSelection(in.After, in.Events, spec.ExcludedEvents)
			if err != nil {
				return nil, err
			}
			if err := m.pipe.Flush(ctx); err != nil {
				return nil, err
			}
			q := Query{Project: in.Project, App: in.App, From: from, To: to, Filters: in.filters()}
			v := NextView{Version: 1, Project: q.Project, App: q.App, Period: label, From: from, To: to, Filters: q.Filters, After: in.After, Events: events, ExcludedEvents: append([]string{}, spec.ExcludedEvents...), Outcomes: []NextOutcome{}, RepeatCoverage: "Unknown. Repeated origins are skipped and some sites record milestones only once."}
			if err := m.store.Next(ctx, q, &v, now); err != nil {
				return nil, err
			}
			return &struct{ Body NextView }{v}, nil
		}))
}
