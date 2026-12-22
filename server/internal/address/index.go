package address

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"math"
	"math/bits"
	"slices"
	"sort"
	"strings"
)

// index is an open address file. The names of all streets and towns are in memory, some
// 100 bytes each; house numbers stay in the file and are read street by street.
type index struct {
	db      *sql.DB
	houses  *sql.Stmt
	crosses *sql.Stmt
	cell    *sql.Stmt

	streets []streetInfo // by id-1
	cores   []uint32     // the words of all streets, one after another
	areas   []areaInfo   // by id-1
	words   map[string]uint32
	list    []string   // of words
	sorted  []uint32   // words in alphabetical order
	uses    [][]uint32 // word -> streets
	named   map[string][]uint32
	names   []string // of areas, sorted
	sources []Credit
	letters []uint32 // of each word, to rule out most of them when looking for typos
	saint   uint32   // the word "st"
	built   Built
}

type streetInfo struct {
	name                     string
	typ, dir                 string
	area                     uint32
	core                     uint32 // where its words start in cores
	words                    uint8
	joined                   uint32 // all words in one, for "Lakeshore" and "Lake Shore"; 0 for none
	lat, lon                 float32
	south, west, north, east float32
	houses, low, high        uint32
}

type areaInfo struct {
	name, kind, city, region string
	key, cityKey             string
	lat, lon                 float64
	houses                   int
}

// Credit names a source on the map.
type Credit struct {
	Name   string `json:"name"`
	Credit string `json:"credit"`
	URL    string `json:"url"`
	Houses int    `json:"houses"`
}

func keyOf(name string) string { return strings.Join(alike(words(name)), " ") }

