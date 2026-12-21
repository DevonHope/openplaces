package store

import (
	"context"
	"database/sql"
	"time"
)

// Tables behind the shared bikes and scooters layer: the public catalogue of systems and
// where each one operates. Live numbers are never stored. Areas are kept as map
// tiles of zoom MobilityZoom, so scattered systems don't claim everything in between.
const mobilitySchema = `
CREATE TABLE IF NOT EXISTS mobility_systems (
	id         INTEGER PRIMARY KEY,
	system_id  TEXT NOT NULL,          -- as in the catalogue
	country    TEXT NOT NULL,
	location   TEXT NOT NULL,          -- the catalogue's words for where it is
	name       TEXT NOT NULL,
	url        TEXT NOT NULL,          -- the operator's site
	feed       TEXT NOT NULL UNIQUE,   -- its gbfs.json
	placed     INTEGER NOT NULL DEFAULT 0, -- location was looked up; without guess tiles it means "somewhere in the country"
	next_check INTEGER NOT NULL DEFAULT 0, -- when to ask the feed where it operates (again)
	failures   INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS mobility_tiles (
	system INTEGER NOT NULL REFERENCES mobility_systems(id) ON DELETE CASCADE,
	known  INTEGER NOT NULL,           -- 1: taken from its feeds, 0: guessed from its location
	x INTEGER NOT NULL, y INTEGER NOT NULL,
	PRIMARY KEY (known, x, y, system)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS mobility_tiles_system ON mobility_tiles(system);
CREATE TABLE IF NOT EXISTS mobility_countries (
	country TEXT NOT NULL, x INTEGER NOT NULL, y INTEGER NOT NULL, -- populated tiles of zoom MobilityCountryZoom
	PRIMARY KEY (x, y, country)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS mobility_catalogue (id INTEGER PRIMARY KEY CHECK (id = 1), fetched_at INTEGER NOT NULL);
`

func (s *Store) migrateMobility() error {
	_, err := s.db.Exec(mobilitySchema)
	return err
}

const (
	MobilityZoom        = 10
	MobilityCountryZoom = 7
)

type MobilitySystem struct {
	ID       int64
	SystemID string
	Country  string
	Location string
	Name     string
	URL      string
	Feed     string
}

// XY is a tile at a zoom level given by the context.
type XY struct{ X, Y int }

func (s *Store) MobilityCatalogueAge(ctx context.Context) (time.Duration, error) {
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(max(fetched_at), 0) FROM mobility_catalogue`).Scan(&at)
	return time.Since(time.Unix(at, 0)), err
}

// SetMobilityCatalogue makes the stored systems match the catalogue. A system that
// moved, or whose feed is new, has to be placed again.
func (s *Store) SetMobilityCatalogue(ctx context.Context, all []MobilitySystem) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`CREATE TEMP TABLE IF NOT EXISTS listed_feeds (feed TEXT PRIMARY KEY)`); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM listed_feeds`); err != nil {
			return err
		}
		for _, m := range all {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO listed_feeds VALUES (?)`, m.Feed); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO mobility_systems(system_id,country,location,name,url,feed) VALUES (?,?,?,?,?,?)
				ON CONFLICT(feed) DO UPDATE SET system_id=excluded.system_id, name=excluded.name, url=excluded.url,
				placed = placed AND country=excluded.country AND location=excluded.location,
				country=excluded.country, location=excluded.location`,
				m.SystemID, m.Country, m.Location, m.Name, m.URL, m.Feed); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM mobility_systems WHERE feed NOT IN (SELECT feed FROM listed_feeds)`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT OR REPLACE INTO mobility_catalogue(id, fetched_at) VALUES (1, ?)`, time.Now().Unix())
		return err
	})
}

func (s *Store) inTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

const mobilityCols = `s.id, s.system_id, s.country, s.location, s.name, s.url, s.feed`

