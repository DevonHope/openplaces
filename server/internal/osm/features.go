package osm

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// Feature is one OSM object that is a place.
type Feature struct {
	Type     byte // 'n', 'w' or 'r'
	OSMID    int64
	Name     string
	Kind     Kind
	Lat, Lon float64
	Box      Box     // of the whole shape
	Size     float64 // m² of areas, m of rivers, 0 for points
	Tags     map[string]string
	Edited   time.Time
}

// FirstID keeps ids of OSM features clear of the ids other places get, which
// count up from 1. Ids stay below 2^53, so JavaScript can hold them.
const FirstID int64 = 1_000_000_000_000

const typeOrder = "nwr"

// ID is the place id of an OSM object. It follows from the object, so it stays
// the same over refreshes and over merging with another place.
func (f *Feature) ID() int64 { return IDOf(f.Type, f.OSMID) }

func IDOf(kind byte, osmID int64) int64 {
	return FirstID + osmID*4 + int64(strings.IndexByte(typeOrder, kind))
}

// IsOSM tells whether a place id belongs to an OSM feature.
func IsOSM(id int64) bool { return id >= FirstID }

// name picks what to call the place; "" means it is not worth showing.
func name(r *rule, tags map[string]string) string {
	tries := []string{"name", "name:en", "brand"}
	switch r.value {
	case "atm", "charging_station", "fuel", "bank", "bicycle_rental", "car_sharing", "post_office":
		tries = append(tries, "operator", "network")
	}
	for _, k := range tries {
		if n := strings.TrimSpace(tags[k]); n != "" {
			return n
		}
	}
	if r.unnamed {
		return r.Category
	}
	return ""
}

// place returns the rule for tags when they describe a place people can go to today.
func place(tags map[string]string, now time.Time) *rule {
	r := findRule(tags)
	if r == nil || name(r, tags) == "" {
		return nil
	}
	for _, k := range []string{"disused", "abandoned", "demolished", "proposed", "construction"} {
		if v := tags[k]; v != "" && v != "no" {
			return nil
		}
	}
	day := now.Format("2006-01-02")
	if v := tags["end_date"]; len(v) >= 4 && v[0] >= '0' && v[0] <= '9' && v < day {
		return nil
	}
	if v := tags["opening_date"]; len(v) >= 4 && v[0] >= '0' && v[0] <= '9' && v > day {
		return nil
	}
	switch access := tags["access"]; r.value {
	case "swimming_pool", "playground", "garden", "toilets", "shower", "drinking_water", "parking", "pitch", "track", "dog_park", "charging_station":
		if access == "private" || access == "no" || access == "residents" {
			return nil
		}
		if access == "customers" && (r.value == "toilets" || r.value == "shower") {
			return nil
		}
	}
	return r
}

