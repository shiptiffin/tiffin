package analytics

import (
	"context"
	"net/http"
	"sort"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

// SiteOutcomes is one project's row in the box's roll-up of journeys.
type SiteOutcomes struct {
	Project string `json:"project"`
	Visits  int64  `json:"visits" doc:"Visits where a browser said what happened"`
	Silent  int64  `json:"silent" doc:"Left out: visits that said nothing, mostly scrapers"`
	Outcomes
	GoalName  string `json:"goalName,omitempty" doc:"What counts as the goal: page:/path or an event"`
	Returning int64  `json:"returning" doc:"Visits by people who had been here before"`
	Asked     int64  `json:"asked" doc:"Visits that asked the front desk something"`
	Seconds   int64  `json:"seconds" doc:"Median seconds in view"`
	TopSource string `json:"topSource,omitempty" doc:"The source of the most visits"`
	LostAt    string `json:"lostAt,omitempty" doc:"The page most visits that came to nothing ended on"`
	Lost      int64  `json:"lost" doc:"How many ended there"`
}

// Rollup is what became of every project's visits, side by side.
type Rollup struct {
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	Visits int64     `json:"visits"`
	Silent int64     `json:"silent"`
	Outcomes
	Returning int64          `json:"returning"`
	Projects  []SiteOutcomes `json:"projects" nullable:"false" doc:"Projects with visits, most first"`
}

func (m *Module) rollup(ctx context.Context, period string) (*Rollup, error) {
	names, err := m.p.DB.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := &Rollup{Projects: []SiteOutcomes{}}
	if out.From, out.To, _, _, err = resolve(period, "", "", time.Now()); err != nil {
		return nil, err
	}
	for _, name := range names {
		if _, on := m.spec(ctx, name); !on {
			continue
		}
		row := SiteOutcomes{Project: name, GoalName: m.goal(ctx, name)}
		sources, ends := map[string]int64{}, map[string]int64{}
		var secs []int64
		_, _, row.Silent, err = m.visits(ctx, &JourneyQuery{Project: name, Period: period}, func(v *Visit) {
			row.Visits++
			row.Outcomes.count(v.Outcome)
			if v.Before != nil {
				row.Returning++
			}
			if v.Asked > 0 {
				row.Asked++
			}
			if v.Seconds > 0 {
				secs = append(secs, v.Seconds)
			}
			if v.Outcome == "bounced" || v.Outcome == "left" {
				ends[v.Exit]++
			}
			if v.Source == "" {
				sources["direct"]++
			} else {
				sources[v.Source]++
			}
		})
		if err != nil {
			return nil, err
		}
		out.Silent += row.Silent
		if row.Visits == 0 {
			continue
		}
		row.Seconds = median(secs)
		row.TopSource, _ = most(sources)
		row.LostAt, row.Lost = most(ends)
		out.Visits += row.Visits
		out.Returning += row.Returning
		out.Bounced += row.Bounced
		out.Left += row.Left
		out.Goal += row.Goal
		out.SignedUp += row.SignedUp
		out.Bought += row.Bought
		out.Projects = append(out.Projects, row)
	}
	sort.SliceStable(out.Projects, func(i, j int) bool { return out.Projects[i].Visits > out.Projects[j].Visits })
	return out, nil
}

// most is the biggest entry (ties by name).
func most(m map[string]int64) (name string, n int64) {
	for k, v := range m {
		if v > n || v == n && k < name {
			name, n = k, v
		}
	}
	return
}

func (m *Module) registerRollupAPI(a huma.API) {
	huma.Register(a, api.Untrusted(api.Op("analytics-box-journeys", http.MethodGet, "/v1/analytics/box/journeys", "analytics box-journeys", api.RiskRead,
		"Show what became of every project's visits",
		"Every project's journeys on one line each, most visits first: how many left at once, looked around, reached the goal, signed up or bought, how many were by people "+
			"who had been there before, the source of most visits and the page where most of them came to nothing. For one project read analytics paths, then analytics journeys. "+
			"Needs a key for all projects."+untrusted, "analytics")),
		api.Wrap(func(ctx context.Context, in *struct {
			Period string `query:"period" enum:"24h,7d,30d" doc:"24h, 7d (the default) or 30d. Days are UTC."`
		}) (*struct{ Body *Rollup }, error) {
			if m.store == nil {
				p := api.NewProblem(409, "precondition", "analytics runs on a Tiffin box; this server was started without --box")
				p.Hint = "use a box: tiffin up"
				return nil, p
			}
			if err := api.PrincipalFrom(ctx).RequireBox(tokens.ScopeRead); err != nil {
				return nil, err
			}
			r, err := m.rollup(ctx, in.Period)
			if err != nil {
				return nil, err
			}
			return &struct{ Body *Rollup }{r}, nil
		}))
}
