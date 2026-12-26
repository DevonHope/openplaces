// Package store keeps places and device tokens in one SQLite file.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite"

	"openplaces/internal/osm"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	db    *sql.DB
	vocab vocabulary
}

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
	name, categories, address, description, cells,
	tokenize = 'porter unicode61 remove_diacritics 2'
);
CREATE TABLE IF NOT EXISTS search_words (one INTEGER PRIMARY KEY CHECK (one = 1), at INTEGER NOT NULL, data BLOB NOT NULL);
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
	// It holds keys and private notes, so only this server's user may read it.
	if f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600); err == nil {
		f.Chmod(0o600)
		f.Close()
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	s := &Store{db: db}
	for _, migrate := range []func() error{s.migrateCollect, s.migrateOSM, s.migrateContrib, s.migrateLists, s.migrateMobility, s.migrateUsage, s.migrateTransit, s.migrateSettings, s.migrateSize} {
		if err := migrate(); err != nil {
			db.Close()
			return nil, fmt.Errorf("create schema: %w", err)
		}
	}
	return s, nil
}

// Whole rows of places are large, so each way of looking for them has an index with all it needs:
// where they are, in strips 0.05 degrees wide; how well known they are; and by id.
const placeIndexes = `
DROP INDEX IF EXISTS places_reviews;
DROP INDEX IF EXISTS places_rank;
CREATE INDEX places_spot ON places(CAST(lon*20 AS INTEGER), lat, lon, max(review_count, prominence), category, detail_at, id);
CREATE INDEX places_known ON places(max(review_count, prominence) DESC, id, lat, lon, category, name);
CREATE INDEX places_narrow ON places(id, lat, lon, max(review_count, prominence));
`

// migrateSize brings an older database to the indexes that also work for a whole country, and
// starts the list of changes that /sync sends.
func (s *Store) migrateSize() error {
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name='place_changes'`).Scan(&n); err != nil || n > 0 {
		return err // all of it was done, in one transaction
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	start := time.Now()
	if _, err := tx.Exec(placeIndexes); err != nil {
		return err
	}
	if err := tx.QueryRow(`SELECT count(*) FROM pragma_table_info('places_fts') WHERE name='cells'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := tx.Exec(`CREATE VIRTUAL TABLE places_fts_new USING fts5(name, categories, address, description, cells, tokenize = 'porter unicode61 remove_diacritics 2');
			INSERT INTO places_fts_new(rowid, name, categories, address, description, cells)
				SELECT f.rowid, f.name, f.categories, f.address, f.description, place_cells(p.lat, p.lon) FROM places_fts f JOIN places p ON p.id = f.rowid;
			INSERT INTO places_fts_new(places_fts_new) VALUES ('optimize');
			DROP TABLE places_fts;
			ALTER TABLE places_fts_new RENAME TO places_fts`); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(syncSchema); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if n == 0 {
		log.Printf("the database has new indexes, made in %s", time.Since(start).Round(time.Second))
	}
	return nil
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
	same := false    // for matching with OSM
	indexed := false // under the same words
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
		indexed = same && deref(p.Category) == deref(old.Category) && deref(p.Description) == deref(od.Description)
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
		if indexed {
			return id, nil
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
	_, err := tx.Exec(`INSERT INTO places_fts(rowid, name, categories, address, description, cells)
		SELECT id, ?, ?, ?, ?, place_cells(lat, lon) FROM places WHERE id = ?`,
		name, strings.Join(cats, " "), address, description, id)
	return err
}

// cellZooms are the sizes of map tile that places can be searched in: some 14, 220 and 900 km.
var cellZooms = []int{11, 7, 5}

func tileAt(lat, lon float64, z int) (x, y int) {
	n := math.Exp2(float64(z))
	lat = min(max(lat, -85.05), 85.05) * math.Pi / 180
	in := func(v float64) int { return min(max(int(v*n), 0), int(n)-1) }
	return in((lon + 180) / 360), in((1 - math.Asinh(math.Tan(lat))/math.Pi) / 2)
}

// cell is a tile as a word of the index. It starts with a character for private use, which the
// index takes for a letter, so nobody's search can hit it.
func cell(z, x, y int) string { return fmt.Sprintf("\ue000%dx%dy%d", z, x, y) }

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("place_cells", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		lat, ok := args[0].(float64)
		lon, ok2 := args[1].(float64)
		if !ok || !ok2 {
			return "", nil
		}
		var out []string
		for _, z := range cellZooms {
			x, y := tileAt(lat, lon, z)
			out = append(out, cell(z, x, y))
		}
		return strings.Join(out, " "), nil
	})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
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

