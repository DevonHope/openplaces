package gtfs

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"openplaces/internal/mvt"
)

// A timetable repeats itself: a bus line makes the same stops all day, and most of its trips
// take the same time between them. So trips that make the same stops share a pattern,
// those that also take the same times share a profile, and a trip is a pattern, a profile and
// a start. Ten million stop times shrink to a few hundred thousand short rows.
const schema = `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID;
CREATE TABLE agencies (id INTEGER PRIMARY KEY, name TEXT NOT NULL, url TEXT NOT NULL, timezone TEXT NOT NULL);
CREATE TABLE routes (
	id INTEGER PRIMARY KEY, route_id TEXT NOT NULL, agency INTEGER NOT NULL,
	short TEXT NOT NULL, long TEXT NOT NULL, kind TEXT NOT NULL, color TEXT NOT NULL, text_color TEXT NOT NULL,
	url TEXT NOT NULL, sort INTEGER NOT NULL
);
CREATE TABLE stops (
	id INTEGER PRIMARY KEY, stop_id TEXT NOT NULL, code TEXT NOT NULL, name TEXT NOT NULL, platform TEXT NOT NULL,
	lat REAL NOT NULL, lon REAL NOT NULL, timezone TEXT NOT NULL, wheelchair INTEGER NOT NULL,
	station INTEGER NOT NULL   -- the stop it is shown as; itself for most
);
CREATE TABLE services (id INTEGER PRIMARY KEY, first TEXT NOT NULL, days BLOB NOT NULL); -- a bit for each day from first
CREATE TABLE shapes (id INTEGER PRIMARY KEY, line BLOB NOT NULL);
CREATE TABLE patterns (
	id INTEGER PRIMARY KEY, route INTEGER NOT NULL, direction INTEGER NOT NULL, headsign TEXT NOT NULL,
	shape INTEGER NOT NULL, trips INTEGER NOT NULL,
	stops BLOB NOT NULL        -- for each: stop, 1 if nobody can board, stop_sequence, earliest and latest seconds after the start
);
CREATE TABLE profiles (id INTEGER PRIMARY KEY, times BLOB NOT NULL); -- for each stop: ride to it, wait at it
CREATE TABLE trips (
	id INTEGER PRIMARY KEY, trip_id TEXT NOT NULL, pattern INTEGER NOT NULL, service INTEGER NOT NULL,
	start INTEGER NOT NULL,    -- seconds after the service day began; -1 when it runs by frequencies
	profile INTEGER NOT NULL, name TEXT NOT NULL
);
CREATE TABLE frequencies (trip INTEGER NOT NULL, first INTEGER NOT NULL, last INTEGER NOT NULL, every INTEGER NOT NULL, exact INTEGER NOT NULL);
`

const indexes = `
CREATE INDEX trips_pattern ON trips(pattern, start);
CREATE INDEX trips_id ON trips(trip_id);
`

// Summary tells what an import found.
type Summary struct {
	Agencies                                 []string
	Routes, Stops, Trips, StopTimes, Skipped int
	First, Last                              string // days with service, YYYY-MM-DD
	MinLon, MinLat, MaxLon, MaxLat           float64
}

const day = "20060102"

type impRoute struct {
	Route
	used bool
}

type impStop struct {
	id, code, name, platform, zone, parent string
	lat, lon                               float64
	wheelchair, kind                       int
	station                                int32
	used                                   bool
}

type impTrip struct {
	id, name        string
	route, service  int32
	headsign, shape int32
	direction       int8
	times           []byte // for each stop: sequence, stop, flags, arrival, departure; numbers as differences
	lastSeq         int64
	lastTime        int64
	unsorted        bool
	broken          bool
}

const (
	noBoarding = 1 << iota
	noTime
)

type importer struct {
	ctx      context.Context
	zip      *archive
	only     []string
	agencies []Agency
	agencyAt map[string]int32
	routes   []impRoute
	routeAt  map[string]int32
	stops    []impStop
	stopAt   map[string]int32
	services []*serviceDays
	servAt   map[string]int32
	texts    []string
	textAt   map[string]int32
	trips    []impTrip
	tripAt   map[string]int32
	sum      Summary
}

type serviceDays struct {
	on   map[string]bool
	used bool
}

