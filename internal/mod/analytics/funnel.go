package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/manifest"
)

const maxFunnelSteps = 12

type funnelQuery struct {
	Project string `query:"project" required:"true" doc:"Project"`
	App     string `query:"app" doc:"One app (default all apps, with visits kept separate)"`
	Steps   string `query:"steps" maxLength:"1451" doc:"Omit for the primary funnel. Otherwise use 2 to 12 comma-separated steps in order. Use page:/path for exact page views or a custom event name, e.g. page:/,page:/pricing,Signup"`
	Period  string `query:"period" enum:"today,yesterday,24h,7d,30d,90d,12mo" doc:"Default 7d. Days are UTC. Ignored when from is set."`
	From    string `query:"from" pattern:"^\\d{4}-\\d{2}-\\d{2}$" doc:"First day, YYYY-MM-DD (UTC)"`
	To      string `query:"to" pattern:"^\\d{4}-\\d{2}-\\d{2}$" doc:"Last day, YYYY-MM-DD (UTC, inclusive)"`
	FilterQuery
}

// FunnelView contains only aggregate counts. A visit can reach each step once.
type FunnelView struct {
	Name     string        `json:"name,omitempty" doc:"Name from services.analytics.funnel when using the project definition"`
	Project  string        `json:"project"`
	App      string        `json:"app,omitempty"`
	Period   string        `json:"period"`
	From     time.Time     `json:"from"`
	To       time.Time     `json:"to" doc:"Exclusive end of the range"`
	Filters  Filters       `json:"filters"`
	Steps    []FunnelStep  `json:"steps"`
	Summary  FunnelSummary `json:"summary" doc:"Ordered visits in the selected range. The final step defines completion."`
	Previous FunnelSummary `json:"previous" doc:"The same funnel and filters applied to the immediately preceding range of equal length"`
}

type FunnelSummary struct {
	Started        int64       `json:"started"`
	Completed      int64       `json:"completed"`
	ConversionRate float64     `json:"conversionRate" doc:"Completed divided by started, 0 to 1. Do not compare rates when started is zero."`
	LargestDrop    *FunnelDrop `json:"largestDrop,omitempty" doc:"First transition with the most visits missing the next recorded step. Check independent observations before drawing conclusions."`
}

type FunnelDrop struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Dropped int64  `json:"dropped"`
}

type FunnelStep struct {
	Name             string  `json:"name"`
	Sessions         int64   `json:"sessions" doc:"Visits reaching this step after all preceding steps in the range"`
	Dropped          int64   `json:"dropped" doc:"Visits reaching the previous step but missing this one. Zero on the first step."`
	StepRate         float64 `json:"stepRate" doc:"Fraction of previous visits reaching this step, 0 to 1. Zero when the denominator is zero."`
	ConversionRate   float64 `json:"conversionRate" doc:"Fraction of first-step visits reaching this step, 0 to 1. Zero for an empty funnel."`
	ObservedSessions int64   `json:"observedSessions" doc:"Visits containing this step anywhere, including outside the sequence. If zero, check instrumentation, dates and filters."`
}

func funnelNames(input string) ([]string, error) {
	names := strings.Split(input, ",")
	if len(names) < 2 || len(names) > maxFunnelSteps {
		return nil, api.NewProblem(422, "validation", fmt.Sprintf("steps must contain 2 to %d comma-separated pages or events", maxFunnelSteps))
	}
	for i, name := range names {
		name = strings.TrimSpace(name)
		if err := manifest.ValidateFunnelStep(name); err != nil {
			return nil, api.NewProblem(422, "validation", fmt.Sprintf("step %d: %s", i+1, err))
		}
		names[i] = name
	}
	return names, nil
}

