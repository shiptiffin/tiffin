package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/datakit"
	"github.com/shiptiffin/tiffin/internal/mod/postgres"
	"github.com/shiptiffin/tiffin/internal/mod/valkey"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// Restore targets.
const (
	TargetPostgres = "postgres"
	TargetValkey   = "valkey"
	TargetFiles    = "files"
	// TargetPlatform is the platform state (projects, settings, secrets,
	// tokens, people, deploy records) and the box key: for recovering onto
	// a box with no projects.
	TargetPlatform = "platform"
)

// Restore sources.
const (
	SourceLocal   = "local"
	SourceOffsite = "offsite"
)

// Overwrite is one thing a restore replaces.
type BackupOverwrite struct {
	Target string   `json:"target"`
	What   string   `json:"what"`
	Items  []string `json:"items,omitempty"`
}

// RestorePreview is what a restore would do. Its hash is the confirm value.
type BackupRestorePreview struct {
	Backup     string            `json:"backup" doc:"The set restored (with time: the newest one at or before it, which Postgres starts from)"`
	From       string            `json:"from" enum:"local,offsite" doc:"local: this box's copy; offsite: the copy in the bucket"`
	TakenAt    time.Time         `json:"takenAt"`
	Time       *time.Time        `json:"time,omitempty" doc:"A point-in-time restore: the moment Postgres goes back to"`
	Targets    []string          `json:"targets"`
	Overwrites []BackupOverwrite `json:"overwrites"`
	Safety     string            `json:"safety"`
	Downtime   string            `json:"downtime"`
}

// Restored is the outcome of a restore.
type BackupRestored struct {
	Backup     string     `json:"backup"`
	From       string     `json:"from" enum:"local,offsite"`
	Time       *time.Time `json:"time,omitempty" doc:"A point-in-time restore: the moment Postgres went back to"`
	Targets    []string   `json:"targets"`
	SafetyID   string     `json:"safetyBackup" doc:"Backup of the state just before the restore; restore it to go back (empty on a box with no projects, or when Postgres would not start: a note then says where its old data folder is)"`
	DurationMs int64      `json:"durationMs"`
	Restarting bool       `json:"restarting,omitempty" doc:"The box's service restarts now to swap in the restored files or state (seconds)"`
	Notes      []string   `json:"notes,omitempty" doc:"What else happened, in plain words"`
}

func normalizeTargets(t, def []string) ([]string, error) {
	if t == nil {
		t = def
	}
	if len(t) == 0 {
		return nil, errors.New("select at least one restore target")
	}
	out := []string{}
	for _, x := range t {
		if x == "all" {
			out = []string{TargetFiles, TargetPlatform, TargetPostgres, TargetValkey}
			continue
		}
		switch x {
		case TargetPostgres, TargetValkey, TargetFiles, TargetPlatform:
			if !slices.Contains(out, x) {
				out = append(out, x)
			}
		default:
			return nil, fmt.Errorf("unknown restore target %q (postgres, valkey, files, platform, all)", x)
		}
	}
	slices.Sort(out)
	return out, nil
}

// defaultTargets: Postgres and Valkey; everything on a box with no
// projects (recovering a lost box onto a new one).
func defaultTargets(ctx context.Context, p *platform.Platform) []string {
	if projects, err := p.DB.ListProjects(ctx); err == nil && len(projects) == 0 {
		return []string{TargetFiles, TargetPlatform, TargetPostgres, TargetValkey}
	}
	if pgDown(ctx) {
		return []string{TargetPostgres}
	}
	return []string{TargetPostgres, TargetValkey}
}

// Key is what the confirm value covers: the backup, the targets and which
// databases would be replaced. Live counts in the preview may drift.
func (pv *BackupRestorePreview) Key() any {
	k := []string{pv.Backup, pv.From}
	if pv.Time != nil {
		k = append(k, pv.Time.UTC().Format(time.RFC3339Nano))
	}
	k = append(k, pv.Targets...)
	for _, o := range pv.Overwrites {
		k = append(k, o.Items...)
	}
	return k
}

