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
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/shiptiffin/tiffin/internal/platform"
)

// Name is the database's name.
const Name = "tiffin_platform"

// ErrNotReady: Postgres is not up yet, or data is still moving in. Try again.
var ErrNotReady = errors.New("the platform database is starting; try again in a moment")

//go:embed sql/*.sql
var files embed.FS

// Projects is what the database needs from the platform state.
type Projects interface {
	ProjectUID(ctx context.Context, project string) (string, error)
	GoneProjects(ctx context.Context) ([]string, error)
	ForgetGone(ctx context.Context, uid string) error
}

// DB is the database. Its methods answer ErrNotReady until it is connected.
type DB struct {
	projects Projects
	log      *slog.Logger

	mu     sync.RWMutex
	pool   *pgxpool.Pool
	status string
	broken bool
	known  map[string]bool // uids with a row in core.projects
	ready  chan struct{}   // closed once connected
}

// New makes a DB that is not connected yet.
func New(ps Projects, log *slog.Logger) *DB {
	return &DB{projects: ps, log: log, status: "starting", known: map[string]bool{}, ready: make(chan struct{})}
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
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return err
	}
	d.mu.Lock()
	d.pool, d.status, d.broken = pool, "running", false
	d.mu.Unlock()
	close(d.ready)
	return nil
}

// Close drops the connections.
func (d *DB) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pool != nil {
		d.pool.Close()
		d.pool = nil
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

// In runs fn in a transaction that sees and writes one project's rows only.
func (d *DB) In(ctx context.Context, project string, fn func(Tx) error) error {
	d.mu.RLock()
	pool := d.pool
	d.mu.RUnlock()
	if pool == nil {
		return ErrNotReady
	}
	uid, err := d.projects.ProjectUID(ctx, project)
	if err != nil {
		return err
	}
	for try := 0; ; try++ {
		err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('tiffin.project', $1, true)`, uid); err != nil {
				return err
			}
			d.mu.RLock()
			known := d.known[uid]
			d.mu.RUnlock()
			if !known {
				if _, err := tx.Exec(ctx, `INSERT INTO core.projects (id, name) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING`, uid, project); err != nil {
					return err
				}
			}
			return fn(Tx{tx, uid})
		})
		d.mu.Lock()
		var pe *pgconn.PgError
		again := try == 0 && d.known[uid] && errors.As(err, &pe) && pe.Code == "23503"
		if again {
			delete(d.known, uid) // Postgres was restored to before the project had data here
		} else if err == nil {
			d.known[uid] = true
		}
		d.mu.Unlock()
		if !again {
			return err
		}
	}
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
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('tiffin.every', 'on', true)`); err != nil {
			return err
		}
		return fn(Tx{Tx: tx})
	})
}

// Sweep deletes what deleted projects left. Each stays listed until its data
// is gone, so an outage only delays it.
func (d *DB) Sweep(ctx context.Context) error {
	gone, err := d.projects.GoneProjects(ctx)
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
		if err := d.projects.ForgetGone(ctx, uid); err != nil {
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
	go m.db.run(ctx, func() (string, error) {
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
		if err := d.Sweep(ctx); err != nil && ctx.Err() == nil {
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
func (m *Module) Checks(context.Context, *platform.Platform) []platform.Check {
	if m.db == nil {
		return nil
	}
	m.db.mu.RLock()
	defer m.db.mu.RUnlock()
	return []platform.Check{{Name: "platform database", OK: !m.db.broken, Detail: m.db.status}}
}
