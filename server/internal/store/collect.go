package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// Tables behind collecting: what has been searched where, and the regions users asked for.
const collectSchema = `
CREATE TABLE IF NOT EXISTS coverage (
	z INTEGER, x INTEGER, y INTEGER, query TEXT,
	split INTEGER NOT NULL, -- the answer was full: look at the four quarters too
	at INTEGER NOT NULL,
	PRIMARY KEY (z, x, y, query)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS live_searches (
	key TEXT PRIMARY KEY, ids TEXT NOT NULL, at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS regions (
	id INTEGER PRIMARY KEY,
	user TEXT NOT NULL, name TEXT NOT NULL,
	min_lon REAL NOT NULL, min_lat REAL NOT NULL, max_lon REAL NOT NULL, max_lat REAL NOT NULL,
	outline TEXT NOT NULL DEFAULT '[]',
	details INTEGER NOT NULL,
	background INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL,
	created_at TEXT NOT NULL, finished_at TEXT
);
CREATE TABLE IF NOT EXISTS region_tasks (
	region_id INTEGER NOT NULL REFERENCES regions(id) ON DELETE CASCADE,
	z INTEGER, x INTEGER, y INTEGER, query TEXT,
	seq INTEGER NOT NULL, done INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (region_id, z, x, y, query)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS region_tasks_next ON region_tasks(region_id, done, z, seq);
`

func (s *Store) migrateCollect() error {
	if _, err := s.db.Exec(collectSchema); err != nil {
		return err
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('places') WHERE name='detail_at'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := s.db.Exec(`ALTER TABLE places ADD COLUMN detail_at INTEGER`) // unix time of the last detailed look
	return err
}

type Tile struct{ Z, X, Y int }

type Task struct {
	Tile
	Query string
}

type Coverage struct{ Known, Split bool }

// Covered tells whether t was searched since the given time. A search of a
// larger tile around it counts when that one was not full.
func (s *Store) Covered(ctx context.Context, t Task, minZoom int, since time.Time) (Coverage, error) {
	tile := t.Tile
	for first := true; tile.Z >= minZoom; first = false {
		var split bool
		err := s.db.QueryRowContext(ctx, `SELECT split FROM coverage WHERE z=? AND x=? AND y=? AND query=? AND at>=?`,
			tile.Z, tile.X, tile.Y, t.Query, since.Unix()).Scan(&split)
		if err == nil && (first || !split) {
			return Coverage{true, split}, nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Coverage{}, err
		}
		tile = Tile{tile.Z - 1, tile.X / 2, tile.Y / 2}
	}
	return Coverage{}, nil
}

func (s *Store) SetCovered(ctx context.Context, t Task, split bool) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO coverage(z,x,y,query,split,at) VALUES (?,?,?,?,?,?)`,
		t.Z, t.X, t.Y, t.Query, split, time.Now().Unix())
	return err
}

// ---------------------------------------------------------------- live searches

func (s *Store) CachedSearch(ctx context.Context, key string, since time.Time) ([]int64, bool) {
	var ids string
	if s.db.QueryRowContext(ctx, `SELECT ids FROM live_searches WHERE key=? AND at>=?`, key, since.Unix()).Scan(&ids) != nil {
		return nil, false
	}
	var out []int64
	return out, json.Unmarshal([]byte(ids), &out) == nil
}

// keepSearches is how long an answer may still help: its places are shown along with newer ones.
const keepSearches = 180 * 24 * time.Hour

// CacheSearch keeps an answer, and forgets the old ones: they say what people looked for.
func (s *Store) CacheSearch(ctx context.Context, key string, ids []int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM live_searches WHERE at < ?`, time.Now().Add(-keepSearches).Unix()); err != nil {
		return err
	}
	b, _ := json.Marshal(ids)
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO live_searches(key,ids,at) VALUES (?,?,?)`, key, string(b), time.Now().Unix())
	return err
}

// Summaries returns the given places in the given order, without repeats.
func (s *Store) Summaries(ctx context.Context, ids []int64) ([]Summary, error) {
	out := []Summary{}
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		p, err := scanSummary(s.db.QueryRowContext(ctx, `SELECT `+summaryCols+` FROM places p WHERE p.id=?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// ---------------------------------------------------------------- regions

type Region struct {
	ID            int64      `json:"id"`
	User          string     `json:"-"`
	Name          string     `json:"name"`
	BBox          [4]float64 `json:"bbox"`
	Details       bool       `json:"details"`
	Wide          bool       `json:"wide"` // the towns of a province or country, rather than an area
	Status        string     `json:"status"`
	SearchesDone  int        `json:"searchesDone"`
	SearchesTotal int        `json:"searchesTotal"`
	DetailsDone   int        `json:"detailsDone"`
	DetailsTotal  int        `json:"detailsTotal"`
	PlaceCount    int        `json:"placeCount"`
	CreatedAt     string     `json:"createdAt"`
	FinishedAt    *string    `json:"finishedAt"`

	Background bool           `json:"-"`
	Outline    [][][2]float64 `json:"-"`
}