// Funnel streams only the requested hits in visit order. The earliest possible
// match for each next step leaves room for every later step. A hit advances at
// most one step, even for a repeated name. Keep no per-visit map or identifiers.
func (s *sqliteStore) Funnel(ctx context.Context, q Query, names []string) ([]FunnelStep, error) {
	where, args, err := s.scope(ctx, q, false)
	if err != nil {
		return nil, err
	}
	pages, events := funnelHits(names)
	steps, err := json.Marshal(map[string][]string{"Pages": pages, "Events": events})
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT app,session,
    CASE WHEN kind='pageview' THEN 'page:' || path ELSE name END
  FROM events WHERE `+where+` AND session != 0 AND (
    (kind='event' AND name IN (SELECT value FROM json_each(?, '$.Events'))) OR
    (kind='pageview' AND path IN (SELECT value FROM json_each(?, '$.Pages'))))
  ORDER BY app,session,ts,id`, append(args, string(steps), string(steps))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return funnelSteps(rows, names)
}

// funnelHits separates the steps' kinds before selecting hits: a custom event
// called "page:/pricing" must never count as a visit to the pricing page.
func funnelHits(names []string) (pages, events []string) {
	pages, events = []string{}, []string{}
	for _, name := range names {
		if path, ok := strings.CutPrefix(name, "page:"); ok {
			pages = append(pages, path)
		} else {
			events = append(events, name)
		}
	}
	return pages, events
}

// resultRows is a query's answer, from either database.
type resultRows interface {
	Next() bool
	Scan(...any) error
	Err() error
}

// funnelSteps counts app, visit and step name rows, in visit order.
func funnelSteps(rows resultRows, names []string) ([]FunnelStep, error) {
	out := make([]FunnelStep, len(names))
	for i, n := range names {
		out[i].Name = n
	}
	var lastApp string
	var lastSession int64
	next := 0
	// Only remember which of the requested names appeared in the current
	// visit. Independent counts reveal steps reached through other routes.
	seen := make(map[string]bool, len(names))
	observed := make(map[string]int64, len(names))
	for rows.Next() {
		var app, name string
		var session int64
		if err := rows.Scan(&app, &session, &name); err != nil {
			return nil, err
		}
		if session != lastSession || app != lastApp {
			lastSession, lastApp, next = session, app, 0
			clear(seen)
		}
		if !seen[name] {
			observed[name]++
			seen[name] = true
		}
		if next < len(out) && name == out[next].Name {
			out[next].Sessions++
			next++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].ObservedSessions = observed[out[i].Name]
		previous := out[0].Sessions
		if i > 0 {
			previous = out[i-1].Sessions
		}
		out[i].Dropped = previous - out[i].Sessions
		out[i].StepRate = ratio(out[i].Sessions, previous)
		out[i].ConversionRate = ratio(out[i].Sessions, out[0].Sessions)
	}
	return out, nil
}

func summarizeFunnel(steps []FunnelStep) FunnelSummary {
	if len(steps) == 0 {
		return FunnelSummary{}
	}
	last := steps[len(steps)-1]
	s := FunnelSummary{Started: steps[0].Sessions, Completed: last.Sessions, ConversionRate: last.ConversionRate}
	for i, step := range steps {
		if i > 0 && step.Dropped > 0 && (s.LargestDrop == nil || step.Dropped > s.LargestDrop.Dropped) {
			s.LargestDrop = &FunnelDrop{From: steps[i-1].Name, To: step.Name, Dropped: step.Dropped}
		}
	}
	return s
}

func (m *Module) funnelView(ctx context.Context, q Query, period, name string, names []string) (*FunnelView, error) {
	steps, err := m.store.Funnel(ctx, q, names)
	if err != nil {
		return nil, err
	}
	prev := q
	prev.From, prev.To = q.From.Add(q.From.Sub(q.To)), q.From
	previous, err := m.store.Funnel(ctx, prev, names)
	if err != nil {
		return nil, err
	}
	return &FunnelView{Project: q.Project, App: q.App, Period: period, From: q.From, To: q.To, Filters: q.Filters,
		Name: name, Steps: steps, Summary: summarizeFunnel(steps), Previous: summarizeFunnel(previous)}, nil
}

func (m *Module) registerFunnelAPI(a huma.API) {
	huma.Register(a, api.Untrusted(api.Op("analytics-funnel", http.MethodGet, "/v1/analytics/funnel", "analytics funnel", api.RiskRead,
		"Measure an ordered page and event funnel",
		"Read the primary funnel from services.analytics.funnel or supply steps for a one-off analysis. "+
			"Count visits reaching each page or custom event in order within one app session and the selected time range. "+
			"Other activity can occur between steps. A repeated step requires another hit. "+
			"Use the same visit filters as analytics overview. Only aggregate counts and rates are returned."+untrusted, "analytics")),
		api.Wrap(func(ctx context.Context, in *funnelQuery) (*struct{ Body FunnelView }, error) {
			if err := m.ready(ctx, in.Project); err != nil {
				return nil, err
			}
			if err := m.enabledHint(ctx, in.Project); err != nil {
				return nil, err
			}
			var name string
			if in.Steps == "" {
				spec, ok := m.spec(ctx, in.Project)
				if !ok || spec.Funnel == nil {
					p := api.NewProblem(422, "validation", "no primary funnel configured")
					p.Hint = "Read analytics overview and analytics events, then supply steps like page:/,page:/pricing,Signup or set services.analytics.funnel."
					return nil, p
				}
				in.Steps, name = strings.Join(spec.Funnel.Steps, ","), spec.Funnel.Name
			}
			names, err := funnelNames(in.Steps)
			if err != nil {
				return nil, err
			}
			from, to, label, _, err := resolve(in.Period, in.From, in.To, time.Now())
			if err != nil {
				return nil, err
			}
			if err := m.pipe.Flush(ctx); err != nil {
				return nil, err
			}
			q := Query{Project: in.Project, App: in.App, From: from, To: to, Filters: in.filters()}
			view, err := m.funnelView(ctx, q, label, name, names)
			if err != nil {
				return nil, err
			}
			return &struct{ Body FunnelView }{*view}, nil
		}))
}
