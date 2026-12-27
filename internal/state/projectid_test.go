package state

import (
	"context"
	"path/filepath"
	"regexp"
	"testing"
)

func TestProjectUID(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, n := range []string{"a", "b"} {
		if _, err := s.SQL().Exec(`INSERT INTO projects(name, version) VALUES (?, 3) ON CONFLICT(name) DO UPDATE SET version = 3`, n); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ProjectUID(ctx, n); err != ErrNoProject {
			t.Fatalf("a project with nothing in it: %v", err)
		}
		if _, err := s.SQL().Exec(`INSERT INTO resources(project, address, spec) VALUES (?, 'project', '{}')`, n); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := s.ProjectUID(ctx, "a")
	b, _ := s.ProjectUID(ctx, "b")
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if !uuid.MatchString(a) || !uuid.MatchString(b) || a == b {
		t.Fatalf("ids %q %q", a, b)
	}
	// Changing a project keeps its id.
	if _, err := s.SQL().Exec(`INSERT INTO projects(name, version) VALUES ('a', 4) ON CONFLICT(name) DO UPDATE SET version = excluded.version`); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.ProjectUID(ctx, "a"); again != a {
		t.Fatalf("the id changed: %s, was %s", again, a)
	}
	// Deleting it does not, and the version goes on.
	if err := s.RetireProject(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	n, _ := s.ProjectUID(ctx, "a")
	var v int
	_ = s.SQL().QueryRow(`SELECT version FROM projects WHERE name = 'a'`).Scan(&v)
	if n == a || !uuid.MatchString(n) || v != 4 {
		t.Fatalf("after deleting: id %s (was %s), version %d", n, a, v)
	}
	if gone, _ := s.GoneProjects(ctx); len(gone) != 1 || gone[0] != a {
		t.Fatalf("gone %v", gone)
	}
	if err := s.ForgetGone(ctx, a); err != nil {
		t.Fatal(err)
	}
	if gone, _ := s.GoneProjects(ctx); len(gone) != 0 {
		t.Fatalf("still gone %v", gone)
	}
	if _, err := s.ProjectUID(ctx, "never"); err != ErrNoProject {
		t.Fatalf("a project that never was: %v", err)
	}
}

// Projects made before ids had none: each gets its own.
func TestProjectUIDsForOlderProjects(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DROP TRIGGER projects_uid`, `INSERT INTO projects(name, version) VALUES ('x', 1), ('y', 1), ('z', 1)`} {
		if _, err := s.SQL().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range migrations {
		if regexp.MustCompile(`^UPDATE projects SET uid`).MatchString(m) {
			if _, err := s.SQL().Exec(m); err != nil {
				t.Fatal(err)
			}
		}
	}
	var n int
	if err := s.SQL().QueryRow(`SELECT COUNT(DISTINCT uid) FROM projects`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("%d ids for 3 projects (%v)", n, err)
	}
	s.Close()
}
