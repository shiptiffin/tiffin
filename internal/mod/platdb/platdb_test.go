package platdb_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/mod/platdb/pgtest"
	"github.com/shiptiffin/tiffin/internal/state"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func projects(t *testing.T, names ...string) *state.DB {
	t.Helper()
	s, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for _, n := range names {
		if _, err := s.SQL().Exec(`INSERT INTO projects(name, version) VALUES (?, 1)`, n); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SQL().Exec(`INSERT INTO resources(project, address, spec) VALUES (?, 'project', '{}')`, n); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

const spend = `INSERT INTO support.spend (project_id, day, calls, micros) VALUES ($1, '2026-12-23', 1, 5)`

func count(t *testing.T, tx platdb.Tx, table string) (n int) {
	t.Helper()
	if err := tx.QueryRow(context.Background(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return
}

// The rule every feature leans on: one project's transaction can't read,
// change, delete or add another's rows, even when the query forgets to ask.
func TestProjectsAreKeptApart(t *testing.T) {
	ctx := context.Background()
	s := projects(t, "a", "b")
	d := pgtest.Open(t, s)
	ids := map[string]string{}
	for _, p := range []string{"a", "b"} {
		if err := d.In(ctx, p, func(tx platdb.Tx) error {
			ids[p] = tx.Project
			_, err := tx.Exec(ctx, spend, tx.Project)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.In(ctx, "a", func(tx platdb.Tx) error {
		if n := count(t, tx, "support.spend"); n != 1 {
			t.Errorf("a sees %d rows", n)
		}
		if n := count(t, tx, "core.projects"); n != 1 {
			t.Errorf("a sees %d projects", n)
		}
		for _, q := range []string{`UPDATE support.spend SET calls = 99 WHERE project_id = $1`, `DELETE FROM support.spend WHERE project_id = $1`} {
			tag, err := tx.Exec(ctx, q, ids["b"])
			if err != nil || tag.RowsAffected() != 0 {
				t.Errorf("%s reached b: %d rows, %v", q, tag.RowsAffected(), err)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.In(ctx, "a", func(tx platdb.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO support.spend (project_id, day, calls, micros) VALUES ($1, '2026-12-24', 1, 5)`, ids["b"])
		return err
	}); err == nil {
		t.Error("a added a row to b")
	}
	if err := d.Every(ctx, func(tx platdb.Tx) error {
		if n := count(t, tx, "support.spend"); n != 2 {
			t.Errorf("the box sees %d rows, want 2", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Every table with a project_id must be under the rule: a new one that
// forgets core.guard fails here.
func TestEveryTableIsGuarded(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t, projects(t))
	if err := d.Every(ctx, func(tx platdb.Tx) error {
		rows, err := tx.Query(ctx, `SELECT c.oid::regclass::text, c.relrowsecurity AND c.relforcerowsecurity
				AND EXISTS (SELECT 1 FROM pg_policy p WHERE p.polrelid = c.oid),
			EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'project_id' AND a.attnotnull)
			FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE c.relkind IN ('r', 'p') AND n.nspname NOT IN ('pg_catalog', 'information_schema', 'pg_toast')`)
		if err != nil {
			return err
		}
		defer rows.Close()
		// The box's own, about no project.
		own := map[string]bool{"public.migrations": true, "core.moves": true, "mail.mark": true}
		n := 0
		for rows.Next() {
			var name string
			var guarded, has bool
			if err := rows.Scan(&name, &guarded, &has); err != nil {
				return err
			}
			n++
			if own[name] {
				continue
			}
			if !guarded {
				t.Errorf("%s: no CALL core.guard", name)
			}
			if !has && name != "core.projects" {
				t.Errorf("%s: no project_id", name)
			}
		}
		if n < 10 {
			t.Errorf("only %d tables looked at", n)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
}

// A deleted project's rows all go, and a new one under its name starts empty.
func TestDeletedProject(t *testing.T) {
	ctx := context.Background()
	s := projects(t, "a", "b")
	d := pgtest.Open(t, s)
	add := func(p string) {
		t.Helper()
		if err := d.In(ctx, p, func(tx platdb.Tx) error { _, err := tx.Exec(ctx, spend, tx.Project); return err }); err != nil {
			t.Fatal(err)
		}
	}
	add("a")
	add("b")
	if err := s.RetireProject(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	// Made again before the old data went.
	if err := d.In(ctx, "a", func(tx platdb.Tx) error {
		if n := count(t, tx, "support.spend"); n != 0 {
			t.Errorf("the new project sees %d old rows", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	add("a")
	if err := d.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if gone, _ := s.GoneProjects(ctx); len(gone) != 0 {
		t.Errorf("still to go: %v", gone)
	}
	if err := d.Every(ctx, func(tx platdb.Tx) error {
		if n := count(t, tx, "support.spend"); n != 2 {
			t.Errorf("%d rows, want the new a's and b's", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// After a restore of Postgres to before a project had data, its next write
// files the project again instead of failing until a restart.
func TestProjectRowComesBack(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t, projects(t, "a"))
	add := func() error {
		return d.In(ctx, "a", func(tx platdb.Tx) error { _, err := tx.Exec(ctx, spend, tx.Project); return err })
	}
	if err := add(); err != nil {
		t.Fatal(err)
	}
	if err := d.Every(ctx, func(tx platdb.Tx) error { _, err := tx.Exec(ctx, `DELETE FROM core.projects`); return err }); err != nil {
		t.Fatal(err)
	}
	if err := add(); err != nil {
		t.Fatal(err)
	}
}

func TestOpen(t *testing.T) {
	ctx := context.Background()
	s := projects(t, "a")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := platdb.New(s, log)
	if err := d.In(ctx, "a", func(platdb.Tx) error { return nil }); !errors.Is(err, platdb.ErrNotReady) {
		t.Fatalf("before it is up: %v", err)
	}
	// Two at once (an update's old and new process) both come up.
	dsn := pgtest.DSN(t)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			d := platdb.New(s, log)
			defer d.Close()
			if err := d.Open(ctx, dsn); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if err := d.Open(ctx, dsn); err != nil { // and again with nothing to do
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.In(ctx, "nobody", func(platdb.Tx) error { return nil }); !errors.Is(err, state.ErrNoProject) {
		t.Fatalf("an unknown project: %v", err)
	}
}

// Work that is under way when the database closes ends first.
func TestCloseWaitsForWork(t *testing.T) {
	d := pgtest.Open(t, projects(t, "a", "b"))
	closed := make(chan struct{})
	worked := make(chan error, 1)
	go func() {
		worked <- d.Each(context.Background(), []string{"a", "b"}, func(_ platdb.Tx, p string) error {
			if p == "a" {
				go func() { d.Close(); close(closed) }()
				time.Sleep(100 * time.Millisecond)
			}
			return nil
		})
	}()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("closing the database hangs while it is in use")
	}
	if err := <-worked; err != nil {
		t.Fatal(err)
	}
}
