package backup

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
)

func TestSetAside(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	write := func(v string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "PG_VERSION"), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(d string) string { b, _ := os.ReadFile(filepath.Join(d, "PG_VERSION")); return string(b) }
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write("old")
	now := time.Now()
	old, back, err := setAside(dir, now)
	if err != nil || read(old) != "old" || read(dir) != "" {
		t.Fatalf("aside: %v %q %q", err, read(old), read(dir))
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("the new folder is %v", fi.Mode())
	}
	write("half restored")
	if err := back(); err != nil || read(dir) != "old" {
		t.Fatalf("put back: %v %q", err, read(dir))
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("two copies after putting it back")
	}

	old, _, err = setAside(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	other := dir + brokenMark + "mine" // not one of ours
	_ = os.Mkdir(other, 0o700)
	if gone := pruneBroken(dir, now.Add(brokenKeep-time.Hour)); len(gone) != 0 {
		t.Fatalf("removed too early: %v", gone)
	}
	if gone := pruneBroken(dir, now.Add(brokenKeep+time.Hour)); !slices.Equal(gone, []string{old}) {
		t.Fatalf("removed %v, want %s", gone, old)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("removed a folder it did not make")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("removed the live folder")
	}
}

// With Postgres down a restore can still be asked for: Postgres alone, and
// the preview says what stands in for the safety backup.
func TestRestorePreviewWhilePostgresIsDown(t *testing.T) {
	defer func(f func(context.Context) bool) { pgDown = f }(pgDown)
	pgDown = func(context.Context) bool { return true }
	ctx := context.Background()
	home := t.TempDir()
	db, err := state.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SQL().Exec(`INSERT INTO projects(name, version) VALUES ('shop', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`INSERT INTO resources(project, address, spec) VALUES ('shop', 'project', '{}')`); err != nil {
		t.Fatal(err)
	}
	p := &platform.Platform{DB: db, Home: home, Log: slog.Default()}
	if got := defaultTargets(ctx, p); !slices.Equal(got, []string{TargetPostgres}) {
		t.Fatalf("default targets %v", got)
	}
	if err := checkTargets(ctx, p, []string{TargetPostgres, TargetValkey}); err != errOnlyPostgres {
		t.Fatalf("with Valkey: %v", err)
	}
	if err := checkTargets(ctx, p, []string{TargetPostgres}); err != nil {
		t.Fatal(err)
	}
	pv, err := Preview(ctx, p, &Backup{ID: "bk_1", StartedAt: time.Now()}, SourceLocal, []string{TargetPostgres}, nil)
	if err != nil || !strings.Contains(pv.Safety, "data folder is kept") || len(pv.Overwrites) != 1 {
		t.Fatalf("%+v %v", pv, err)
	}
}

func TestRoomAside(t *testing.T) {
	defer func(f func(string) (int64, error)) { freeBytes = f }(freeBytes)
	freeBytes = func(string) (int64, error) { return 100 << 20, nil }
	if err := roomAside(90 << 20); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("too little room: %v", err)
	}
	if err := roomAside(50 << 20); err != nil {
		t.Fatal(err)
	}
}
