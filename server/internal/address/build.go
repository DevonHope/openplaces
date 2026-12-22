package address

import (
	"bufio"
	"cmp"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"

	_ "modernc.org/sqlite"
)

// Building the file that searches use. Sources come in order of trust: where two list the
// same house, the first one's position and spelling count, and a later one fills in what
// is missing, such as the postcode. To need little memory, all records are first dealt
// out by street name into piles, which are then worked through one by one.

const fileFormat = "1"

const schema = `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE sources (id INTEGER PRIMARY KEY, name TEXT NOT NULL, credit TEXT NOT NULL, url TEXT NOT NULL, houses INTEGER NOT NULL);
CREATE TABLE areas (id INTEGER PRIMARY KEY, name TEXT NOT NULL, kind TEXT NOT NULL, city TEXT NOT NULL, region TEXT NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL, houses INTEGER NOT NULL);
CREATE TABLE streets (id INTEGER PRIMARY KEY, name TEXT NOT NULL, area INTEGER NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL,
	south REAL NOT NULL, west REAL NOT NULL, north REAL NOT NULL, east REAL NOT NULL, houses INTEGER NOT NULL, low INTEGER NOT NULL, high INTEGER NOT NULL);
CREATE TABLE houses (street INTEGER PRIMARY KEY, data BLOB NOT NULL);
CREATE TABLE crossings (street INTEGER PRIMARY KEY, data BLOB NOT NULL);
CREATE TABLE cells (id INTEGER PRIMARY KEY, data BLOB NOT NULL);
CREATE TABLE postcodes (code TEXT PRIMARY KEY, area INTEGER NOT NULL, houses INTEGER NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL,
	south REAL NOT NULL, west REAL NOT NULL, north REAL NOT NULL, east REAL NOT NULL) WITHOUT ROWID;
`

const (
	piles   = 128
	workers = 4
	cellDeg = 0.005 // of the grid that reverse looks in, some 500 m
)

type label struct{ locality, city, region string }

// extent grows around points.
type extent struct{ south, west, north, east float64 }

var nowhere = extent{90, 180, -90, -180}

func (e *extent) add(lat, lon float64) {
	e.south, e.north = min(e.south, lat), max(e.north, lat)
	e.west, e.east = min(e.west, lon), max(e.east, lon)
}

type middle struct {
	lat, lon float64
	n        int
	extent
	area int64
}

func (m *middle) add(lat, lon float64) {
	if m.n == 0 {
		m.extent = nowhere
	}
	m.lat, m.lon, m.n = m.lat+lat, m.lon+lon, m.n+1
	m.extent.add(lat, lon)
}

// Built says what a build made.
type Built struct{ Streets, Houses, Crossings, Postcodes int }

type crossing struct {
	lat, lon float64
	street   [2]int64 // filled in as the piles are worked through
}

type builder struct {
	dir     string
	labels  map[[2]int32]*vote // which town a spot is in
	towns   []Record
	cross   []crossing
	db      *sql.Tx
	areas   map[label]*middle
	codes   map[string]*middle
	cells   []inCell
	built   Built
	perSrc  [maxSources]int
	streets int64
	loose   [maxSources]bool
	put     struct{ street, houses *sql.Stmt }
}

type vote struct {
	label
	n int
}

// inCell is one house for the grid.
type inCell struct {
	cell     int64
	street   int64
	house    uint32 // its place in the street's list
	lat, lon int32
	block    bool
}

func cellOf(lat, lon float64) int64 {
	return int64(math.Floor((lat+90)/cellDeg))<<20 | int64(math.Floor((lon+180)/cellDeg))
}

func gridOf(lat, lon float64) [2]int32 {
	return [2]int32{int32(math.Floor(lat * 100)), int32(math.Floor(lon * 100))}
}

// BuildSource is one stored list for Build.
type BuildSource struct {
	File, Name, Credit, URL string
	Loose                   bool // its towns are what mappers wrote; the other lists know better
}

