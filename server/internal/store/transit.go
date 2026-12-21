package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Which timetables the server keeps. Their content is not in this database: each feed has a
// folder with the published zip and a database made from it (see package transit), so a
// new timetable is swapped in by changing one version here.
const transitSchema = `
CREATE TABLE IF NOT EXISTS transit_feeds (
	id TEXT PRIMARY KEY,          -- the Mobility Database's, or the owner's own name
	name TEXT NOT NULL,
	source TEXT NOT NULL,         -- address or file of the GTFS zip
	mirror TEXT NOT NULL,         -- the Mobility Database's copy, for when the publisher's is gone
	realtime TEXT NOT NULL,       -- addresses of GTFS-Realtime feeds, as JSON
	routes TEXT NOT NULL,         -- the only routes to take, as JSON; empty: all
	licence TEXT NOT NULL,
	etag TEXT NOT NULL DEFAULT '', modified TEXT NOT NULL DEFAULT '',
	version INTEGER NOT NULL DEFAULT 0, -- names the files in use; 0 before the first import
	summary TEXT NOT NULL DEFAULT '{}', -- what the import found
	checked_at INTEGER NOT NULL DEFAULT 0,
	imported_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS transit_map (id INTEGER PRIMARY KEY CHECK (id = 1), version INTEGER NOT NULL);
`

func (s *Store) migrateTransit() error {
	_, err := s.db.Exec(transitSchema)
	return err
}

type TransitFeed struct {
	ID, Name, Source, Mirror, Licence string
	Realtime, Routes                  []string
	ETag, Modified                    string
	Version                           int64
	Summary                           json.RawMessage
	CheckedAt, ImportedAt             time.Time
}

func (s *Store) TransitFeeds(ctx context.Context) ([]TransitFeed, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, source, mirror, realtime, routes, licence, etag, modified, version, summary, checked_at, imported_at FROM transit_feeds ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TransitFeed
	for rows.Next() {
		var f TransitFeed
		var realtime, routes, summary string
		var checked, imported int64
		if err := rows.Scan(&f.ID, &f.Name, &f.Source, &f.Mirror, &realtime, &routes, &f.Licence, &f.ETag, &f.Modified, &f.Version, &summary, &checked, &imported); err != nil {
			return nil, err
		}
		if err := errors.Join(json.Unmarshal([]byte(realtime), &f.Realtime), json.Unmarshal([]byte(routes), &f.Routes)); err != nil {
			return nil, err
		}
		f.Summary = json.RawMessage(summary)
		f.CheckedAt, f.ImportedAt = time.Unix(checked, 0), time.Unix(imported, 0)
		out = append(out, f)
	}
	return out, rows.Err()
}

// PutTransitFeed adds a feed or changes all about it.
func (s *Store) PutTransitFeed(ctx context.Context, f TransitFeed) error {
	list := func(l []string) string {
		if l == nil {
			l = []string{}
		}
		b, _ := json.Marshal(l)
		return string(b)
	}
	if len(f.Summary) == 0 {
		f.Summary = json.RawMessage(`{}`)
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO transit_feeds(id, name, source, mirror, realtime, routes, licence, etag, modified, version, summary, checked_at, imported_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, f.ID, f.Name, f.Source, f.Mirror, list(f.Realtime), list(f.Routes), f.Licence, f.ETag, f.Modified, f.Version, string(f.Summary),
		f.CheckedAt.Unix(), f.ImportedAt.Unix())
	return err
}

func (s *Store) DeleteTransitFeed(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM transit_feeds WHERE id = ?`, id)
	return err
}

// TransitMap is the version of the drawn network; 0 when there is none.
func (s *Store) TransitMap(ctx context.Context) (v int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT version FROM transit_map WHERE id = 1`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

func (s *Store) SetTransitMap(ctx context.Context, version int64) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO transit_map(id, version) VALUES (1, ?)`, version)
	return err
}

// Area is the box around what this server covers: its imported OpenStreetMap areas, or else
// where nearly all of its places are.
func (s *Store) Area(ctx context.Context) (BBox, bool, error) {
	areas, err := s.OSMAreas(ctx)
	if err != nil {
		return BBox{}, false, err
	}
	b := BBox{180, 90, -180, -90}
	for _, a := range areas {
		x := a.Area.Box
		b = BBox{min(b.MinLon, x.MinLon), min(b.MinLat, x.MinLat), max(b.MaxLon, x.MaxLon), max(b.MaxLat, x.MaxLat)}
	}
	if len(areas) > 0 {
		return b, true, nil
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM places`).Scan(&n); err != nil || n == 0 {
		return b, false, err
	}
	at := func(col string, share float64) (v float64) {
		if e := s.db.QueryRowContext(ctx, `SELECT `+col+` FROM places ORDER BY `+col+` LIMIT 1 OFFSET ?`, int(share*float64(n-1))).Scan(&v); e != nil {
			err = e
		}
		return v
	}
	return BBox{at("lon", 0.02), at("lat", 0.02), at("lon", 0.98), at("lat", 0.98)}, true, err
}
