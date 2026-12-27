// Package platdb is the platform's own database, tiffin_platform: what
// Tiffin's features collect about the projects on the box (conversations,
// search history, visits, sales). One Postgres database per box, a schema per
// subject, and every row filed under the project it belongs to.
//
// An app's own data and sign-in stay in its project's database, jobs in
// tiffin_queue, and what the box needs while Postgres is down (settings,
// deploys, errors, the webhook inbox) in SQLite.
//
// Work goes through In (one project) or Every (the whole box). In tells
// Postgres which project the transaction is for, and row-level security then
// hides all others: a query that forgets its project finds nothing instead of
// someone else's rows.
package platdb

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
)

// Name is the database's name.
const Name = "tiffin_platform"

// ErrNotReady: Postgres is not up yet, or data is still moving in. Try again.
var ErrNotReady = platform.ErrDatabaseStarting

//go:embed sql/*.sql
var files embed.FS

// State is what the database needs from the platform state (state.DB).
type State interface {
	ListProjects(ctx context.Context) ([]string, error)
	ProjectUID(ctx context.Context, project string) (string, error)
	AdoptProjectUID(ctx context.Context, project, uid string) error
	RetireProject(ctx context.Context, project string) error
	GoneProjects(ctx context.Context) ([]string, error)
	ForgetGone(ctx context.Context, uid string) error
	KVGet(ctx context.Context, ns, key string) ([]byte, bool, error)
	KVPut(ctx context.Context, ns, key string, value []byte) error
	KVList(ctx context.Context, ns string) (map[string][]byte, error)
}

// DB is the database. Its methods answer ErrNotReady until it is connected.
type DB struct {
	// Root is where the data of before v0.43 is ("": nothing to move in), and
	// Moves what is moved in from there.
	Root  string
	Moves []Move
	state State
	log   *slog.Logger

	mu     sync.RWMutex
	pool   *pgxpool.Pool
	status string
	broken bool
	known  map[string]bool // uids with a row in core.projects
	ready  chan struct{}   // closed once connected
}

// New makes a DB that is not connected yet.
func New(st State, log *slog.Logger) *DB {
	return &DB{Moves: moves, state: st, log: log, status: "starting", known: map[string]bool{}, ready: make(chan struct{})}
}

// Open connects to dsn and brings the schemas up to date.
func (d *DB) Open(ctx context.Context, dsn string) error {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return err
	}
	cfg.MaxConns, cfg.MaxConnIdleTime = 8, 5*time.Minute
	cfg.ConnConfig.ConnectTimeout = 10 * time.Second
	for k, v := range map[string]string{"application_name": "tiffin", "timezone": "UTC", "search_path": "pg_catalog",
		"statement_timeout": "60000", "idle_in_transaction_session_timeout": "120000"} {
		cfg.ConnConfig.RuntimeParams[k] = v
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return err
	}
	err = migrate(ctx, pool)
	if err == nil {
		err = d.adopt(ctx, pool)
	}
	if err == nil {
		err = d.moveIn(ctx, pool)
	}
	if err != nil {
		pool.Close()
		return err
	}
	d.mu.Lock()
	d.pool, d.status, d.broken = pool, "running", false
	d.mu.Unlock()
	close(d.ready)
	return nil
}

// Close drops the connections, once the work that is under way has ended. It
// waits without the lock, which that work needs too.
func (d *DB) Close() {
	d.mu.Lock()
	pool := d.pool
	d.pool = nil
	d.mu.Unlock()
	if pool != nil {
		pool.Close()
	}
}

// Ready is closed once the database can be used.
func (d *DB) Ready() <-chan struct{} { return d.ready }

func (d *DB) setStatus(s string, broken bool) {
	d.mu.Lock()
	d.status, d.broken = s, broken
	d.mu.Unlock()
}

