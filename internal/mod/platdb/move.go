package platdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/ncruces/go-sqlite3/driver"
)

// A Move brings a feature's rows over from the SQLite file it used before
// v0.43. It runs before the database is ready, so nothing reads or writes the
// tables meanwhile, and in one transaction, so it happens whole or not at all.
//
// It counts as done when both this database and the platform state say so. If
// one of them is put back to before the move (an update undone, Postgres
// restored), it runs again from the file, replacing what it brought before.
type Move struct {
	Name   string            // the schema
	File   string            // under the data root
	Attach map[string]string // more files, by the name their tables go by
	Tables []string          // what it fills, parents first; emptied first
	Copy   func(ctx context.Context, m *Mover) error
}

var moves []Move

// RegisterMove adds a move. Call it from init().
func RegisterMove(m Move) { moves = append(moves, m) }

// Mover is what a Move works with.
type Mover struct {
	Tx
	Old   *sql.DB
	State State
	Rows  map[string]int // rows per table, and how many had no project any more
	ids   map[string]string
}

const kvNS = "platdb"

func (d *DB) moveIn(ctx context.Context, pool *pgxpool.Pool) error {
	if d.Root == "" {
		return nil
	}
	for _, mv := range d.Moves {
		path := filepath.Join(d.Root, mv.File)
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		_, inState, err := d.state.KVGet(ctx, kvNS, "moved/"+mv.Name)
		if err != nil {
			return err
		}
		var rows map[string]int
		if err := every(ctx, pool, func(tx Tx) error {
			var here bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.moves WHERE name = $1)`, mv.Name).Scan(&here); err != nil || here && inState {
				return err
			}
			rows, err = d.move(ctx, tx, mv)
			return err
		}); err != nil {
			return fmt.Errorf("moving %s in: %w", mv.File, err)
		}
		if rows == nil {
			continue
		}
		b, _ := json.Marshal(rows)
		if err := d.state.KVPut(ctx, kvNS, "moved/"+mv.Name, b); err != nil {
			return err
		}
		d.log.Info("platform database: moved in", "from", mv.File, "rows", string(b))
	}
	return nil
}

func (d *DB) move(ctx context.Context, tx Tx, mv Move) (map[string]int, error) {
	file := func(name string) string { return "file:" + (&url.URL{Path: filepath.Join(d.Root, name)}).EscapedPath() }
	old, err := sql.Open("sqlite3", file(mv.File)+"?_pragma=busy_timeout(5000)&_pragma=query_only(true)")
	if err != nil {
		return nil, err
	}
	defer old.Close()
	old.SetMaxOpenConns(1) // ATTACH is a connection's own
	for name, f := range mv.Attach {
		if _, err := old.ExecContext(ctx, `ATTACH DATABASE ? AS `+name, file(f)); err != nil {
			return nil, err
		}
	}
	m := &Mover{Tx: tx, Old: old, State: d.state, Rows: map[string]int{}, ids: map[string]string{}}
	names, err := d.state.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		uid, err := d.state.ProjectUID(ctx, n)
		if err != nil {
			return nil, err
		}
		m.ids[n] = uid
		if _, err := tx.Exec(ctx, `INSERT INTO core.projects (id, name) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING`, uid, n); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = 0`); err != nil {
		return nil, err
	}
	// COPY refuses tables under row-level security; the owner is free of it
	// until FORCE is back, which this transaction puts before it ends.
	for _, t := range mv.Tables {
		if _, err := tx.Exec(ctx, `ALTER TABLE `+t+` NO FORCE ROW LEVEL SECURITY`); err != nil {
			return nil, err
		}
	}
	for i := len(mv.Tables) - 1; i >= 0; i-- { // children come after their parents
		if _, err := tx.Exec(ctx, `DELETE FROM `+mv.Tables[i]); err != nil {
			return nil, err
		}
	}
	if err := mv.Copy(ctx, m); err != nil {
		return nil, err
	}
	for _, t := range mv.Tables {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+t).Scan(&n); err != nil {
			return nil, err
		}
		if n != m.Rows[t] {
			return nil, fmt.Errorf("%s has %d rows, %d were sent", t, n, m.Rows[t])
		}
		if _, err := tx.Exec(ctx, `ALTER TABLE `+t+` FORCE ROW LEVEL SECURITY`); err != nil {
			return nil, err
		}
	}
	b, _ := json.Marshal(m.Rows)
	_, err = tx.Exec(ctx, `INSERT INTO core.moves (name, rows) VALUES ($1, $2) ON CONFLICT (name) DO UPDATE SET moved_at = now(), rows = excluded.rows`, mv.Name, string(b))
	return m.Rows, err
}

// ID is a project's id; false when it was deleted since.
func (m *Mover) ID(project string) (string, bool) {
	id, ok := m.ids[project]
	return id, ok
}

// Put fills table with rows that were worked out in memory.
func (m *Mover) Put(ctx context.Context, table string, cols []string, rows [][]any) error {
	schema, name, _ := strings.Cut(table, ".")
	n, err := m.Tx.CopyFrom(ctx, pgx.Identifier{schema, name}, cols, pgx.CopyFromRows(rows))
	if err != nil {
		return fmt.Errorf("%s: %w", table, err)
	}
	m.Rows[table] += int(n)
	return nil
}

// Copy fills table from query, which reads the old file. row scans one of its
// rows into the new columns' values, or returns none to leave it behind: its
// project was deleted. Every row read is either written or counted as left.
func (m *Mover) Copy(ctx context.Context, table string, cols []string, query string, row func(scan func(...any) error) ([]any, error)) error {
	schema, name, _ := strings.Cut(table, ".")
	rows, err := m.Old.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	left := 0
	n, err := m.Tx.CopyFrom(ctx, pgx.Identifier{schema, name}, cols, pgx.CopyFromFunc(func() ([]any, error) {
		for rows.Next() {
			v, err := row(rows.Scan)
			if err != nil || v != nil {
				return v, err
			}
			left++
		}
		return nil, rows.Err()
	}))
	if err != nil {
		return fmt.Errorf("%s: %w", table, err)
	}
	m.Rows[table] += int(n)
	if left > 0 {
		m.Rows[table+", left behind"] += left
	}
	return nil
}
