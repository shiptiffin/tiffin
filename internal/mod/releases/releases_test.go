package releases

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/platdb/pgtest"
	"github.com/shiptiffin/tiffin/internal/state"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func TestReleases(t *testing.T) {
	ctx := context.Background()
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, q := range []string{`INSERT INTO projects(name, version) VALUES ('shop', 1), ('gone', 1)`, `INSERT INTO resources(project, address, spec) VALUES ('shop', 'project', '{}')`} {
		if _, err := st.SQL().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Date(2026, 12, 23, 10, 0, 0, 123456789, time.UTC)
	notes := []Release{
		{Project: "shop", App: "web", Deploy: "dep_1", Version: 1, Kind: Deploy, LiveAt: t0},
		{Project: "shop", App: "web", Deploy: "dep_2", Version: 2, Kind: Deploy, LiveAt: t0.Add(time.Hour), Message: "New headline"},
		{Project: "shop", App: "web", Deploy: "dep_1", Version: 1, Kind: Rollback, LiveAt: t0.Add(2 * time.Hour)},
		{Project: "gone", App: "web", Deploy: "dep_9", Version: 1, Kind: Deploy, LiveAt: t0},
	}
	db := pgtest.Open(t, st)
	for range 2 { // noted and written twice: the same three
		for _, r := range notes {
			if err := Note(ctx, st, r); err != nil {
				t.Fatal(err)
			}
		}
		if err := flush(ctx, st, db); err != nil {
			t.Fatal(err)
		}
	}
	if left, _ := st.KVList(ctx, ns); len(left) != 0 {
		t.Fatalf("notes left: %v", left)
	}
	rs, err := list(ctx, db, "shop", "web", 10)
	if err != nil || len(rs) != 3 {
		t.Fatalf("%+v %v", rs, err)
	}
	if r := rs[0]; r.Deploy != "dep_1" || r.Kind != Rollback || r.Until != nil {
		t.Fatalf("live now: %+v", r)
	}
	if r := rs[1]; r.Message != "New headline" || r.Until == nil || !r.Until.Equal(rs[0].LiveAt) {
		t.Fatalf("before it: %+v", r)
	}
	if one, _ := list(ctx, db, "shop", "web", 2); len(one) != 2 || one[1].Until == nil {
		t.Fatalf("a short list: %+v", one)
	}
}