// migrate applies the numbered files in sql/ that this database lacks, all
// in one transaction. Callers at the same time wait for each other.
func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	names, err := fs.Glob(files, "sql/*.sql") // sorted
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = 0; SELECT pg_advisory_xact_lock(7357003)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS public.migrations (name text PRIMARY KEY, at timestamptz NOT NULL DEFAULT now())`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT name FROM public.migrations`)
		if err != nil {
			return err
		}
		done, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, n := range done {
			have[n] = true
		}
		for _, n := range names {
			short := strings.TrimSuffix(strings.TrimPrefix(n, "sql/"), ".sql")
			if have[short] {
				continue
			}
			b, err := files.ReadFile(n)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(b)); err != nil {
				return fmt.Errorf("platform database, %s: %w", short, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO public.migrations (name) VALUES ($1)`, short); err != nil {
				return err
			}
		}
		return nil
	})
}

// Tx is a transaction for one project, or for the whole box.
type Tx struct {
	pgx.Tx
	// Project is the project's id: every statement names it. Empty in Every.
	Project string
}

// For is In for a project, and Every for "".
func (d *DB) For(ctx context.Context, project string, fn func(Tx) error) error {
	if project == "" {
		return d.Every(ctx, fn)
	}
	return d.In(ctx, project, fn)
}

// In runs fn in a transaction that sees and writes one project's rows only.
func (d *DB) In(ctx context.Context, project string, fn func(Tx) error) error {
	uid, err := d.state.ProjectUID(ctx, project)
	if err != nil {
		return err
	}
	return d.each(ctx, [][2]string{{uid, project}}, func(tx Tx, _ string) error { return fn(tx) })
}

// Each runs fn for one project after another in a single transaction, so a
// batch about many projects is written whole or not at all. fn sees one
// project's rows at a time. Projects that were deleted are passed over.
func (d *DB) Each(ctx context.Context, projects []string, fn func(tx Tx, project string) error) error {
	var in [][2]string
	for _, p := range projects {
		uid, err := d.state.ProjectUID(ctx, p)
		if errors.Is(err, state.ErrNoProject) {
			continue
		}
		if err != nil {
			return err
		}
		in = append(in, [2]string{uid, p})
	}
	return d.each(ctx, in, fn)
}

func (d *DB) each(ctx context.Context, projects [][2]string, fn func(Tx, string) error) error {
	d.mu.RLock()
	pool := d.pool
	d.mu.RUnlock()
	if pool == nil {
		return ErrNotReady
	}
	for try := 0; ; try++ {
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			for _, p := range projects {
				if _, err := tx.Exec(ctx, `SELECT set_config('tiffin.project', $1, true)`, p[0]); err != nil {
					return err
				}
				d.mu.RLock()
				known := d.known[p[0]]
				d.mu.RUnlock()
				if !known {
					if _, err := tx.Exec(ctx, `INSERT INTO core.projects (id, name) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING`, p[0], p[1]); err != nil {
						return err
					}
				}
				if err := fn(Tx{tx, p[0]}, p[1]); err != nil {
					return err
				}
			}
			return nil
		})
		d.mu.Lock()
		var pe *pgconn.PgError
		again := false
		for _, p := range projects {
			if try == 0 && d.known[p[0]] && errors.As(err, &pe) && pe.Code == "23503" {
				delete(d.known, p[0]) // Postgres was restored to before the project had data here
				again = true
			} else if err == nil {
				d.known[p[0]] = true
			}
		}
		d.mu.Unlock()
		if !again {
			return away(err)
		}
	}
}

// away marks an error that only says Postgres can't be reached: callers and
// the API then ask to try again instead of reporting a fault.
func away(err error) error {
	var ce *pgconn.ConnectError
	var pe *pgconn.PgError
	var ne *net.OpError
	switch {
	case errors.As(err, &pe):
		if !strings.HasPrefix(pe.Code, "08") && !strings.HasPrefix(pe.Code, "57P") { // connection lost, shutting down, starting up
			return err
		}
	case errors.As(err, &ce), errors.As(err, &ne), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
	default:
		return err
	}
	return fmt.Errorf("%w: %w", ErrNotReady, err)
}

// Every runs fn in a transaction that sees every project's rows. Join
// core.projects for their names.
func (d *DB) Every(ctx context.Context, fn func(Tx) error) error {
	d.mu.RLock()
	pool := d.pool
	d.mu.RUnlock()
	if pool == nil {
		return ErrNotReady
	}
	return away(every(ctx, pool, fn))
}

func every(ctx context.Context, pool *pgxpool.Pool, fn func(Tx) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('tiffin.every', 'on', true)`); err != nil {
			return err
		}
		return fn(Tx{Tx: tx})
	})
}