// Preview describes what restoring b would overwrite; with at, a restore of
// Postgres to that moment (b is the newest set at or before it).
func Preview(ctx context.Context, p *platform.Platform, b *Backup, from string, targets []string, at *time.Time) (*BackupRestorePreview, error) {
	pv := &BackupRestorePreview{Backup: b.ID, From: from, TakenAt: b.StartedAt, Time: at, Targets: targets,
		Safety:   "a backup of the current state is taken first; its ID is returned so you can restore back",
		Downtime: "Apps lose connections to the selected services while their data is replaced. The time depends on data size and storage speed"}
	projects, err := p.DB.ListProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing projects before restore: %w", err)
	}
	if from == SourceOffsite && len(projects) == 0 {
		pv.Safety = "none: this box has no projects to lose"
	}
	restart := false
	for _, t := range targets {
		switch t {
		case TargetPostgres:
			if len(projects) > 0 && pgDown(ctx) {
				point := "the Postgres backup in this set"
				if at != nil {
					point = "their state at " + at.UTC().Format(time.RFC3339)
				}
				pv.Safety = "Postgres is not answering, so no backup can be taken first. Its data folder is kept beside the new one for 7 days instead, and put back if the restore fails"
				pv.Overwrites = append(pv.Overwrites, BackupOverwrite{Target: t, Items: []string{"every database"},
					What: "every database goes back to " + point + ". Changes since then are lost"})
				continue
			}
			admin, err := postgres.Admin(ctx, "postgres")
			if err != nil {
				return nil, err
			}
			rows, err := admin.Query(ctx, `SELECT datname FROM pg_database WHERE datname NOT IN ('template0','template1') ORDER BY datname`)
			var dbs []string
			if err != nil {
				admin.Close(ctx)
				return nil, err
			}
			for rows.Next() {
				var n string
				if err := rows.Scan(&n); err != nil {
					rows.Close()
					admin.Close(ctx)
					return nil, err
				}
				dbs = append(dbs, n)
			}
			admin.Close(ctx)
			if err := rows.Err(); err != nil {
				return nil, err
			}
			point := "the Postgres backup in this set"
			if from == SourceOffsite && b.Offsite != nil && !b.Offsite.PostgresAt.IsZero() {
				point += " completed at " + b.Offsite.PostgresAt.Format(time.RFC3339)
			}
			what := fmt.Sprintf("all %d databases go back to %s. Later changes and databases created since then are lost", len(dbs), point)
			if at != nil {
				what = fmt.Sprintf("the whole Postgres cluster: every database (%d now) goes back to its state at %s (backup %s, then the log replayed up to that moment); changes since then are lost and databases created since are removed",
					len(dbs), at.UTC().Format(time.RFC3339), b.ID)
			}
			if from == SourceOffsite {
				what += "; it is restored from the off-box copy (pgBackRest repo2)"
			}
			pv.Overwrites = append(pv.Overwrites, BackupOverwrite{Target: t, Items: dbs, What: what})
		case TargetValkey:
			c, err := valkey.Admin(ctx)
			if err != nil {
				return nil, err
			}
			n, err := c.Int(ctx, "DBSIZE")
			c.Close()
			if err != nil {
				return nil, err
			}
			what := fmt.Sprintf("all Valkey keys of every project (%d now) are replaced by the %s snapshot", n, b.StartedAt.Format(time.RFC3339))
			if at != nil {
				what += fmt.Sprintf(", the newest at or before %s: Valkey keeps no log to replay, so it goes back to that backup, not to the second", at.UTC().Format(time.RFC3339))
			}
			pv.Overwrites = append(pv.Overwrites, BackupOverwrite{Target: t, What: what})
		case TargetFiles:
			var items []string
			for name := range b.Files {
				items = append(items, name+" ("+b.Files[name].Detail+")")
			}
			slices.Sort(items)
			what := "registered files and directories are replaced by their copies in the backup"
			if at != nil {
				what += fmt.Sprintf(" of %s, the newest at or before %s (files go back to that backup, not to the second)", b.StartedAt.Format(time.RFC3339), at.UTC().Format(time.RFC3339))
			}
			pv.Overwrites = append(pv.Overwrites, BackupOverwrite{Target: t, Items: items, What: what})
			restart = true
		case TargetPlatform:
			pv.Overwrites = append(pv.Overwrites, BackupOverwrite{Target: t, Items: projects,
				What: "the platform state becomes the backup's: projects, their settings, secrets and deploy records, tokens, people and passkeys, and the box key; " +
					"this box's owner token, domain, backup settings and off-box destination are kept. Apps are not in backups: deploy them again afterwards"})
			restart = true
		}
	}
	if restart {
		pv.Downtime += "; the box's service restarts once to swap the files and state in (seconds)"
	}
	return pv, nil
}

