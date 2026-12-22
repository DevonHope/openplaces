package gtfs

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strings"

	"openplaces/internal/mvt"
)

// The map shows streets, not trips: where several routes, both directions and several
// agencies run along one street, there is one bundle of lines, one line for each colour,
// next to each other. To find the bundles, all courses are laid onto one graph, whose nodes
// are places closer together than a street is wide.

const mapSchema = `
CREATE TABLE lines (
	id INTEGER PRIMARY KEY, kind TEXT NOT NULL, color TEXT NOT NULL, text_color TEXT NOT NULL, label TEXT NOT NULL,
	slot INTEGER NOT NULL, -- half line widths to the right of the middle
	line BLOB NOT NULL
);
CREATE VIRTUAL TABLE line_boxes USING rtree(id, min_lon, max_lon, min_lat, max_lat);
CREATE TABLE stops (
	id INTEGER PRIMARY KEY, feed TEXT NOT NULL, stop TEXT NOT NULL, name TEXT NOT NULL, kind TEXT NOT NULL,
	routes TEXT NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL
);
CREATE VIRTUAL TABLE stop_boxes USING rtree(id, min_lon, max_lon, min_lat, max_lat);
`

const (
	MapMinZoom = 8
	MapMaxZoom = 15
	near       = 16.0 // metres between things on the same street
	railNear   = 22.0 // and on the same railway
)

type ink struct {
	kind, color, text string
}

type courseLine struct {
	ink   int32
	label string
	line  []Point
}

// DrawMap writes the lines and stops of all feeds into a new database at out.
func DrawMap(ctx context.Context, out string, feeds map[string]*Feed) error {
	db, err := sql.Open("sqlite", "file:"+out+"?_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)&_pragma=temp_store(MEMORY)")
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	err = drawMap(ctx, db, feeds)
	if err = errors.Join(err, db.Close()); err != nil {
		os.Remove(out)
	}
	return err
}

