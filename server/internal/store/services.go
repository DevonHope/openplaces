package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"
)

// Keys of other programs that read this server's data (docs/SERVICES.md). They belong to
// nobody, so nothing personal can be reached with them.
const serviceSchema = `
CREATE TABLE IF NOT EXISTS service_keys (
	id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE, hash TEXT NOT NULL UNIQUE,
	created_at TEXT NOT NULL, last_used_at TEXT NOT NULL DEFAULT ''
);
`

const servicePrefix = "ops_"

type ServiceKey struct {
	ID         int64
	Name       string
	CreatedAt  string
	LastUsedAt string
}

var ErrNameTaken = errors.New("there is a key with this name already")

// CreateServiceKey makes a key. It is returned once; only its hash is kept.
func (s *Store) CreateServiceKey(ctx context.Context, name string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	plain := servicePrefix + base64.RawURLEncoding.EncodeToString(b)
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO service_keys(name, hash, created_at) VALUES (?,?,?)`, name, hashToken(plain), now())
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNameTaken
	}
	return plain, nil
}

// CheckServiceKey returns the key's record, or ErrNotFound.
func (s *Store) CheckServiceKey(ctx context.Context, plain string) (k ServiceKey, err error) {
	if !strings.HasPrefix(plain, servicePrefix) || len(plain) > 100 {
		return k, ErrNotFound
	}
	err = s.db.QueryRowContext(ctx, `SELECT id, name, created_at, last_used_at FROM service_keys WHERE hash=?`, hashToken(plain)).Scan(&k.ID, &k.Name, &k.CreatedAt, &k.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return k, ErrNotFound
	}
	if at, _ := time.Parse(time.RFC3339, k.LastUsedAt); err == nil && time.Since(at) > time.Hour {
		s.db.ExecContext(ctx, `UPDATE service_keys SET last_used_at=? WHERE id=?`, now(), k.ID)
	}
	return k, err
}

func (s *Store) ServiceKeys(ctx context.Context) (out []ServiceKey, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, created_at, last_used_at FROM service_keys ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k ServiceKey
		if err := rows.Scan(&k.ID, &k.Name, &k.CreatedAt, &k.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) DeleteServiceKey(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM service_keys WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Filter chooses places for a complete listing.
type Filter struct {
	Box       *BBox
	Category  string // an everyday kind ("parks") or a category as it is stored
	Since     string // updated at or after this time (RFC 3339, UTC)
	MinRating float64
	After     int64       // id of the last one of the page before
	Near      *[2]float64 // the nearest first instead, without pages
	Limit     int
}

// List returns whole places by id, a page at a time; unlike InBBox and Search it leaves none out.
func (s *Store) List(ctx context.Context, f Filter) ([]Place, error) {
	from, args := `places p WHERE 1`, []any(nil)
	if f.Box != nil {
		from, args = f.Box.spots()
	}
	q := `SELECT p.id FROM ` + from + ` AND p.id > ?`
	args = append(args, f.After)
	if f.Category != "" {
		names, _, err := s.categories(ctx, f.Category)
		if err != nil {
			return nil, err
		}
		in, more := inCategories(names)
		q += ` AND EXISTS (SELECT 1 FROM place_categories c WHERE c.place_id = p.id AND +` + in + `)`
		args = append(args, more...)
	}
	if f.Since != "" {
		q += ` AND p.updated_at >= ?`
		args = append(args, f.Since)
	}
	if f.MinRating > 0 {
		q += ` AND p.rating >= ?`
		args = append(args, f.MinRating)
	}
	order := ` ORDER BY p.id LIMIT ?`
	if f.Near != nil {
		order = ` ORDER BY (p.lat-?)*(p.lat-?) + (p.lon-?)*(p.lon-?)*?, p.id LIMIT ?`
		c := cosDeg(f.Near[0])
		args = append(args, f.Near[0], f.Near[0], f.Near[1], f.Near[1], c*c)
	}
	rows, err := s.db.QueryContext(ctx, q+order, append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []any
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return nil, err
	}
	rows.Close()
	found, err := s.places(ctx, ids) // in any order
	at := map[int64]int{}
	for i, id := range ids {
		at[id.(int64)] = i
	}
	slices.SortFunc(found, func(a, b Place) int { return at[a.ID] - at[b.ID] })
	return found, err
}

// OfCategory is about how many places are of a kind.
func (s *Store) OfCategory(ctx context.Context, name string) (int, error) {
	_, n, err := s.categories(ctx, name)
	return n, err
}

// AllRegions are the regions of everybody, without saying whose they are.
func (s *Store) AllRegions(ctx context.Context) ([]Region, error) {
	rs, err := s.regions(ctx, `WHERE user<>? ORDER BY id`, backlogUser)
	for i := range rs {
		if err == nil {
			err = s.withProgress(ctx, &rs[i])
		}
	}
	return rs, err
}
