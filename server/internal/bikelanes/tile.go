// Package bikelanes draws the bike lanes from OpenStreetMap as vector tiles.
package bikelanes

import (
	"context"

	"openplaces/internal/mvt"
	"openplaces/internal/osm"
	"openplaces/internal/store"
)

const (
	MinZoom = 9
	MaxZoom = 15 // clients enlarge these when zoomed in further
)

// The order is the drawing order: the best protected on top.
var classes = []string{osm.Path, osm.Shared, osm.Painted, osm.Trail, osm.Protected}

// fromZoom keeps a view of a whole region readable.
var fromZoom = map[string]int{osm.Protected: MinZoom, osm.Trail: MinZoom, osm.Painted: 11, osm.Shared: 12, osm.Path: 13}

// Tile draws the lanes in one map tile as a Mapbox Vector Tile with one layer, "lanes",
// whose features have a "class". It is empty when there is nothing.
func Tile(ctx context.Context, st *store.Store, id mvt.ID) ([]byte, error) {
	if id.Z < MinZoom {
		return nil, nil
	}
	west, south, east, north := id.Box()
	lanes, err := st.BikeLanes(ctx, store.BBox{MinLon: west, MinLat: south, MaxLon: east, MaxLat: north})
	if err != nil {
		return nil, err
	}
	byClass := map[string][][]osm.LanePoint{}
	for _, l := range lanes {
		if id.Z >= fromZoom[l.Class] {
			byClass[l.Class] = append(byClass[l.Class], l.Line)
		}
	}
	tolerance, shortest := mvt.Pixel/2, 0.0
	if id.Z == MaxZoom {
		tolerance = 1 // it gets enlarged
	} else if id.Z < 13 {
		shortest = 4 * mvt.Pixel
	}
	layer := mvt.NewLayer("lanes")
	for _, c := range classes {
		var lines [][]mvt.Pt
		for _, line := range mvt.Join(byClass[c]) {
			ps := make([]mvt.Pt, len(line))
			for j, p := range line {
				ps[j] = id.At(float64(p.Lat)/1e6, float64(p.Lon)/1e6)
			}
			if mvt.Length(ps) >= shortest {
				lines = append(lines, mvt.Simplify(ps, tolerance))
			}
		}
		layer.Lines(lines, mvt.Prop{Key: "class", Value: c})
	}
	return mvt.Encode(layer), nil
}