// restoreFrom is where a restore reads a set from.
type restoreFrom struct {
	b              *Backup
	from           string
	dir            string // the set's files: its local directory, or a download of the off-box copy
	repo           int    // pgBackRest repository: 1 local, 2 off-box
	label          string // its Postgres backup in that repository
	systemID       string // verified off-site cluster, bound to the selected label
	replaceCluster bool   // another box's cluster is taking over this empty box
	// at is a point-in-time restore's moment: Postgres replays WAL from
	// label up to it; the other targets come back from b.
	at *time.Time
	// aside: Postgres does not start, so its folder is kept instead of a
	// safety backup.
	aside bool
}

// checkTargets refuses what the box cannot do.
func checkTargets(ctx context.Context, p *platform.Platform, targets []string) error {
	if slices.Contains(targets, TargetPlatform) {
		projects, err := p.DB.ListProjects(ctx)
		if err != nil {
			return fmt.Errorf("cannot verify whether the box is empty: %w", err)
		}
		if len(projects) > 0 {
			return fmt.Errorf("the platform target replaces every project's settings, so it is only for a box with no projects (recovering a lost box onto a new one); this box has %d", len(projects))
		}
	}
	if (slices.Contains(targets, TargetPlatform) || slices.Contains(targets, TargetFiles)) && p.Restart == nil {
		return errors.New("files and the platform state are swapped in by a restart of the box's service, and this process is not it")
	}
	return checkDown(ctx, p, targets)
}

// Restore puts a backup back from this box. It takes a safety backup first.
// With at, Postgres goes back to that moment instead (b must be the newest
// set at or before it: pickForTime) and the other targets to b.
func Restore(ctx context.Context, p *platform.Platform, b *Backup, targets []string, at *time.Time) (*BackupRestored, error) {
	if !run.TryLock() {
		return nil, ErrBusy
	}
	defer run.Unlock()
	if b.Status != "ok" {
		return nil, errors.New("only successful backups can be restored")
	}
	return restore(ctx, p, restoreFrom{b: b, from: SourceLocal, dir: b.dir(), repo: 1, label: b.Postgres.Label, at: at}, targets, true)
}

