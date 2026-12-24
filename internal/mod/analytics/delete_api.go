package analytics

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/mod/datakit"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

// DeletePreview is what analytics delete would remove.
type DeletePreview struct {
	Project string           `json:"project"`
	What    string           `json:"what" enum:"all,people,sales"`
	Events  int64            `json:"events" doc:"Visits, clicks and events (all only)"`
	Rows    map[string]int64 `json:"rows" doc:"Sign-up sources, payments and the like, by kind"`
	Note    string           `json:"note"`
}

var deleteNotes = map[string]string{
	deleteAll:    "Every visit, event, sign-up source and payment of the project goes, for good. With analytics on, it starts again from nothing.",
	deletePeople: "Sign-up sources, checkout returns and the links between a person's visits go, for good. Visits and payments stay.",
	deleteSales:  "Payments, refunds and subscriptions go from the reports, for good. Nothing changes in Stripe; connecting it again imports the last 12 months.",
}

var peopleTables = map[string]bool{"signups": true, "checkouts": true, "first_visits": true}

func (m *Module) deletePreview(ctx context.Context, project, what string) (*DeletePreview, error) {
	pv := &DeletePreview{Project: project, What: what, Rows: map[string]int64{}, Note: deleteNotes[what]}
	if what == deleteAll {
		n, _, err := m.store.Footprint(ctx, project, time.Time{})
		if err != nil {
			return nil, err
		}
		pv.Events = n
	}
	rows, err := m.attr.projectRows(ctx, project)
	if err != nil {
		return nil, err
	}
	for t, n := range rows {
		if n > 0 && (what == deleteAll || peopleTables[t] == (what == deletePeople)) {
			pv.Rows[t] = n
		}
	}
	return pv, nil
}

// registerDelete adds the one way to delete what analytics collected:
// turning it, or attribution, off only stops it.
func (m *Module) registerDelete(a huma.API) {
	o := api.Op("analytics-delete", http.MethodDelete, "/v1/analytics/data", "analytics delete", api.RiskDestructive, "Delete a project's analytics data",
		"Deletes what analytics collected, whether it is on or off: all of it, only what links visits to people, or only sales. "+
			"Turning analytics, attribution or Stripe off deletes nothing; this does, for good. Without confirm nothing changes: "+
			"you get status 428 with what would go and the confirm value.", "analytics")
	o.Extensions[api.ExtConfirm] = true
	o.Errors = append(o.Errors, 404, 428)
	huma.Register(a, o, api.Wrap(func(ctx context.Context, in *struct {
		Project string `query:"project" required:"true" doc:"Project"`
		What    string `query:"what" enum:"all,people,sales" default:"all" doc:"all: everything. people: sign-up sources and what links visits to people. sales: payments, refunds and subscriptions."`
		Confirm string `query:"confirm" doc:"The confirm value from the preview (status 428)"`
	}) (*struct{ Body *DeletePreview }, error) {
		pr := api.PrincipalFrom(ctx)
		if err := pr.Require(tokens.ScopeApplyIrreversible, in.Project); err != nil {
			return nil, err
		}
		if m.store == nil {
			return nil, api.NewProblem(503, "precondition", "analytics is not running on this server")
		}
		if _, err := m.p.DB.ProjectUID(ctx, in.Project); err != nil {
			return nil, api.NewProblem(404, "not_found", "no project "+in.Project)
		}
		pv, err := m.deletePreview(ctx, in.Project, in.What)
		if err != nil {
			return nil, err
		}
		if err := datakit.RequireConfirm(in.Confirm, []string{"analytics-delete", in.Project, in.What}, pv); err != nil {
			return nil, err
		}
		if err := m.deleteData(ctx, in.Project, in.What); err != nil {
			return nil, err
		}
		_ = m.p.DB.Audit(ctx, pr.TokenID, "analytics.delete", in.Project, map[string]any{"what": in.What, "events": pv.Events, "session": pr.Session})
		return &struct{ Body *DeletePreview }{pv}, nil
	}))
}
