// Package bikelanes draws the bike lanes from OpenStreetMap as vector tiles.
package bikelanes

import (
	"context"
	"encoding/binary"
	"math"
	"slices"

	"openplaces/internal/osm"
	"openplaces/internal/store"
)

const (
	MinZoom = 9
	MaxZoom = 15 // clients enlarge these when zoomed in further
	extent  = 4096.0
	buffer  = 128.0 // drawn beyond the edge so thick lines meet across tiles
	pixel   = extent / 512
)

// The order is the drawing order: the best protected on top.
var classes = []string{osm.Path, osm.Shared, osm.Painted, osm.Trail, osm.Protected}

// fromZoom keeps a view of a whole region readable.
var fromZoom = map[string]int{osm.Protected: MinZoom, osm.Trail: MinZoom, osm.Painted: 11, osm.Shared: 12, osm.Path: 13}

type pt struct{ x, y float64 }

// Tile draws the lanes in one map tile as a Mapbox Vector Tile with one layer, "lanes",
// whose features have a "class". It is empty when there is nothing.
func Tile(ctx context.Context, st *store.Store, z, x, y int) ([]byte, error) {
	if z < MinZoom {
		return nil, nil
	}
	n := math.Exp2(float64(z))
	lon := func(px float64) float64 { return (float64(x)+px/extent)/n*360 - 180 }
	lat := func(py float64) float64 {
		return math.Atan(math.Sinh(math.Pi*(1-2*(float64(y)+py/extent)/n))) * 180 / math.Pi
	}
	lanes, err := st.BikeLanes(ctx, store.BBox{MinLon: lon(-buffer), MinLat: lat(extent + buffer), MaxLon: lon(extent + buffer), MaxLat: lat(-buffer)})
	if err != nil {
		return nil, err
	}
	byClass := map[string][][]osm.LanePoint{}
	for _, l := range lanes {
		if z >= fromZoom[l.Class] {
			byClass[l.Class] = append(byClass[l.Class], l.Line)
		}
	}
	tolerance, shortest := pixel/2, 0.0
	if z == MaxZoom {
		tolerance = 1 // it gets enlarged
	} else if z < 13 {
		shortest = 4 * pixel
	}
	var feats [][]byte
	for i, c := range classes {
		var geom []uint32
		var at [2]int
		for _, line := range join(byClass[c]) {
			ps := make([]pt, len(line))
			length := 0.0
			for j, p := range line {
				s := math.Sin(float64(p.Lat) / 1e6 * math.Pi / 180)
				ps[j] = pt{((float64(p.Lon)/1e6+180)/360*n - float64(x)) * extent, ((0.5-math.Log((1+s)/(1-s))/(4*math.Pi))*n - float64(y)) * extent}
				if j > 0 {
					length += math.Hypot(ps[j].x-ps[j-1].x, ps[j].y-ps[j-1].y)
				}
			}
			if length < shortest {
				continue
			}
			for _, part := range clip(simplify(ps, tolerance)) {
				geom, at = appendLine(geom, at, part)
			}
		}
		if len(geom) > 0 {
			feats = append(feats, feature(i, geom))
		}
	}
	if len(feats) == 0 {
		return nil, nil
	}
	return encode(feats), nil
}

// join strings lines together where exactly two of them meet end to end, so that dashes
// run on and short pieces of a long lane survive at low zooms.
func join(lines [][]osm.LanePoint) [][]osm.LanePoint {
	ends := map[osm.LanePoint][]int{}
	for i, l := range lines {
		ends[l[0]] = append(ends[l[0]], i)
		ends[l[len(l)-1]] = append(ends[l[len(l)-1]], i)
	}
	used := make([]bool, len(lines))
	var out [][]osm.LanePoint
	for i := range lines {
		if used[i] {
			continue
		}
		used[i] = true
		l := slices.Clone(lines[i])
		for range 2 { // forward, then turned round to do the other end
			for {
				tail := l[len(l)-1]
				at := ends[tail]
				if len(at) != 2 {
					break
				}
				k := at[0]
				if used[k] {
					k = at[1]
				}
				if used[k] {
					break
				}
				used[k] = true
				next := slices.Clone(lines[k])
				if next[0] != tail {
					slices.Reverse(next)
				}
				l = append(l, next[1:]...)
			}
			slices.Reverse(l)
		}
		out = append(out, l)
	}
	return out
}

