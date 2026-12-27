package hooks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"
)

// The inbox: every event a source took, as it came (raw body, the headers
// that matter), with where it was routed and how its delivery went. It is
// the source of truth for replay. Events are kept 30 days.

// Statuses of an event.
const (
	StatusPending   = "pending"   // taken, not routed yet (or routing is tried again)
	StatusUnrouted  = "unrouted"  // no project claims it; kept, listed, replayable
	StatusRouted    = "routed"    // routed to a project whose hook has no path: only the box reads it
	StatusQueued    = "queued"    // handed to the queue; on its way to the app
	StatusDelivered = "delivered" // the app answered 2xx
	StatusFailed    = "failed"    // the delivery was given up (dead-lettered), or routing kept failing
)

// Statuses lists them, for docs and filters.
var Statuses = []string{StatusPending, StatusUnrouted, StatusRouted, StatusQueued, StatusDelivered, StatusFailed}

const (
	keepEvents   = 30 * 24 * time.Hour
	keepRoutes   = 90 * 24 * time.Hour
	maxRouteTrys = 10
)

var schema = []string{
	`CREATE TABLE IF NOT EXISTS events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		source TEXT NOT NULL, event_id TEXT NOT NULL, provider TEXT NOT NULL, type TEXT NOT NULL DEFAULT '',
		received_at INTEGER NOT NULL, origin TEXT NOT NULL DEFAULT 'push',
		headers TEXT NOT NULL DEFAULT '{}', body BLOB NOT NULL,
		route_key TEXT NOT NULL DEFAULT '', route_via TEXT NOT NULL DEFAULT '',
		project TEXT NOT NULL DEFAULT '', hook TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL, job TEXT NOT NULL DEFAULT '', attempts INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '',
		route_tries INTEGER NOT NULL DEFAULT 0, next_try INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL,
		UNIQUE(source, event_id))`,
	`CREATE INDEX IF NOT EXISTS events_status ON events(status, next_try)`,
	`CREATE INDEX IF NOT EXISTS events_source ON events(source, id)`,
	`CREATE INDEX IF NOT EXISTS events_received ON events(received_at)`,
	// What a Stripe object (pi_, sub_, in_, prod_...) was found to be tagged
	// with, so a charge or an invoice does not cost the same lookups again.
	`CREATE TABLE IF NOT EXISTS stripe_keys (
		source TEXT NOT NULL, object TEXT NOT NULL, key TEXT NOT NULL, via TEXT NOT NULL, at INTEGER NOT NULL,
		PRIMARY KEY(source, object)) WITHOUT ROWID`,
	// How far each of the box's consumers is with an event (consumers.go).
	`CREATE TABLE IF NOT EXISTS taken (
		event INTEGER NOT NULL, consumer TEXT NOT NULL, project TEXT NOT NULL, received_at INTEGER NOT NULL,
		state TEXT NOT NULL, tries INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', next_try INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(event, consumer)) WITHOUT ROWID`,
	`CREATE INDEX IF NOT EXISTS taken_due ON taken(state, next_try)`,
	`CREATE INDEX IF NOT EXISTS taken_project ON taken(consumer, project)`,
}

type store struct {
	db *sql.DB
	mu sync.Mutex // one writer at a time
}

func openStore(path string) (*store, error) {
	dsn := "file::memory:"
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return nil, err
		}
		dsn = "file:" + (&url.URL{Path: path}).EscapedPath()
	}
	dsn += "?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(normal)&_pragma=journal_mode(wal)"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	if path == ":memory:" {
		db.SetMaxOpenConns(1)
	}
	for _, q := range schema {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &store{db: db}, nil
}

func (s *store) close() error { return s.db.Close() }

// record is one stored event.
type record struct {
	ID         int64
	Source     string
	EventID    string
	Provider   string
	Type       string
	ReceivedAt time.Time
	Origin     string
	Headers    map[string]string
	Body       json.RawMessage
	RouteKey   string
	RouteVia   string
	Project    string
	Hook       string
	Status     string
	Job        string
	Attempts   int
	Error      string
	RouteTries int
	UpdatedAt  time.Time
}

// PublicID is the id the API shows: hook_<n>.
func PublicID(id int64) string { return "hook_" + strconv.FormatInt(id, 10) }

// parseID reads hook_<n> (or a bare n).
func parseID(s string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "hook_"), 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%q is not an event id (hook_<n>)", s)
	}
	return n, nil
}

const cols = `id, source, event_id, provider, type, received_at, origin, headers, body, route_key, route_via, project, hook,
	status, job, attempts, error, route_tries, updated_at`

func scan(sc interface{ Scan(...any) error }) (*record, error) {
	var r record
	var recv, upd int64
	var headers string
	var body []byte
	if err := sc.Scan(&r.ID, &r.Source, &r.EventID, &r.Provider, &r.Type, &recv, &r.Origin, &headers, &body, &r.RouteKey, &r.RouteVia,
		&r.Project, &r.Hook, &r.Status, &r.Job, &r.Attempts, &r.Error, &r.RouteTries, &upd); err != nil {
		return nil, err
	}
	r.ReceivedAt, r.UpdatedAt = time.UnixMilli(recv).UTC(), time.UnixMilli(upd).UTC()
	_ = json.Unmarshal([]byte(headers), &r.Headers)
	r.Body = body
	return &r, nil
}

