package search

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/mod/platdb/pgtest"
	"github.com/shiptiffin/tiffin/internal/state"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func histState(t *testing.T, root string) *state.DB {
	t.Helper()
	st, err := state.Open(filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, q := range []string{`INSERT INTO projects(name, version) VALUES ('shop', 1), ('other', 1)`,
		`INSERT INTO resources(project, address, spec) VALUES ('shop', 'project', '{}'), ('other', 'project', '{}')`} {
		if _, err := st.SQL().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func TestHistory(t *testing.T) {
	ctx := context.Background()
	s := &histStore{pgtest.Open(t, histState(t, t.TempDir()))}
	put := func(project, host string, from, to string, days, queries []gscRow) {
		t.Helper()
		if err := s.putGSC(ctx, project, host, from, to, days, queries, nil); err != nil {
			t.Fatal(err)
		}
	}
	put("shop", "a.com", "2026-10-01", "2026-10-03",
		[]gscRow{{Day: "2026-10-01", Clicks: 2, Impression: 10, Pos: 50}, {Day: "2026-10-03", Clicks: 1, Impression: 5, Pos: 5}, {Day: "2026-10-09", Clicks: 9}},
		[]gscRow{{Day: "2026-10-01", Key: "x\x00y", Clicks: 1, Impression: 4, Pos: 4}, {Day: "2026-10-01", Key: "xy", Clicks: 2, Impression: 4, Pos: 4}, {Day: "2026-10-01", Key: "B", Clicks: 2, Impression: 4, Pos: 4}})
	put("shop", "b.com", "2026-10-01", "2026-10-03", []gscRow{{Day: "2026-10-01", Clicks: 1, Impression: 10, Pos: 10}}, nil)
	both := []string{"a.com", "b.com"}
	if d, err := s.gscDays(ctx, "shop", both, "2026-10-01", "2026-10-31"); err != nil || len(d) != 2 || d[0] != (SearchDay{Date: "2026-10-01", Clicks: 3, Impressions: 20, Position: 3}) || d[1].Date != "2026-10-03" {
		t.Fatalf("days %+v %v", d, err)
	}
	if q, err := s.gscTop(ctx, "shop", both, "queries", "query", "2026-10-01", "2026-10-31", 9); err != nil || len(q) != 2 || q[0].Key != "B" || q[1].Key != "xy" || q[1].Clicks != 2 {
		t.Fatalf("queries %+v %v", q, err)
	}
	// Reading the days again replaces them.
	put("shop", "a.com", "2026-10-02", "2026-10-03", nil, nil)
	if a, b, err := s.gscSpan(ctx, "shop", []string{"a.com"}); err != nil || a != "2026-10-01" || b != "2026-10-01" {
		t.Fatalf("span %s..%s %v", a, b, err)
	}
	if a, b, err := s.gscSpan(ctx, "shop", []string{"never.com"}); err != nil || a != "" || b != "" {
		t.Fatalf("span of nothing %q..%q %v", a, b, err)
	}
	// Another project can't read it, until the address moves to it.
	if d, err := s.gscDays(ctx, "other", both, "2026-10-01", "2026-10-31"); err != nil || len(d) != 0 {
		t.Fatalf("read from another project: %+v %v", d, err)
	}
	put("other", "a.com", "2026-10-05", "2026-10-05", []gscRow{{Day: "2026-10-05", Clicks: 1, Impression: 1, Pos: 1}}, nil)
	if d, err := s.gscDays(ctx, "other", both, "2026-10-01", "2026-10-31"); err != nil || len(d) != 2 {
		t.Fatalf("after moving: %+v %v", d, err)
	}
	if d, _ := s.gscDays(ctx, "shop", both, "2026-10-01", "2026-10-31"); len(d) != 1 || d[0].Clicks != 1 {
		t.Fatalf("left with the old project: %+v", d)
	}
	if err := s.forgetGoogle(ctx); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.gscDays(ctx, "other", both, "2026-10-01", "2026-10-31"); len(d) != 0 {
		t.Fatalf("after disconnecting: %+v", d)
	}
}

func TestMoveIn(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st := histState(t, root)
	for host, project := range map[string]string{"a.com": "shop", "gone.com": "deleted"} {
		if err := st.KVPut(ctx, kvNS, "host/"+host, []byte(`{"host":"`+host+`","project":"`+project+`"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "search"), 0o700); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite3", "file:"+filepath.Join(root, "search", "search.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE gsc_day (host TEXT NOT NULL, day TEXT NOT NULL, clicks INTEGER NOT NULL, impressions INTEGER NOT NULL, pos REAL NOT NULL, PRIMARY KEY(host, day)) WITHOUT ROWID`,
		`CREATE TABLE gsc_query (host TEXT NOT NULL, day TEXT NOT NULL, query TEXT NOT NULL, clicks INTEGER NOT NULL, impressions INTEGER NOT NULL, pos REAL NOT NULL, PRIMARY KEY(host, day, query)) WITHOUT ROWID`,
		`CREATE TABLE gsc_page (host TEXT NOT NULL, day TEXT NOT NULL, page TEXT NOT NULL, clicks INTEGER NOT NULL, impressions INTEGER NOT NULL, pos REAL NOT NULL, PRIMARY KEY(host, day, page)) WITHOUT ROWID`,
		`CREATE TABLE crawl_day (host TEXT NOT NULL, day TEXT NOT NULL, bot TEXT NOT NULL, hits INTEGER NOT NULL, errors INTEGER NOT NULL, PRIMARY KEY(host, day, bot)) WITHOUT ROWID`,
		`INSERT INTO gsc_day VALUES ('a.com', '2026-10-01', 3, 30, 45.5), ('gone.com', '2026-10-01', 1, 1, 1)`,
		`INSERT INTO gsc_query VALUES ('a.com', '2026-10-01', 'tax sale list', 3, 30, 45.5)`,
		`INSERT INTO gsc_page VALUES ('a.com', '2026-10-01', 'https://a.com/', 3, 30, 45.5)`,
		`INSERT INTO crawl_day VALUES ('a.com', '2026-10-01', 'Googlebot', 5, 1), ('a.com', '2026-10-01', '~fake', 2, 0)`} {
		if _, err := old.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	d := platdb.New(st, slog.New(slog.DiscardHandler))
	d.Root = root
	if err := d.Open(ctx, pgtest.DSN(t)); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, hosts := &histStore{d}, []string{"a.com", "gone.com"}
	if q, err := s.gscTop(ctx, "shop", hosts, "queries", "query", "2026-10-01", "2026-10-01", 5); err != nil || len(q) != 1 || q[0].Key != "tax sale list" || q[0].Position != 1.5 {
		t.Fatalf("queries %+v %v", q, err)
	}
	if p, err := s.gscTop(ctx, "shop", hosts, "pages", "page", "2026-10-01", "2026-10-01", 5); err != nil || len(p) != 1 {
		t.Fatalf("pages %+v %v", p, err)
	}
	if bots, fakes, err := s.crawlTotals(ctx, "shop", hosts, "2026-10-01", "2026-10-01"); err != nil || bots["Googlebot"] != [2]int{5, 1} || fakes != 2 {
		t.Fatalf("crawls %v %d %v", bots, fakes, err)
	}
	b, _, _ := st.KVGet(ctx, "platdb", "moved/search")
	if want := `{"no project: gone.com":1,"search.crawls":2,"search.days":1,"search.days, left behind":1,"search.pages":1,"search.queries":1,"search.sites":1}`; string(b) != want {
		t.Fatalf("moved %s, want %s", b, want)
	}
}