// simplify is Douglas-Peucker: it drops points closer than tol to the line without them.
func simplify(p []pt, tol float64) []pt {
	if len(p) < 3 {
		return p
	}
	keep := make([]bool, len(p))
	keep[0], keep[len(p)-1] = true, true
	stack := [][2]int{{0, len(p) - 1}}
	for len(stack) > 0 {
		a, b := stack[len(stack)-1][0], stack[len(stack)-1][1]
		stack = stack[:len(stack)-1]
		far, at := tol, -1
		for i := a + 1; i < b; i++ {
			if d := distance(p[i], p[a], p[b]); d > far {
				far, at = d, i
			}
		}
		if at > 0 {
			keep[at] = true
			stack = append(stack, [2]int{a, at}, [2]int{at, b})
		}
	}
	out := p[:0:0]
	for i, k := range keep {
		if k {
			out = append(out, p[i])
		}
	}
	return out
}

func distance(p, a, b pt) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	t := 0.0
	if l := dx*dx + dy*dy; l > 0 {
		t = min(max(((p.x-a.x)*dx+(p.y-a.y)*dy)/l, 0), 1)
	}
	return math.Hypot(p.x-a.x-t*dx, p.y-a.y-t*dy)
}

// clip cuts a line to the tile and its buffer (Liang-Barsky), which may leave several parts.
func clip(p []pt) (out [][]pt) {
	const lo, hi = -buffer, extent + buffer
	var part []pt
	flush := func() {
		if len(part) > 1 {
			out = append(out, part)
		}
		part = nil
	}
	for i := 1; i < len(p); i++ {
		a, b := p[i-1], p[i]
		t0, t1 := 0.0, 1.0
		dx, dy := b.x-a.x, b.y-a.y
		in := true
		for _, e := range [][2]float64{{-dx, a.x - lo}, {dx, hi - a.x}, {-dy, a.y - lo}, {dy, hi - a.y}} {
			switch {
			case e[0] == 0:
				in = in && e[1] >= 0
			case e[0] < 0:
				t0 = max(t0, e[1]/e[0])
			default:
				t1 = min(t1, e[1]/e[0])
			}
		}
		if !in || t0 >= t1 {
			flush()
			continue
		}
		if t0 > 0 || len(part) == 0 {
			flush()
			part = []pt{{a.x + t0*dx, a.y + t0*dy}}
		}
		part = append(part, pt{a.x + t1*dx, a.y + t1*dy})
		if t1 < 1 {
			flush()
		}
	}
	flush()
	return out
}

// ---------------------------------------------------------------- Mapbox Vector Tile 2.1

func zigzag(v int) uint32 { return uint32(v<<1) ^ uint32(v>>31) }

func appendLine(geom []uint32, at [2]int, line []pt) ([]uint32, [2]int) {
	var ps [][2]int
	for _, p := range line {
		q := [2]int{int(math.Round(p.x)), int(math.Round(p.y))}
		if len(ps) == 0 || ps[len(ps)-1] != q {
			ps = append(ps, q)
		}
	}
	if len(ps) < 2 {
		return geom, at
	}
	for i, q := range ps {
		if i == 0 {
			geom = append(geom, 1|1<<3) // MoveTo, once
		} else if i == 1 {
			geom = append(geom, 2|uint32(len(ps)-1)<<3) // LineTo, for the rest
		}
		geom = append(geom, zigzag(q[0]-at[0]), zigzag(q[1]-at[1]))
		at = q
	}
	return geom, at
}

func field(b []byte, n int, data []byte) []byte { // length-delimited protobuf field
	b = binary.AppendUvarint(b, uint64(n<<3|2))
	b = binary.AppendUvarint(b, uint64(len(data)))
	return append(b, data...)
}

func number(b []byte, n int, v uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(b, uint64(n<<3)), v)
}

func feature(class int, geom []uint32) []byte {
	var g []byte
	for _, v := range geom {
		g = binary.AppendUvarint(g, uint64(v))
	}
	f := field(nil, 2, []byte{0, byte(class)}) // tags: key 0, value class
	f = number(f, 3, 2)                        // LINESTRING
	return field(f, 4, g)
}

func encode(feats [][]byte) []byte {
	l := field(nil, 1, []byte("lanes"))
	for _, f := range feats {
		l = field(l, 2, f)
	}
	l = field(l, 3, []byte("class"))
	for _, c := range classes {
		l = field(l, 4, field(nil, 1, []byte(c)))
	}
	l = number(l, 5, uint64(extent))
	l = number(l, 15, 2) // version
	return field(nil, 3, l)
}
