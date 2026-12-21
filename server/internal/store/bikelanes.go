package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"slices"
	"time"

	"openplaces/internal/osm"
)

// Bike lanes come in with the OpenStreetMap places of an area. A new import is written
// next to the old one, in small steps, and shown by one change of osm_areas.lanes_run.
const osmLaneSchema = `
CREATE TABLE IF NOT EXISTS osm_lanes (
	id    INTEGER PRIMARY KEY,
	run   INTEGER NOT NULL, -- shown when an area has this lanes_run
	area  TEXT NOT NULL,
	way   INTEGER NOT NULL, -- in OpenStreetMap; where areas overlap it is there twice
	class TEXT NOT NULL,
	line  BLOB NOT NULL     -- see packLine
);
CREATE INDEX IF NOT EXISTS osm_lanes_area ON osm_lanes(area, run);
CREATE VIRTUAL TABLE IF NOT EXISTS osm_lane_boxes USING rtree(id, min_lon, max_lon, min_lat, max_lat);
`

const laneBatch = 2000 // rows per transaction; they are small and nothing else is looked up

func packLine(l []osm.LanePoint) []byte { // differences between points as varints
	var b []byte
	var last osm.LanePoint
	for _, p := range l {
		b = binary.AppendVarint(binary.AppendVarint(b, int64(p.Lon-last.Lon)), int64(p.Lat-last.Lat))
		last = p
	}
	return b
}

func unpackLine(b []byte) []osm.LanePoint {
	var out []osm.LanePoint
	var last osm.LanePoint
	for len(b) > 0 {
		x, n := binary.Varint(b)
		if n <= 0 {
			break
		}
		y, m := binary.Varint(b[n:])
		if m <= 0 {
			break
		}
		b = b[n+m:]
		last = osm.LanePoint{Lon: last.Lon + int32(x), Lat: last.Lat + int32(y)}
		out = append(out, last)
	}
	return out
}

// ReplaceBikeLanes makes lanes the bike lanes of an imported area. Until all of them are in,
// and if it is interrupted, the ones from the import before stay.
func (s *Store) ReplaceBikeLanes(ctx context.Context, area string, lanes []osm.Lane) error {
	run := time.Now().UnixNano()
	if err := s.dropLanes(ctx, area); err != nil { // of an interrupted import
		return err
	}
	for part := range slices.Chunk(lanes, laneBatch) {
		if err := s.osmStep(ctx, func(tx *sql.Tx) error {
			add, err := tx.Prepare(`INSERT INTO osm_lanes(run, area, way, class, line) VALUES (?,?,?,?,?)`)
			if err != nil {
				return err
			}
			defer add.Close()
			addBox, err := tx.Prepare(`INSERT INTO osm_lane_boxes VALUES (?,?,?,?,?)`)
			if err != nil {
				return err
			}
			defer addBox.Close()
			for _, l := range part {
				lo, hi := l.Line[0], l.Line[0]
				for _, p := range l.Line {
					lo = osm.LanePoint{Lon: min(lo.Lon, p.Lon), Lat: min(lo.Lat, p.Lat)}
					hi = osm.LanePoint{Lon: max(hi.Lon, p.Lon), Lat: max(hi.Lat, p.Lat)}
				}
				res, err := add.Exec(run, area, l.ID, l.Class, packLine(l.Line))
				if err != nil {
					return err
				}
				id, err := res.LastInsertId()
				if err != nil {
					return err
				}
				if _, err := addBox.Exec(id, float64(lo.Lon)/1e6, float64(hi.Lon)/1e6, float64(lo.Lat)/1e6, float64(hi.Lat)/1e6); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	if err := s.osmStep(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE osm_areas SET lanes_run = ? WHERE name = ?`, run, area)
		return err
	}); err != nil {
		return err
	}
	return s.dropLanes(ctx, area)
}

// dropLanes deletes the lanes of an area that are not shown.
func (s *Store) dropLanes(ctx context.Context, area string) error {
	for gone := int64(1); gone > 0; {
		if err := s.osmStep(ctx, func(tx *sql.Tx) error {
			const old = `(SELECT id FROM osm_lanes WHERE area = ?1 AND run <> (SELECT lanes_run FROM osm_areas WHERE name = ?1) ORDER BY id LIMIT ?2)`
			if _, err := tx.Exec(`DELETE FROM osm_lane_boxes WHERE id IN `+old, area, laneBatch); err != nil {
				return err
			}
			res, err := tx.Exec(`DELETE FROM osm_lanes WHERE id IN `+old, area, laneBatch)
			if err != nil {
				return err
			}
			gone, err = res.RowsAffected()
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// BikeLanes returns the lanes that touch box.
func (s *Store) BikeLanes(ctx context.Context, box BBox) ([]osm.Lane, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT l.way, l.class, l.line FROM osm_lane_boxes b JOIN osm_lanes l ON l.id = b.id
		JOIN osm_areas a ON a.name = l.area AND a.lanes_run = l.run
		WHERE b.max_lon >= ? AND b.min_lon <= ? AND b.max_lat >= ? AND b.min_lat <= ? ORDER BY l.way`, box.MinLon, box.MaxLon, box.MinLat, box.MaxLat)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []osm.Lane
	for rows.Next() {
		var l osm.Lane
		var b []byte
		if err := rows.Scan(&l.ID, &l.Class, &b); err != nil {
			return nil, err
		}
		if len(out) > 0 && out[len(out)-1].ID == l.ID { // the same way from an area next to it
			continue
		}
		l.Line = unpackLine(b)
		out = append(out, l)
	}
	return out, rows.Err()
}