// Import reads the zip into a new database at out, which must not exist. only limits it to
// some routes, by id or short name; with a minus in front it leaves them out.
func Import(ctx context.Context, zipFile, out string, only []string) (Summary, error) {
	z, closer, err := openZip(zipFile)
	if err != nil {
		return Summary{}, err
	}
	defer closer.Close()
	im := &importer{ctx: ctx, zip: z, only: only, agencyAt: map[string]int32{}, routeAt: map[string]int32{}, stopAt: map[string]int32{},
		servAt: map[string]int32{}, textAt: map[string]int32{}, tripAt: map[string]int32{}}
	for _, step := range []func() error{im.readAgencies, im.readRoutes, im.readServices, im.readStops, im.readTrips, im.readStopTimes} {
		if err := step(); err != nil {
			return im.sum, err
		}
		if err := ctx.Err(); err != nil {
			return im.sum, err
		}
	}
	db, err := sql.Open("sqlite", "file:"+out+"?_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-65536)")
	if err != nil {
		return im.sum, err
	}
	db.SetMaxOpenConns(1)
	err = im.write(db)
	if err = errors.Join(err, db.Close()); err != nil {
		os.Remove(out)
		return im.sum, err
	}
	// It was written without a journal; make sure it is on disk before anything refers to it.
	f, err := os.OpenFile(out, os.O_RDWR, 0)
	if err == nil {
		err = errors.Join(f.Sync(), f.Close())
	}
	return im.sum, err
}

func (im *importer) readAgencies() error {
	var id, name, url, zone int
	return im.zip.read("agency.txt", maxRows, func(c func(string) int) {
		id, name, url, zone = c("agency_id"), c("agency_name"), c("agency_url"), c("agency_timezone")
	}, func(r *row) error {
		if _, err := time.LoadLocation(r.str(zone)); err != nil || r.str(zone) == "" {
			return fmt.Errorf("unknown time zone %q", r.str(zone))
		}
		im.agencyAt[r.str(id)] = int32(len(im.agencies))
		im.agencies = append(im.agencies, Agency{Name: r.text(name), URL: r.str(url), Timezone: r.str(zone)})
		return nil
	})
}

func (im *importer) readRoutes() error {
	if len(im.agencies) == 0 {
		return errors.New("agency.txt is empty")
	}
	var id, agency, short, long, kind, color, text, url, sort int
	return im.zip.read("routes.txt", maxRows, func(c func(string) int) {
		id, agency, short, long, kind = c("route_id"), c("agency_id"), c("route_short_name"), c("route_long_name"), c("route_type")
		color, text, url, sort = c("route_color"), c("route_text_color"), c("route_url"), c("route_sort_order")
	}, func(r *row) error {
		k := kindOf(r.num(kind, 3))
		if !im.wants(r.str(id), r.str(short)) {
			return nil
		}
		x := Route{ID: r.str(id), Agency: im.agencyAt[r.str(agency)], Short: r.text(short), Long: r.text(long), Kind: k, URL: r.str(url), Sort: r.num(sort, 0)}
		x.Color, x.TextColor = colors(k, r.str(color), r.str(text))
		im.routeAt[x.ID] = int32(len(im.routes))
		im.routes = append(im.routes, impRoute{Route: x})
		return nil
	})
}

// wants applies the owner's choice of routes: names to take, or, with a minus, to leave out.
func (im *importer) wants(id, short string) bool {
	named, listed := false, false
	for _, x := range im.only {
		if n, out := strings.CutPrefix(x, "-"); out {
			if n == id || n == short {
				return false
			}
			continue
		}
		listed = true
		named = named || x == id || x == short
	}
	return named || !listed
}

func (im *importer) service(id string) *serviceDays {
	i, ok := im.servAt[id]
	if !ok {
		i = int32(len(im.services))
		im.servAt[id] = i
		im.services = append(im.services, &serviceDays{on: map[string]bool{}})
	}
	return im.services[i]
}