func (s *Store) mobilitySystems(ctx context.Context, query string, args ...any) ([]MobilitySystem, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MobilitySystem
	for rows.Next() {
		var m MobilitySystem
		if err := rows.Scan(&m.ID, &m.SystemID, &m.Country, &m.Location, &m.Name, &m.URL, &m.Feed); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// UnplacedMobility lists systems whose location has not been looked up.
func (s *Store) UnplacedMobility(ctx context.Context) ([]MobilitySystem, error) {
	return s.mobilitySystems(ctx, `SELECT `+mobilityCols+` FROM mobility_systems s WHERE placed = 0`)
}

// PlaceMobility stores the guessed tiles of systems (none: somewhere in its country)
// and which tiles belong to which country.
func (s *Store) PlaceMobility(ctx context.Context, guesses map[int64][]XY, countries map[string]map[XY]bool) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		for id, tiles := range guesses {
			if _, err := tx.Exec(`UPDATE mobility_systems SET placed = 1, next_check = 0, failures = 0 WHERE id = ?`, id); err != nil {
				return err
			}
			if err := setTiles(tx, id, 0, tiles); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM mobility_countries`); err != nil {
			return err
		}
		for c, tiles := range countries {
			for t := range tiles {
				if _, err := tx.Exec(`INSERT INTO mobility_countries VALUES (?,?,?)`, c, t.X, t.Y); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func setTiles(tx *sql.Tx, id int64, known int, tiles []XY) error {
	if _, err := tx.Exec(`DELETE FROM mobility_tiles WHERE system = ? AND known = ?`, id, known); err != nil {
		return err
	}
	for _, t := range tiles {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO mobility_tiles(system, known, x, y) VALUES (?,?,?,?)`, id, known, t.X, t.Y); err != nil {
			return err
		}
	}
	return nil
}

// MobilityTiles is the area a system was last known to operate in.
func (s *Store) MobilityTiles(ctx context.Context, id int64) (map[XY]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT x, y FROM mobility_tiles WHERE system = ? AND known = 1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[XY]bool{}
	for rows.Next() {
		var t XY
		if err := rows.Scan(&t.X, &t.Y); err != nil {
			return nil, err
		}
		out[t] = true
	}
	return out, rows.Err()
}

// SetMobilityArea remembers where a system operates, as its feeds say.
func (s *Store) SetMobilityArea(ctx context.Context, id int64, tiles []XY, next time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE mobility_systems SET next_check = ?, failures = 0 WHERE id = ?`, next.Unix(), id); err != nil {
			return err
		}
		return setTiles(tx, id, 1, tiles)
	})
}

// MobilityFailed puts off asking a feed again: ten minutes, then twice as long each time, up to two weeks.
func (s *Store) MobilityFailed(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mobility_systems SET next_check = ? + 600 * (1 << min(failures, 11)), failures = failures + 1 WHERE id = ?`,
		time.Now().Unix(), id)
	return err
}

// MobilityNear returns the systems that operate in the tiles lo..hi of zoom MobilityZoom,
// and those that might and have to be asked first.
func (s *Store) MobilityNear(ctx context.Context, lo, hi XY) (known, ask []MobilitySystem, err error) {
	known, err = s.mobilitySystems(ctx, `SELECT DISTINCT `+mobilityCols+` FROM mobility_tiles t JOIN mobility_systems s ON s.id = t.system
		WHERE t.known = 1 AND t.x BETWEEN ? AND ? AND t.y BETWEEN ? AND ?`, lo.X, hi.X, lo.Y, hi.Y)
	if err != nil {
		return nil, nil, err
	}
	const d = MobilityZoom - MobilityCountryZoom
	ask, err = s.mobilitySystems(ctx, `SELECT `+mobilityCols+` FROM mobility_systems s WHERE s.placed = 1 AND s.next_check <= ? AND (
		s.id IN (SELECT system FROM mobility_tiles WHERE known = 0 AND x BETWEEN ? AND ? AND y BETWEEN ? AND ?)
		OR (s.country IN (SELECT country FROM mobility_countries WHERE x BETWEEN ? AND ? AND y BETWEEN ? AND ?)
			AND NOT EXISTS (SELECT 1 FROM mobility_tiles WHERE system = s.id AND known = 0)))`,
		time.Now().Unix(), lo.X, hi.X, lo.Y, hi.Y, lo.X>>d, hi.X>>d, lo.Y>>d, hi.Y>>d)
	return known, ask, err
}
