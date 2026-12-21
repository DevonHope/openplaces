// Package mvt draws lines and points as Mapbox Vector Tiles 2.1.
package mvt

import (
	"encoding/binary"
	"math"
	"slices"
)

const (
	Extent = 4096.0
	Buffer = 128.0 // drawn beyond the edge so thick lines meet across tiles
	Pixel  = Extent / 512
)

// Pt is a position in a tile, 0 to Extent each way.
type Pt struct{ X, Y float64 }

// ID names a tile.
type ID struct{ Z, X, Y int }

// Box is the tile with its buffer in degrees: west, south, east, north.
func (t ID) Box() (w, s, e, n float64) {
	all := math.Exp2(float64(t.Z))
	lon := func(px float64) float64 { return (float64(t.X)+px/Extent)/all*360 - 180 }
	lat := func(py float64) float64 {
		return math.Atan(math.Sinh(math.Pi*(1-2*(float64(t.Y)+py/Extent)/all))) * 180 / math.Pi
	}
	return lon(-Buffer), lat(Extent + Buffer), lon(Extent + Buffer), lat(-Buffer)
}

// At is where a point falls in the tile.
func (t ID) At(lat, lon float64) Pt {
	all := math.Exp2(float64(t.Z))
	s := math.Sin(lat * math.Pi / 180)
	return Pt{((lon+180)/360*all - float64(t.X)) * Extent, ((0.5-math.Log((1+s)/(1-s))/(4*math.Pi))*all - float64(t.Y)) * Extent}
}

// Length is how long a line is in tile units.
func Length(p []Pt) (l float64) {
	for i := 1; i < len(p); i++ {
		l += math.Hypot(p[i].X-p[i-1].X, p[i].Y-p[i-1].Y)
	}
	return l
}

// Join strings lines together where exactly two of them meet end to end, so that dashes
// run on and short pieces of a long lane survive at low zooms.
func Join[P comparable](lines [][]P) [][]P {
	ends := map[P][]int{}
	for i, l := range lines {
		ends[l[0]] = append(ends[l[0]], i)
		ends[l[len(l)-1]] = append(ends[l[len(l)-1]], i)
	}
	used := make([]bool, len(lines))
	var out [][]P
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

// Simplify is Douglas-Peucker: it drops points closer than tol to the line without them.
func Simplify(p []Pt, tol float64) []Pt {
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
			if d := Distance(p[i], p[a], p[b]); d > far {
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

// Distance is from p to the nearest point between a and b.
func Distance(p, a, b Pt) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	t := 0.0
	if l := dx*dx + dy*dy; l > 0 {
		t = min(max(((p.X-a.X)*dx+(p.Y-a.Y)*dy)/l, 0), 1)
	}
	return math.Hypot(p.X-a.X-t*dx, p.Y-a.Y-t*dy)
}

// clip cuts a line to the tile and its buffer (Liang-Barsky), which may leave several parts.
func clip(p []Pt) (out [][]Pt) {
	const lo, hi = -Buffer, Extent + Buffer
	var part []Pt
	flush := func() {
		if len(part) > 1 {
			out = append(out, part)
		}
		part = nil
	}
	for i := 1; i < len(p); i++ {
		a, b := p[i-1], p[i]
		t0, t1 := 0.0, 1.0
		dx, dy := b.X-a.X, b.Y-a.Y
		in := true
		for _, e := range [][2]float64{{-dx, a.X - lo}, {dx, hi - a.X}, {-dy, a.Y - lo}, {dy, hi - a.Y}} {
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
			part = []Pt{{a.X + t0*dx, a.Y + t0*dy}}
		}
		part = append(part, Pt{a.X + t1*dx, a.Y + t1*dy})
		if t1 < 1 {
			flush()
		}
	}
	flush()
	return out
}

// ---------------------------------------------------------------- encoding

// Prop is one property of a feature: a string, an int or a bool.
type Prop struct {
	Key   string
	Value any
}

// Layer collects the features of one layer.
type Layer struct {
	name     string
	features []byte
	keys     []string
	values   [][]byte
	keyAt    map[string]int
	valueAt  map[string]int
}

func NewLayer(name string) *Layer {
	return &Layer{name: name, keyAt: map[string]int{}, valueAt: map[string]int{}}
}

func zigzag(v int) uint32 { return uint32(v<<1) ^ uint32(v>>31) }

func whole(p Pt) [2]int { return [2]int{int(math.Round(p.X)), int(math.Round(p.Y))} }

// Lines adds one feature made of lines, cut to the tile.
func (l *Layer) Lines(lines [][]Pt, props ...Prop) {
	var geom []uint32
	var at [2]int
	for _, line := range lines {
		for _, part := range clip(line) {
			var ps [][2]int
			for _, p := range part {
				if q := whole(p); len(ps) == 0 || ps[len(ps)-1] != q {
					ps = append(ps, q)
				}
			}
			if len(ps) < 2 {
				continue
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
		}
	}
	if len(geom) > 0 {
		l.add(2, geom, props)
	}
}

// Point adds a point if it lies in the tile itself, so that it is in one tile only.
func (l *Layer) Point(p Pt, props ...Prop) {
	if p.X < 0 || p.Y < 0 || p.X >= Extent || p.Y >= Extent {
		return
	}
	q := whole(p)
	l.add(1, []uint32{1 | 1<<3, zigzag(q[0]), zigzag(q[1])}, props)
}

func (l *Layer) add(kind uint64, geom []uint32, props []Prop) {
	var tags, g []byte
	for _, p := range props {
		k, ok := l.keyAt[p.Key]
		if !ok {
			k = len(l.keys)
			l.keyAt[p.Key], l.keys = k, append(l.keys, p.Key)
		}
		var b []byte
		switch v := p.Value.(type) {
		case string:
			b = field(nil, 1, []byte(v))
		case int:
			b = number(nil, 6, uint64(v<<1)^uint64(v>>63))
		case bool:
			b = number(nil, 7, map[bool]uint64{true: 1}[v])
		}
		v, ok := l.valueAt[string(b)]
		if !ok {
			v = len(l.values)
			l.valueAt[string(b)], l.values = v, append(l.values, b)
		}
		tags = binary.AppendUvarint(binary.AppendUvarint(tags, uint64(k)), uint64(v))
	}
	for _, v := range geom {
		g = binary.AppendUvarint(g, uint64(v))
	}
	f := number(field(nil, 2, tags), 3, kind)
	l.features = field(l.features, 2, field(f, 4, g))
}

// Encode puts the layers that hold something into a tile; it is empty when none does.
func Encode(layers ...*Layer) []byte {
	var out []byte
	for _, l := range layers {
		if len(l.features) == 0 {
			continue
		}
		b := append(field(nil, 1, []byte(l.name)), l.features...)
		for _, k := range l.keys {
			b = field(b, 3, []byte(k))
		}
		for _, v := range l.values {
			b = field(b, 4, v)
		}
		b = number(number(b, 5, uint64(Extent)), 15, 2) // size, version
		out = field(out, 3, b)
	}
	return out
}

func field(b []byte, n int, data []byte) []byte { // length-delimited protobuf field
	b = binary.AppendUvarint(b, uint64(n<<3|2))
	b = binary.AppendUvarint(b, uint64(len(data)))
	return append(b, data...)
}

func number(b []byte, n int, v uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(b, uint64(n<<3)), v)
}
