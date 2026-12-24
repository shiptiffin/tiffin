package state

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrNoProject: there is no project of that name.
var ErrNoProject = errors.New("no such project")

// ProjectUID is a project's permanent id.
func (s *DB) ProjectUID(ctx context.Context, project string) (string, error) {
	var uid string
	err := s.sql.QueryRowContext(ctx, `SELECT uid FROM projects WHERE name = ?`, project).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoProject
	}
	return uid, err
}

// RetireProject gives a deleted project's name a new id, and lists the old
// one for its data to be deleted (GoneProjects).
func (s *DB) RetireProject(ctx context.Context, project string) error {
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO projects_gone(uid, name, at) SELECT uid, name, ? FROM projects WHERE name = ?`,
		time.Now().UTC().Format(time.RFC3339Nano), project); err != nil {
		return err
	}
	// The version stays: a project made again under the name goes on counting.
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE again AS SELECT name, version FROM projects WHERE name = ?`, project); err != nil {
		return err
	}
	for _, q := range []string{`DELETE FROM projects WHERE name IN (SELECT name FROM again)`,
		`INSERT INTO projects(name, version) SELECT name, version FROM again`, `DROP TABLE again`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GoneProjects are the ids of deleted projects whose data is still to go.
func (s *DB) GoneProjects(ctx context.Context) ([]string, error) {
	return s.projects(ctx, `SELECT uid FROM projects_gone ORDER BY at`)
}

// ForgetGone drops a deleted project's id once its data is gone.
func (s *DB) ForgetGone(ctx context.Context, uid string) error {
	_, err := s.sql.ExecContext(ctx, `DELETE FROM projects_gone WHERE uid = ?`, uid)
	return err
}