// Build makes the address file at path. dir is for temporary files.
func Build(ctx context.Context, path, dir string, sources []BuildSource) (Built, error) {
	if len(sources) > maxSources {
		return Built{}, fmt.Errorf("at most %d address lists", maxSources)
	}
	tmp, err := os.MkdirTemp(dir, "build-")
	if err != nil {
		return Built{}, err
	}
	defer os.RemoveAll(tmp)
	b := &builder{dir: tmp, labels: map[[2]int32]*vote{}, areas: map[label]*middle{}, codes: map[string]*middle{}}
	for i, s := range sources {
		b.loose[i] = s.Loose
		if err := b.deal(ctx, i, s.File); err != nil {
			return Built{}, err
		}
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)&_pragma=page_size(8192)")
	if err != nil {
		return Built{}, err
	}
	db.SetMaxOpenConns(1)
	err = b.fill(ctx, db, sources)
	return b.built, errors.Join(err, db.Close())
}

func pileOf(key string) int {
	h := fnv.New32a()
	h.Write([]byte(key))
	return int(h.Sum32() % piles)
}

// deal sorts one source's records into piles by street name.
func (b *builder) deal(ctx context.Context, source int, file string) error {
	outs := make([]*recordWriter, piles)
	defer func() {
		for _, o := range outs {
			if o != nil {
				o.f.Close()
			}
		}
	}()
	for i := range outs {
		f, err := os.Create(b.pile(i, source))
		if err != nil {
			return err
		}
		outs[i] = &recordWriter{f: f, w: bufio.NewWriterSize(f, 1<<16)}
	}
	pileFor := map[string]int{}
	pile := func(street string) *recordWriter {
		p, ok := pileFor[street]
		if !ok {
			p = pileOf(ParseName(street).Key())
			pileFor[street] = p
		}
		return outs[p]
	}
	official := maps.Clone(b.labels)
	if !b.loose[source] {
		official = nil
	}
	n := 0
	if err := eachRecord(file, func(r *Record) error {
		if n++; n%50000 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		switch r.kind {
		case isPlace:
			b.towns = append(b.towns, *r)
			return nil
		case isCrossing:
			id := strconv.Itoa(len(b.cross))
			b.cross = append(b.cross, crossing{lat: r.Lat, lon: r.Lon})
			for side, s := range []string{r.Street, r.Street2} {
				pile(s).put(&Record{kind: isCrossing, Street: s, Street2: strconv.Itoa(side) + id, Lat: r.Lat, Lon: r.Lon})
			}
			return nil
		}
		if r.Locality != "" {
			// The majority of a spot's addresses decides its town.
			g, l := gridOf(r.Lat, r.Lon), label{r.Locality, r.City, r.Region}
			if official[g] != nil {
				// known better
			} else if v := b.labels[g]; v == nil {
				b.labels[g] = &vote{l, 1}
			} else if v.label == l {
				v.n++
			} else if v.n--; v.n < 0 {
				*v = vote{l, 1}
			}
		}
		pile(r.Street).put(r)
		return nil
	}); err != nil {
		return err
	}
	for _, o := range outs {
		if err := errors.Join(o.err, o.w.Flush()); err != nil {
			return err
		}
	}
	return nil
}

func (b *builder) pile(i, source int) string {
	return filepath.Join(b.dir, fmt.Sprintf("%d-%d", i, source))
}

// town names the place around a position.
func (b *builder) town(lat, lon float64) label {
	g := gridOf(lat, lon)
	for reach := int32(0); reach <= 5; reach++ {
		var best *vote
		for y := g[0] - reach; y <= g[0]+reach; y++ {
			for x := g[1] - reach; x <= g[1]+reach; x++ {
				if v := b.labels[[2]int32{y, x}]; v != nil && (best == nil || v.n > best.n || v.n == best.n && v.locality < best.locality) {
					best = v
				}
			}
		}
		if best != nil {
			return best.label
		}
	}
	name, near := "", math.MaxFloat64
	for i := range b.towns {
		t := &b.towns[i]
		reach := map[string]float64{"city": 3, "town": 1.5, "village": 1}[t.Locality] // cities are large
		if reach == 0 {
			continue
		}
		if d := meters(lat, lon, t.Lat, t.Lon) / reach; d < near {
			name, near = t.Street, d
		}
	}
	if near > 30000 {
		return label{}
	}
	return label{locality: name, city: name}
}

// ---------------------------------------------------------------- working through a pile

// street is one street of one town.
type street struct {
	label
	name      string
	houses    []*entry
	points    middle // where there are no houses
	crossings []int  // sides of crossings, 2*crossing+side
}

type entry struct {
	house
	postcode string
	of       *street
	lat, lon float64
	source   int
}

