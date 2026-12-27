package desk

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/mod/platdb/pgtest"
	"github.com/shiptiffin/tiffin/internal/state"
)

// The file v0.42 kept: two projects, one of them deleted since.
var oldFile = []string{
	`CREATE TABLE chats (id TEXT PRIMARY KEY, project TEXT NOT NULL, app TEXT NOT NULL, host TEXT NOT NULL, page TEXT NOT NULL,
		started INTEGER NOT NULL, last INTEGER NOT NULL, email TEXT NOT NULL DEFAULT '', test INTEGER NOT NULL DEFAULT 0, waiting INTEGER NOT NULL DEFAULT 0, visit TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE messages (id INTEGER PRIMARY KEY, chat TEXT NOT NULL, project TEXT NOT NULL, at INTEGER NOT NULL, page TEXT NOT NULL,
		question TEXT NOT NULL, reply TEXT NOT NULL, answered INTEGER NOT NULL, kind TEXT NOT NULL, topic TEXT NOT NULL, test INTEGER NOT NULL DEFAULT 0)`,
	`CREATE TABLE replies (id INTEGER PRIMARY KEY, chat TEXT NOT NULL, project TEXT NOT NULL, at INTEGER NOT NULL, author TEXT NOT NULL,
		recipient TEXT NOT NULL, subject TEXT NOT NULL, body TEXT NOT NULL, message TEXT NOT NULL)`,
	`CREATE TABLE knowledge (project TEXT PRIMARY KEY, at INTEGER NOT NULL, title TEXT NOT NULL, pages TEXT NOT NULL, body TEXT NOT NULL)`,
	`CREATE TABLE spend (day TEXT NOT NULL, project TEXT NOT NULL, calls INTEGER NOT NULL, micros REAL NOT NULL, PRIMARY KEY (day, project))`,
	`INSERT INTO chats VALUES ('a', 'crisp', 'web', 'crisphours.test', '/pricing', 1766448000123, 1766448060456, 'jane@example.com', 0, 1, '1f'),
		('t', 'crisp', 'web', 'crisphours.test', '/', 1766448000000, 1766448000000, '', 1, 0, ''),
		('g', 'gone', 'web', 'gone.test', '/', 1766448000000, 1766448000000, '', 0, 0, '')`,
	`INSERT INTO messages (id, chat, project, at, page, question, reply, answered, kind, topic) VALUES
		(7, 'a', 'crisp', 1766448000123, '/pricing', 'How' || char(0) || ' much?', '$5', 1, 'question', 'Price'),
		(9, 'a', 'crisp', 1766448060456, '/pricing', 'Refunds?', 'No idea', 0, 'question', 'Refunds'),
		(10, 'g', 'gone', 1766448060456, '/', 'Hi', 'Hi', 1, 'other', 'Hi')`,
	`INSERT INTO replies VALUES (1, 'a', 'crisp', 1766448060400, 'owner', 'jane@example.com', 'Re: Price', 'Five.', 'msg_1')`,
	`INSERT INTO knowledge VALUES ('crisp', 1766448000000, 'Crisp Hours', '["/","/pricing"]', 'Teams pay $5.')`,
	`INSERT INTO spend VALUES ('2025-12-23', 'crisp', 3, 6000.5)`,
}

