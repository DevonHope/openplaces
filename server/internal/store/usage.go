package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Counts requests to services with a monthly allowance.
const usageSchema = `
CREATE TABLE IF NOT EXISTS service_usage (
	service TEXT NOT NULL,
	month   TEXT NOT NULL, -- 2026-12, in UTC
	used    INTEGER NOT NULL,
	PRIMARY KEY (service, month)
) WITHOUT ROWID;
`

func (s *Store) migrateUsage() error {
	_, err := s.db.Exec(usageSchema)
	return err
}

// Use counts one request to a service. It is false, and nothing is counted, when the month's
// allowance is used up.
func (s *Store) Use(ctx context.Context, service string, allowance int) (bool, error) {
	if allowance < 1 {
		return false, nil
	}
	var used int
	err := s.db.QueryRowContext(ctx, `INSERT INTO service_usage VALUES (?, ?, 1)
		ON CONFLICT DO UPDATE SET used = used + 1 WHERE used < ? RETURNING used`, service, time.Now().UTC().Format("2006-01"), allowance).Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Used tells how many requests to a service were counted this month.
func (s *Store) Used(ctx context.Context, service string) (n int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT coalesce(sum(used), 0) FROM service_usage WHERE service = ? AND month = ?`, service, time.Now().UTC().Format("2006-01")).Scan(&n)
	return n, err
}