// sameName collects everything with one street name, in whatever town.
type sameName struct {
	streets []*street
	numbers map[Number][]*entry
	near    map[[2]int32][]spot
}

type spot struct {
	lat, lon float64
	of       *street
	source   int
}

func (g *sameName) street(l label, name string) *street {
	for _, s := range g.streets {
		if s.label == l {
			return s
		}
	}
	s := &street{label: l, name: short(name)}
	g.streets = append(g.streets, s)
	return s
}

func (g *sameName) mark(lat, lon float64, s *street, source int) {
	k := gridOf(lat, lon)
	if l := g.near[k]; len(l) < 60 {
		g.near[k] = append(l, spot{lat, lon, s, source})
	}
}

// around finds the closest part of a street of this name within reach metres. below
// limits it to better sources.
func (g *sameName) around(lat, lon, reach float64, below int) *street {
	k := gridOf(lat, lon)
	var best *street
	for y := k[0] - 1; y <= k[0]+1; y++ {
		for x := k[1] - 2; x <= k[1]+2; x++ {
			for _, p := range g.near[[2]int32{y, x}] {
				if d := meters(lat, lon, p.lat, p.lon); d < reach && p.source < below {
					best, reach = p.of, d
				}
			}
		}
	}
	return best
}

const (
	sameHouse     = 250 // two sources place the same house this far apart, in metres
	sameHouseTown = 800 // and in the same town up to this
)

func (b *builder) address(g *sameName, r *Record, source int) {
	l := label{r.Locality, r.City, r.Region}
	if b.loose[source] {
		if t := b.town(r.Lat, r.Lon); t.locality != "" {
			l = t
		}
	}
	for _, e := range g.numbers[r.Number] {
		d := meters(r.Lat, r.Lon, e.lat, e.lon)
		if d < sameHouse || d < sameHouseTown && (e.of.label == l || r.Block || e.block) {
			if e.postcode == "" {
				e.postcode = r.Postcode
			}
			if e.block && !r.Block {
				e.lat, e.lon, e.block, e.source = r.Lat, r.Lon, false, source
			}
			return
		}
	}
	// A better source's street right here also knows its town better.
	s := g.around(r.Lat, r.Lon, 400, source)
	if s == nil && l.locality == "" {
		if s = g.around(r.Lat, r.Lon, 1500, maxSources); s == nil {
			l = b.town(r.Lat, r.Lon)
		}
	}
	if s == nil {
		if l.region == "" {
			l.region = b.town(r.Lat, r.Lon).region
		}
		s = g.street(l, r.Street)
	}
	e := &entry{house: house{Number: r.Number, block: r.Block}, postcode: r.Postcode, of: s, lat: r.Lat, lon: r.Lon, source: source}
	s.houses = append(s.houses, e)
	g.numbers[r.Number] = append(g.numbers[r.Number], e)
	g.mark(r.Lat, r.Lon, s, source)
}

// point is a piece of road without a number, for streets no list has.
func (b *builder) point(g *sameName, r *Record, source int) *street {
	s := g.around(r.Lat, r.Lon, 1500, maxSources+1)
	if s == nil {
		s = g.street(b.town(r.Lat, r.Lon), r.Street)
	}
	if len(s.houses) == 0 {
		s.points.add(r.Lat, r.Lon)
		g.mark(r.Lat, r.Lon, s, source)
	}
	return s
}

// work turns a pile into streets.
func (b *builder) work(pile, sources int) ([]*street, error) {
	groups := map[string]*sameName{}
	keys := map[string]string{}
	var order []*sameName
	group := func(name string) *sameName {
		k, ok := keys[name]
		if !ok {
			k = ParseName(name).Key()
			keys[name] = k
		}
		g := groups[k]
		if g == nil {
			g = &sameName{numbers: map[Number][]*entry{}, near: map[[2]int32][]spot{}}
			groups[k] = g
			order = append(order, g)
		}
		return g
	}
	for _, kind := range []byte{isAddress, isStreet, isCrossing} { // roads need to find the houses on them
		for source := range sources {
			f, err := os.Open(b.pile(pile, source))
			if err != nil {
				return nil, err
			}
			err = readRecords(bufio.NewReaderSize(f, 1<<18), func(r *Record) error {
				if r.kind != kind {
					return nil
				}
				g := group(r.Street)
				switch kind {
				case isAddress:
					b.address(g, r, source)
				case isStreet:
					b.point(g, r, source)
				case isCrossing:
					id, err := strconv.Atoi(r.Street2[1:])
					if err != nil {
						return err
					}
					s := b.point(g, r, source)
					s.crossings = append(s.crossings, 2*id+int(r.Street2[0]-'0'))
				}
				return nil
			})
			f.Close()
			if err != nil {
				return nil, err
			}
		}
	}
	var out []*street
	for _, g := range order {
		out = append(out, g.streets...)
	}
	return out, nil
}