// restore puts a set back; the caller holds run.
func restore(ctx context.Context, p *platform.Platform, src restoreFrom, targets []string, safety bool) (*BackupRestored, error) {
	start := time.Now()
	if err := checkTargets(ctx, p, targets); err != nil {
		return nil, err
	}
	if src.from == SourceOffsite && slices.Contains(targets, TargetPostgres) {
		live, err := liveClusterID(ctx)
		if err != nil {
			return nil, err
		}
		src.replaceCluster = src.systemID != live
		if src.replaceCluster && (safety || !slices.Contains(targets, TargetPlatform)) {
			return nil, errors.New("another cluster's backup requires an empty box and its platform state")
		}
	}
	out := &BackupRestored{Backup: src.b.ID, From: src.from, Time: src.at, Targets: targets}
	// Sets taken before now no longer match the database: they are not
	// copied off the box any more (a copy pairs a set with the database of
	// the moment; the safety backup below is never copied either).
	if err := p.DB.KVPut(ctx, nsOffsite, "notBefore", []byte(time.Now().UTC().Format(time.RFC3339Nano))); err != nil {
		return nil, err
	}
	aside := safety && slices.Contains(targets, TargetPostgres) && pgDown(ctx)
	if aside {
		if err := roomAside(src.b.Postgres.SizeBytes); err != nil {
			return nil, err
		}
		safety = false
	}
	src.aside = aside
	if src.at != nil && !safety && !aside {
		// The safety backup's marker commit and WAL archiving are what give
		// the recovery a commit after the target to stop at.
		return nil, errors.New("a point-in-time restore needs its safety backup")
	}
	if safety {
		s, err := take(ctx, p, "incremental", "pre-restore")
		if err != nil {
			return nil, fmt.Errorf("safety backup before restoring failed, nothing was changed: %w", err)
		}
		out.SafetyID = s.ID
	}
	failed := func(t string, err error) error {
		if out.SafetyID != "" {
			return fmt.Errorf("restore %s: %w (safety backup %s holds the state from before)", t, err, out.SafetyID)
		}
		return fmt.Errorf("restore %s: %w", t, err)
	}
	// Files and the state are staged first (nothing live changes), and
	// swapped in by the restart at the end.
	plan := platform.PendingImport{Import: "backup " + src.b.ID, Aside: restoreAside}
	staged := false
	if slices.Contains(targets, TargetFiles) || slices.Contains(targets, TargetPlatform) {
		if _, err := os.Stat(platform.PendingImportPath(p.DataRoot)); err == nil {
			return out, errors.New("a box import is waiting for the service to restart; restore after it")
		}
		_ = os.RemoveAll(restoreStage)
		_ = os.RemoveAll(restoreAside)
		staged = true
	}
	for _, t := range targets {
		var err error
		switch t {
		case TargetFiles:
			err = stageFiles(ctx, src.dir, src.b, &plan)
		case TargetPlatform:
			err = stagePlatform(ctx, p, src.dir, &plan, src.replaceCluster)
		}
		if err != nil {
			return out, failed(t, err)
		}
	}
	for _, t := range targets {
		var err error
		switch t {
		case TargetPostgres:
			var note string
			note, err = restorePostgres(ctx, p, src)
			if note != "" {
				out.Notes = append(out.Notes, note)
			}
		case TargetValkey:
			err = restoreValkey(ctx, src.dir)
		default:
			continue
		}
		if err != nil {
			return out, failed(t, err)
		}
		p.Log.Info("backup: restored", "backup", src.b.ID, "from", src.from, "target", t)
	}
	if staged {
		if err := writePlan(p.DataRoot, plan); err != nil {
			return out, err
		}
		// Swapped in by the next start, before any module opens them
		// (platform.ApplyPendingImport); every project reconciles then.
		out.Restarting = true
		out.DurationMs = time.Since(start).Milliseconds()
		p.Restart("swap in the files and state of backup " + src.b.ID)
		return out, nil
	}
	// Re-converge every project: roles, ACL users and extensions created
	// after the backup come back; passwords match what apps have.
	if projects, err := p.DB.ListProjects(ctx); err == nil {
		for _, pr := range projects {
			p.ReconcileProject(pr)
		}
	}
	out.DurationMs = time.Since(start).Milliseconds()
	return out, nil
}

func systemctl(ctx context.Context, args ...string) error {
	_, err := datakit.Run(ctx, "systemctl", args...)
	return err
}

