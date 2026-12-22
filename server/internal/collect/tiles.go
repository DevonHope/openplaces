package collect

import (
	"encoding/json"
	"errors"
	"math"

	"openplaces/internal/store"
)

// Areas are searched in web-map tiles, so every region and view shares one grid.
// At mid latitudes a zoom 13 tile is roughly 3.5 km wide and a zoom 16 one 450 m.
const (
	minZoom = 13
	maxZoom = 16
)

func tileBBox(t store.Tile) store.BBox {
	n := math.Exp2(float64(t.Z))
	lat := func(y float64) float64 { return math.Atan(math.Sinh(math.Pi*(1-2*y/n))) * 180 / math.Pi }
	return store.BBox{MinLon: float64(t.X)/n*360 - 180, MaxLon: float64(t.X+1)/n*360 - 180,
		MinLat: lat(float64(t.Y + 1)), MaxLat: lat(float64(t.Y))}
}

func tileAt(lat, lon float64, z int) store.Tile {
	n := math.Exp2(float64(z))
	r := math.Max(-85, math.Min(85, lat)) * math.Pi / 180
	clamp := func(v float64) int { return int(math.Max(0, math.Min(n-1, math.Floor(v)))) }
	return store.Tile{Z: z, X: clamp((lon + 180) / 360 * n), Y: clamp((1 - math.Asinh(math.Tan(r))/math.Pi) / 2 * n)}
}

// countIn is len(tilesIn(b, z)) without making the tiles: a view of the world has billions.
func countIn(b store.BBox, z int) int {
	a, c := tileAt(b.MaxLat, b.MinLon, z), tileAt(b.MinLat, b.MaxLon, z)
	return max(0, c.X-a.X+1) * max(0, c.Y-a.Y+1)
}

func tilesIn(b store.BBox, z int) []store.Tile {
	a, c := tileAt(b.MaxLat, b.MinLon, z), tileAt(b.MinLat, b.MaxLon, z)
	var out []store.Tile
	for y := a.Y; y <= c.Y; y++ {
		for x := a.X; x <= c.X; x++ {
			out = append(out, store.Tile{Z: z, X: x, Y: y})
		}
	}
	return out
}

func children(t store.Tile) []store.Tile {
	x, y, z := t.X*2, t.Y*2, t.Z+1
	return []store.Tile{{Z: z, X: x, Y: y}, {Z: z, X: x + 1, Y: y}, {Z: z, X: x, Y: y + 1}, {Z: z, X: x + 1, Y: y + 1}}
}

func overlaps(a, b store.BBox) bool {
	return a.MinLon < b.MaxLon && b.MinLon < a.MaxLon && a.MinLat < b.MaxLat && b.MinLat < a.MaxLat
}

func center(b store.BBox) (lat, lon float64) {
	return (b.MinLat + b.MaxLat) / 2, (b.MinLon + b.MaxLon) / 2
}

// inOutline reports whether a point is inside any of the rings ([lon, lat] points).
func inOutline(lat, lon float64, rings [][][2]float64) bool {
	for _, r := range rings {
		in := false
		for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
			if (r[i][1] > lat) != (r[j][1] > lat) && lon < (r[j][0]-r[i][0])*(lat-r[i][1])/(r[j][1]-r[i][1])+r[i][0] {
				in = !in
			}
		}
		if in {
			return true
		}
	}
	return false
}

// touches reports whether tile box b holds any part of the area. An empty outline
// means the whole bounding box counts.
func touches(b, area store.BBox, outline [][][2]float64) bool {
	if !overlaps(b, area) {
		return false
	}
	if len(outline) == 0 {
		return true
	}
	const n = 8
	for i := 0; i <= n; i++ {
		for j := 0; j <= n; j++ {
			if inOutline(b.MinLat+(b.MaxLat-b.MinLat)*float64(i)/n, b.MinLon+(b.MaxLon-b.MinLon)*float64(j)/n, outline) {
				return true
			}
		}
	}
	for _, r := range outline {
		for _, p := range r {
			if p[0] >= b.MinLon && p[0] <= b.MaxLon && p[1] >= b.MinLat && p[1] <= b.MaxLat {
				return true
			}
		}
	}
	return false
}

// ParseOutline reads the outer rings of a GeoJSON Polygon or MultiPolygon, which
// may be wrapped in a Feature or FeatureCollection.
func ParseOutline(b []byte) ([][][2]float64, error) {
	var g struct {
		Type        string
		Features    []json.RawMessage
		Geometry    json.RawMessage
		Coordinates json.RawMessage
	}
	if err := json.Unmarshal(b, &g); err != nil {
		return nil, err
	}
	var polys [][][][2]float64
	switch {
	case len(g.Features) > 0:
		return ParseOutline(g.Features[0])
	case len(g.Geometry) > 0:
		return ParseOutline(g.Geometry)
	case g.Type == "Polygon":
		polys = make([][][][2]float64, 1)
		if err := json.Unmarshal(g.Coordinates, &polys[0]); err != nil {
			return nil, err
		}
	case g.Type == "MultiPolygon":
		if err := json.Unmarshal(g.Coordinates, &polys); err != nil {
			return nil, err
		}
	}
	var out [][][2]float64
	for _, p := range polys {
		if len(p) > 0 && len(p[0]) > 3 {
			out = append(out, p[0])
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no Polygon or MultiPolygon in the file")
	}
	return out, nil
}