func drawMap(ctx context.Context, db *sql.DB, feeds map[string]*Feed) error {
	if _, err := db.Exec(mapSchema); err != nil {
		return err
	}
	var inks []ink
	inkAt := map[ink]int32{}
	byKind := map[string][]courseLine{}
	ids := slices.Sorted(maps.Keys(feeds))
	for _, id := range ids {
		f := feeds[id]
		type job struct{ route, shape int32 }
		seen := map[job]bool{}
		for _, p := range f.patterns {
			seen[job{p.route, p.shape}] = true
		}
		jobs := slices.SortedFunc(maps.Keys(seen), func(a, b job) int { return cmp.Or(cmp.Compare(a.route, b.route), cmp.Compare(a.shape, b.shape)) })
		for _, j := range jobs {
			r := f.routes[j.route]
			k := ink{r.Kind, r.Color, r.TextColor}
			n, ok := inkAt[k]
			if !ok {
				n = int32(len(inks))
				inkAt[k], inks = n, append(inks, k)
			}
			var b []byte
			if err := f.db.QueryRowContext(ctx, `SELECT line FROM shapes WHERE id=?`, j.shape).Scan(&b); err != nil {
				return err
			}
			byKind[r.Kind] = append(byKind[r.Kind], courseLine{n, r.Label(), unpack(b)})
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	next := 0
	for _, kind := range Kinds {
		reach := near
		if kind == Rail || kind == Subway || kind == Ferry {
			reach = railNear
		}
		for _, s := range bundle(byKind[kind], reach) {
			for i, l := range s.lines {
				k := inks[l.ink]
				if _, err := tx.Exec(`INSERT INTO lines VALUES (?,?,?,?,?,?,?)`, next, k.kind, k.color, k.text, labels(l.labels), 2*i-(len(s.lines)-1), pack(s.path)); err != nil {
					return err
				}
				lo, hi := s.path[0], s.path[0]
				for _, p := range s.path {
					lo, hi = Point{min(lo.Lon, p.Lon), min(lo.Lat, p.Lat)}, Point{max(hi.Lon, p.Lon), max(hi.Lat, p.Lat)}
				}
				if _, err := tx.Exec(`INSERT INTO line_boxes VALUES (?,?,?,?,?)`, next, float64(lo.Lon)/1e6, float64(hi.Lon)/1e6, float64(lo.Lat)/1e6, float64(hi.Lat)/1e6); err != nil {
					return err
				}
				next++
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	next = 0
	for _, id := range ids {
		f := feeds[id]
		for _, i := range slices.Sorted(maps.Keys(f.members)) {
			routes := f.routesAt(i)
			if len(routes) == 0 {
				continue
			}
			s := f.stops[i]
			var names []string
			for _, r := range routes {
				names = append(names, r.Label())
			}
			if _, err := tx.Exec(`INSERT INTO stops VALUES (?,?,?,?,?,?,?,?)`, next, id, s.ID, s.Name, routes[0].Kind, labels(names), s.Lat, s.Lon); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO stop_boxes VALUES (?,?,?,?,?)`, next, s.Lon, s.Lon, s.Lat, s.Lat); err != nil {
				return err
			}
			next++
		}
	}
	return tx.Commit()
}

// labels joins route names for a sign on a line: "7 · 12 · 40 +3".
func labels(names []string) string {
	names = slices.Clone(names)
	slices.SortStableFunc(names, natural)
	names = slices.Compact(names)
	for i, n := range names {
		if r := []rune(n); len(r) > 24 {
			names[i] = string(r[:23]) + "…"
		}
	}
	const most = 4
	if len(names) > most {
		return fmt.Sprintf("%s +%d", strings.Join(names[:most], " · "), len(names)-most)
	}
	return strings.Join(names, " · ")
}

// ---------------------------------------------------------------- bundling

type bundled struct {
	ink    int32
	labels []string
}

type street struct {
	path  []Point
	lines []bundled
	from  int32
	to    int32
}

type spotNode struct {
	x, y float64
	next []int32 // neighbours
}

type edgeKey struct{ a, b int32 } // a < b

type edgeUse struct {
	ink   int32
	label int32
}

func edge(a, b int32) edgeKey {
	if a > b {
		a, b = b, a
	}
	return edgeKey{a, b}
}

// bundle lays the courses onto a graph and returns its streets, each with the lines on it.
func bundle(courses []courseLine, reach float64) []street {
	if len(courses) == 0 {
		return nil
	}
	const unit = 6378137 * math.Pi / 180 // Mercator metres in a degree at the equator
	project := func(p Point) (x, y, stretch float64) {
		lat := float64(p.Lat) / 1e6 * math.Pi / 180
		return float64(p.Lon) / 1e6 * unit, 6378137 * math.Asinh(math.Tan(lat)), 1 / math.Cos(lat)
	}
	back := func(x, y float64) Point {
		return point(math.Atan(math.Sinh(y/6378137))*180/math.Pi, x/unit)
	}
	widest := 1.0
	for _, c := range courses {
		for _, p := range c.line {
			widest = max(widest, 1/math.Cos(float64(p.Lat)/1e6*math.Pi/180))
		}
	}
	cell := reach * widest
	var nodes []spotNode
	type square struct{ x, y int32 }
	grid := map[square][]int32{}
	at := func(x, y, r float64) int32 { // the node here, a new one if none is near
		q := square{int32(math.Floor(x / cell)), int32(math.Floor(y / cell))}
		best, far := int32(-1), r*r
		for dx := int32(-1); dx <= 1; dx++ {
			for dy := int32(-1); dy <= 1; dy++ {
				for _, n := range grid[square{q.x + dx, q.y + dy}] {
					if d := (nodes[n].x-x)*(nodes[n].x-x) + (nodes[n].y-y)*(nodes[n].y-y); d < far {
						best, far = n, d
					}
				}
			}
		}
		if best < 0 {
			best = int32(len(nodes))
			nodes = append(nodes, spotNode{x: x, y: y})
			grid[q] = append(grid[q], best)
		}
		return best
	}
	uses := map[edgeKey][]edgeUse{}
	var names []string
	nameAt := map[string]int32{}
	for _, c := range courses {
		name, ok := nameAt[c.label]
		if !ok {
			name = int32(len(names))
			nameAt[c.label], names = name, append(names, c.label)
		}
		use := edgeUse{c.ink, name}
		last := int32(-1)
		visit := func(x, y, r float64) {
			n := at(x, y, r)
			if n == last {
				return
			}
			if last >= 0 {
				k := edge(last, n)
				if u, ok := uses[k]; !ok {
					nodes[last].next, nodes[n].next = append(nodes[last].next, n), append(nodes[n].next, last)
					uses[k] = []edgeUse{use}
				} else if !slices.Contains(u, use) {
					uses[k] = append(u, use)
				}
			}
			last = n
		}
		for i, p := range c.line {
			x, y, stretch := project(p)
			r := reach * stretch
			if i > 0 {
				px, py, _ := project(c.line[i-1])
				steps := int(math.Hypot(x-px, y-py) / (r * 0.6))
				for s := 1; s <= steps; s++ {
					t := float64(s) / float64(steps+1)
					visit(px+(x-px)*t, py+(y-py)*t, r)
				}
			}
			visit(x, y, r)
		}
	}

	// Courses that meet the nodes of a street in different steps leave shortcuts: a direct edge next
	// to one with a stop on the way. The longer way takes over.
	keys := slices.SortedFunc(maps.Keys(uses), func(a, b edgeKey) int {
		length := func(k edgeKey) float64 { return math.Hypot(nodes[k.a].x-nodes[k.b].x, nodes[k.a].y-nodes[k.b].y) }
		return cmp.Or(cmp.Compare(length(b), length(a)), cmp.Compare(a.a, b.a), cmp.Compare(a.b, b.b))
	})
	for _, k := range keys {
		a, b := nodes[k.a], nodes[k.b]
		over, off := int32(-1), cell*0.6
		for _, n := range a.next {
			if n == k.b || !slices.Contains(b.next, n) {
				continue
			}
			if d := mvt.Distance(mvt.Pt{X: nodes[n].x, Y: nodes[n].y}, mvt.Pt{X: a.x, Y: a.y}, mvt.Pt{X: b.x, Y: b.y}); d < off {
				over, off = n, d
			}
		}
		if over < 0 {
			continue
		}
		for _, half := range []edgeKey{edge(k.a, over), edge(over, k.b)} {
			for _, u := range uses[k] {
				if !slices.Contains(uses[half], u) {
					uses[half] = append(uses[half], u)
				}
			}
		}
		delete(uses, k)
		nodes[k.a].next = slices.DeleteFunc(nodes[k.a].next, func(n int32) bool { return n == k.b })
		nodes[k.b].next = slices.DeleteFunc(nodes[k.b].next, func(n int32) bool { return n == k.a })
	}

	// On wide roads courses change between the two sides, which makes ladders. No real block is so
	// small that three or four neighbouring nodes go round it, so such rings close up.
	short := func(a, b int32) bool { return math.Hypot(nodes[a].x-nodes[b].x, nodes[a].y-nodes[b].y) < cell*1.7 }
	ring := func(a, b int32) bool {
		for _, c := range nodes[a].next {
			if c == b || !short(a, c) {
				continue
			}
			for _, d := range nodes[c].next {
				if d == b && short(c, b) || d != a && d != b && short(c, d) && short(d, b) && slices.Contains(nodes[d].next, b) {
					return true
				}
			}
		}
		return false
	}
	without := func(l []int32, n int32) []int32 { return slices.DeleteFunc(l, func(x int32) bool { return x == n }) }
	for changed := true; changed; {
		changed = false
		for a := range int32(len(nodes)) {
			for i := 0; i < len(nodes[a].next); i++ {
				b := nodes[a].next[i]
				if b < a || !short(a, b) || !ring(a, b) {
					continue
				}
				delete(uses, edge(a, b))
				nodes[a].next = without(nodes[a].next, b)
				for _, n := range without(nodes[b].next, a) { // b becomes part of a
					old := uses[edge(b, n)]
					delete(uses, edge(b, n))
					nodes[n].next = without(nodes[n].next, b)
					k := edge(a, n)
					if uses[k] == nil {
						nodes[a].next, nodes[n].next = append(nodes[a].next, n), append(nodes[n].next, a)
					}
					for _, u := range old {
						if !slices.Contains(uses[k], u) {
							uses[k] = append(uses[k], u)
						}
					}
				}
				nodes[a].x, nodes[a].y, nodes[b].next = (nodes[a].x+nodes[b].x)/2, (nodes[a].y+nodes[b].y)/2, nil
				changed, i = true, -1
			}
		}
	}

	// Lines of one colour are one line; what it is called is all their names.
	lines := map[edgeKey][]bundled{}
	same := func(a, b []bundled) bool {
		return slices.EqualFunc(a, b, func(x, y bundled) bool { return x.ink == y.ink && slices.Equal(x.labels, y.labels) })
	}
	for k, u := range uses {
		slices.SortFunc(u, func(a, b edgeUse) int {
			return cmp.Or(cmp.Compare(a.ink, b.ink), natural(names[a.label], names[b.label]))
		})
		var out []bundled
		for _, x := range u {
			if n := len(out); n == 0 || out[n-1].ink != x.ink {
				out = append(out, bundled{ink: x.ink})
			}
			out[len(out)-1].labels = append(out[len(out)-1].labels, names[x.label])
		}
		lines[k] = out
	}

	// Streets: runs of edges with the same lines between two places where something changes.
	through := func(n int32) bool {
		next := nodes[n].next
		return len(next) == 2 && same(lines[edge(n, next[0])], lines[edge(n, next[1])])
	}
	done := map[edgeKey]bool{}
	var out []street
	walk := func(from, to int32) {
		k := edge(from, to)
		if done[k] {
			return
		}
		done[k] = true
		s := street{lines: lines[k], from: from}
		s.path = append(s.path, back(nodes[from].x, nodes[from].y), back(nodes[to].x, nodes[to].y))
		for through(to) && to != s.from {
			n := nodes[to].next[0]
			if n == from {
				n = nodes[to].next[1]
			}
			if done[edge(to, n)] {
				break
			}
			from, to = to, n
			done[edge(from, to)] = true
			s.path = append(s.path, back(nodes[to].x, nodes[to].y))
		}
		s.to = to
		s.path = thin(smooth(s.path), 1.5)
		out = append(out, s)
	}
	for n := range nodes {
		if !through(int32(n)) {
			for _, m := range nodes[n].next {
				walk(int32(n), m)
			}
		}
	}
	for n := range nodes { // rings
		for _, m := range nodes[n].next {
			walk(int32(n), m)
		}
	}
	orient(out)
	return out
}

// smooth takes the small steps out of a street that come from nodes left and right of its
// middle, and leaves real corners alone.
func smooth(l []Point) []Point {
	k := math.Cos(float64(l[0].Lat) / 1e6 * math.Pi / 180)
	for range 2 {
		out := slices.Clone(l)
		for i := 1; i < len(l)-1; i++ {
			a, b, c := l[i-1], l[i], l[i+1]
			ux, uy, vx, vy := float64(b.Lon-a.Lon)*k, float64(b.Lat-a.Lat), float64(c.Lon-b.Lon)*k, float64(c.Lat-b.Lat)
			if ux*vx+uy*vy < 0.55*math.Hypot(ux, uy)*math.Hypot(vx, vy) {
				continue
			}
			out[i] = Point{int32((int64(a.Lon) + 2*int64(b.Lon) + int64(c.Lon)) / 4), int32((int64(a.Lat) + 2*int64(b.Lat) + int64(c.Lat)) / 4)}
		}
		l = out
	}
	return l
}

// orient turns streets so that one leads into the next. A line keeps to its side of the
// bundle only as long as the streets it runs through point the same way. Where that can't hold
// everywhere, as in loops, the courses most routes take straight on win.
func orient(streets []street) {
	at := map[int32][]int32{}
	for i, s := range streets {
		if s.from != s.to {
			at[s.from] = append(at[s.from], int32(i))
			at[s.to] = append(at[s.to], int32(i))
		}
	}
	type name struct {
		ink   int32
		label string
	}
	on := make([]map[name]bool, len(streets))
	for i, s := range streets {
		on[i] = map[name]bool{}
		for _, l := range s.lines {
			for _, x := range l.labels {
				on[i][name{l.ink, x}] = true
			}
		}
	}
	away := func(i, n int32) (x, y float64) { // the direction a street leaves a node in
		p := streets[i].path
		a, b := p[0], p[1]
		if streets[i].to == n {
			a, b = p[len(p)-1], p[len(p)-2]
		}
		x, y = float64(b.Lon-a.Lon)*math.Cos(float64(a.Lat)/1e6*math.Pi/180), float64(b.Lat-a.Lat)
		l := math.Hypot(x, y)
		return x / max(l, 1), y / max(l, 1)
	}
	type pair struct {
		a, b   int32
		turn   bool // one of the two has to be turned
		weight float64
	}
	var pairs []pair
	for _, n := range sortedKeys(at) {
		all := at[n]
		for i, a := range all {
			for _, b := range all[i+1:] {
				shared := 0
				for x := range on[a] {
					if on[b][x] {
						shared++
					}
				}
				if shared == 0 {
					continue
				}
				ax, ay := away(a, n)
				bx, by := away(b, n)
				pairs = append(pairs, pair{a, b, (streets[a].to == n) == (streets[b].to == n), float64(shared) * (1.05 - ax*bx - ay*by)})
			}
		}
	}
	slices.SortStableFunc(pairs, func(a, b pair) int { return cmp.Compare(b.weight, a.weight) })
	// Groups of streets whose directions are settled relative to each other.
	group, turned := make([]int32, len(streets)), make([]bool, len(streets))
	members := make([][]int32, len(streets))
	for i := range group {
		group[i], members[i] = int32(i), []int32{int32(i)}
	}
	for _, p := range pairs {
		g, h := group[p.a], group[p.b]
		if g == h {
			continue
		}
		flip := (turned[p.a] != turned[p.b]) != p.turn
		if len(members[g]) < len(members[h]) {
			g, h = h, g
		}
		for _, m := range members[h] {
			group[m], turned[m] = g, turned[m] != flip
		}
		members[g], members[h] = append(members[g], members[h]...), nil
	}
	for i := range streets {
		if turned[i] {
			slices.Reverse(streets[i].path)
			streets[i].from, streets[i].to = streets[i].to, streets[i].from
		}
	}
}

// ---------------------------------------------------------------- tiles

// Map is a drawn network, open for reading.
type Map struct{ db *sql.DB }

func OpenMap(file string) (*Map, error) {
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro&immutable=1")
	if err == nil {
		if err = db.Ping(); err != nil {
			db.Close()
		}
	}
	return &Map{db}, err
}

func (m *Map) Close() error { return m.db.Close() }

// stopZoom is where stops of a kind appear.
func stopZoom(kind string) int {
	switch kind {
	case Rail, Subway, Ferry:
		return 11
	}
	return 14
}

// Tile draws one tile with the layers "lines" and "stops"; it is empty when there is nothing.
func (m *Map) Tile(ctx context.Context, id mvt.ID) ([]byte, error) {
	if id.Z < MapMinZoom {
		return nil, nil
	}
	var shown []string
	for _, k := range Kinds {
		if id.Z >= fromZoom[k] {
			shown = append(shown, "'"+k+"'")
		}
	}
	west, south, east, north := id.Box()
	type look struct {
		kind, color, text, label string
		slot                     int
	}
	var order []look
	groups := map[look][][]Point{}
	rows, err := m.db.QueryContext(ctx, `SELECT l.kind, l.color, l.text_color, l.label, l.slot, l.line FROM line_boxes b JOIN lines l ON l.id = b.id
		WHERE b.max_lon >= ? AND b.min_lon <= ? AND b.max_lat >= ? AND b.min_lat <= ? AND l.kind IN (`+strings.Join(shown, ",")+`) ORDER BY l.id DESC`, west, east, south, north)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k look
		var b []byte
		if err := rows.Scan(&k.kind, &k.color, &k.text, &k.label, &k.slot, &b); err != nil {
			return nil, err
		}
		if id.Z < fromZoom[k.kind]+2 && k.kind != Rail && k.kind != Subway {
			k.label = "" // no room for signs yet, and lines join better without
		}
		if groups[k] == nil {
			order = append(order, k)
		}
		groups[k] = append(groups[k], unpack(b))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	tolerance := mvt.Pixel / 2
	if id.Z == MapMaxZoom {
		tolerance = 1 // it gets enlarged
	}
	lines, stops := mvt.NewLayer("lines"), mvt.NewLayer("stops")
	for _, k := range order {
		ls := groups[k]
		if k.slot == 0 { // turning a line round would move it to the other side
			ls = mvt.Join(ls)
		}
		var draw [][]mvt.Pt
		for _, l := range ls {
			ps := make([]mvt.Pt, len(l))
			for i, p := range l {
				ps[i] = id.At(float64(p.Lat)/1e6, float64(p.Lon)/1e6)
			}
			draw = append(draw, mvt.Simplify(ps, tolerance))
		}
		props := []mvt.Prop{{Key: "kind", Value: k.kind}, {Key: "color", Value: k.color}, {Key: "text", Value: k.text}, {Key: "slot", Value: k.slot}}
		if k.label != "" {
			props = append(props, mvt.Prop{Key: "label", Value: k.label})
		}
		lines.Lines(draw, props...)
	}
	if id.Z >= 11 {
		rows, err := m.db.QueryContext(ctx, `SELECT s.feed, s.stop, s.name, s.kind, s.routes, s.lat, s.lon FROM stop_boxes b JOIN stops s ON s.id = b.id
			WHERE b.max_lon >= ? AND b.min_lon <= ? AND b.max_lat >= ? AND b.min_lat <= ? ORDER BY s.id`, west, east, south, north)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var feed, stop, name, kind, routes string
			var lat, lon float64
			if err := rows.Scan(&feed, &stop, &name, &kind, &routes, &lat, &lon); err != nil {
				return nil, err
			}
			if id.Z >= stopZoom(kind) {
				stops.Point(id.At(lat, lon), mvt.Prop{Key: "feed", Value: feed}, mvt.Prop{Key: "stop", Value: stop}, mvt.Prop{Key: "name", Value: name},
					mvt.Prop{Key: "kind", Value: kind}, mvt.Prop{Key: "routes", Value: routes})
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return mvt.Encode(lines, stops), nil
}

// FeedsNear lists the feeds with a stop within so many metres of a point.
func (m *Map) FeedsNear(ctx context.Context, lat, lon, reach float64) ([]string, error) {
	dy := reach / 111195
	dx := dy / max(math.Cos(lat*math.Pi/180), 0.05)
	rows, err := m.db.QueryContext(ctx, `SELECT DISTINCT s.feed FROM stop_boxes b JOIN stops s ON s.id = b.id
		WHERE b.max_lon >= ? AND b.min_lon <= ? AND b.max_lat >= ? AND b.min_lat <= ? ORDER BY s.feed`, lon-dx, lon+dx, lat-dy, lat+dy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