// restorePostgres restores the cluster from the set's Postgres backup. From
// the off-box repository, WAL comes from there too, and a cluster that is
// not this box's (a lost box's, restored onto a new one) takes over the
// local repository and the off-box copies.
func restorePostgres(ctx context.Context, p *platform.Platform, src restoreFrom) (string, error) {
	if src.label == "" {
		return "", errors.New("this backup has no Postgres part")
	}
	// A safety copy or a lengthy download may have changed retention.
	// Verify the exact label again immediately before any service downtime.
	info, err := repoInfoOf(ctx, src.repo)
	if err != nil {
		return "", fmt.Errorf("cannot verify the Postgres repository before restore: %s", clean(err))
	}
	if !slices.ContainsFunc(info, func(b repoBackup) bool {
		return b.Label == src.label && (src.repo == 1 || (src.systemID != "" && src.systemID == b.SystemID))
	}) {
		return "", errors.New("the selected Postgres backup is no longer available in the expected repository")
	}
	if src.replaceCluster {
		if err := checkTargets(ctx, p, []string{TargetPlatform}); err != nil {
			return "", err
		}
	}
	if err := systemctl(ctx, "stop", postgres.UnitName); err != nil {
		return "", err
	}
	note, old, back := "", "", func() error { return nil }
	if src.aside {
		_ = systemctl(ctx, "reset-failed", postgres.UnitName) // it may have given up starting it
		if old, back, err = setAside(postgres.DataDir, time.Now()); err != nil {
			return "", fmt.Errorf("moving the broken data folder aside: %w", err)
		}
		note = "The data folder of the Postgres that would not start is kept at " + old + " for 7 days."
	}
	args := restoreArgs(src)
	run := pgbackrest
	if src.repo == 2 {
		run = pgbackrestOff
		args = append(args, `--recovery-option=restore_command=pgbackrest --config=`+offConfPath+` --stanza=`+Stanza+` --repo=2 archive-get %f "%p"`)
	}
	_, rerr := run(ctx, append(args, "restore")...)
	if rerr == nil && src.repo == 2 {
		var n string
		n, rerr = adoptCluster(ctx, p, src)
		note = strings.TrimSpace(note + " " + n)
	}
	// Start again whatever happened. A restore that failed partway may have
	// rewritten some files already; the safety backup taken before it is how
	// to get back.
	ctx = context.WithoutCancel(ctx)
	if err := systemctl(ctx, "start", postgres.UnitName); err != nil && rerr == nil {
		rerr = err
	}
	if err := postgres.WaitReady(ctx, 5*time.Minute); err != nil && rerr == nil {
		rerr = err
	}
	if rerr != nil && src.aside {
		// Nothing better came of it: the old folder goes back, as it was.
		if err := errors.Join(systemctl(ctx, "stop", postgres.UnitName), back()); err != nil {
			return "", fmt.Errorf("%w; the old data folder is at %s (putting it back failed: %v)", rerr, old, err)
		}
		_ = systemctl(ctx, "reset-failed", postgres.UnitName)
		_ = systemctl(ctx, "start", postgres.UnitName)
		return "", fmt.Errorf("%w; the old data folder was put back as it was", rerr)
	}
	return note, rerr
}

// clusterID reads the physical identifier without relying on PostgreSQL
// accepting connections (it is also used just after recovery).
func clusterID(ctx context.Context) (string, error) {
	out, err := datakit.Run(ctx, postgres.BinDir+"/pg_controldata", "-D", postgres.DataDir)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "Database system identifier" {
			id := strings.TrimSpace(v)
			if n, err := strconv.ParseUint(id, 10, 64); err == nil && n != 0 {
				return id, nil
			}
		}
	}
	return "", errors.New("cannot identify the Postgres cluster")
}

// prepare a new repository before parking the old one. No stanza is
// deleted, even when the replacement fails or the machine restarts.
func rotateRepository(path, next string) (string, error) {
	aside, err := os.MkdirTemp(filepath.Dir(path), "previous-cluster-")
	if err != nil {
		return "", err
	}
	old := filepath.Join(aside, "pgbackrest")
	if err := os.Rename(path, old); err != nil {
		return "", err
	}
	if err := os.Rename(next, path); err != nil {
		return old, errors.Join(err, os.Rename(old, path))
	}
	return old, nil
}

func adoptCluster(ctx context.Context, p *platform.Platform, src restoreFrom) (string, error) {
	note := ""
	id, err := clusterID(ctx)
	if err != nil {
		return "", err
	}
	if id != src.systemID {
		return "", errors.New("restored cluster identity differs from the verified backup")
	}
	if src.replaceCluster {
		uid, gid, err := pgIDs()
		if err != nil {
			return "", err
		}
		next, err := os.MkdirTemp(Root, "new-cluster-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(next)
		if err := os.Chown(next, uid, gid); err != nil {
			return "", err
		}
		if _, err := pgbackrest(ctx, "--log-level-console=warn", "--repo1-path="+next, "--no-online", "stanza-create"); err != nil {
			return "", fmt.Errorf("preparing a local repository for the restored cluster: %s", clean(err))
		}
		old, err := rotateRepository(RepoPath, next)
		if err != nil {
			return "", fmt.Errorf("switching local repositories (previous repository %s): %w", old, err)
		}
		note = "the previous local Postgres repository is preserved at " + old + ". Keep it until the new box has passed a restore drill."
		p.Log.Info("backup: previous local Postgres repository preserved", "path", old)
	}
	if c, s := current(); c != nil && c.State != OffsiteActive {
		n := *c
		n.State = OffsiteActive
		if err := saveOffsite(ctx, p, &n, s); err != nil {
			return note, err
		}
	}
	return note, nil
}

// restoreValkey replaces the dataset with the set's RDB.
func restoreValkey(ctx context.Context, dir string) error {
	src := filepath.Join(dir, "valkey.rdb")
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("this backup has no Valkey snapshot: %w", err)
	}
	return RestoreValkeyRDB(ctx, src)
}

