package osm

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// ---------------------------------------------------------------- a tiny PBF writer

type pb struct{ bytes.Buffer }

func (b *pb) uint(v uint64)           { b.Write(binary.AppendUvarint(nil, v)) }
func (b *pb) num(field int, v uint64) { b.uint(uint64(field) << 3); b.uint(v) }
func (b *pb) sub(field int, v []byte) {
	b.uint(uint64(field)<<3 | 2)
	b.uint(uint64(len(v)))
	b.Write(v)
}
func zig(v int64) uint64 { return uint64(v<<1) ^ uint64(v>>63) }
func deltas(v ...int64) []byte {
	var b pb
	last := int64(0)
	for _, x := range v {
		b.uint(zig(x - last))
		last = x
	}
	return b.Bytes()
}
func list(v ...uint64) []byte {
	var b pb
	for _, x := range v {
		b.uint(x)
	}
	return b.Bytes()
}

type extract struct {
	strings []string
	group   pb
}

func (e *extract) str(s string) uint64 {
	if i := slices.Index(e.strings, s); i >= 0 {
		return uint64(i)
	}
	e.strings = append(e.strings, s)
	return uint64(len(e.strings) - 1)
}

func (e *extract) tagged(o *pb, tags []string) {
	var k, v []uint64
	for i := 0; i < len(tags); i += 2 {
		k, v = append(k, e.str(tags[i])), append(v, e.str(tags[i+1]))
	}
	o.sub(2, list(k...))
	o.sub(3, list(v...))
}

func deg(f float64) int64 { return int64(f * 1e7) }

// nodes writes dense nodes: id, lat, lon and tags each.
func (e *extract) nodes(ids []int64, at [][2]float64, tags [][]string) {
	var lat, lon, when []int64
	var kv []uint64
	for i := range ids {
		lat, lon, when = append(lat, deg(at[i][0])), append(lon, deg(at[i][1])), append(when, 1700000000)
		if tags != nil {
			for _, t := range tags[i] {
				kv = append(kv, e.str(t))
			}
		}
		kv = append(kv, 0)
	}
	var d, info pb
	info.sub(2, deltas(when...))
	d.sub(1, deltas(ids...))
	d.sub(5, info.Bytes())
	d.sub(8, deltas(lat...))
	d.sub(9, deltas(lon...))
	d.sub(10, list(kv...))
	e.group.sub(2, d.Bytes())
}

func (e *extract) way(id int64, refs []int64, tags ...string) {
	var w pb
	w.num(1, uint64(id))
	e.tagged(&w, tags)
	w.sub(8, deltas(refs...))
	e.group.sub(3, w.Bytes())
}

func (e *extract) relation(id int64, ways []int64, roles []string, tags ...string) {
	var r pb
	r.num(1, uint64(id))
	e.tagged(&r, tags)
	var rs, kinds []uint64
	for _, x := range roles {
		rs, kinds = append(rs, e.str(x)), append(kinds, 1)
	}
	r.sub(8, list(rs...))
	r.sub(9, deltas(ways...))
	r.sub(10, list(kinds...))
	e.group.sub(4, r.Bytes())
}

