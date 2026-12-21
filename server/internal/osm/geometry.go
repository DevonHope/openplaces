package osm

import (
	"cmp"
	"math"
	"slices"
)

// Box is a rectangle in degrees.
type Box struct{ MinLon, MinLat, MaxLon, MaxLat float64 }

func (b Box) contains(lat, lon float64) bool {
	return lat >= b.MinLat && lat <= b.MaxLat && lon >= b.MinLon && lon <= b.MaxLon
}

func (b *Box) add(p point) {
	b.MinLon, b.MaxLon = min(b.MinLon, p.lon), max(b.MaxLon, p.lon)
	b.MinLat, b.MaxLat = min(b.MinLat, p.lat), max(b.MaxLat, p.lat)
}

var noBox = Box{180, 90, -180, -90}

// Meters is the distance from a point to the box, 0 inside it.
func (b Box) Meters(lat, lon float64) float64 {
	return meters(point{lat, lon}, point{min(max(lat, b.MinLat), b.MaxLat), min(max(lon, b.MinLon), b.MaxLon)})
}

// Area is the part of the world to import: a box, cut by an outline if there is one.
type Area struct {
	Box     Box
	Outline [][][2]float64 // rings of lon, lat
}

func (a Area) contains(lat, lon float64) bool {
	if !a.Box.contains(lat, lon) {
		return false
	}
	if len(a.Outline) == 0 {
		return true
	}
	for _, r := range a.Outline {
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

type point struct{ lat, lon float64 }

const metersPerDegree = 111195

// meters is accurate enough for the few kilometres it is used on.
func meters(a, b point) float64 {
	return math.Hypot(a.lat-b.lat, (a.lon-b.lon)*math.Cos(a.lat*math.Pi/180)) * metersPerDegree
}

// ringArea gives the size in m² and the centre of a closed ring.
func ringArea(r []point) (float64, point) {
	if len(r) < 3 {
		return 0, point{}
	}
	// Work relative to the first point, or small shapes drown in rounding errors.
	o, k := r[0], math.Cos(r[0].lat*math.Pi/180)
	var sum, x, y float64
	for i := range r {
		a, b := r[i], r[(i+1)%len(r)]
		ax, ay, bx, by := a.lon-o.lon, a.lat-o.lat, b.lon-o.lon, b.lat-o.lat
		c := ax*by - bx*ay
		sum += c
		x += (ax + bx) * c
		y += (ay + by) * c
	}
	if sum == 0 {
		return 0, o
	}
	return math.Abs(sum) / 2 * k * metersPerDegree * metersPerDegree, point{o.lat + y/(3*sum), o.lon + x/(3*sum)}
}

// labelPoint is a point well inside the shape: its centre, or when that falls
// outside (a crescent, a lake around an island) the middle of the widest part at
// the centre's height. It stays between the two longitudes.
func labelPoint(center point, rings [][]point, west, east float64) point {
	var cross []float64
	for _, r := range rings {
		for i := range r {
			a, b := r[i], r[(i+1)%len(r)]
			if (a.lat > center.lat) != (b.lat > center.lat) {
				cross = append(cross, a.lon+(b.lon-a.lon)*(center.lat-a.lat)/(b.lat-a.lat))
			}
		}
	}
	slices.Sort(cross)
	best, width := center, 0.0
	for i := 0; i+1 < len(cross); i += 2 {
		a, b := max(cross[i], west), min(cross[i+1], east)
		if center.lon >= a && center.lon <= b {
			return center
		}
		if b-a > width {
			best, width = point{center.lat, (a + b) / 2}, b-a
		}
	}
	return best
}

// joinRings puts ways end to end into rings. Ones that stay open, because the
// extract cuts them off, are closed by a straight line.
func joinRings(ways [][]int64) [][]int64 {
	at := map[int64][]int{} // end node -> ways
	for i, w := range ways {
		if len(w) > 1 {
			at[w[0]] = append(at[w[0]], i)
			at[w[len(w)-1]] = append(at[w[len(w)-1]], i)
		}
	}
	used := make([]bool, len(ways))
	var out [][]int64
	for i, w := range ways {
		if used[i] || len(w) < 2 {
			continue
		}
		used[i] = true
		ring := slices.Clone(w)
		for ring[0] != ring[len(ring)-1] {
			end, grew := ring[len(ring)-1], false
			for _, j := range at[end] {
				if used[j] {
					continue
				}
				used[j], grew = true, true
				next := slices.Clone(ways[j])
				if next[0] != end {
					slices.Reverse(next)
				}
				ring = append(ring, next[1:]...)
				break
			}
			if !grew {
				break
			}
		}
		out = append(out, ring)
	}
	return out
}

// coords finds node positions by id. A city has many millions of nodes, so they
// are kept small and sorted; index narrows the search.
type coords struct {
	at    []located
	base  point
	index []uint32 // first entry with id>>coordShift >= i
}

type located struct {
	id       int64
	lat, lon float32 // from base, precise to a few centimetres
}

const coordShift = 12

func (b point) locate(n node) located {
	return located{n.id, float32(n.lat - b.lat), float32(n.lon - b.lon)}
}

func newCoords(parts [][]located, base point) *coords {
	c := &coords{base: base, at: slices.Concat(parts...)}
	slices.SortFunc(c.at, func(a, b located) int { return cmp.Compare(a.id, b.id) })
	if n := len(c.at); n > 0 {
		c.index = make([]uint32, c.at[n-1].id>>coordShift+2)
		i := 0
		for p := range c.index {
			for i < n && c.at[i].id>>coordShift < int64(p) {
				i++
			}
			c.index[p] = uint32(i)
		}
	}
	return c
}

func (c *coords) get(id int64) (point, bool) {
	p := id >> coordShift
	if p < 0 || p+1 >= int64(len(c.index)) {
		return point{}, false
	}
	part := c.at[c.index[p]:c.index[p+1]]
	i, ok := slices.BinarySearchFunc(part, id, func(l located, id int64) int { return cmp.Compare(l.id, id) })
	if !ok {
		return point{}, false
	}
	return point{c.base.lat + float64(part[i].lat), c.base.lon + float64(part[i].lon)}, true
}
