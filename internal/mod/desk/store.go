package desk

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

var schema = []string{
	`CREATE TABLE IF NOT EXISTS knowledge (project TEXT PRIMARY KEY, at INTEGER NOT NULL, title TEXT NOT NULL, pages TEXT NOT NULL, body TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS chats (
		id TEXT PRIMARY KEY, project TEXT NOT NULL, app TEXT NOT NULL, host TEXT NOT NULL, page TEXT NOT NULL,
		started INTEGER NOT NULL, last INTEGER NOT NULL, email TEXT NOT NULL DEFAULT '', test INTEGER NOT NULL DEFAULT 0)`,
	`CREATE INDEX IF NOT EXISTS chats_project ON chats(project, last DESC)`,
	`CREATE TABLE IF NOT EXISTS messages (
		id INTEGER PRIMARY KEY AUTOINCREMENT, chat TEXT NOT NULL, project TEXT NOT NULL, at INTEGER NOT NULL,
		page TEXT NOT NULL, question TEXT NOT NULL, reply TEXT NOT NULL,
		answered INTEGER NOT NULL, kind TEXT NOT NULL, topic TEXT NOT NULL, test INTEGER NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS messages_chat ON messages(chat, id)`,
	`CREATE INDEX IF NOT EXISTS messages_project ON messages(project, at)`,
	`CREATE TABLE IF NOT EXISTS spend (day TEXT NOT NULL, project TEXT NOT NULL, calls INTEGER NOT NULL, micros REAL NOT NULL, PRIMARY KEY(day, project))`,
}

type store struct{ db *sql.DB }

func openStore(path string) (*store, error) {
	dsn := "file::memory:"
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return nil, err
		}
		dsn = "file:" + (&url.URL{Path: path}).EscapedPath()
	}
	db, err := sql.Open("sqlite3", dsn+"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(normal)&_pragma=journal_mode(wal)")
	if err != nil {
		return nil, err
	}
	if path == ":memory:" {
		db.SetMaxOpenConns(1)
	}
	for _, s := range schema {
		if _, err := db.Exec(s); err != nil {
			db.Close()
			return nil, err
		}
	}
	if path != ":memory:" {
		_ = os.Chmod(path, 0o600)
	}
	return &store{db}, nil
}

// Knowledge is what the assistant read on the site.
type Knowledge struct {
	At    time.Time `json:"at" doc:"When the site was last read"`
	Title string    `json:"title" doc:"The home page's title"`
	Pages []string  `json:"pages" doc:"Pages it read"`
	Chars int       `json:"chars" doc:"How much text it kept"`
	body  string
}

func (s *store) knowledge(ctx context.Context, project string) (Knowledge, error) {
	var k Knowledge
	var at int64
	var pages string
	err := s.db.QueryRowContext(ctx, `SELECT at, title, pages, body FROM knowledge WHERE project = ?`, project).Scan(&at, &k.Title, &pages, &k.body)
	if errors.Is(err, sql.ErrNoRows) {
		return Knowledge{Pages: []string{}}, nil
	}
	if err != nil {
		return k, err
	}
	k.At, k.Chars = time.UnixMilli(at).UTC(), len(k.body)
	return k, json.Unmarshal([]byte(pages), &k.Pages)
}

func (s *store) putKnowledge(ctx context.Context, project string, k Knowledge) error {
	pages, _ := json.Marshal(k.Pages)
	_, err := s.db.ExecContext(ctx, `INSERT INTO knowledge(project, at, title, pages, body) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(project) DO UPDATE SET at = excluded.at, title = excluded.title, pages = excluded.pages, body = excluded.body`,
		project, k.At.UnixMilli(), k.Title, string(pages), k.body)
	return err
}

func (s *store) touchKnowledge(ctx context.Context, project string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO knowledge(project, at, title, pages, body) VALUES (?, ?, '', '[]', '')
		ON CONFLICT(project) DO UPDATE SET at = excluded.at`, project, time.Now().UnixMilli())
	return err
}

// Chat is one visitor's conversation.
type Chat struct {
	ID        string    `json:"id"`
	Project   string    `json:"project"`
	App       string    `json:"app"`
	Host      string    `json:"host"`
	Page      string    `json:"page" doc:"Where it began"`
	StartedAt time.Time `json:"startedAt"`
	LastAt    time.Time `json:"lastAt"`
	Email     string    `json:"email,omitempty" doc:"Left by the visitor to get a reply"`
	Test      bool      `json:"test,omitempty" doc:"Asked by the owner with desk ask"`
	Messages  []Message `json:"messages"`
}

// Message is a question and its answer.
type Message struct {
	At       time.Time `json:"at"`
	Page     string    `json:"page" doc:"The page it was asked on"`
	Question string    `json:"question"`
	Reply    string    `json:"reply"`
	Answered bool      `json:"answered" doc:"false: the assistant didn't know"`
	Kind     string    `json:"kind" enum:"question,problem,request,feedback,other" doc:"problem: something doesn't work. request: something the product doesn't offer."`
	Topic    string    `json:"topic" doc:"What it is about, in a few words"`
}

func (s *store) chat(ctx context.Context, id string) (*Chat, error) {
	c := &Chat{ID: id, Messages: []Message{}}
	var start, last int64
	err := s.db.QueryRowContext(ctx, `SELECT project, app, host, page, started, last, email, test FROM chats WHERE id = ?`, id).
		Scan(&c.Project, &c.App, &c.Host, &c.Page, &start, &last, &c.Email, &c.Test)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.StartedAt, c.LastAt = time.UnixMilli(start).UTC(), time.UnixMilli(last).UTC()
	rows, err := s.db.QueryContext(ctx, `SELECT at, page, question, reply, answered, kind, topic FROM messages WHERE chat = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Message
		var at int64
		if err := rows.Scan(&at, &m.Page, &m.Question, &m.Reply, &m.Answered, &m.Kind, &m.Topic); err != nil {
			return nil, err
		}
		m.At = time.UnixMilli(at).UTC()
		c.Messages = append(c.Messages, m)
	}
	return c, rows.Err()
}

