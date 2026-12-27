// Package releases keeps every time a version of an app went live, by a
// deploy or by rolling back: what an experiment, a drop in sales or a new
// error is held against. A deploy record holds only its latest time.
//
// The runtime notes each one in the platform state in the same moment, and
// this module moves the notes into the platform database (core.releases), so
// a deploy never waits for Postgres and nothing is lost while it is down.
package releases

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

// How a version went live.
const (
	Deploy   = "deploy"
	Rollback = "rollback"
)

// Release is one time a version went live in production.
type Release struct {
	Project string    `json:"project"`
	App     string    `json:"app"`
	Deploy  string    `json:"deploy" doc:"The deploy that went live (dep_...)"`
	Version int       `json:"version" doc:"The app's production version"`
	Kind    string    `json:"kind" enum:"deploy,rollback" doc:"rollback: an earlier version came back"`
	Commit  string    `json:"commit,omitempty"`
	Message string    `json:"message,omitempty"`
	LiveAt  time.Time `json:"liveAt"`
	// Until is when the next one took over; none: it is the latest.
	Until *time.Time `json:"until,omitempty" doc:"When the next version took over. Absent: nothing has since."`
}

const ns = "releases" // the notes on their way to the database, by a key of their own

var poke = make(chan struct{}, 1)

// Note keeps r until the module has written it to the database.
func Note(ctx context.Context, db *state.DB, r Release) error {
	r.LiveAt = platdb.MS(r.LiveAt)
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	err = db.KVPut(ctx, ns, r.LiveAt.Format("20060102T150405.000")+"/"+r.Project+"/"+r.App, b)
	select {
	case poke <- struct{}{}:
	default:
	}
	return err
}

// flush moves the notes into the database. One written before (the state
// was put back after an update was undone) changes nothing.
func flush(ctx context.Context, st *state.DB, db *platdb.DB) error {
	notes, err := st.KVList(ctx, ns)
	if err != nil {
		return err
	}
	for k, raw := range notes {
		var r Release
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		err := db.In(ctx, r.Project, func(tx platdb.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO core.releases (project_id, app, deploy, version, kind, commit_id, message, live_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
				ON CONFLICT (project_id, app, live_at) DO NOTHING`, tx.Project, r.App, r.Deploy, r.Version, r.Kind, platdb.Text(r.Commit), platdb.Text(r.Message), r.LiveAt)
			return err
		})
		if err != nil && !errors.Is(err, state.ErrNoProject) { // its project was deleted meanwhile
			return err
		}
		if err := st.KVDelete(ctx, ns, k); err != nil {
			return err
		}
	}
	return nil
}

// list is an app's releases, the newest first.
func list(ctx context.Context, db *platdb.DB, project, app string, limit int) ([]Release, error) {
	out := []Release{}
	err := db.In(ctx, project, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT deploy, version, kind, commit_id, message, live_at, lead(live_at) OVER (ORDER BY live_at)
			FROM core.releases WHERE project_id = $1 AND app = $2 ORDER BY live_at DESC LIMIT $3`, tx.Project, app, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Release, error) {
			r := Release{Project: project, App: app}
			err := row.Scan(&r.Deploy, &r.Version, &r.Kind, &r.Commit, &r.Message, &r.LiveAt, &r.Until)
			r.LiveAt = r.LiveAt.UTC()
			if r.Until != nil {
				u := r.Until.UTC()
				r.Until = &u
			}
			return r, err
		})
		return err
	})
	return out, err
}

func init() { platform.Register(&Module{}) }

// Module writes the notes and answers `tiffin releases list`.
type Module struct{}

func (*Module) Name() string { return "releases" }
func (*Module) Order() int   { return 39 } // before the runtime, which notes them

func (*Module) Start(ctx context.Context, p *platform.Platform) error {
	db := platdb.Of()
	if db == nil {
		return nil
	}
	go func() {
		select {
		case <-db.Ready():
		case <-ctx.Done():
			return
		}
		for {
			wait := time.Hour
			if err := flush(ctx, p.DB, db); err != nil && ctx.Err() == nil {
				p.Log.Warn("release history: writing", "err", err)
				wait = time.Minute
			}
			select {
			case <-ctx.Done():
				return
			case <-poke:
			case <-time.After(wait):
			}
		}
	}()
	return nil
}

func (*Module) RegisterAPI(a huma.API, p *platform.Platform) {
	o := api.Op("releases-list", http.MethodGet, "/v1/projects/{project}/apps/{app}/releases", "releases list", api.RiskRead, "List when an app's versions went live",
		"Every time a version of the app went live in production, newest first: deploys, and rollbacks to an earlier version, with the time each took over and ended. "+
			"deploys list has the builds themselves. (Rollbacks from before v0.43 are missing, except a version's latest.)", "apps")
	o.Errors = append(o.Errors, 404, 503)
	huma.Register(a, api.Untrusted(o), api.Wrap(func(ctx context.Context, in *struct {
		Project string `path:"project" pattern:"^[a-z][a-z0-9-]{0,39}$" doc:"Project slug"`
		App     string `path:"app" pattern:"^[a-z][a-z0-9-]{0,39}$" doc:"App name"`
		Limit   int    `query:"limit" minimum:"1" maximum:"500" default:"50" doc:"How many"`
	}) (*struct {
		Body struct {
			Releases []Release `json:"releases"`
		}
	}, error) {
		if err := api.PrincipalFrom(ctx).Require(tokens.ScopeRead, in.Project); err != nil {
			return nil, err
		}
		db := platdb.Of()
		if db == nil {
			return nil, platdb.ErrNotReady
		}
		rs, err := list(ctx, db, in.Project, in.App, in.Limit)
		if errors.Is(err, state.ErrNoProject) {
			return nil, api.NewProblem(404, "not_found", "no project "+in.Project)
		}
		if err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Releases []Release `json:"releases"`
			}
		}{}
		out.Body.Releases = rs
		return out, nil
	}))
}