// Read collects the places and bike lanes in area from an extract. It reads the file a few times
// instead of holding it: a country-sized file needs little more memory than the area.
func Read(path string, area Area) ([]Feature, []Lane, Header, error) {
	now := time.Now()
	var mu sync.Mutex
	var out []Feature

	// 1. Nodes: the ones in the area, and places among them. Relations that are places.
	base := point{area.Box.MinLat, area.Box.MinLon}
	var inside [][]located
	rels := map[int64]*relation{}
	lanes := laneSet{routes: map[int64]bool{}}
	head, err := scan(path, readNodes|readRelations, keys, func(b *block) {
		var in []located
		var found []Feature
		for _, n := range b.nodes {
			if !area.Box.contains(n.lat, n.lon) {
				continue
			}
			if n.tags != nil && area.contains(n.lat, n.lon) {
				if r := place(n.tags, now); r != nil {
					found = append(found, Feature{Type: 'n', OSMID: n.id, Name: name(r, n.tags), Kind: classify(r, n.tags, 0), Lat: n.lat, Lon: n.lon,
						Box: Box{n.lon, n.lat, n.lon, n.lat}, Tags: n.tags, Edited: time.Unix(n.edited, 0).UTC()})
				}
			}
			in = append(in, base.locate(n))
		}
		mu.Lock()
		defer mu.Unlock()
		inside = append(inside, in)
		out = append(out, found...)
		for i := range b.relations {
			r := &b.relations[i]
			lanes.relation(r)
			if t := r.tags["type"]; (t == "multipolygon" || t == "boundary" || t == "waterway") && place(r.tags, now) != nil {
				rels[r.id] = r
			}
		}
	})
	if err != nil {
		return nil, nil, head, err
	}
	near := newCoords(inside, base)
	inside = nil

	// 2. Ways that are places or bike lanes and touch the area; relations that have such a way.
	memberOf := map[int64][]int64{}
	for _, r := range rels {
		for _, m := range r.members {
			if m.kind == 'w' {
				memberOf[m.id] = append(memberOf[m.id], r.id)
			}
		}
	}
	touching := map[int64]bool{} // relations
	ways := map[int64]way{}
	err = again(path, readWays, func(b *block) {
		for _, w := range b.ways {
			parents := memberOf[w.id]
			keep := w.tags != nil && place(w.tags, now) != nil
			lane, isLane := lanes.lane(&w)
			if !keep && !isLane && parents == nil {
				continue
			}
			if !slices.ContainsFunc(w.refs, func(id int64) bool { _, ok := near.get(id); return ok }) {
				continue
			}
			if isLane && len(area.Outline) > 0 {
				isLane = slices.ContainsFunc(w.refs, func(id int64) bool { p, ok := near.get(id); return ok && area.contains(p.lat, p.lon) })
			}
			mu.Lock()
			for _, p := range parents {
				touching[p] = true
			}
			if keep {
				ways[w.id] = w
			}
			if isLane {
				lanes.ways = append(lanes.ways, lane)
			}
			mu.Unlock()
		}
	})
	if err != nil {
		return nil, nil, head, err
	}

	// 3. The other ways of those relations, wherever they are.
	parts := map[int64][]int64{}
	if len(touching) > 0 {
		err = again(path, readWays, func(b *block) {
			for _, w := range b.ways {
				if slices.ContainsFunc(memberOf[w.id], func(r int64) bool { return touching[r] }) {
					mu.Lock()
					parts[w.id] = w.refs
					mu.Unlock()
				}
			}
		})
		if err != nil {
			return nil, nil, head, err
		}
	}

	// 4. Nodes outside the area that these shapes need.
	missing := map[int64]bool{}
	need := func(refs []int64) {
		for _, id := range refs {
			if _, ok := near.get(id); !ok {
				missing[id] = true
			}
		}
	}
	for _, w := range ways {
		need(w.refs)
	}
	for _, refs := range parts {
		need(refs)
	}
	for _, w := range lanes.ways {
		need(w.refs)
	}
	var far []located
	if len(missing) > 0 {
		err = again(path, readNodes, func(b *block) {
			for _, n := range b.nodes {
				if missing[n.id] {
					mu.Lock()
					far = append(far, base.locate(n))
					mu.Unlock()
				}
			}
		})
		if err != nil {
			return nil, nil, head, err
		}
	}
	others := newCoords([][]located{far}, base)
	locate := func(refs []int64) []point {
		var pts []point
		for _, id := range refs {
			p, ok := near.get(id)
			if !ok {
				p, ok = others.get(id)
			}
			if ok {
				pts = append(pts, p)
			}
		}
		return pts
	}

	// Shapes.
	add := func(o object, kind byte, outer, inner [][]int64) {
		r := place(o.tags, now)
		if r == nil {
			return
		}
		f := Feature{Type: kind, OSMID: o.id, Name: name(r, o.tags), Tags: o.tags, Edited: time.Unix(o.edited, 0).UTC(), Box: noBox}
		var rings [][]point
		var center point
		largest := 0.0
		for i, refs := range slices.Concat(outer, inner) {
			pts := locate(refs)
			if len(pts) == 0 {
				continue
			}
			rings = append(rings, pts)
			size, c := ringArea(pts)
			if i >= len(outer) {
				f.Size -= size
				continue
			}
			for _, p := range pts {
				f.Box.add(p)
			}
			f.Size += size
			if size > largest || len(rings) == 1 {
				largest, center = size, c
			}
			if size == 0 {
				center = pts[len(pts)/2]
			}
		}
		if len(rings) == 0 {
			return
		}
		f.Size = max(f.Size, 0)
		c := labelPoint(center, rings, -180, 180)
		if !area.contains(c.lat, c.lon) && f.Size > 1e6 {
			// A large lake or park that reaches into the area: label the part that does.
			w, e := max(f.Box.MinLon, area.Box.MinLon), min(f.Box.MaxLon, area.Box.MaxLon)
			s, n := max(f.Box.MinLat, area.Box.MinLat), min(f.Box.MaxLat, area.Box.MaxLat)
			c = labelPoint(point{(s + n) / 2, (w + e) / 2}, rings, w, e)
		}
		if f.Lat, f.Lon = c.lat, c.lon; area.contains(f.Lat, f.Lon) {
			f.Kind = classify(r, o.tags, f.Size)
			out = append(out, f)
		}
	}

	inRiver := map[int64]bool{} // ways that a river's own relation covers
	for id := range touching {
		r := rels[id]
		var outer, inner [][]int64
		for _, m := range r.members {
			refs := parts[m.id]
			if m.kind != 'w' || len(refs) == 0 {
				continue
			}
			if r.tags["type"] == "waterway" {
				if m.role != "side_stream" {
					inRiver[m.id] = true
				}
			} else if m.role == "inner" {
				inner = append(inner, refs)
			} else {
				outer = append(outer, refs)
			}
		}
		if r.tags["type"] == "waterway" {
			if f, ok := river(r.object, 'r', slices.DeleteFunc(waysOf(r, parts), func(w []int64) bool { return len(w) < 2 }), locate, area, now); ok {
				out = append(out, f)
			}
			continue
		}
		add(r.object, 'r', joinRings(outer), joinRings(inner))
	}
	lines := map[string][]way{}
	for _, w := range ways {
		if ww := w.tags["waterway"]; ww == "river" || ww == "stream" || ww == "canal" {
			if !inRiver[w.id] && w.tags["name"] != "" {
				lines[ww+"\x00"+w.tags["name"]] = append(lines[ww+"\x00"+w.tags["name"]], w)
			}
			continue
		}
		add(w.object, 'w', [][]int64{w.refs}, nil)
	}
	for _, segments := range lines {
		// A river is mapped in many pieces; show each connected run once, under its longest piece.
		slices.SortFunc(segments, func(a, b way) int { return cmp.Compare(a.id, b.id) })
		for _, run := range connected(segments) {
			best, refs := run[0], [][]int64{}
			for _, w := range run {
				refs = append(refs, w.refs)
				if len(w.refs) > len(best.refs) {
					best = w
				}
			}
			if f, ok := river(best.object, 'w', refs, locate, area, now); ok {
				out = append(out, f)
			}
		}
	}
	return dedupe(out), lanes.lanes(locate), head, nil
}

