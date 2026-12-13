package runtime

import (
	"context"
	"errors"

	"github.com/shiptiffin/tiffin/internal/manifest"

	"github.com/shiptiffin/tiffin/internal/mod/postgres"
	"github.com/shiptiffin/tiffin/internal/mod/valkey"
)

// Construct a separate environment, never filter a production secret map
// by name. New providers (jobs, identity, buckets, etc.) stay out by default.
// Branches still contain production data: only trusted code belongs here.
func (r *rt) environment(ctx context.Context, project, app, preview string) (map[string]string, error) {
	if preview == "" {
		return r.p.ProjectEnv(ctx, project, app)
	}
	env := map[string]string{"TIFFIN_PROJECT": project, "TIFFIN_APP": app, "TIFFIN_DOMAIN": r.p.AppsDomain()}
	pg, err := postgres.HasService(ctx, r.p, project)
	if err != nil {
		return nil, err
	}
	if pg {
		var values map[string]string
		if isVersionEnv(preview) {
			values, err = r.opt.ReadAccess.PostgresReadEnv(ctx, r.p, project, "")
		} else {
			// Select the branch before constructing credentials. Failure to
			// load its settings must never imply consent to use production.
			cfg := r.postgresSpec(ctx, project)
			if cfg == nil {
				return nil, errors.New("could not verify preview database settings")
			}
			branch := previewBranchName(preview)
			if cfg.Previews == manifest.PreviewDBShared {
				branch = ""
			}
			values, err = postgres.ConnEnv(ctx, r.p, project, branch, false)
		}
		if err != nil {
			return nil, err
		}
		for k, v := range values {
			env[k] = v
		}
	}
	if isVersionEnv(preview) {
		kv, err := valkey.HasService(ctx, r.p, project)
		if err != nil {
			return nil, err
		}
		if kv {
			values, err := r.opt.ReadAccess.ValkeyReadEnv(ctx, r.p, project)
			if err != nil {
				return nil, err
			}
			for k, v := range values {
				env[k] = v
			}
		}
	}
	return env, nil
}

// Slugs cannot contain a colon. Keep build keys stable within a preview
// while preventing it from inheriting the production signing key.
func keyOwner(app, preview string) string {
	if preview == "" || isVersionEnv(preview) {
		return app
	}
	return app + ":preview:" + preview
}