// ---------------------------------------------------------------- writing

func (b *builder) fill(ctx context.Context, db *sql.DB, sources []BuildSource) error {
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	b.db = tx
	if b.put.street, err = tx.Prepare(`INSERT INTO streets VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`); err != nil {
		return err
	}
	if b.put.houses, err = tx.Prepare(`INSERT INTO houses VALUES (?,?)`); err != nil {
		return err
	}
	// Workers sort the piles out; this goroutine writes them, in order.
	type result struct {
		streets []*street
		err     error
	}
	results := make([]chan result, piles)
	for i := range results {
		results[i] = make(chan result, 1)
	}
	room := make(chan struct{}, 2*workers) // piles in memory
	next := make(chan int)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range next {
				s, err := b.work(i, len(sources))
				results[i] <- result{s, err}
			}
		})
	}
	wg.Go(func() {
		defer close(next)
		for i := range piles {
			select {
			case room <- struct{}{}:
			case <-stop:
				return
			}
			select {
			case next <- i:
			case <-stop:
				return
			}
		}
	})
	defer wg.Wait()
	defer close(stop)
	for i := range results {
		var r result
		select {
		case r = <-results[i]:
		case <-ctx.Done():
			return ctx.Err()
		}
		if r.err != nil {
			return r.err
		}
		for _, s := range r.streets {
			if err := b.write(s); err != nil {
				return err
			}
		}
		results[i] = nil
		<-room
	}
	return b.finish(tx, sources)
}

func (b *builder) area(l label) *middle {
	m := b.areas[l]
	if m == nil {
		m = &middle{area: int64(len(b.areas) + 1)}
		b.areas[l] = m
	}
	return m
}

func (b *builder) write(s *street) error {
	m := s.points
	area := b.area(s.label)
	slices.SortStableFunc(s.houses, func(x, y *entry) int { return cmp.Or(cmp.Compare(x.N, y.N), cmp.Compare(x.Suffix, y.Suffix)) })
	b.streets++
	id := b.streets
	var low, high uint32
	if len(s.houses) > 0 {
		m = middle{}
		low, high = s.houses[0].N, s.houses[len(s.houses)-1].N
		var codes []string
		at := map[string]uint32{}
		hs := make([]house, len(s.houses))
		for i, e := range s.houses {
			m.add(e.lat, e.lon)
			area.add(e.lat, e.lon)
			b.perSrc[e.source]++
			h := e.house
			h.lat, h.lon, h.source = toUnits(e.lat), toUnits(e.lon), uint8(e.source)
			if e.postcode != "" {
				if at[e.postcode] == 0 {
					codes = append(codes, e.postcode)
					at[e.postcode] = uint32(len(codes))
				}
				h.code = at[e.postcode]
				c := b.codes[e.postcode]
				if c == nil {
					c = &middle{area: area.area}
					b.codes[e.postcode] = c
				}
				c.add(e.lat, e.lon)
			}
			hs[i] = h
			b.cells = append(b.cells, inCell{cellOf(e.lat, e.lon), id, uint32(i), h.lat, h.lon, h.block})
		}
		if _, err := b.put.houses.Exec(id, packHouses(codes, hs)); err != nil {
			return err
		}
		b.built.Houses += len(hs)
	}
	if m.n == 0 {
		return nil
	}
	if len(s.houses) == 0 {
		area.add(m.lat/float64(m.n), m.lon/float64(m.n))
	}
	// The label point is the house, or piece of road, in the middle.
	lat, lon := m.lat/float64(m.n), m.lon/float64(m.n)
	if len(s.houses) > 0 {
		e := slices.MinFunc(s.houses, func(x, y *entry) int {
			return cmp.Compare(meters(lat, lon, x.lat, x.lon), meters(lat, lon, y.lat, y.lon))
		})
		lat, lon = e.lat, e.lon
	}
	for _, c := range s.crossings {
		b.cross[c/2].street[c%2] = id
	}
	b.built.Streets++
	_, err := b.put.street.Exec(id, s.name, area.area, lat, lon, m.south, m.west, m.north, m.east, len(s.houses), low, high)
	return err
}