func (r Region) Box() BBox { return BBox{r.BBox[0], r.BBox[1], r.BBox[2], r.BBox[3]} }

const regionCols = `id, user, name, min_lon, min_lat, max_lon, max_lat, outline, details, background, status, created_at, finished_at`

func (s *Store) regions(ctx context.Context, where string, args ...any) ([]Region, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+regionCols+` FROM regions `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Region{}
	for rows.Next() {
		var r Region
		var outline string
		if err := rows.Scan(&r.ID, &r.User, &r.Name, &r.BBox[0], &r.BBox[1], &r.BBox[2], &r.BBox[3], &outline,
			&r.Details, &r.Background, &r.Status, &r.CreatedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(outline), &r.Outline); err != nil {
			return nil, err
		}
		r.Wide = r.Background && (r.BBox[3]-r.BBox[1] > 1.5 || r.BBox[2]-r.BBox[0] > 3)
		out = append(out, r)
	}
	return out, rows.Err()
}

// withProgress fills the counters.
func (s *Store) withProgress(ctx context.Context, r *Region) error {
	b := r.Box()
	if err := s.db.QueryRowContext(ctx, `SELECT coalesce(sum(done),0), count(*) FROM region_tasks WHERE region_id=?`, r.ID).
		Scan(&r.SearchesDone, &r.SearchesTotal); err != nil {
		return err
	}
	var looked int
	var listed int // OSM's own places have no listing to open
	if err := s.db.QueryRowContext(ctx, `SELECT count(*), count(*) FILTER (WHERE source<>'osm'), count(detail_at) FROM places WHERE lat BETWEEN ? AND ? AND lon BETWEEN ? AND ?`,
		b.MinLat, b.MaxLat, b.MinLon, b.MaxLon).Scan(&r.PlaceCount, &listed, &looked); err != nil {
		return err
	}
	if r.Details {
		r.DetailsDone, r.DetailsTotal = looked, listed
	}
	return nil
}

func (s *Store) Regions(ctx context.Context, user string) ([]Region, error) {
	rs, err := s.regions(ctx, `WHERE user=? ORDER BY id DESC`, user)
	for i := range rs {
		if err == nil {
			err = s.withProgress(ctx, &rs[i])
		}
	}
	return rs, err
}

func (s *Store) Region(ctx context.Context, user string, id int64) (Region, error) {
	rs, err := s.regions(ctx, `WHERE user=? AND id=?`, user, id)
	if err != nil {
		return Region{}, err
	}
	if len(rs) == 0 {
		return Region{}, ErrNotFound
	}
	return rs[0], s.withProgress(ctx, &rs[0])
}

// backlogUser owns the one region that holds the backlog: every area somebody looked at
// or searched in, to be collected in full when there is nothing more urgent.
const backlogUser = ""

// AddBacklog remembers searches to finish later. Ones already waiting stay where they are.
func (s *Store) AddBacklog(ctx context.Context, tasks []Task) error {
	if len(tasks) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRow(`UPDATE regions SET status='collecting', finished_at=NULL WHERE user=? RETURNING id`, backlogUser).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRow(`INSERT INTO regions(user,name,min_lon,min_lat,max_lon,max_lat,details,background,status,created_at)
			VALUES (?,'Backlog',-180,-90,180,90,0,1,'collecting',?) RETURNING id`, backlogUser, now()).Scan(&id)
	}
	if err != nil {
		return err
	}
	st, err := tx.Prepare(`INSERT INTO region_tasks(region_id,z,x,y,query,seq) VALUES (?,?,?,?,?,?)
		ON CONFLICT DO UPDATE SET done=0 WHERE done=1`)
	if err != nil {
		return err
	}
	defer st.Close()
	for i, t := range tasks {
		if _, err := st.Exec(id, t.Z, t.X, t.Y, t.Query, i); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// NextRegion is the unfinished region to work on: users' own first, oldest first. After them
// the backlog and the background regions take turns.
func (s *Store) NextRegion(ctx context.Context, backlog bool) (*Region, error) {
	rs, err := s.regions(ctx, `WHERE status<>'done' ORDER BY background, (user=?)<>?, id LIMIT 1`, backlogUser, backlog)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	return &rs[0], nil
}

func (s *Store) UnfinishedRegions(ctx context.Context, user string) (n int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM regions WHERE user=? AND status<>'done' AND NOT background`, user).Scan(&n)
	return n, err
}

// AddRegion stores r with its first tasks; the order of tasks is kept per tile size.
func (s *Store) AddRegion(ctx context.Context, r Region, tasks []Task) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if r.Outline == nil {
		r.Outline = [][][2]float64{}
	}
	outline, _ := json.Marshal(r.Outline)
	res, err := tx.Exec(`INSERT INTO regions(user,name,min_lon,min_lat,max_lon,max_lat,outline,details,background,status,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,'queued',?)`, r.User, r.Name, r.BBox[0], r.BBox[1], r.BBox[2], r.BBox[3], string(outline), r.Details, r.Background, now())
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	st, err := tx.Prepare(`INSERT INTO region_tasks(region_id,z,x,y,query,seq) VALUES (?,?,?,?,?,?)`)
	if err != nil {
		return 0, err
	}
	defer st.Close()
	for i, t := range tasks {
		if _, err := st.Exec(id, t.Z, t.X, t.Y, t.Query, i); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

// CountIn is the number of known places in b.
func (s *Store) CountIn(ctx context.Context, b BBox) (n int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM places WHERE lat BETWEEN ? AND ? AND lon BETWEEN ? AND ?`, b.MinLat, b.MaxLat, b.MinLon, b.MaxLon).Scan(&n)
	return n, err
}