func open(ctx context.Context, path string) (*index, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1&_pragma=mmap_size(1073741824)&_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	ix := &index{db: db, words: map[string]uint32{"": 0}, list: []string{""}, uses: [][]uint32{nil}, named: map[string][]uint32{}}
	if err := ix.load(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return ix, nil
}

func (ix *index) close() { ix.db.Close() }

func (ix *index) word(w string) uint32 {
	id, ok := ix.words[w]
	if !ok {
		id = uint32(len(ix.list))
		ix.words[w] = id
		ix.list = append(ix.list, w)
		ix.uses = append(ix.uses, nil)
	}
	return id
}

func (ix *index) load(ctx context.Context) error {
	var format string
	if err := ix.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='format'`).Scan(&format); err != nil {
		return err
	}
	if format != fileFormat {
		return errors.New("the address file was made by another version; run addresses refresh -force")
	}
	each := func(q string, f func(*sql.Rows) error) error {
		rows, err := ix.db.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := f(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	err := each(`SELECT name, kind, city, region, lat, lon, houses FROM areas ORDER BY id`, func(r *sql.Rows) error {
		var a areaInfo
		if err := r.Scan(&a.name, &a.kind, &a.city, &a.region, &a.lat, &a.lon, &a.houses); err != nil {
			return err
		}
		a.key, a.cityKey = keyOf(a.name), keyOf(a.city)
		id := uint32(len(ix.areas))
		ix.areas = append(ix.areas, a)
		if a.key != "" {
			ix.named[a.key] = append(ix.named[a.key], id)
		}
		if a.cityKey != "" && a.cityKey != a.key && a.kind == "" { // people also look for the municipality
			ix.named[a.cityKey] = append(ix.named[a.cityKey], id)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for k := range ix.named {
		ix.names = append(ix.names, k)
	}
	sort.Strings(ix.names)
	types := map[string]string{} // one string for all streets of a type
	one := func(s string) string {
		if t, ok := types[s]; ok {
			return t
		}
		types[s] = strings.Clone(s)
		return types[s]
	}
	parsed := map[string]Name{}
	err = each(`SELECT name, area, lat, lon, south, west, north, east, houses, low, high FROM streets ORDER BY id`, func(r *sql.Rows) error {
		var s streetInfo
		if err := r.Scan(&s.name, &s.area, &s.lat, &s.lon, &s.south, &s.west, &s.north, &s.east, &s.houses, &s.low, &s.high); err != nil {
			return err
		}
		s.area--
		n, ok := parsed[s.name]
		if !ok {
			n = ParseName(s.name)
			parsed[s.name] = n
		}
		id := uint32(len(ix.streets))
		s.typ, s.dir, s.core, s.words = one(n.Type), one(n.Dir), uint32(len(ix.cores)), uint8(min(len(n.Core), 200))
		for _, w := range n.Core[:s.words] {
			i := ix.word(w)
			ix.cores = append(ix.cores, i)
			if u := ix.uses[i]; len(u) == 0 || u[len(u)-1] != id {
				ix.uses[i] = append(u, id)
			}
		}
		if len(n.Core) > 1 {
			if j := strings.Join(n.Core, ""); len(j) > 5 {
				s.joined = ix.word(j)
				ix.uses[s.joined] = append(ix.uses[s.joined], id)
			}
		}
		ix.streets = append(ix.streets, s)
		return nil
	})
	if err != nil {
		return err
	}
	ix.saint = ix.word("st")
	for _, w := range ix.list {
		ix.letters = append(ix.letters, lettersOf(w))
	}
	ix.sorted = make([]uint32, len(ix.list)-1)
	for i := range ix.sorted {
		ix.sorted[i] = uint32(i + 1)
	}
	slices.SortFunc(ix.sorted, func(a, b uint32) int { return strings.Compare(ix.list[a], ix.list[b]) })
	if err := each(`SELECT name, credit, url, houses FROM sources ORDER BY id`, func(r *sql.Rows) error {
		var c Credit
		err := r.Scan(&c.Name, &c.Credit, &c.URL, &c.Houses)
		ix.sources = append(ix.sources, c)
		ix.built.Houses += c.Houses
		return err
	}); err != nil {
		return err
	}
	ix.built.Streets = len(ix.streets)
	for q, s := range map[string]**sql.Stmt{`SELECT data FROM houses WHERE street=?`: &ix.houses, `SELECT data FROM crossings WHERE street=?`: &ix.crosses, `SELECT data FROM cells WHERE id=?`: &ix.cell} {
		if *s, err = ix.db.PrepareContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func (ix *index) core(s *streetInfo) []uint32 { return ix.cores[s.core : s.core+uint32(s.words)] }

// away is the distance to the nearest part of a street's bounding box, in metres.
func (s *streetInfo) away(lat, lon float64) float64 {
	return meters(lat, lon, min(max(lat, float64(s.south)), float64(s.north)), min(max(lon, float64(s.west)), float64(s.east)))
}

func (ix *index) housesOf(ctx context.Context, street uint32) ([]string, []house, error) {
	var b []byte
	err := ix.houses.QueryRowContext(ctx, street+1).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return unpackHouses(b)
}

type meeting struct {
	other    uint32
	lat, lon float64
}

func (ix *index) crossingsOf(ctx context.Context, street uint32) ([]meeting, error) {
	var b []byte
	err := ix.crosses.QueryRowContext(ctx, street+1).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []meeting
	var other, lat, lon int64
	for len(b) > 0 {
		o, n1 := binary.Uvarint(b)
		if n1 <= 0 {
			return nil, errDamaged
		}
		y, n2 := binary.Varint(b[n1:])
		if n2 <= 0 {
			return nil, errDamaged
		}
		x, n3 := binary.Varint(b[n1+n2:])
		if n3 <= 0 {
			return nil, errDamaged
		}
		b = b[n1+n2+n3:]
		other, lat, lon = other+int64(o), lat+y, lon+x
		if other < 1 || other > int64(len(ix.streets)) {
			return nil, errDamaged
		}
		out = append(out, meeting{uint32(other - 1), float64(lat) * unit, float64(lon) * unit})
	}
	return out, nil
}

// near finds the house closest to a point: its street, its place in the list there, and how far.
func (ix *index) near(ctx context.Context, lat, lon, reach float64) (street uint32, house int, dist float64, ok bool, err error) {
	dist = math.MaxFloat64
	best := math.MaxFloat64
	home := cellOf(lat, lon)
	step := cellDeg * metersPerDegree * math.Cos(lat*math.Pi/180) // the narrower side of a cell
	for ring := int64(0); ; ring++ {
		// Anything in this ring is at least that far; what was found may be closer.
		if least := float64(ring-1) * step; ring > 0 && (least > best || least > reach) || ring > 40 {
			break
		}
		for y := -ring; y <= ring; y++ {
			for x := -ring; x <= ring; x++ {
				if max(y, -y) != ring && max(x, -x) != ring {
					continue
				}
				var b []byte
				err := ix.cell.QueryRowContext(ctx, home+y<<20+x).Scan(&b)
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				if err != nil {
					return 0, 0, 0, false, err
				}
				var st, hy, hx int64
				for len(b) > 0 {
					var v [4]int64
					for i := range v {
						u, n := binary.Uvarint(b)
						if n <= 0 {
							return 0, 0, 0, false, errDamaged
						}
						b = b[n:]
						if v[i] = int64(u); i > 1 {
							v[i] = int64(u>>1) ^ -int64(u&1)
						}
					}
					st, hy, hx = st+v[0], hy+v[2], hx+v[3]
					d := meters(lat, lon, float64(hy)*unit, float64(hx)*unit)
					rank := d
					if v[1]&1 != 0 { // only known to be on this block
						rank += 60
					}
					if rank < best && d <= reach && st >= 1 && st <= int64(len(ix.streets)) {
						best, dist, street, house, ok = rank, d, uint32(st-1), int(v[1]>>1), true
					}
				}
			}
		}
	}
	return street, house, dist, ok, nil
}

// starting lists words that begin with p, at most limit.
func (ix *index) starting(p string, limit int) []uint32 {
	i := sort.Search(len(ix.sorted), func(i int) bool { return ix.list[ix.sorted[i]] >= p })
	n := i
	for n < len(ix.sorted) && n-i < limit && strings.HasPrefix(ix.list[ix.sorted[n]], p) {
		n++
	}
	return ix.sorted[i:n]
}

// typos lists words that p could be a misspelling of, with the number of edits.
func (ix *index) typos(p string) map[uint32]int {
	out := map[uint32]int{}
	most := allowed(p)
	if most == 0 {
		return out
	}
	mine := lettersOf(p)
	for i := 1; i < len(ix.list); i++ {
		if bits.OnesCount32(mine&^ix.letters[i]) > most || bits.OnesCount32(ix.letters[i]&^mine) > most {
			continue
		}
		if d := edits(p, ix.list[i], most); d <= most && d > 0 {
			out[uint32(i)] = d
		}
	}
	return out
}

func lettersOf(w string) (m uint32) {
	for i := range len(w) {
		if c := w[i]; c >= 'a' && c <= 'z' {
			m |= 1 << (c - 'a')
		}
	}
	return m
}

func allowed(w string) int {
	switch {
	case len(w) < 3 || isNumber(w):
		return 0
	case len(w) < 5:
		return 1
	}
	return 2
}

// edits counts letters to add, drop, change or swap to get from a to b, or most+1. Two
// edits must leave the first letter alone.
func edits(a, b string, most int) int {
	if d := len(a) - len(b); d > most || -d > most || a == "" || b == "" {
		return most + 1
	}
	if len(a) == 3 { // too short for typos, but Jay can be Jays
		if b == a+"s" {
			return 1
		}
		return most + 1
	}
	if a[0] != b[0] {
		if most = min(most, 1); len(a) != len(b) && a[1:] != b && b[1:] != a || len(a) == len(b) && a[1:] != b[1:] {
			return 3
		}
		return 1
	}
	var room [3][34]int8
	if len(a) > 32 || len(b) > 32 {
		return most + 1
	}
	two, one, now := &room[0], &room[1], &room[2]
	for j := 0; j <= len(b); j++ {
		one[j] = int8(j)
	}
	for i := 1; i <= len(a); i++ {
		now[0] = int8(i)
		least := now[0]
		for j := 1; j <= len(b); j++ {
			c := int8(1)
			if a[i-1] == b[j-1] {
				c = 0
			}
			v := min(one[j]+1, now[j-1]+1, one[j-1]+c)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				v = min(v, two[j-2]+1)
			}
			now[j] = v
			least = min(least, v)
		}
		if int(least) > most {
			return most + 1
		}
		two, one, now = one, now, two
	}
	return int(one[len(b)])
}
