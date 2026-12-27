package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/postgres"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// Restoring when Postgres does not start: no safety backup can be taken of
// it, so its data folder is moved aside instead, and the backup is restored
// into a new one.

// pgDown says whether Postgres is not answering.
var pgDown = func(ctx context.Context) bool { return postgres.WaitReady(ctx, 3*time.Second) != nil }

// brokenKeep is how long the folder of a Postgres that would not start is
// kept after a restore.
const brokenKeep = 7 * 24 * time.Hour

const brokenMark = ".broken-"

//lint:ignore ST1005 Postgres is a name
var errOnlyPostgres = errors.New("Postgres is not answering, so no safety backup can be taken: restore Postgres alone first (`--targets postgres`), and the rest once it is back")

// checkDown refuses targets that need a safety backup while there can be none.
func checkDown(ctx context.Context, p *platform.Platform, targets []string) error {
	if len(targets) == 1 && targets[0] == TargetPostgres || !pgDown(ctx) {
		return nil
	}
	if projects, err := p.DB.ListProjects(ctx); err == nil && len(projects) == 0 {
		return nil // nothing to keep safe
	}
	return errOnlyPostgres
}

// roomAside checks that the data disk holds a restored cluster next to the
// broken one.
func roomAside(size int64) error {
	free, err := freeBytes(filepath.Dir(postgres.DataDir))
	if err != nil {
		return fmt.Errorf("checking free space: %w", err)
	}
	if need := int64(float64(size) * diskHeadroom); free < need {
		return fmt.Errorf("the data disk has %s free and the restore needs %s, because the folder of the broken database is kept beside it; free some space first (nothing was changed)", human(free), human(need))
	}
	return nil
}

// setAside moves the data folder dir away and puts an empty one in its
// place. back undoes it.
func setAside(dir string, now time.Time) (old string, back func() error, err error) {
	fi, err := os.Stat(dir)
	if err != nil {
		return "", nil, err
	}
	old = dir + brokenMark + strconv.FormatInt(now.Unix(), 10)
	if err := os.Rename(dir, old); err != nil {
		return "", nil, err
	}
	back = func() error {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		return os.Rename(old, dir)
	}
	err = os.Mkdir(dir, 0o700)
	if err == nil {
		err = chownLike(dir, fi)
	}
	if err != nil {
		return "", nil, errors.Join(err, back())
	}
	return old, back, nil
}

// pruneBroken deletes folders set aside more than brokenKeep ago.
func pruneBroken(dir string, now time.Time) (gone []string) {
	olds, _ := filepath.Glob(dir + brokenMark + "*")
	for _, o := range olds {
		at, err := strconv.ParseInt(strings.TrimPrefix(o, dir+brokenMark), 10, 64)
		if err == nil && now.Sub(time.Unix(at, 0)) > brokenKeep && os.RemoveAll(o) == nil {
			gone = append(gone, o)
		}
	}
	return gone
}

// liveClusterID is this box's cluster: what its data folder says or, when
// that can't be read, what its newest local backup says.
func liveClusterID(ctx context.Context) (string, error) {
	id, err := clusterID(ctx)
	if err == nil {
		return id, nil
	}
	info, ierr := repoInfo(ctx)
	for _, b := range slices.Backward(info) {
		if ierr == nil && b.SystemID != "" {
			return b.SystemID, nil
		}
	}
	return "", err
}