func again(path string, what int, f func(*block)) error {
	_, err := scan(path, what, keys, f)
	return err
}

func waysOf(r *relation, parts map[int64][]int64) (out [][]int64) {
	for _, m := range r.members {
		if m.kind == 'w' && m.role != "side_stream" {
			out = append(out, parts[m.id])
		}
	}
	return out
}

// connected splits ways into groups that share nodes.
func connected(ways []way) [][]way {
	parent := make([]int, len(ways))
	var root func(int) int
	root = func(i int) int {
		if parent[i] != i {
			parent[i] = root(parent[i])
		}
		return parent[i]
	}
	at := map[int64]int{}
	for i, w := range ways {
		parent[i] = i
		for _, id := range w.refs {
			if j, ok := at[id]; ok {
				parent[root(i)] = root(j)
			}
			at[id] = i
		}
	}
	groups := map[int][]way{}
	for i, w := range ways {
		groups[root(i)] = append(groups[root(i)], w)
	}
	return slices.Collect(maps.Values(groups))
}

// river makes one feature of a line in pieces, placed on the point of the line
// in the area that is closest to its middle.
func river(o object, kind byte, lines [][]int64, locate func([]int64) []point, area Area, now time.Time) (Feature, bool) {
	r := place(o.tags, now)
	if r == nil {
		return Feature{}, false
	}
	f := Feature{Type: kind, OSMID: o.id, Name: name(r, o.tags), Tags: o.tags, Edited: time.Unix(o.edited, 0).UTC(), Box: noBox}
	local := noBox
	var pts []point
	for _, refs := range lines {
		line := locate(refs)
		for i, p := range line {
			f.Box.add(p)
			if i > 0 {
				f.Size += meters(line[i-1], p)
			}
			if area.contains(p.lat, p.lon) {
				local.add(p)
				pts = append(pts, p)
			}
		}
	}
	if len(pts) == 0 {
		return f, false
	}
	mid := point{(local.MinLat + local.MaxLat) / 2, (local.MinLon + local.MaxLon) / 2}
	p := slices.MinFunc(pts, func(a, b point) int { return cmp.Compare(meters(mid, a), meters(mid, b)) })
	f.Lat, f.Lon, f.Kind = p.lat, p.lon, classify(r, o.tags, f.Size)
	return f, true
}

// dedupe drops objects that repeat another: a point inside the outline of the
// same place, the same shop added twice, a park or river mapped in several pieces.
func dedupe(in []Feature) []Feature {
	slices.SortFunc(in, func(a, b Feature) int {
		return cmp.Or(cmp.Compare(b.Size, a.Size), b.Edited.Compare(a.Edited), cmp.Compare(a.ID(), b.ID()))
	})
	byName := map[string][]*Feature{}
	out := make([]Feature, 0, len(in))
	for i := range in {
		f := &in[i]
		key := strings.Join(Words(f.Name), " ")
		same := func(o *Feature) bool {
			if o.Kind.Group&f.Kind.Group == 0 {
				return false
			}
			reach := 10.0
			if o.Size == 0 {
				reach = 30
			}
			if f.Kind.Group&(Nature|Water) != 0 && f.Name != "Playground" {
				reach = 300
			}
			return o.Box.Meters(f.Lat, f.Lon) <= reach
		}
		if !slices.ContainsFunc(byName[key], same) {
			byName[key] = append(byName[key], f)
			out = append(out, *f)
		}
	}
	return out
}

// String names the object the way openstreetmap.org does, e.g. way/123.
func (f *Feature) String() string { return fmt.Sprintf("%s/%d", TypeName(f.Type), f.OSMID) }

func TypeName(kind byte) string {
	switch kind {
	case 'n':
		return "node"
	case 'w':
		return "way"
	}
	return "relation"
}
