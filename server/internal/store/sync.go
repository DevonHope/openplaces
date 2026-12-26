package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
)

// What GET /sync sends: every place that was added, changed or deleted, in the order of its last
// change. place_changes has one row for each place there ever was. A place counts as changed
// only when something that is sent is different, so collecting it again costs phones nothing.
//
// sync_id tells this database from others, whose numbers mean something else.
const syncSchema = `
CREATE TABLE place_changes (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	place_id INTEGER NOT NULL UNIQUE
);
CREATE TABLE sync_id (id TEXT NOT NULL);
INSERT INTO sync_id VALUES (lower(hex(randomblob(6))));
INSERT INTO place_changes(place_id) SELECT id FROM places ORDER BY id;
CREATE TRIGGER place_added AFTER INSERT ON places BEGIN
	DELETE FROM place_changes WHERE place_id = new.id;
	INSERT INTO place_changes(place_id) VALUES (new.id);
END;
CREATE TRIGGER place_deleted AFTER DELETE ON places BEGIN
	DELETE FROM place_changes WHERE place_id = old.id;
	INSERT INTO place_changes(place_id) VALUES (old.id);
END;
CREATE TRIGGER place_changed AFTER UPDATE OF name, category, address, lat, lon, rating, review_count, price_range, detail, osm_id, prominence ON places
WHEN (old.name, old.category, old.address, old.lat, old.lon, old.rating, old.review_count, old.price_range, old.osm_id, old.prominence)
	IS NOT (new.name, new.category, new.address, new.lat, new.lon, new.rating, new.review_count, new.price_range, new.osm_id, new.prominence)
	OR old.detail IS NOT new.detail AND json_extract(old.detail, '$.categories', '$.phone', '$.website', '$.hours')
		IS NOT json_extract(new.detail, '$.categories', '$.phone', '$.website', '$.hours') BEGIN
	DELETE FROM place_changes WHERE place_id = new.id;
	INSERT INTO place_changes(place_id) VALUES (new.id);
END;
-- The address, phone, website and hours can come from OpenStreetMap.
CREATE TRIGGER place_osm_changed AFTER UPDATE OF tags ON osm_features WHEN old.tags IS NOT new.tags AND new.place_id IS NOT NULL BEGIN
	DELETE FROM place_changes WHERE place_id = new.place_id;
	INSERT INTO place_changes(place_id) VALUES (new.place_id);
END;
`

// ErrOtherDatabase means that a client's copy was made from another database, or from a newer
// state of this one, so it has to start again.
var ErrOtherDatabase = errors.New("this copy is from another database; start again")

// SyncStart turns the `after` of a client into the number that Changes wants; "" is the beginning.
func (s *Store) SyncStart(ctx context.Context, after string) (int64, error) {
	if after == "" {
		return 0, nil
	}
	id, err := s.syncID(ctx)
	if err != nil {
		return 0, err
	}
	of, number, _ := strings.Cut(after, "-")
	n, err := strconv.ParseInt(number, 10, 64)
	if err != nil || of != id || n < 0 {
		return 0, ErrOtherDatabase
	}
	last, err := lastChange(ctx, s.db)
	if err != nil {
		return 0, err
	}
	if n > last { // a backup was put back
		return 0, ErrOtherDatabase
	}
	return n, nil
}

// SyncAfter is what a client gets to go on after the change with this number.
func (s *Store) SyncAfter(ctx context.Context, seq int64) (string, error) {
	id, err := s.syncID(ctx)
	return id + "-" + strconv.FormatInt(seq, 10), err
}

func (s *Store) syncID(ctx context.Context) (id string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id FROM sync_id`).Scan(&id)
	return id, err
}

func lastChange(ctx context.Context, db *sql.DB) (n int64, err error) {
	err = db.QueryRowContext(ctx, `SELECT coalesce(max(seq), 0) FROM place_changes`).Scan(&n)
	return n, err
}

// syncLine is a place as /sync sends it; docs/API.md says what the letters stand for.
type syncLine struct {
	ID       int64    `json:"id"`
	Name     string   `json:"n"`
	Kind     *string  `json:"c,omitempty"`
	Kinds    []string `json:"k,omitempty"`
	Lat      float64  `json:"y"`
	Lon      float64  `json:"x"`
	Address  *string  `json:"a,omitempty"`
	Rating   *float64 `json:"r,omitempty"`
	Reviews  int      `json:"v,omitempty"`
	Price    *string  `json:"p,omitempty"`
	Known    int      `json:"w,omitempty"`
	Replaces *int64   `json:"o,omitempty"`
	Phone    *string  `json:"t,omitempty"`
	Website  *string  `json:"u,omitempty"`
	Hours    [][2]any `json:"h,omitempty"` // weekday, text
}

func syncLineOf(p Place) syncLine {
	const cm10 = 1e6 // more digits only make the answer longer
	l := syncLine{ID: p.ID, Name: p.Name, Kind: p.Category, Lat: math.Round(p.Lat*cm10) / cm10, Lon: math.Round(p.Lon*cm10) / cm10,
		Address: p.Address, Rating: p.Rating, Reviews: p.ReviewCount, Price: p.PriceRange, Known: p.Prominence, Replaces: p.OSMPlaceID, Phone: p.Phone, Website: p.Website}
	for _, c := range p.Categories {
		if c != deref(p.Category) {
			l.Kinds = append(l.Kinds, c)
		}
	}
	for _, h := range p.Hours {
		if d := slices.Index(weekdays, h.Day); d >= 0 && len(h.Hours) > 0 {
			l.Hours = append(l.Hours, [2]any{d + 1, strings.Join(h.Hours, ", ")})
		}
	}
	return l
}

// Changes calls f with a line of JSON for each of the next limit changes after the one numbered
// after. next is the last of them, and more tells whether there are others. f may be slow: no
// query stays open meanwhile.
func (s *Store) Changes(ctx context.Context, after int64, limit int, f func(line []byte) error) (next int64, more bool, err error) {
	type change struct{ seq, place int64 }
	var all []change
	rows, err := s.db.QueryContext(ctx, `SELECT seq, place_id FROM place_changes WHERE seq > ? ORDER BY seq LIMIT ?`, after, limit+1)
	if err != nil {
		return after, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var c change
		if err := rows.Scan(&c.seq, &c.place); err != nil {
			return after, false, err
		}
		all = append(all, c)
	}
	if err := rows.Err(); err != nil {
		return after, false, err
	}
	rows.Close()
	if len(all) > limit {
		all, more = all[:limit], true
	}
	next = after
	for part := range slices.Chunk(all, 500) {
		ids := make([]any, len(part))
		for i, c := range part {
			ids[i] = c.place
		}
		places, err := s.places(ctx, ids)
		if err != nil {
			return next, more, err
		}
		have := make(map[int64]Place, len(places))
		for _, p := range places {
			have[p.ID] = p
		}
		for _, c := range part {
			var line any = struct {
				ID   int64 `json:"id"`
				Gone bool  `json:"gone"`
			}{c.place, true}
			if p, ok := have[c.place]; ok {
				line = syncLineOf(p)
			}
			b, err := json.Marshal(line)
			if err != nil {
				return next, more, err
			}
			if err := f(b); err != nil {
				return next, more, err
			}
			next = c.seq
		}
	}
	return next, more, nil
}