func (s *store) add(ctx context.Context, c *Chat, m Message) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO chats(id, project, app, host, page, started, last, test) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET last = excluded.last`,
		c.ID, c.Project, c.App, c.Host, c.Page, m.At.UnixMilli(), m.At.UnixMilli(), c.Test); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO messages(chat, project, at, page, question, reply, answered, kind, topic, test) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Project, m.At.UnixMilli(), m.Page, m.Question, m.Reply, m.Answered, m.Kind, m.Topic, c.Test); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) setEmail(ctx context.Context, id, email string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE chats SET email = ? WHERE id = ?`, email, id)
	return err
}

type chatFilter struct {
	project              string // empty: every project in projects
	since                time.Time
	unanswered, contacts bool
	kind                 string
	limit                int
}

func (s *store) chats(ctx context.Context, f chatFilter) ([]*Chat, error) {
	where, args := `last >= ? AND test = 0`, []any{f.since.UnixMilli()}
	if f.project != "" {
		where, args = where+` AND project = ?`, append(args, f.project)
	}
	if f.contacts {
		where += ` AND email != ''`
	}
	if f.unanswered {
		where += ` AND EXISTS (SELECT 1 FROM messages m WHERE m.chat = chats.id AND m.answered = 0)`
	}
	if f.kind != "" {
		where, args = where+` AND EXISTS (SELECT 1 FROM messages m WHERE m.chat = chats.id AND m.kind = ?)`, append(args, f.kind)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM chats WHERE `+where+` ORDER BY last DESC LIMIT ?`, append(args, f.limit)...)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []*Chat{}
	for _, id := range ids {
		c, err := s.chat(ctx, id)
		if err != nil {
			return nil, err
		}
		if c != nil {
			out = append(out, c)
		}
	}
	return out, nil
}

// Topic is something visitors keep asking about.
type Topic struct {
	Project    string `json:"project"`
	Topic      string `json:"topic"`
	Kind       string `json:"kind" enum:"question,problem,request,feedback,other"`
	Messages   int    `json:"messages"`
	Unanswered int    `json:"unanswered"`
	Example    string `json:"example" doc:"The latest one, in the visitor's words"`
}

func (s *store) topics(ctx context.Context, project string, since time.Time, limit int) ([]Topic, error) {
	where, args := `at >= ? AND test = 0`, []any{since.UnixMilli()}
	if project != "" {
		where, args = where+` AND project = ?`, append(args, project)
	}
	// A bare column beside MAX() comes from the row with the maximum.
	rows, err := s.db.QueryContext(ctx, `SELECT project, lower(topic) AS t, kind, COUNT(*), SUM(answered = 0), question, MAX(id)
		FROM messages WHERE `+where+` GROUP BY project, t, kind ORDER BY COUNT(*) DESC, MAX(id) DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Topic{}
	for rows.Next() {
		var t Topic
		var id int64
		if err := rows.Scan(&t.Project, &t.Topic, &t.Kind, &t.Messages, &t.Unanswered, &t.Example, &id); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

type usage struct {
	Calls   int
	Dollars float64
}

func today() string { return time.Now().UTC().Format(time.DateOnly) }

func (s *store) spent(ctx context.Context, project, day string) (usage, error) {
	var u usage
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(calls), 0), COALESCE(SUM(micros), 0) / 1e6 FROM spend WHERE day = ? AND (?2 = '' OR project = ?2)`, day, project).
		Scan(&u.Calls, &u.Dollars)
	return u, err
}

func (s *store) spend(ctx context.Context, project string, micros float64) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO spend(day, project, calls, micros) VALUES (?, ?, 1, ?)
		ON CONFLICT(day, project) DO UPDATE SET calls = calls + 1, micros = micros + excluded.micros`, today(), project, micros)
	return err
}

func (s *store) counts(ctx context.Context, project string, since time.Time) (chats, messages, unanswered, contacts int, err error) {
	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(email != ''), 0) FROM chats WHERE project = ? AND test = 0 AND last >= ?`, project, since.UnixMilli()).
		Scan(&chats, &contacts); err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(answered = 0), 0) FROM messages WHERE project = ? AND test = 0 AND at >= ?`, project, since.UnixMilli()).
		Scan(&messages, &unanswered)
	return
}

func (s *store) deleteChat(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE chat = ?`, id); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM chats WHERE id = ?`, id)
	return err
}

func (s *store) deleteProject(ctx context.Context, project string) error {
	for _, q := range []string{`DELETE FROM messages WHERE project = ?`, `DELETE FROM chats WHERE project = ?`, `DELETE FROM knowledge WHERE project = ?`} {
		if _, err := s.db.ExecContext(ctx, q, project); err != nil {
			return err
		}
	}
	return nil
}

func (s *store) purge(ctx context.Context, before time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM messages WHERE chat IN (SELECT id FROM chats WHERE last < ?)`, before.UnixMilli()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM chats WHERE last < ?`, before.UnixMilli())
	return err
}
