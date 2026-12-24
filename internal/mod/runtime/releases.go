package runtime

import (
	"context"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/releases"
)

func releaseOf(d *Deploy, kind string, at time.Time) releases.Release {
	return releases.Release{Project: d.Project, App: d.App, Deploy: d.ID, Version: d.Version, Kind: kind, Commit: d.Commit, Message: d.Message, LiveAt: at}
}

// noteEarlierReleases starts the release history of a box that kept none
// (before v0.43) with what its deploy records say: when each version first
// went live, and when it last came back.
func (r *rt) noteEarlierReleases(ctx context.Context) error {
	const key = "releases-noted"
	if _, ok, err := r.p.DB.KVGet(ctx, "runtime", key); ok || err != nil {
		return err
	}
	ds, err := r.st.allDeploys(ctx)
	if err != nil {
		return err
	}
	for _, d := range ds {
		if d.Preview != "" || d.LiveAt == nil {
			continue
		}
		first := *d.LiveAt
		if d.FinishedAt != nil && d.LiveAt.Sub(*d.FinishedAt) > time.Minute {
			first = *d.FinishedAt
			if err := releases.Note(ctx, r.p.DB, releaseOf(d, releases.Rollback, *d.LiveAt)); err != nil {
				return err
			}
		}
		if err := releases.Note(ctx, r.p.DB, releaseOf(d, releases.Deploy, first)); err != nil {
			return err
		}
	}
	return r.p.DB.KVPut(ctx, "runtime", key, []byte("true"))
}