func (b *builder) finish(tx *sql.Tx, sources []BuildSource) error {
	// Crossings, listed with both streets.
	type side struct {
		street, other int64
		lat, lon      int32
	}
	var sides []side
	for _, c := range b.cross {
		if x, y := c.street[0], c.street[1]; x != 0 && y != 0 && x != y {
			lat, lon := toUnits(c.lat), toUnits(c.lon)
			sides = append(sides, side{x, y, lat, lon}, side{y, x, lat, lon})
		}
	}
	slices.SortFunc(sides, func(a, b side) int {
		return cmp.Or(cmp.Compare(a.street, b.street), cmp.Compare(a.other, b.other), cmp.Compare(a.lat, b.lat), cmp.Compare(a.lon, b.lon))
	})
	sides = slices.Compact(sides)
	b.built.Crossings = len(sides) / 2
	put, err := tx.Prepare(`INSERT INTO crossings VALUES (?,?)`)
	if err != nil {
		return err
	}
	for i := 0; i < len(sides); {
		n := i
		var data []byte
		var last side
		for ; n < len(sides) && sides[n].street == sides[i].street; n++ {
			c := sides[n]
			data = binary.AppendUvarint(data, uint64(c.other-last.other))
			data = binary.AppendVarint(data, int64(c.lat-last.lat))
			data = binary.AppendVarint(data, int64(c.lon-last.lon))
			last = c
		}
		if _, err := put.Exec(sides[i].street, data); err != nil {
			return err
		}
		i = n
	}
	// The grid.
	slices.SortFunc(b.cells, func(a, b inCell) int {
		return cmp.Or(cmp.Compare(a.cell, b.cell), cmp.Compare(a.street, b.street), cmp.Compare(a.house, b.house))
	})
	if put, err = tx.Prepare(`INSERT INTO cells VALUES (?,?)`); err != nil {
		return err
	}
	for i := 0; i < len(b.cells); {
		n := i
		var data []byte
		var last inCell
		for ; n < len(b.cells) && b.cells[n].cell == b.cells[i].cell; n++ {
			c := b.cells[n]
			data = binary.AppendUvarint(data, uint64(c.street-last.street))
			flags := uint64(c.house) << 1
			if c.block {
				flags |= 1
			}
			data = binary.AppendUvarint(data, flags)
			data = binary.AppendVarint(data, int64(c.lat-last.lat))
			data = binary.AppendVarint(data, int64(c.lon-last.lon))
			last = c
		}
		if _, err := put.Exec(b.cells[i].cell, data); err != nil {
			return err
		}
		i = n
	}
	if put, err = tx.Prepare(`INSERT INTO postcodes VALUES (?,?,?,?,?,?,?,?,?)`); err != nil {
		return err
	}
	for code, m := range b.codes {
		if _, err := put.Exec(code, m.area, m.n, m.lat/float64(m.n), m.lon/float64(m.n), m.south, m.west, m.north, m.east); err != nil {
			return err
		}
	}
	b.built.Postcodes = len(b.codes)
	if put, err = tx.Prepare(`INSERT INTO areas VALUES (?,?,?,?,?,?,?,?)`); err != nil {
		return err
	}
	for l, m := range b.areas {
		n := max(m.n, 1)
		if _, err := put.Exec(m.area, l.locality, "", l.city, l.region, m.lat/float64(n), m.lon/float64(n), m.n); err != nil {
			return err
		}
	}
	id := int64(len(b.areas))
	for i := range b.towns {
		t := &b.towns[i]
		id++
		in := b.town(t.Lat, t.Lon)
		if _, err := put.Exec(id, t.Street, t.Locality, in.city, in.region, t.Lat, t.Lon, 0); err != nil {
			return err
		}
	}
	for i, s := range sources {
		if _, err := tx.Exec(`INSERT INTO sources VALUES (?,?,?,?,?)`, i, s.Name, s.Credit, s.URL, b.perSrc[i]); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta VALUES ('format', ?)`, fileFormat); err != nil {
		return err
	}
	return tx.Commit()
}