// spots is what to select from for the places in b, with its arguments; more conditions can
// follow. It reads only an index unless other columns than those of places_spot are wanted.
func (b BBox) spots() (string, []any) {
	strip := func(lon float64) int { return int(lon * 20) }
	in := fmt.Sprintf(`BETWEEN %d AND %d`, strip(b.MinLon), strip(b.MaxLon))
	if n := strip(b.MaxLon) - strip(b.MinLon); n < 2000 { // each strip on its own, so that lat narrows it down too
		all := make([]string, 0, n+1)
		for i := strip(b.MinLon); i <= strip(b.MaxLon); i++ {
			all = append(all, strconv.Itoa(i))
		}
		in = `IN (` + strings.Join(all, ",") + `)`
	}
	return `places p INDEXED BY places_spot WHERE CAST(p.lon*20 AS INTEGER) ` + in + ` AND ` + inBox, b.args()
}

const inBox = `p.lat BETWEEN ? AND ? AND p.lon BETWEEN ? AND ?`

func (b BBox) args() []any { return []any{b.MinLat, b.MaxLat, b.MinLon, b.MaxLon} }

// InBBox returns places inside b: the best known of every kind, in the order they should win
// space on the map. With a category, only those, best known first. truncated says more exist.
func (s *Store) InBBox(ctx context.Context, b BBox, category string, limit int) ([]Summary, bool, error) {
	pool := 5 * limit // to choose from
	var names []string
	ofKind := 0
	if category != "" {
		var err error
		if names, ofKind, err = s.categories(ctx, category); err != nil {
			return nil, false, err
		}
		pool = limit + 1
	}
	q, args, err := s.bestIn(ctx, b, names, ofKind, pool)
	if err != nil {
		return nil, false, err
	}
	const known = `max(p.review_count, p.prominence)`
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.category FROM `+q+` ORDER BY `+known+` DESC, p.id LIMIT ?`, append(args, pool)...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var best []Summary
	for rows.Next() {
		var p Summary
		if err := rows.Scan(&p.ID, &p.Category); err != nil {
			return nil, false, err
		}
		best = append(best, p)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	rows.Close()
	truncated := len(best) > limit
	if category == "" {
		best = mix(best, limit)
	}
	ids := make([]int64, min(len(best), limit))
	for i := range ids {
		ids[i] = best[i].ID
	}
	out, err := s.Summaries(ctx, ids)
	return out, truncated, err
}

// bestIn chooses the cheapest way to the best known places in b, of any of the categories in
// names if there are some, which ofKind places have: all places in b, those of the kind, or the
// best known anywhere until there are enough.
func (s *Store) bestIn(ctx context.Context, b BBox, names []string, ofKind, enough int) (string, []any, error) {
	const most = 60_000 // counted at most; that takes 20 ms
	from, args := b.spots()
	var here int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT 1 FROM `+from+` LIMIT ?)`, append(slices.Clone(args), most)...).Scan(&here); err != nil {
		return "", nil, err
	}
	if here == 0 {
		return from, args, nil
	}
	var all int // about; counting takes too long
	if err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(id), 1) FROM places WHERE id < ?`, osm.FirstID).Scan(&all); err != nil {
		return "", nil, err
	}
	const look = 8 // reading a place's categories takes as long as this many entries of an index
	share, perPlace := 1.0, 1.0
	if names != nil {
		share, perPlace = min(1, float64(max(ofKind, 1))/float64(all)), look
	}
	byArea, byRank := perPlace*float64(here), float64(enough)/share*(float64(all)/float64(here)+perPlace)
	if here == most {
		byArea = math.Inf(1) // there may be millions
	}
	in, more := inCategories(names)
	if names != nil && look*float64(ofKind) < min(byArea, byRank) {
		return `(SELECT DISTINCT c.place_id FROM place_categories c WHERE ` + in + `) k CROSS JOIN places p INDEXED BY places_narrow ON p.id = k.place_id WHERE ` + inBox,
			append(more, b.args()...), nil
	}
	if byRank < byArea {
		from, args = `places p INDEXED BY places_known WHERE `+inBox, b.args()
	}
	if names != nil {
		// The + keeps SQLite from looking up every name for every place.
		from += ` AND EXISTS (SELECT 1 FROM place_categories c WHERE c.place_id = p.id AND +` + in + `)`
		args = append(args, more...)
	}
	return from, args, nil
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