// RestoreValkeyRDB replaces Valkey's whole dataset with the RDB snapshot at
// src (box imports use it too). With AOF on, Valkey loads only the AOF at
// startup, so the RDB is loaded by a temporary server with AOF off, which
// then rewrites a fresh AOF from it. Valkey is down meanwhile.
func RestoreValkeyRDB(ctx context.Context, src string) (err error) {
	if err := systemctl(ctx, "stop", valkey.UnitName); err != nil {
		return err
	}
	defer func() {
		if serr := systemctl(context.WithoutCancel(ctx), "start", valkey.UnitName); err == nil && serr != nil {
			err = fmt.Errorf("start valkey after the restore: %w", serr)
		}
	}()
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	aof := filepath.Join(valkey.DataDir, "appendonlydir")
	aside := aof + ".pre-restore-" + stamp
	if _, err := os.Stat(aof); err == nil {
		if err := os.Rename(aof, aside); err != nil {
			return err
		}
		// On any failure from here, put the old AOF back so the server
		// comes up with the old data (it loads only the AOF).
		defer func() {
			if err != nil {
				os.RemoveAll(aof)
				_ = os.Rename(aside, aof)
			}
		}()
	}
	rdb := filepath.Join(valkey.DataDir, "dump.rdb")
	if _, err := datakit.Run(ctx, "cp", "--reflink=auto", src, rdb); err != nil {
		return err
	}
	if _, err := datakit.Run(ctx, "chown", "valkey:valkey", rdb); err != nil {
		return err
	}
	if err := rewriteAOF(ctx); err != nil {
		return err
	}
	os.RemoveAll(aside)
	return nil
}