func (e *extract) write(t *testing.T) string {
	t.Helper()
	var out bytes.Buffer
	blob := func(kind string, raw []byte) {
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		zw.Write(raw)
		zw.Close()
		var b, h pb
		b.num(2, uint64(len(raw)))
		b.sub(3, z.Bytes())
		h.sub(1, []byte(kind))
		h.num(3, uint64(b.Len()))
		binary.Write(&out, binary.BigEndian, uint32(h.Len()))
		out.Write(h.Bytes())
		out.Write(b.Bytes())
	}
	var head pb
	head.sub(4, []byte("OsmSchema-V0.6"))
	head.sub(4, []byte("DenseNodes"))
	head.num(32, 1700000000)
	blob("OSMHeader", head.Bytes())
	var strs, data pb
	for _, s := range e.strings {
		strs.sub(1, []byte(s))
	}
	data.sub(1, strs.Bytes())
	data.sub(2, e.group.Bytes())
	blob("OSMData", data.Bytes())
	path := filepath.Join(t.TempDir(), "x.osm.pbf")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

var springfield = Area{Box: Box{-0.2, 51.4, 0, 51.6}}

func TestReadNodesWaysAndRelations(t *testing.T) {
	e := &extract{strings: []string{""}}
	e.nodes([]int64{1, 2, 3, 4}, [][2]float64{{51.5, -0.1}, {51.51, -0.1}, {51.52, -0.1}, {52.5, -0.1}}, [][]string{
		{"shop", "bakery", "name", "Example Bakery"}, {"amenity", "bench", "name", "Bench"}, {"amenity", "toilets"}, {"shop", "bakery", "name", "Too far"}})
	// A square park of about 1 km, and a lake in two half rings of which one leaves the area.
	e.nodes([]int64{10, 11, 12, 13}, [][2]float64{{51.45, -0.15}, {51.45, -0.14}, {51.459, -0.14}, {51.459, -0.15}}, nil)
	e.nodes([]int64{20, 21, 22, 23}, [][2]float64{{51.55, -0.05}, {51.55, 0.02}, {51.57, 0.02}, {51.57, -0.05}}, nil)
	e.way(100, []int64{10, 11, 12, 13, 10}, "leisure", "park", "name", "Example Park")
	e.way(200, []int64{20, 21, 22})
	e.way(201, []int64{20, 23, 22})
	e.relation(300, []int64{200, 201}, []string{"outer", "outer"}, "type", "multipolygon", "natural", "water", "name", "Example Lake")
	got, _, head, err := Read(e.write(t), springfield)
	if err != nil {
		t.Fatal(err)
	}
	if head.Time.Unix() != 1700000000 {
		t.Errorf("data time %v", head.Time)
	}
	by := map[string]Feature{}
	for _, f := range got {
		by[f.Name] = f
	}
	if len(got) != 4 {
		t.Fatalf("want bakery, toilet, park and lake, got %+v", got)
	}
	if f := by["Example Bakery"]; f.Kind.Category != "Bakery" || f.String() != "node/1" || !f.Edited.Equal(time.Unix(1700000000, 0)) {
		t.Errorf("bakery: %+v", f)
	}
	if by["Public toilet"].OSMID != 3 {
		t.Error("a public toilet needs no name")
	}
	if f := by["Example Park"]; f.Size < 600_000 || f.Size > 800_000 || f.Kind.Weight < 1500 || f.Lat < 51.454 || f.Lat > 51.455 {
		t.Errorf("park: %+v", f)
	}
	if f := by["Example Lake"]; f.String() != "relation/300" || f.Kind.Category != "Lake" || f.Lon < -0.02 || f.Lon > -0.01 {
		t.Errorf("lake: %+v", f)
	}
}

func TestReadRejectsDamagedFiles(t *testing.T) {
	e := &extract{strings: []string{""}}
	e.nodes([]int64{1}, [][2]float64{{51.5, -0.1}}, [][]string{{"shop", "bakery", "name", "Example"}})
	path := e.write(t)
	good, _ := os.ReadFile(path)
	for cut := 1; cut < len(good); cut += 3 {
		os.WriteFile(path, good[:cut], 0o600)
		if _, _, _, err := Read(path, springfield); err == nil && cut > 60 {
			// Cutting exactly between two blocks leaves a valid, shorter file.
			if f, _, _, _ := Read(path, springfield); len(f) > 0 {
				t.Fatalf("a file cut at %d still gave places", cut)
			}
		}
	}
	for i := range good { // must never panic
		bad := slices.Clone(good)
		bad[i] ^= 0x55
		os.WriteFile(path, bad, 0o600)
		Read(path, springfield)
	}
}

func TestLabelPointLiesInside(t *testing.T) {
	// A U shape: its centre of gravity is in the gap.
	u := []point{{0, 0}, {0, 3}, {3, 3}, {3, 2}, {0.5, 2}, {0.5, 1}, {3, 1}, {3, 0}}
	_, c := ringArea(u)
	p := labelPoint(c, [][]point{u}, -180, 180)
	if p.lon > 1 && p.lon < 2 {
		t.Errorf("label at %v is in the gap", p)
	}
}

func TestParseHours(t *testing.T) {
	for in, want := range map[string][2]string{ // Monday, Sunday
		"Mo-Fr 09:00-17:00; Sa 10:00-14:00; Su off": {"9\u202fam–5\u202fpm", "Closed"},
		"24/7":                             {"Open 24 hours", "Open 24 hours"},
		"11:30-02:00":                      {"11:30\u202fam–2\u202fam", "11:30\u202fam–2\u202fam"},
		"Mo-Su,PH 07:00-11:00,17:00-22:00": {"7–11\u202fam", "7–11\u202fam"},
		"Mo-Sa 09:00-17:00, Su 12:00-16:00; PH off": {"9\u202fam–5\u202fpm", "12–4\u202fpm"},
	} {
		w, ok := ParseHours(in)
		if !ok || Text(w[0])[0] != want[0] || Text(w[6])[0] != want[1] {
			t.Errorf("%q: %v %q %q", in, ok, Text(w[0]), Text(w[6]))
		}
		if back, ok := ParseText(Text(w[0])); !ok || !slices.Equal(back, w[0]) {
			t.Errorf("%q does not read back: %v %v", in, back, w[0])
		}
	}
	for _, in := range []string{"", "sunrise-sunset", "Apr-Oct 09:00-17:00", "Mo-Fr 09:00+", "by appointment", "open", "Mo 25:00-26:00", "PH off", "Mo-Fr"} {
		if _, ok := ParseHours(in); ok {
			t.Errorf("%q should not be understood", in)
		}
	}
}

// ---------------------------------------------------------------- matching

func feature(id int64, name string, meters float64, tags ...string) *Item {
	m := map[string]string{"name": name}
	for i := 0; i < len(tags); i += 2 {
		m[tags[i]] = tags[i+1]
	}
	lat := 51.5 + meters/metersPerDegree
	r := findRule(m)
	return FeatureItem(id, lat, -0.1, Box{-0.1, lat, -0.1, lat}, r.Group, name, m)
}

func listing(name, category string) *Item {
	return PlaceItem(1, 51.5, -0.1, name, []string{category}, "+44 20 7946 0000", "12 Example Street, Springfield")
}

func TestCompare(t *testing.T) {
	cafe := []string{"amenity", "cafe"}
	for _, c := range []struct {
		f    *Item
		p    *Item
		fits bool
	}{
		{feature(1, "Café Crème", 20, cafe...), listing("Cafe Creme", "Coffee shop"), true},
		{feature(1, "Bella", 20, "amenity", "restaurant"), listing("BELLA Town Centre", "Restaurant"), true},
		{feature(1, "McDonald's", 100, "amenity", "fast_food"), listing("McDonald’s", "Hamburger restaurant"), true},
		{feature(1, "McDonald's", 200, "amenity", "fast_food"), listing("McDonald’s", "Hamburger restaurant"), false},
		{feature(1, "A&W", 10, "amenity", "fast_food"), listing("A & W Canada", "Fast food restaurant"), true},
		{feature(1, "Saint Mary's Church", 40, "amenity", "place_of_worship"), listing("St. Mary's Church", "Catholic church"), true},
		{feature(1, "Bibliothèque Centrale", 10, "amenity", "library", "name:en", "Central Library"), listing("Central Library", "Library"), true},
		{feature(1, "Silver Spring 金泉", 10, "amenity", "restaurant"), listing("Silver Spring Restaurant", "Chinese restaurant"), true},
		{feature(1, "Thai Kitchen", 20, "amenity", "restaurant"), listing("Thai House", "Thai restaurant"), false},
		{feature(1, "Springfield Dental", 20, "amenity", "dentist"), listing("Springfield Bakery", "Bakery"), false},
		{feature(1, "Bigstore", 10, "shop", "supermarket"), listing("Bigstore Pharmacy", "Pharmacy"), false},
		{feature(1, "Bigstore", 10, "amenity", "fuel"), listing("Bigstore", "Department store"), false},
		{feature(1, "Victoria Park", 0, "leisure", "park"), listing("Victoria Park Playground", "Playground"), false},
		{feature(1, "Town Centre", 0, "shop", "mall"), listing("Perfumery Town Centre", "Cosmetics store"), false},
		{feature(1, "Town Centre", 0, "shop", "mall"), listing("Bakery - Town Centre", "Bakery"), false},
		{feature(1, "Bank of Springfield", 5, "amenity", "bank"), listing("Bank of Springfield", "ATM"), false},
		{feature(1, "Pump on Mill Road", 5, "amenity", "pub"), listing("Crown on Mill Road", "Pub"), false},
		{feature(1, "Bank of Springfield", 5, "amenity", "bank"), listing("Bank of Springfield Wealth Management", "Financial planner"), false},
		{feature(1, "Springfield Hospital", 0, "amenity", "hospital", "alt_name", "The Springfield"), listing("Springfield Outpatient Pharmacy", "Pharmacy"), false},
		{feature(1, "Kids World", 5, "shop", "toys", "brand", "World"), listing("Toy Town", "Toy store"), false},
	} {
		if got := Compare(c.f, c.p); got.Fits != c.fits {
			t.Errorf("%v: %+v, want fits=%v", c.p.names[0], got, c.fits)
		}
	}
}

type fakeWorld struct{ places, features []*Item }

func (w fakeWorld) PlacesNear(*Item) ([]*Item, error)   { return w.places, nil }
func (w fakeWorld) FeaturesNear(*Item) ([]*Item, error) { return w.features, nil }

func TestMatchIsOneToOneAndCautious(t *testing.T) {
	at := func(id int64, meters float64) *Item {
		p := PlaceItem(id, 51.5+meters/metersPerDegree, -0.1, "Beans", []string{"Coffee shop"}, "", "")
		return p
	}
	f1, f2 := feature(101, "Beans", 0, "amenity", "cafe"), feature(102, "Beans", 80, "amenity", "cafe")
	match := func(w fakeWorld, f *Item) int64 {
		m, err := NewMatcher(w).Match(f)
		if err != nil {
			t.Fatal(err)
		}
		if m == nil {
			return 0
		}
		return m.ID
	}
	// Two branches, each side knows both.
	two := fakeWorld{[]*Item{at(1, 3), at(2, 85)}, []*Item{f1, f2}}
	if match(two, f1) != 1 || match(two, f2) != 2 {
		t.Errorf("branches: %d %d", match(two, f1), match(two, f2))
	}
	// One listing, two features: only the closer one is it.
	one := fakeWorld{[]*Item{at(1, 3)}, []*Item{f1, f2}}
	if match(one, f1) != 1 || match(one, f2) != 0 {
		t.Errorf("one listing: %d %d", match(one, f1), match(one, f2))
	}
	// Halfway between two listings nobody can tell.
	if got := match(fakeWorld{[]*Item{at(1, -10), at(2, 12)}, []*Item{f1}}, f1); got != 0 {
		t.Errorf("ambiguous, but matched %d", got)
	}
}