func TestMoveIn(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := state.Open(filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	path := filepath.Join(root, "desk", "desk.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	exec := func(db *sql.DB, qs ...string) {
		t.Helper()
		for _, q := range qs {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
	}
	exec(old, oldFile...)
	exec(st.SQL(), `INSERT INTO projects(name, version) VALUES ('crisp', 1), ('gone', 2)`, `INSERT INTO resources(project, address, spec) VALUES ('crisp', 'project', '{}')`)

	dsn := pgtest.DSN(t)
	open := func() *store {
		t.Helper()
		d := platdb.New(st, slog.New(slog.DiscardHandler))
		d.Root = root
		if err := d.Open(ctx, dsn); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return &store{d}
	}
	s := open()
	c, err := s.chat(ctx, "crisp", "a")
	if err != nil || c == nil {
		t.Fatal(c, err)
	}
	if !c.StartedAt.Equal(time.UnixMilli(1766448000123)) || !c.LastAt.Equal(time.UnixMilli(1766448060456)) || c.Email != "jane@example.com" || !c.Waiting || c.Test || c.Visit != "1f" ||
		len(c.Messages) != 2 || c.Messages[0].Question != "How much?" || c.Messages[1].Answered || len(c.Replies) != 1 || c.Replies[0].Text != "Five." {
		t.Fatalf("%+v", c)
	}
	if k, err := s.knowledge(ctx, "crisp"); err != nil || k.Title != "Crisp Hours" || len(k.Pages) != 2 || k.body != "Teams pay $5." {
		t.Fatalf("knowledge %+v %v", k, err)
	}
	if u, err := s.spent(ctx, "", "2025-12-23"); err != nil || u.Calls != 3 || u.Dollars != 0.0060005 {
		t.Fatalf("spent %+v %v", u, err)
	}
	if g, err := s.chat(ctx, "", "g"); g != nil || err != nil {
		t.Fatalf("a deleted project's conversation came along: %+v %v", g, err)
	}

	// A start with everything moved leaves it alone, and new rows stay.
	if err := s.add(ctx, c, Message{At: time.Now(), Page: "/", Question: "New", Kind: "other"}); err != nil {
		t.Fatal(err)
	}
	s = open()
	if c, _ = s.chat(ctx, "crisp", "a"); len(c.Messages) != 3 || c.Messages[2].Question != "New" {
		t.Fatalf("after a restart: %+v", c.Messages)
	}

	// The update is undone: the state goes back to before it, the old version
	// writes to its file again, and the next update brings that.
	exec(st.SQL(), `DELETE FROM kv WHERE ns = 'platdb'`, `UPDATE projects SET uid = '00000000-0000-4000-8000-000000000001' WHERE name = 'crisp'`)
	exec(old, `INSERT INTO messages (chat, project, at, page, question, reply, answered, kind, topic) VALUES ('a', 'crisp', 1766448090000, '/', 'While undone', '', 0, 'other', '')`)
	s = open()
	if c, err = s.chat(ctx, "crisp", "a"); err != nil || c == nil || len(c.Messages) != 3 || c.Messages[2].Question != "While undone" {
		t.Fatalf("after an undone update: %+v %v", c, err)
	}
	var projects int
	if err := s.db.Every(ctx, func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM core.projects`).Scan(&projects)
	}); err != nil || projects != 1 {
		t.Fatalf("%d projects, want crisp once (%v)", projects, err)
	}
}

// What a visitor sends must not break the store, and one project's
// conversation can't be reached from another.
func TestStore(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	s := f.m.store
	if _, err := f.p.DB.SQL().Exec(`INSERT INTO projects(name, version) VALUES ('other', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.DB.SQL().Exec(`INSERT INTO resources(project, address, spec) VALUES ('other', 'project', '{}')`); err != nil {
		t.Fatal(err)
	}
	c := &Chat{ID: "x1", Project: "crisp", App: "web", Host: "h", Page: "/"}
	if err := s.add(ctx, c, Message{At: time.Now(), Page: "/", Question: "a\x00b\xff 100% _sure_", Kind: "question", Topic: "Odd"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.chat(ctx, "crisp", "x1")
	if err != nil || got.Messages[0].Question != "ab\uFFFD 100% _sure_" {
		t.Fatalf("%+v %v", got, err)
	}
	if o, err := s.chat(ctx, "other", "x1"); o != nil || err != nil {
		t.Fatalf("read from another project: %+v %v", o, err)
	}
	if err := s.setEmail(ctx, &Chat{ID: "x1", Project: "other"}, "eve@example.com"); err == nil {
		t.Fatal("changed from another project")
	}
	for q, want := range map[string]int{"100%": 1, "_SURE_": 1, "100_": 0, "%": 1, "\\": 0} {
		if cs, err := s.chats(ctx, chatFilter{project: "crisp", words: []string{q}, limit: 5}); err != nil || len(cs) != want {
			t.Errorf("search %q: %d, want %d (%v)", q, len(cs), want, err)
		}
	}
}
