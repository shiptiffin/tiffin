package state

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNoProject: there is no project of that name.
var ErrNoProject = errors.New("no such project")

// ProjectUID is a project's permanent id. A destroyed project has none.
func (s *DB) ProjectUID(ctx context.Context, project string) (string, error) {
	var uid string
	err := s.sql.QueryRowContext(ctx, `SELECT uid FROM projects WHERE name = ?1 AND EXISTS (SELECT 1 FROM resources WHERE project = ?1)`, project).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNoProject
	}
	return uid, err
}

// ProjectOf is the project with a permanent id ("" none here).
func (s *DB) ProjectOf(ctx context.Context, uid string) (string, error) {
	var name string
	err := s.sql.QueryRowContext(ctx, `SELECT name FROM projects WHERE uid = ?1 AND EXISTS (SELECT 1 FROM resources WHERE project = projects.name)`, uid).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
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
	if _, err := tx.ExecContext(ctx, `UPDATE projects SET uid = ? WHERE name = ?`, uuid.NewString(), project); err != nil {
		return err
	}
	return tx.Commit()
}

// AdoptProjectUID sets a project's id to the one its data is filed under:
// the two part when an update was undone and with it the state's new ids.
func (s *DB) AdoptProjectUID(ctx context.Context, project, uid string) error {
	_, err := s.sql.ExecContext(ctx, `UPDATE projects SET uid = ? WHERE name = ?`, uid, project)
	return err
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