// adopt gives projects the ids their data here is filed under, where the
// state has others: an update that was undone took the state's new ids with
// it, not this database's.
func (d *DB) adopt(ctx context.Context, pool *pgxpool.Pool) error {
	gone, err := d.state.GoneProjects(ctx)
	if err != nil {
		return err
	}
	have := map[string]string{} // name: id here
	ids := map[string]bool{}
	if err := every(ctx, pool, func(tx Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text, name FROM core.projects WHERE id::text <> ALL ($1) ORDER BY created_at`, append([]string{}, gone...)) // never NULL
		if err != nil {
			return err
		}
		var id, name string
		_, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error { have[name], ids[id] = id, true; return nil })
		return err
	}); err != nil {
		return err
	}
	projects, err := d.state.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, name := range projects {
		uid, err := d.state.ProjectUID(ctx, name)
		if err != nil {
			return err
		}
		if id := have[name]; id != "" && !ids[uid] {
			if err := d.state.AdoptProjectUID(ctx, name, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// Sweep deletes what deleted projects left. Each stays listed until its data
// is gone, so an outage only delays it.
func (d *DB) Sweep(ctx context.Context) error {
	gone, err := d.state.GoneProjects(ctx)
	if err != nil {
		return err
	}
	for _, uid := range gone {
		if err := d.Every(ctx, func(tx Tx) error {
			_, err := tx.Exec(ctx, `SET LOCAL statement_timeout = 0`)
			if err == nil {
				_, err = tx.Exec(ctx, `DELETE FROM core.projects WHERE id = $1`, uid)
			}
			return err
		}); err != nil {
			return err
		}
		d.mu.Lock()
		delete(d.known, uid)
		d.mu.Unlock()
		if err := d.state.ForgetGone(ctx, uid); err != nil {
			return err
		}
	}
	return nil
}

// Text makes s storable: Postgres text takes no zero bytes and only UTF-8,
// and visitors send both.
func Text(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "\uFFFD")
}

// MS is t as it is kept: to the millisecond, in UTC, so a time read back
// equals the one written and pages can continue from it.
func MS(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }

// ---- the module ----

func init() { platform.Register(&Module{}) }

// Module connects the database in the background and keeps it swept.
type Module struct{ db *DB }

func (*Module) Name() string { return "platdb" }
func (*Module) Order() int   { return 21 } // after postgres

// systemDatabases is the postgres module (it imports nothing of ours).
type systemDatabases interface {
	SystemDatabase(ctx context.Context, p *platform.Platform, name string) (string, error)
}

// Start connects in the background: Postgres may come up after us, and the
// box must start without it.
func (m *Module) Start(ctx context.Context, p *platform.Platform) error {
	m.db = New(p.DB, p.Log)
	if m.db.Root = p.DataRoot; m.db.Root == "" {
		m.db.Root = "/var/lib/tiffin"
	}
	go m.db.run(ctx, func() (string, error) {
		// A dev box without its own Postgres (the dashboard's browser tests) points it at one.
		if v := os.Getenv("TIFFIN_PLATFORM_DATABASE_URL"); v != "" {
			return v, nil
		}
		for _, x := range platform.Modules() {
			if s, ok := x.(systemDatabases); ok {
				return s.SystemDatabase(ctx, p, Name)
			}
		}
		return "", errors.New("this box has no Postgres")
	})
	return nil
}

func (d *DB) run(ctx context.Context, dsn func() (string, error)) {
	wait := time.Second
	for {
		s, err := dsn()
		if err == nil {
			err = d.Open(ctx, s)
		}
		if err == nil {
			break
		}
		d.setStatus("cannot open the platform database: "+err.Error(), true)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, 30*time.Second)
	}
	for {
		if err := d.Sweep(ctx); err != nil && ctx.Err() == nil { // tried again in a minute
			d.log.Error("platform database: deleted projects' data", "err", err)
		}
		select {
		case <-ctx.Done():
			d.Close()
			return
		case <-time.After(time.Minute):
		}
	}
}

// ProjectDeleted drops everything the platform collected about a project.
// Postgres may be down: the project then stays on the list for run's sweep.
func (m *Module) ProjectDeleted(ctx context.Context, p *platform.Platform, project string) error {
	if m.db == nil {
		return nil
	}
	if err := p.DB.RetireProject(ctx, project); err != nil {
		return err
	}
	if err := m.db.Sweep(ctx); err != nil && !errors.Is(err, ErrNotReady) {
		return err
	}
	return nil
}

// Of is the box's platform database (nil before the modules start).
func Of() *DB {
	for _, x := range platform.Modules() {
		if m, ok := x.(*Module); ok {
			return m.db
		}
	}
	return nil
}

// Checks reports whether the database is up.
func (m *Module) Checks(ctx context.Context, _ *platform.Platform) []platform.Check {
	if m.db == nil {
		return nil
	}
	m.db.mu.RLock()
	c, pool := platform.Check{Name: "platform database", OK: !m.db.broken, Detail: m.db.status}, m.db.pool
	m.db.mu.RUnlock()
	if pool != nil {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := pool.Ping(ctx); err != nil {
			c.OK, c.Detail = false, "not answering: "+err.Error()
		}
	}
	return []platform.Check{c}
}
