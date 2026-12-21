// Package store keeps places and device tokens in one SQLite file.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	_ "modernc.org/sqlite"

	"openplaces/internal/osm"
)

var ErrNotFound = errors.New("not found")

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS places (
	id           INTEGER PRIMARY KEY,
	place_key    TEXT NOT NULL UNIQUE,
	name         TEXT NOT NULL,
	category     TEXT,
	address      TEXT,
	lat          REAL NOT NULL,
	lon          REAL NOT NULL,
	rating       REAL,
	review_count INTEGER NOT NULL DEFAULT 0,
	price_range  TEXT,
	thumbnail    TEXT,
	detail       TEXT NOT NULL,
	raw          TEXT NOT NULL,
	source       TEXT NOT NULL,
	updated_at   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS places_lat_lon ON places(lat, lon);
CREATE TABLE IF NOT EXISTS place_categories (
	place_id INTEGER NOT NULL REFERENCES places(id) ON DELETE CASCADE,
	name     TEXT NOT NULL COLLATE NOCASE,
	PRIMARY KEY (place_id, name)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS place_categories_name ON place_categories(name);
CREATE VIRTUAL TABLE IF NOT EXISTS places_fts USING fts5(
	name, categories, address, description,
	tokenize = 'porter unicode61 remove_diacritics 2'
);
CREATE TABLE IF NOT EXISTS imports (
	path        TEXT PRIMARY KEY,
	size        INTEGER NOT NULL,
	mtime       INTEGER NOT NULL,
	places      INTEGER NOT NULL,
	imported_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS tokens (
	id           INTEGER PRIMARY KEY,
	user         TEXT NOT NULL,
	name         TEXT NOT NULL,
	hash         TEXT NOT NULL UNIQUE,
	created_at   TEXT NOT NULL,
	last_used_at TEXT
);
CREATE INDEX IF NOT EXISTS tokens_user ON tokens(user);
`

func Open(path string) (*Store, error) {
	// Transactions here always write. Taking the write lock at their start makes them wait
	// for another process (an import) instead of failing halfway. Temporary data stays in
	// memory: the container has no writable folder for it.
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	s := &Store{db: db}
	for _, migrate := range []func() error{s.migrateCollect, s.migrateOSM, s.migrateContrib, s.migrateMobility, s.migrateUsage, s.migrateTransit} {
		if err := migrate(); err != nil {
			db.Close()
			return nil, fmt.Errorf("create schema: %w", err)
		}
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// ---------------------------------------------------------------- writing places

// Tx batches many upserts (one import file) into one transaction.
type Tx struct {
	tx      *sql.Tx
	changed []int64 // places that may match other OSM features now
}

func (s *Store) Begin(ctx context.Context) (*Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	return &Tx{tx: tx}, err
}

func (t *Tx) Commit() error {
	if len(t.changed) > 0 {
		s := newSettler(t.tx)
		features, err := s.aroundPlaces(t.changed)
		if err == nil {
			err = s.settle(features)
		}
		if err != nil {
			return fmt.Errorf("match with OpenStreetMap: %w", err)
		}
	}
	return t.tx.Commit()
}

func (t *Tx) Rollback() error { return t.tx.Rollback() }

// Upsert stores p under key, merging with what is already stored. raw is the
// source record exactly as received; it is kept so a later version can
// re-normalise without scraping again.
func (t *Tx) Upsert(key string, p Place, raw json.RawMessage, source string) (int64, error) {
	var id int64
	var oldDetail string
	var old Summary
	same := false // for matching with OSM
	err := t.tx.QueryRow(`SELECT id, name, lat, lon, category, address, rating, review_count, price_range, thumbnail, detail
		FROM places WHERE place_key = ?`, key).
		Scan(&id, &old.Name, &old.Lat, &old.Lon, &old.Category, &old.Address, &old.Rating, &old.ReviewCount, &old.PriceRange, &old.Thumbnail, &oldDetail)
	switch {
	case err == nil:
		var od Detail
		if json.Unmarshal([]byte(oldDetail), &od) == nil {
			p.Detail.Merge(od)
		}
		p.Summary.Merge(old)
		same = p.Name == old.Name && p.Lat == old.Lat && p.Lon == old.Lon && deref(p.Address) == deref(old.Address) &&
			deref(p.Phone) == deref(od.Phone) && slices.Equal(p.Categories, od.Categories)
	case errors.Is(err, sql.ErrNoRows):
		id = 0
	default:
		return 0, err
	}
	detail, err := json.Marshal(p.Detail)
	if err != nil {
		return 0, err
	}
	ts := now()
	if id == 0 {
		res, err := t.tx.Exec(`INSERT INTO places
			(id, place_key, name, category, address, lat, lon, rating, review_count, price_range, thumbnail, detail, raw, source, updated_at)
			VALUES ((SELECT coalesce(max(id),0)+1 FROM places WHERE id < ?),?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			osm.FirstID, key, p.Name, p.Category, p.Address, p.Lat, p.Lon, p.Rating, p.ReviewCount, p.PriceRange, p.Thumbnail,
			string(detail), string(raw), source, ts)
		if err != nil {
			return 0, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return 0, err
		}
	} else {
		if _, err := t.tx.Exec(`UPDATE places SET name=?, category=?, address=?, lat=?, lon=?, rating=?, review_count=?,
			price_range=?, thumbnail=?, detail=?, raw=?, source=?, updated_at=? WHERE id=?`,
			p.Name, p.Category, p.Address, p.Lat, p.Lon, p.Rating, p.ReviewCount, p.PriceRange, p.Thumbnail,
			string(detail), string(raw), source, ts, id); err != nil {
			return 0, err
		}
		if _, err := t.tx.Exec(`DELETE FROM place_categories WHERE place_id=?`, id); err != nil {
			return 0, err
		}
		if _, err := t.tx.Exec(`DELETE FROM places_fts WHERE rowid=?`, id); err != nil {
			return 0, err
		}
	}
	cats := p.Detail.Categories
	if len(cats) == 0 && p.Category != nil {
		cats = []string{*p.Category}
	}
	if !same {
		t.changed = append(t.changed, id)
	}
	return id, indexPlace(t.tx, id, p.Name, cats, deref(p.Address), deref(p.Description))
}

// indexPlace makes a place findable by category and words.
func indexPlace(tx *sql.Tx, id int64, name string, cats []string, address, description string) error {
	for _, c := range cats {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO place_categories(place_id, name) VALUES (?,?)`, id, c); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`INSERT INTO places_fts(rowid, name, categories, address, description) VALUES (?,?,?,?,?)`,
		id, name, strings.Join(cats, " "), address, description)
	return err
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ImportedBefore reports whether a file with this path, size and mtime was imported already.
func (s *Store) ImportedBefore(path string, size, mtime int64) bool {
	var n int
	s.db.QueryRow(`SELECT count(*) FROM imports WHERE path=? AND size=? AND mtime=?`, path, size, mtime).Scan(&n)
	return n > 0
}

func (s *Store) RecordImport(path string, size, mtime int64, places int) error {
	_, err := s.db.Exec(`INSERT INTO imports(path,size,mtime,places,imported_at) VALUES (?,?,?,?,?)
		ON CONFLICT(path) DO UPDATE SET size=excluded.size, mtime=excluded.mtime, places=excluded.places, imported_at=excluded.imported_at`,
		path, size, mtime, places, now())
	return err
}

// ---------------------------------------------------------------- reading places

const summaryCols = `p.id, p.name, p.category, p.lat, p.lon, p.address, p.rating, p.review_count, p.price_range, p.thumbnail, p.osm_id, max(p.review_count, p.prominence)`

func scanSummary(sc interface{ Scan(...any) error }, extra ...any) (Summary, error) {
	var p Summary
	var osmID sql.NullInt64
	dest := append([]any{&p.ID, &p.Name, &p.Category, &p.Lat, &p.Lon, &p.Address, &p.Rating, &p.ReviewCount, &p.PriceRange, &p.Thumbnail, &osmID, &p.Prominence}, extra...)
	err := sc.Scan(dest...)
	switch {
	case osm.IsOSM(p.ID):
		p.Sources = []string{"osm"}
	case osmID.Valid:
		p.Sources, p.OSMPlaceID = []string{"google", "osm"}, &osmID.Int64
	default:
		p.Sources = []string{"google"}
	}
	return p, err
}

func (s *Store) Get(ctx context.Context, id int64) (Place, error) {
	p, err := placeOf(s.db.QueryRowContext(ctx, placeQuery+`WHERE p.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		if osm.IsOSM(id) {
			return s.getOSM(ctx, id)
		}
		return Place{}, ErrNotFound
	}
	return p, err
}

type BBox struct{ MinLon, MinLat, MaxLon, MaxLat float64 }

// InBBox returns places inside b, best-known first. truncated says more exist.
func (s *Store) InBBox(ctx context.Context, b BBox, category string, limit int) ([]Summary, bool, error) {
	q := `SELECT ` + summaryCols + ` FROM places p WHERE p.lat BETWEEN ? AND ? AND p.lon BETWEEN ? AND ?`
	args := []any{b.MinLat, b.MaxLat, b.MinLon, b.MaxLon}
	if category != "" {
		q += ` AND EXISTS (SELECT 1 FROM place_categories c WHERE c.place_id = p.id AND c.name = ?)`
		args = append(args, category)
	}
	q += ` ORDER BY max(p.review_count, p.prominence) DESC, p.id LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []Summary{}
	for rows.Next() {
		p, err := scanSummary(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, p)
	}
	truncated := len(out) > limit
	if truncated {
		out = out[:limit]
	}
	return out, truncated, rows.Err()
}

// FTSQuery turns free text into a safe FTS5 query: every word becomes a quoted
// prefix term, so user input can never use FTS syntax. Returns "" if no words.
func FTSQuery(text string) string {
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var terms []string
	for _, w := range words {
		if len(terms) == 12 {
			break
		}
		terms = append(terms, `"`+w+`"*`)
	}
	return strings.Join(terms, " ")
}

type SearchParams struct {
	Text  string
	Near  *[2]float64 // lat, lon
	BBox  *BBox
	Limit int
}

// Search ranks by text relevance, then nudges nearer and better-known places up.
func (s *Store) Search(ctx context.Context, sp SearchParams) ([]Summary, error) {
	match := FTSQuery(sp.Text)
	if match == "" {
		return []Summary{}, nil
	}
	q := `SELECT ` + summaryCols + `, bm25(places_fts, 10.0, 4.0, 2.0, 1.0)
		FROM places_fts JOIN places p ON p.id = places_fts.rowid WHERE places_fts MATCH ?`
	args := []any{match}
	if b := sp.BBox; b != nil {
		q += ` AND p.lat BETWEEN ? AND ? AND p.lon BETWEEN ? AND ?`
		args = append(args, b.MinLat, b.MaxLat, b.MinLon, b.MaxLon)
	}
	q += ` ORDER BY bm25(places_fts, 10.0, 4.0, 2.0, 1.0) LIMIT 300`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type scored struct {
		Summary
		score float64
	}
	var all []scored
	for rows.Next() {
		var rank float64
		p, err := scanSummary(rows, &rank)
		if err != nil {
			return nil, err
		}
		// bm25 is negative; more negative is better. Scale it toward 0 for far
		// or little-known places.
		score := rank * (1 + 0.15*math.Log10(1+float64(p.Prominence)))
		if sp.Near != nil {
			// A lake or large park is wide, and wanted from further away than a shop.
			reach := 3 + float64(max(0, p.Prominence-p.ReviewCount))/1000
			score /= 1 + DistanceKm(sp.Near[0], sp.Near[1], p.Lat, p.Lon)/reach
		}
		all = append(all, scored{p, score})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].score < all[j].score })
	out := make([]Summary, 0, sp.Limit)
	for i := 0; i < len(all) && i < sp.Limit; i++ {
		out = append(out, all[i].Summary)
	}
	return out, nil
}

// DistanceKm is the great-circle distance between two points.
func DistanceKm(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371.0
	rad := math.Pi / 180
	dLat, dLon := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(a)))
}

func cosDeg(d float64) float64 { return math.Cos(d * math.Pi / 180) }

func (s *Store) Categories(ctx context.Context, limit int) ([]Category, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.name, count(*) FROM place_categories c JOIN places p ON p.id = c.place_id
		GROUP BY c.name COLLATE NOCASE
		ORDER BY sum(max(p.review_count, p.prominence) >= 10) DESC, c.name LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.Name, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

type Stats struct {
	Places     int
	LastImport string
	Imports    int
}

func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	var last sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM places), (SELECT count(*) FROM imports),
		(SELECT max(imported_at) FROM imports)`).Scan(&st.Places, &st.Imports, &last)
	st.LastImport = last.String
	return st, err
}

