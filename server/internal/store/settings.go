package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const settingsSchema = `
CREATE TABLE IF NOT EXISTS settings ( -- what an admin set on the admin page, such as keys
	name TEXT PRIMARY KEY, value TEXT NOT NULL, user TEXT NOT NULL, at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS jobs ( -- the last run of each
	name TEXT PRIMARY KEY, started INTEGER NOT NULL, finished INTEGER NOT NULL, ok INTEGER NOT NULL, log TEXT NOT NULL
);
`

func (s *Store) migrateSettings() error {
	_, err := s.db.Exec(settingsSchema)
	return err
}

// Setting returns "" when nobody has set it.
func (s *Store) Setting(ctx context.Context, name string) (value string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE name=?`, name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

// SetSetting stores a value, or removes it when it is "".
func (s *Store) SetSetting(ctx context.Context, name, value, user string) error {
	if value == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE name=?`, name)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO settings(name,value,user,at) VALUES (?,?,?,?)`, name, value, user, time.Now().Unix())
	return err
}

// JobRun is the last run of a job.
type JobRun struct {
	Started, Finished time.Time
	OK                bool
	Log               string
}

func (s *Store) JobRun(ctx context.Context, name string) (r JobRun, err error) {
	var a, b int64
	err = s.db.QueryRowContext(ctx, `SELECT started, finished, ok, log FROM jobs WHERE name=?`, name).Scan(&a, &b, &r.OK, &r.Log)
	if errors.Is(err, sql.ErrNoRows) {
		return JobRun{}, nil
	}
	r.Started, r.Finished = time.Unix(a, 0), time.Unix(b, 0)
	return r, err
}

func (s *Store) SetJobRun(ctx context.Context, name string, r JobRun) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO jobs(name,started,finished,ok,log) VALUES (?,?,?,?,?)`,
		name, r.Started.Unix(), r.Finished.Unix(), r.OK, r.Log)
	return err
}