func (im *importer) readServices() error {
	// Far dates are typing errors or "for ever"; two years ahead is plenty.
	oldest, newest := time.Now().AddDate(-1, 0, 0), time.Now().AddDate(2, 0, 0)
	var id, from, to int
	var week [7]int
	err := im.zip.read("calendar.txt", maxRows, func(c func(string) int) {
		id, from, to = c("service_id"), c("start_date"), c("end_date")
		for i, d := range []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"} {
			week[i] = c(d)
		}
	}, func(r *row) error {
		s := im.service(r.str(id))
		a, err1 := time.Parse(day, r.str(from))
		b, err2 := time.Parse(day, r.str(to))
		if err1 != nil || err2 != nil {
			return fmt.Errorf("bad dates for service %q", r.str(id))
		}
		if a.Before(oldest) {
			a = oldest
		}
		if b.After(newest) {
			b = newest
		}
		for ; !a.After(b); a = a.AddDate(0, 0, 1) {
			if r.str(week[a.Weekday()]) == "1" {
				s.on[a.Format(day)] = true
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	var date, what int
	return im.zip.read("calendar_dates.txt", maxRows, func(c func(string) int) {
		id, date, what = c("service_id"), c("date"), c("exception_type")
	}, func(r *row) error {
		s := im.service(r.str(id))
		d, err := time.Parse(day, r.str(date))
		if err != nil {
			return fmt.Errorf("bad date %q", r.str(date))
		}
		if d.Before(oldest) || d.After(newest) {
			return nil
		}
		if r.str(what) == "2" {
			delete(s.on, r.str(date))
		} else {
			s.on[r.str(date)] = true
		}
		return nil
	})
}

func (im *importer) readStops() error {
	var id, code, name, platform, lat, lon, kind, parent, zone, wheel int
	err := im.zip.read("stops.txt", maxRows, func(c func(string) int) {
		id, code, name, platform, lat, lon = c("stop_id"), c("stop_code"), c("stop_name"), c("platform_code"), c("stop_lat"), c("stop_lon")
		kind, parent, zone, wheel = c("location_type"), c("parent_station"), c("stop_timezone"), c("wheelchair_boarding")
	}, func(r *row) error {
		y, ok1 := r.float(lat)
		x, ok2 := r.float(lon)
		if !ok1 || !ok2 || math.Abs(y) > 85 || math.Abs(x) > 180 || y == 0 && x == 0 {
			y, x = math.NaN(), math.NaN() // allowed for some; fatal only if a trip stops there
		}
		z := r.str(zone)
		if z != "" {
			if _, err := time.LoadLocation(z); err != nil {
				z = ""
			}
		}
		im.stopAt[r.str(id)] = int32(len(im.stops))
		im.stops = append(im.stops, impStop{id: r.str(id), code: r.text(code), name: r.text(name), platform: r.text(platform), lat: y, lon: x,
			kind: r.num(kind, 0), parent: r.str(parent), zone: z, wheelchair: r.num(wheel, 0), station: int32(len(im.stops))})
		return nil
	})
	return err
}

func (im *importer) text(s string) int32 {
	i, ok := im.textAt[s]
	if !ok {
		i = int32(len(im.texts))
		im.textAt[s] = i
		im.texts = append(im.texts, s)
	}
	return i
}

func (im *importer) readTrips() error {
	var id, route, service, head, dir, shape, name int
	return im.zip.read("trips.txt", maxTrips, func(c func(string) int) {
		id, route, service, head, dir, shape, name = c("trip_id"), c("route_id"), c("service_id"), c("trip_headsign"), c("direction_id"), c("shape_id"), c("trip_short_name")
	}, func(r *row) error {
		rt, ok := im.routeAt[r.str(route)]
		if !ok {
			return nil // not wanted
		}
		s, ok := im.servAt[r.str(service)]
		if !ok || len(im.services[s].on) == 0 {
			im.sum.Skipped++
			return nil
		}
		im.tripAt[r.str(id)] = int32(len(im.trips))
		im.trips = append(im.trips, impTrip{id: r.str(id), name: r.text(name), route: rt, service: s, headsign: im.text(r.text(head)),
			direction: int8(min(max(r.num(dir, 0), 0), 1)), shape: im.text(r.str(shape))})
		return nil
	})
}

func (im *importer) readStopTimes() error {
	var trip, stop, seq, arr, dep, pickup int
	last, at := "", int32(-1) // rows of a trip usually follow each other
	size := 0
	err := im.zip.read("stop_times.txt", maxStopTimes, func(c func(string) int) {
		trip, stop, seq, arr, dep, pickup = c("trip_id"), c("stop_id"), c("stop_sequence"), c("arrival_time"), c("departure_time"), c("pickup_type")
	}, func(r *row) error {
		if id := r.str(trip); id != last || at < 0 {
			i, ok := im.tripAt[id]
			if !ok {
				i = -1
			}
			last, at = id, i
		}
		if at < 0 {
			return nil
		}
		s, ok := im.stopAt[r.str(stop)]
		t := &im.trips[at]
		if !ok { // a flexible service that serves an area, or a mistake
			t.times, t.broken = nil, true
		}
		if t.broken {
			return nil
		}
		n := int64(r.num(seq, 0))
		flags := uint64(0)
		if r.str(pickup) == "1" {
			flags |= noBoarding
		}
		a, d := r.str(arr), r.str(dep)
		if a == "" {
			a = d
		}
		if d == "" {
			d = a
		}
		ta, err1 := clock(a)
		td, err2 := clock(d)
		if a == "" {
			flags, ta, td, err1, err2 = flags|noTime, int32(t.lastTime), int32(t.lastTime), nil, nil
		}
		if err1 != nil || err2 != nil {
			return fmt.Errorf("bad time %q", a+" "+d)
		}
		if len(t.times) > 0 && n <= t.lastSeq {
			t.unsorted = true
		}
		before := len(t.times)
		t.times = binary.AppendVarint(t.times, n-t.lastSeq)
		t.times = binary.AppendUvarint(t.times, uint64(s))
		t.times = binary.AppendUvarint(t.times, flags)
		t.times = binary.AppendVarint(t.times, int64(ta)-t.lastTime)
		t.times = binary.AppendVarint(t.times, int64(td)-int64(ta))
		t.lastSeq, t.lastTime = n, int64(td)
		im.sum.StopTimes++
		if size += len(t.times) - before; size > maxTimeBytes {
			return errors.New("too much to hold in memory")
		}
		if im.sum.StopTimes%1_000_000 == 0 {
			return im.ctx.Err()
		}
		return nil
	})
	return err
}

type visit struct {
	seq      int64
	stop     int32
	flags    uint64
	arr, dep int64
}

// visits unpacks a trip and fills in the times its feed left out.
func (t *impTrip) visits(buf []visit) []visit {
	buf = buf[:0]
	var seq, at int64
	for b := t.times; len(b) > 0; {
		v := visit{}
		n := 0
		next := func(signed bool) (x int64) {
			var k int
			if signed {
				x, k = binary.Varint(b[n:])
			} else {
				var u uint64
				u, k = binary.Uvarint(b[n:])
				x = int64(u)
			}
			n += k
			return x
		}
		seq += next(true)
		v.seq, v.stop, v.flags = seq, int32(next(false)), uint64(next(false))
		v.arr = at + next(true)
		v.dep = v.arr + next(true)
		at = v.dep
		b = b[n:]
		buf = append(buf, v)
	}
	if t.unsorted {
		slices.SortStableFunc(buf, func(a, b visit) int { return cmp.Compare(a.seq, b.seq) })
	}
	for i := 1; i < len(buf); i++ {
		if buf[i].flags&noTime == 0 {
			continue
		}
		j := i
		for j < len(buf) && buf[j].flags&noTime != 0 {
			j++
		}
		if j == len(buf) {
			break
		}
		from, step := buf[i-1].dep, float64(buf[j].arr-buf[i-1].dep)/float64(j-i+1)
		for k := i; k < j; k++ {
			buf[k].arr = from + int64(step*float64(k-i+1))
			buf[k].dep = buf[k].arr
		}
		i = j
	}
	for i := 1; i < len(buf); i++ { // never back in time
		buf[i].arr = max(buf[i].arr, buf[i-1].dep)
		buf[i].dep = max(buf[i].dep, buf[i].arr)
	}
	return buf
}

type impPattern struct {
	route, shape, headsign int32
	direction              int8
	stops                  []visit // arr and dep hold the earliest and latest departure after the start
	trips                  int
}

func (im *importer) write(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	tx, err := db.BeginTx(im.ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var prepErr error
	insert := func(table string, cols int) func(...any) error {
		st, err := tx.Prepare(`INSERT INTO ` + table + ` VALUES (?` + strings.Repeat(",?", cols-1) + `)`)
		prepErr = errors.Join(prepErr, err)
		return func(v ...any) error { _, err := st.Exec(v...); return err }
	}
	addTrip, addProfile, addPattern := insert("trips", 7), insert("profiles", 2), insert("patterns", 7)
	addStop, addRoute, addAgency := insert("stops", 10), insert("routes", 10), insert("agencies", 4)
	addService, addShape, addFreq, addMeta := insert("services", 3), insert("shapes", 2), insert("frequencies", 5), insert("meta", 2)
	if prepErr != nil {
		return prepErr
	}

	frequent, err := im.frequencies(addFreq)
	if err != nil {
		return err
	}
	patterns := []*impPattern{}
	patternAt, profileAt := map[string]int32{}, map[string]int32{}
	noShape := im.text("")
	var buf []visit
	var key, prof []byte
	for i := range im.trips {
		t := &im.trips[i]
		buf = t.visits(buf)
		t.times = nil
		if len(buf) < 2 {
			im.sum.Skipped++
			continue
		}
		start := buf[0].dep
		key = binary.AppendVarint(key[:0], int64(t.route))
		for _, x := range []int64{int64(t.direction), int64(t.headsign), int64(t.shape)} {
			key = binary.AppendVarint(key, x)
		}
		prof = prof[:0]
		at := start
		for j, v := range buf {
			if j == 0 {
				v.arr = min(v.arr, start)
			}
			key = binary.AppendUvarint(binary.AppendUvarint(binary.AppendVarint(key, v.seq), uint64(v.stop)), v.flags&noBoarding)
			prof = binary.AppendUvarint(binary.AppendVarint(prof, v.arr-at), uint64(v.dep-v.arr))
			at = v.dep
		}
		p, ok := patternAt[string(key)]
		if !ok {
			p = int32(len(patterns))
			patternAt[string(key)] = p
			stops := slices.Clone(buf)
			for j := range stops {
				if s := &im.stops[stops[j].stop]; math.IsNaN(s.lat) {
					return fmt.Errorf("stop %q has no position", s.id)
				} else {
					s.used = true
				}
				stops[j].arr, stops[j].dep = math.MaxInt64, 0
			}
			patterns = append(patterns, &impPattern{route: t.route, shape: t.shape, headsign: t.headsign, direction: t.direction, stops: stops})
			im.routes[t.route].used = true
		}
		pt := patterns[p]
		pt.trips++
		for j, v := range buf {
			pt.stops[j].arr, pt.stops[j].dep = min(pt.stops[j].arr, v.dep-start), max(pt.stops[j].dep, v.dep-start)
		}
		pr, ok := profileAt[string(prof)]
		if !ok {
			pr = int32(len(profileAt))
			profileAt[string(prof)] = pr
			if err := addProfile(pr, prof); err != nil {
				return err
			}
		}
		if frequent[int32(i)] {
			start = -1
		}
		if err := addTrip(i, t.id, p, t.service, start, pr, t.name); err != nil {
			return err
		}
		im.sum.Trips++
		im.services[t.service].used = true
	}
	for _, s := range im.services {
		if !s.used {
			continue
		}
		for d := range s.on {
			if im.sum.First == "" || d < im.sum.First {
				im.sum.First = d
			}
			im.sum.Last = max(im.sum.Last, d)
		}
	}
	if im.sum.Trips == 0 {
		return errors.New("no trips: the timetable is empty, over, or has none of the routes asked for")
	}
	im.trips, im.tripAt, profileAt, patternAt = nil, nil, nil, nil

	shapes, err := im.shapes(patterns, addShape)
	if err != nil {
		return err
	}
	drawn := map[string]int32{} // for patterns without a shape, by their stops
	for i, p := range patterns {
		sh, ok := shapes[p.shape]
		if !ok || p.shape == noShape {
			var line []Point
			var k []byte
			for _, v := range p.stops {
				s := im.stops[v.stop]
				line = append(line, point(s.lat, s.lon))
				k = binary.AppendVarint(k, int64(v.stop))
			}
			if sh, ok = drawn[string(k)]; !ok {
				sh = int32(len(shapes) + len(drawn))
				drawn[string(k)] = sh
				if err := addShape(sh, pack(line)); err != nil {
					return err
				}
			}
		}
		var b []byte
		for _, v := range p.stops {
			b = binary.AppendUvarint(binary.AppendUvarint(b, uint64(v.stop)), v.flags&noBoarding)
			b = binary.AppendUvarint(binary.AppendVarint(b, v.seq), uint64(v.arr))
			b = binary.AppendUvarint(b, uint64(v.dep-v.arr))
		}
		if err := addPattern(i, p.route, p.direction, im.texts[p.headsign], sh, p.trips, b); err != nil {
			return err
		}
	}
	for i, s := range im.services {
		first, bits := s.bits()
		if err := addService(i, first, bits); err != nil {
			return err
		}
	}
	for i, a := range im.agencies {
		im.sum.Agencies = append(im.sum.Agencies, a.Name)
		if err := addAgency(i, a.Name, a.URL, a.Timezone); err != nil {
			return err
		}
	}
	for i, r := range im.routes {
		if r.used {
			im.sum.Routes++
			if err := addRoute(i, r.ID, r.Agency, r.Short, r.Long, r.Kind, r.Color, r.TextColor, r.URL, r.Sort); err != nil {
				return err
			}
		}
	}
	im.mergeStations()
	im.sum.MinLon, im.sum.MinLat, im.sum.MaxLon, im.sum.MaxLat = 180, 90, -180, -90
	for i, s := range im.stops {
		if !s.used {
			continue
		}
		if s.station == int32(i) {
			im.sum.Stops++
		}
		im.sum.MinLon, im.sum.MaxLon = min(im.sum.MinLon, s.lon), max(im.sum.MaxLon, s.lon)
		im.sum.MinLat, im.sum.MaxLat = min(im.sum.MinLat, s.lat), max(im.sum.MaxLat, s.lat)
		if err := addStop(i, s.id, s.code, s.name, s.platform, s.lat, s.lon, s.zone, s.wheelchair, s.station); err != nil {
			return err
		}
	}
	iso := func(d string) string { return d[:4] + "-" + d[4:6] + "-" + d[6:] }
	im.sum.First, im.sum.Last = iso(im.sum.First), iso(im.sum.Last)
	for k, v := range map[string]string{"first": im.sum.First, "last": im.sum.Last} {
		if err := addMeta(k, v); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, err = db.Exec(indexes)
	return err
}

func (im *importer) frequencies(add func(...any) error) (map[int32]bool, error) {
	out := map[int32]bool{}
	var trip, from, to, every, exact int
	return out, im.zip.read("frequencies.txt", maxRows, func(c func(string) int) {
		trip, from, to, every, exact = c("trip_id"), c("start_time"), c("end_time"), c("headway_secs"), c("exact_times")
	}, func(r *row) error {
		t, ok := im.tripAt[r.str(trip)]
		if !ok {
			return nil
		}
		a, err1 := clock(r.str(from))
		b, err2 := clock(r.str(to))
		n := r.num(every, 0)
		if err1 != nil || err2 != nil || n < 10 {
			return fmt.Errorf("bad frequency for trip %q", r.str(trip))
		}
		out[t] = true
		return add(t, a, b, n, r.num(exact, 0))
	})
}

// bits gives the days with service as a first day and a bit for each from then on.
func (s *serviceDays) bits() (string, []byte) {
	days := slices.Sorted(maps.Keys(s.on))
	if len(days) == 0 {
		return "", []byte{}
	}
	first, _ := time.Parse(day, days[0])
	var bits []byte
	for _, d := range days {
		t, _ := time.Parse(day, d)
		n := int(t.Sub(first).Hours()+1) / 24
		for len(bits) <= n/8 {
			bits = append(bits, 0)
		}
		bits[n/8] |= 1 << (n % 8)
	}
	return first.Format(time.DateOnly), bits
}

// shapes stores the shapes that patterns use, without the points nobody would miss.
func (im *importer) shapes(patterns []*impPattern, add func(...any) error) (map[int32]int32, error) {
	wanted := map[int32]bool{}
	for _, p := range patterns {
		wanted[p.shape] = true
	}
	type at struct {
		seq int
		p   Point
	}
	points := map[int32][]at{}
	var id, lat, lon, seq int
	err := im.zip.read("shapes.txt", maxStopTimes, func(c func(string) int) {
		id, lat, lon, seq = c("shape_id"), c("shape_pt_lat"), c("shape_pt_lon"), c("shape_pt_sequence")
	}, func(r *row) error {
		s, ok := im.textAt[r.str(id)]
		if !ok || !wanted[s] {
			return nil
		}
		y, ok1 := r.float(lat)
		x, ok2 := r.float(lon)
		if ok1 && ok2 && math.Abs(y) <= 85 && math.Abs(x) <= 180 && (x != 0 || y != 0) {
			points[s] = append(points[s], at{r.num(seq, 0), point(y, x)})
		}
		return nil
	})
	out := map[int32]int32{}
	if err != nil {
		return nil, err
	}
	for _, s := range slices.Sorted(maps.Keys(points)) {
		ps := points[s]
		if len(ps) < 2 {
			continue
		}
		slices.SortStableFunc(ps, func(a, b at) int { return cmp.Compare(a.seq, b.seq) })
		line := make([]Point, len(ps))
		for i, p := range ps {
			line[i] = p.p
		}
		out[s] = int32(len(out))
		if err := add(out[s], pack(thin(line, 2))); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// thin drops points closer than so many metres to the line without them.
func thin(line []Point, meters float64) []Point {
	k := math.Cos(float64(line[0].Lat) / 1e6 * math.Pi / 180)
	ps := make([]mvt.Pt, len(line))
	for i, p := range line {
		ps[i] = mvt.Pt{X: float64(p.Lon) * k, Y: float64(p.Lat)}
	}
	ps = mvt.Simplify(ps, meters/0.111195) // a millionth of a degree is 11 cm
	out := make([]Point, len(ps))
	for i, p := range ps {
		out[i] = Point{int32(math.Round(p.X / k)), int32(math.Round(p.Y))}
	}
	return out
}

// platform matches what follows a station's name on its platforms: "Example Station - Bus Bay 2".
var platform = regexp.MustCompile(`(?i)^(.+?)(?:\s*[-–,/(]\s*|\s+at\s+|\s+)(?:(?:north|south|east|west|in|out)bound\s+)?(?:bus|subway|metro|train|rail|tram|streetcar|lrt)?\s*(?:platform|bay|track|berth|quay|gate|gleis|steig|bussteig|voie|perron|spoor)\b.*$`)

var leadingAt = regexp.MustCompile(`(?i)^at\s+`)

const stationReach = 300.0 // metres

// mergeStations decides which stop each is shown as: the station the feed names, or, where
// it names none, one of the platforms that share a station's name and place.
func (im *importer) mergeStations() {
	byName := map[string][]int32{}
	named := map[string]string{}
	for i := range im.stops {
		s := &im.stops[i]
		if !s.used {
			continue
		}
		if p, ok := im.stopAt[s.parent]; ok && s.parent != "" {
			if up, ok := im.stopAt[im.stops[p].parent]; ok && im.stops[p].parent != "" {
				p = up // from a boarding area over its platform to the station
			}
			if !math.IsNaN(im.stops[p].lat) {
				s.station = p
				continue
			}
		}
		base := s.name
		if m := platform.FindStringSubmatch(s.name); m != nil {
			base = strings.TrimSpace(m[1])
			named[strings.ToLower(base)] = base
			if s.platform == "" {
				s.platform = leadingAt.ReplaceAllString(strings.Trim(s.name[len(m[1]):], " -–,/()"), "")
			}
		}
		byName[strings.ToLower(base)] = append(byName[strings.ToLower(base)], int32(i))
	}
	for i := range im.stops { // stations are kept when a platform of theirs is
		if s := &im.stops[i]; s.used && s.station != int32(i) {
			im.stops[s.station].used = true
		}
	}
	for low, base := range named {
		rest := byName[low]
		slices.SortFunc(rest, func(a, b int32) int { return cmp.Compare(im.stops[a].id, im.stops[b].id) })
		for len(rest) > 0 {
			head := rest[0]
			var later []int32
			var lat, lon float64
			n := 0
			for _, i := range rest {
				if meters(im.stops[head], im.stops[i]) > stationReach {
					later = append(later, i)
					continue
				}
				im.stops[i].station = head
				lat, lon, n = lat+im.stops[i].lat, lon+im.stops[i].lon, n+1
			}
			if n > 1 {
				im.stops[head].name, im.stops[head].lat, im.stops[head].lon = base, lat/float64(n), lon/float64(n)
				im.stops[head].code = "" // it is one platform's
			}
			rest = later
		}
	}
}

func meters(a, b impStop) float64 {
	return math.Hypot(a.lat-b.lat, (a.lon-b.lon)*math.Cos(a.lat*math.Pi/180)) * 111195
}