// ---------------------------------------------------------------- device tokens

type Token struct {
	ID         int64
	User       string
	Name       string
	CreatedAt  string
	LastUsedAt string
}

const tokenPrefix = "op_"

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// CreateToken makes a new device token. The plain token is returned once and
// only its SHA-256 is stored (it is 256 random bits, so a fast hash is enough).
func (s *Store) CreateToken(ctx context.Context, user, name string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	plain := tokenPrefix + base64.RawURLEncoding.EncodeToString(b)
	_, err := s.db.ExecContext(ctx, `INSERT INTO tokens(user, name, hash, created_at) VALUES (?,?,?,?)`,
		user, name, hashToken(plain), now())
	return plain, err
}

// CheckToken returns the token's owner, or ErrNotFound.
func (s *Store) CheckToken(ctx context.Context, plain string) (Token, error) {
	if !strings.HasPrefix(plain, tokenPrefix) || len(plain) > 100 {
		return Token{}, ErrNotFound
	}
	var t Token
	var last sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT id, user, name, created_at, last_used_at FROM tokens WHERE hash=?`, hashToken(plain)).
		Scan(&t.ID, &t.User, &t.Name, &t.CreatedAt, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return Token{}, ErrNotFound
	}
	if err != nil {
		return Token{}, err
	}
	t.LastUsedAt = last.String
	// Day resolution is enough for "last used" and keeps writes rare.
	today := time.Now().UTC().Format("2006-01-02")
	if !strings.HasPrefix(t.LastUsedAt, today) {
		s.db.ExecContext(ctx, `UPDATE tokens SET last_used_at=? WHERE id=?`, now(), t.ID)
	}
	return t, nil
}

func (s *Store) ListTokens(ctx context.Context, user string) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user, name, created_at, coalesce(last_used_at,'') FROM tokens
		WHERE user=? ORDER BY id DESC`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.User, &t.Name, &t.CreatedAt, &t.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeToken deletes one of user's tokens; other users' tokens are untouched.
func (s *Store) RevokeToken(ctx context.Context, user string, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tokens WHERE id=? AND user=?`, id, user)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Centroid is the average position of all places, or 0,0 when there are none.
func (s *Store) Centroid(ctx context.Context) *[2]float64 {
	var lat, lon sql.NullFloat64
	s.db.QueryRowContext(ctx, `SELECT avg(lat), avg(lon) FROM places`).Scan(&lat, &lon)
	return &[2]float64{lat.Float64, lon.Float64}
}