func rewriteAOF(ctx context.Context) error {
	sock := filepath.Join(valkey.SocketDir, "restore.sock")
	cmdCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := asUser(cmdCtx, "valkey", valkey.InstallDir+"/bin/valkey-server", valkey.ConfDir+"/valkey.conf",
			"--appendonly", "no", "--port", "0", "--unixsocket", sock, "--save", "")
		done <- err
	}()
	pw, err := os.ReadFile(valkey.ConfDir + "/admin.pass")
	if err != nil {
		return err
	}
	var c *valkey.Client
	for i := 0; i < 600; i++ {
		select {
		case err := <-done:
			return fmt.Errorf("temporary server exited: %v", err)
		default:
		}
		if c, err = valkey.Dial(ctx, "unix", sock, "tiffin", strings.TrimSpace(string(pw))); err == nil {
			if _, err = c.Do(ctx, "PING"); err == nil {
				break
			}
			c.Close()
			c = nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if c == nil {
		return fmt.Errorf("temporary server did not answer: %v", err)
	}
	defer c.Close()
	if _, err := c.Do(ctx, "CONFIG", "SET", "appendonly", "yes"); err != nil {
		return err
	}
	for {
		raw, err := c.String(ctx, "INFO", "persistence")
		if err != nil {
			return err
		}
		if strings.Contains(raw, "aof_rewrite_in_progress:0") && strings.Contains(raw, "aof_rewrite_scheduled:0") && strings.Contains(raw, "aof_enabled:1") {
			if !strings.Contains(raw, "aof_last_bgrewrite_status:ok") {
				return errors.New("rewriting the AOF from the restored snapshot failed")
			}
			break
		}
		select {
		case <-cmdCtx.Done():
			return cmdCtx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	_, _ = c.Do(ctx, "SHUTDOWN", "NOSAVE")
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		cancel()
		<-done
	}
	return nil
}

// Where a files restore stages its copies and moves the replaced files
// (the data disk, so the swap is a rename).
var (
	restoreStage = Root + "/restore-staged"
	restoreAside = Root + "/pre-restore"
)

// stageFiles copies the backup's files next to the live ones and adds them
// to the plan the next start of the service swaps in, before any module
// opens them: observe and analytics hold their SQLite databases open in
// this process, so replacing them under it would keep it reading (and
// writing) the old ones. The units that write a set are stopped meanwhile.
func stageFiles(ctx context.Context, setDir string, b *Backup, plan *platform.PendingImport) error {
	inc := included()
	for name, part := range b.Files {
		src := filepath.Join(setDir, "files", name)
		dst := part.Detail
		if dst == "" || !filepath.IsAbs(dst) {
			continue
		}
		staged := filepath.Join(restoreStage, name)
		_ = os.MkdirAll(restoreStage, 0o700)
		if _, err := datakit.Run(ctx, "cp", "-a", "--reflink=auto", src, staged); err != nil {
			return err
		}
		plan.Swaps = append(plan.Swaps, platform.PendingSwap{From: staged, To: dst})
		if fi, err := os.Stat(staged); err == nil && !fi.IsDir() {
			// A single database: its old WAL must not be replayed onto the restored one.
			for _, s := range []string{"-wal", "-shm", "-journal"} {
				plan.Swaps = append(plan.Swaps, platform.PendingSwap{To: dst + s})
			}
		}
		for _, u := range inc[name].units {
			if !slices.Contains(plan.StopUnits, u) {
				plan.StopUnits, plan.StartUnits = append(plan.StopUnits, u), append(plan.StartUnits, u)
			}
		}
	}
	return nil
}

// writePlan leaves the plan for the next start of the service; it refuses
// when another (a box import's) is waiting.
func writePlan(dataRoot string, plan platform.PendingImport) error {
	path := platform.PendingImportPath(dataRoot)
	if _, err := os.Stat(path); err == nil {
		return errors.New("a box import is waiting for the service to restart; restore after it")
	}
	raw, _ := json.MarshalIndent(plan, "", "  ")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// stagePlatform prepares the set's platform state and box key for the swap
// (adoptState keeps what belongs to this box) and adds them to the plan.
func stagePlatform(ctx context.Context, p *platform.Platform, setDir string, plan *platform.PendingImport, replaceCluster bool) error {
	src := filepath.Join(setDir, "platform")
	for _, f := range []string{"state.db", "secrets.key"} {
		if _, err := os.Stat(filepath.Join(src, f)); err != nil {
			return fmt.Errorf("this backup has no platform state: %w", err)
		}
	}
	dir := filepath.Join(restoreStage, "platform")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, f := range []string{"state.db", "secrets.key"} {
		if _, err := datakit.Run(ctx, "cp", "--reflink=auto", filepath.Join(src, f), filepath.Join(dir, f)); err != nil {
			return err
		}
	}
	if err := adoptState(ctx, p, filepath.Join(dir, "state.db"), filepath.Join(dir, "secrets.key"), replaceCluster); err != nil {
		return fmt.Errorf("preparing the state: %w", err)
	}
	plan.Swaps = append(plan.Swaps,
		platform.PendingSwap{From: filepath.Join(dir, "state.db"), To: filepath.Join(p.Home, "state.db")},
		platform.PendingSwap{To: filepath.Join(p.Home, "state.db-wal")},
		platform.PendingSwap{To: filepath.Join(p.Home, "state.db-shm")},
		platform.PendingSwap{From: filepath.Join(dir, "secrets.key"), To: filepath.Join(p.Home, "secrets.key")})
	return nil
}

// finishFilesRestore reports how the swap of a files restore went and
// removes what it staged and replaced (the safety backup has the latter).
func finishFilesRestore(p *platform.Platform) {
	raw, err := os.ReadFile(platform.PendingResultPath(p.DataRoot))
	var res platform.PendingResult
	if err == nil && json.Unmarshal(raw, &res) == nil && strings.HasPrefix(res.Import, "backup ") {
		if res.OK {
			p.Log.Info("backup: restored files swapped in", "backup", strings.TrimPrefix(res.Import, "backup "), "items", res.Swapped)
		} else {
			p.Log.Error("backup: swapping in restored files failed; the box kept its files", "backup", strings.TrimPrefix(res.Import, "backup "), "err", res.Error)
		}
		_ = os.Remove(platform.PendingResultPath(p.DataRoot))
	}
	_ = os.RemoveAll(restoreStage)
	_ = os.RemoveAll(restoreAside)
	_ = os.RemoveAll(offsiteStage)
}