// insert stores an event once per (source, event id). fresh is false when
// the source already had it (the sender retried): id is the stored one.
func (s *store) insert(ctx context.Context, r *record) (id int64, fresh bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, _ := json.Marshal(r.Headers)
	now := time.Now().UnixMilli()
	res, err := s.db.ExecContext(ctx, `INSERT INTO events (source, event_id, provider, type, received_at, origin, headers, body, status, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(source, event_id) DO NOTHING`,
		r.Source, r.EventID, r.Provider, r.Type, r.ReceivedAt.UnixMilli(), r.Origin, string(h), []byte(r.Body), StatusPending, now)
	if err != nil {
		return 0, false, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		id, err := res.LastInsertId()
		return id, true, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT id FROM events WHERE source = ? AND event_id = ?`, r.Source, r.EventID).Scan(&id)
	return id, false, err
}

var errNoEvent = errors.New("no such event")

func (s *store) get(ctx context.Context, id int64) (*record, error) {
	r, err := scan(s.db.QueryRowContext(ctx, `SELECT `+cols+` FROM events WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoEvent
	}
	return r, err
}

// list gives a source's events newest first (source "" for all), with a
// status if one is given, before an id (0: from the newest).
func (s *store) list(ctx context.Context, source, status, project string, before int64, limit int) ([]*record, error) {
	q := `SELECT ` + cols + ` FROM events WHERE 1=1`
	var args []any
	if source != "" {
		q += ` AND source = ?`
		args = append(args, source)
	}
	if status != "" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	if project != "" {
		q += ` AND project = ?`
		args = append(args, project)
	}
	if before > 0 {
		q += ` AND id < ?`
		args = append(args, before)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	return s.query(ctx, q, args...)
}

func (s *store) query(ctx context.Context, q string, args ...any) ([]*record, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*record
	for rows.Next() {
		r, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// due are pending events whose next try has come, oldest first.
func (s *store) due(ctx context.Context, now time.Time, limit int) ([]*record, error) {
	return s.query(ctx, `SELECT `+cols+` FROM events WHERE status = ? AND next_try <= ? ORDER BY id LIMIT ?`, StatusPending, now.UnixMilli(), limit)
}

// inFlight are events whose delivery may still change: queued ones, and
// failed ones of the last week a dead-letter replay may have revived.
func (s *store) inFlight(ctx context.Context, now time.Time, limit int) ([]*record, error) {
	return s.query(ctx, `SELECT `+cols+` FROM events WHERE (status = ? OR (status = ? AND job != '' AND updated_at > ?)) ORDER BY id LIMIT ?`,
		StatusQueued, StatusFailed, now.Add(-7*24*time.Hour).UnixMilli(), limit)
}

// routed records where an event goes (or that it goes nowhere) and its
// next status; job and error describe the delivery.
func (s *store) routed(ctx context.Context, r *record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE events SET route_key = ?, route_via = ?, project = ?, hook = ?, status = ?, job = ?, attempts = ?, error = ?,
		route_tries = ?, next_try = 0, updated_at = ? WHERE id = ?`,
		r.RouteKey, r.RouteVia, r.Project, r.Hook, r.Status, r.Job, r.Attempts, r.Error, r.RouteTries, time.Now().UnixMilli(), r.ID)
	return err
}

// retryLater keeps an event pending, tried again at next.
func (s *store) retryLater(ctx context.Context, id int64, tries int, errText string, next time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE events SET status = ?, route_tries = ?, error = ?, next_try = ?, updated_at = ? WHERE id = ?`,
		StatusPending, tries, errText, next.UnixMilli(), time.Now().UnixMilli(), id)
	return err
}

// delivery records a delivery's state as the queue reports it.
func (s *store) delivery(ctx context.Context, id int64, status string, attempts int, errText string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `UPDATE events SET status = ?, attempts = ?, error = ?, updated_at = ? WHERE id = ? AND (status != ? OR attempts != ? OR error != ?)`,
		status, attempts, errText, time.Now().UnixMilli(), id, status, attempts, errText)
	return err
}

// sourceStats are one source's counts by status and its newest event.
type sourceStats struct {
	Counts map[string]int64
	Last   time.Time
}

func (s *store) stats(ctx context.Context) (map[string]*sourceStats, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT source, status, COUNT(*), MAX(received_at) FROM events GROUP BY source, status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*sourceStats{}
	for rows.Next() {
		var src, st string
		var n, last int64
		if err := rows.Scan(&src, &st, &n, &last); err != nil {
			return nil, err
		}
		ss := out[src]
		if ss == nil {
			ss = &sourceStats{Counts: map[string]int64{}}
			out[src] = ss
		}
		ss.Counts[st] = n
		if t := time.UnixMilli(last).UTC(); t.After(ss.Last) {
			ss.Last = t
		}
	}
	return out, rows.Err()
}

// purge deletes events past keepEvents and cached Stripe tags past keepRoutes.
func (s *store) purge(ctx context.Context, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE received_at < ?`, now.Add(-keepEvents).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM taken WHERE received_at < ?`, now.Add(-keepEvents).UnixMilli()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM stripe_keys WHERE at < ?`, now.Add(-keepRoutes).UnixMilli())
	return err
}

// forget deletes a source's events and cached tags (the source was deleted).
func (s *store) forget(ctx context.Context, source string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM taken WHERE event IN (SELECT id FROM events WHERE source = ?)`, source); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE source = ?`, source); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM stripe_keys WHERE source = ?`, source)
	return err
}

func (s *store) cachedKey(ctx context.Context, source, object string) (key, via string, ok bool) {
	err := s.db.QueryRowContext(ctx, `SELECT key, via FROM stripe_keys WHERE source = ? AND object = ?`, source, object).Scan(&key, &via)
	return key, via, err == nil
}

func (s *store) cacheKey(ctx context.Context, source, object, key, via string) {
	if object == "" || key == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.db.ExecContext(ctx, `INSERT INTO stripe_keys (source, object, key, via, at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(source, object) DO UPDATE SET key = excluded.key, via = excluded.via, at = excluded.at`,
		source, object, key, via, time.Now().UnixMilli())
}