// GrowRegion adds more searches in a tile of a region, unless they are there. A group of them
// waits for the group before it in all other tiles.
func (s *Store) GrowRegion(ctx context.Context, region int64, t Tile, queries []string, group int) error {
	if len(queries) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var first int // the tile's place in the region's order
	if err := tx.QueryRow(`SELECT coalesce(min(seq),0) FROM region_tasks WHERE region_id=? AND z=? AND x=? AND y=?`, region, t.Z, t.X, t.Y).Scan(&first); err != nil {
		return err
	}
	for i, q := range queries {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO region_tasks(region_id,z,x,y,query,seq) SELECT ?1,?2,?3,?4,?5,?6 WHERE EXISTS (SELECT 1 FROM regions WHERE id=?1)`,
			region, t.Z, t.X, t.Y, q, (i/group+1)*10_000_000+first); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteRegion(ctx context.Context, user string, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM regions WHERE id=? AND user=?`, id, user)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetRegionStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE regions SET status=?, finished_at=CASE WHEN ?='done' THEN ? END WHERE id=?`, status, status, now(), id)
	return err
}

// PendingTasks returns up to limit open searches that all lie in one tile, largest tiles first.
func (s *Store) PendingTasks(ctx context.Context, region int64, limit int) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `WITH next AS (SELECT z,x,y FROM region_tasks WHERE region_id=?1 AND done=0 ORDER BY z, seq LIMIT 1)
		SELECT t.z,t.x,t.y,t.query FROM region_tasks t JOIN next USING (z,x,y) WHERE t.region_id=?1 AND t.done=0 ORDER BY t.seq LIMIT ?2`, region, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.Z, &t.X, &t.Y, &t.Query); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// FinishTask ticks off a region's search and adds the closer ones it led to.
func (s *Store) FinishTask(ctx context.Context, region int64, t Task, more []Tile) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var seq int
	err = tx.QueryRow(`UPDATE region_tasks SET done=1 WHERE region_id=? AND z=? AND x=? AND y=? AND query=? RETURNING seq`,
		region, t.Z, t.X, t.Y, t.Query).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // region deleted meanwhile
	}
	if err != nil {
		return err
	}
	for _, m := range more {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO region_tasks(region_id,z,x,y,query,seq) VALUES (?,?,?,?,?,?)`,
			region, m.Z, m.X, m.Y, t.Query, seq); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type Listing struct {
	ID       int64
	Lat, Lon float64
	Name     string
	DataID   string // the source's own id, e.g. 0x0:0x1
}

// NeedDetails lists places in b that were not opened in detail since the given time.
func (s *Store) NeedDetails(ctx context.Context, b BBox, since time.Time, limit int) ([]Listing, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, lat, lon, name, coalesce(json_extract(raw,'$.data_id'),'') FROM places
		WHERE lat BETWEEN ? AND ? AND lon BETWEEN ? AND ? AND coalesce(detail_at,0) < ? AND source<>'osm' ORDER BY review_count DESC LIMIT ?`,
		b.MinLat, b.MaxLat, b.MinLon, b.MaxLon, since.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Listing
	for rows.Next() {
		var l Listing
		if err := rows.Scan(&l.ID, &l.Lat, &l.Lon, &l.Name, &l.DataID); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// MarkDetailed records that places were opened in detail at the given time.
func (s *Store) MarkDetailed(ctx context.Context, ids []int64, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	args := []any{at.Unix()}
	for _, id := range ids {
		args = append(args, id)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE places SET detail_at=? WHERE id IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, args...)
	return err
}

// EachInBBox calls f with every place in b, in full. f may be slow, as a phone on a bad line is, so
// no query stays open meanwhile: that would keep the database's log from being cleared.
func (s *Store) EachInBBox(ctx context.Context, b BBox, f func(Place) error) error {
	all, err := s.idsInBBox(ctx, b)
	if err != nil {
		return err
	}
	for part := range slices.Chunk(all, 200) {
		places, err := s.places(ctx, part)
		if err != nil {
			return err
		}
		for _, p := range places {
			if err := f(p); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) idsInBBox(ctx context.Context, b BBox) (out []any, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM places WHERE lat BETWEEN ? AND ? AND lon BETWEEN ? AND ?`, b.MinLat, b.MaxLat, b.MinLon, b.MaxLon)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// places reads whole places; ones that are gone are left out.
func (s *Store) places(ctx context.Context, ids []any) (out []Place, err error) {
	rows, err := s.db.QueryContext(ctx, placeQuery+`WHERE p.id IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, ids...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := placeOf(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
