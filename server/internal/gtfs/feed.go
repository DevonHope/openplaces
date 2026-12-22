package gtfs

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

var ErrNotFound = errors.New("not found")

type Agency struct{ Name, URL, Timezone string }

type Route struct {
	ID        string
	Agency    int32
	Short     string
	Long      string
	Kind      string
	Color     string
	TextColor string
	URL       string
	Sort      int
}

// Label is what the line is called on signs and vehicles.
func (r *Route) Label() string {
	if r.Short != "" {
		return r.Short
	}
	return r.Long
}

type Stop struct {
	ID, Code, Name, Platform string
	Lat, Lon                 float64
	Wheelchair               int
	zone                     string
	station                  int32
}

type call struct {
	stop       int32
	noBoarding bool
	seq        int64
	lo, hi     int64 // earliest and latest departure after the start of the trip
}

type pattern struct {
	route     int32
	direction int
	headsign  string
	shape     int32
	trips     int
	calls     []call
}

type visitAt struct{ pattern, pos int32 }

type frequency struct {
	trip               int64
	first, last, every int64
	exact              bool
}

// Feed is one imported timetable, open for reading. Everything but the trips is held in
// memory, a few megabytes for a big city.
type Feed struct {
	First, Last string // days with service
	Agencies    []Agency
	db          *sql.DB
	loc         *time.Location
	routes      map[int32]*Route
	routeAt     map[string]int32
	stops       map[int32]*Stop
	stopAt      map[string]int32
	members     map[int32][]int32 // stops by the one they are shown as
	services    map[int32]serviceBits
	patterns    map[int32]*pattern
	at          map[int32][]visitAt // by stop
	frequent    map[int32][]frequency
}

type serviceBits struct {
	first time.Time
	days  []byte
}

func (s serviceBits) on(d time.Time) bool {
	n := int(d.Sub(s.first).Hours()+1) / 24
	return !d.Before(s.first) && n/8 < len(s.days) && s.days[n/8]&(1<<(n%8)) != 0
}

func Open(file string) (*Feed, error) {
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro&immutable=1")
	if err != nil {
		return nil, err
	}
	f := &Feed{db: db, routes: map[int32]*Route{}, routeAt: map[string]int32{}, stops: map[int32]*Stop{}, stopAt: map[string]int32{}, members: map[int32][]int32{},
		services: map[int32]serviceBits{}, patterns: map[int32]*pattern{}, at: map[int32][]visitAt{}, frequent: map[int32][]frequency{}}
	if err := f.load(); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return f, nil
}

func (f *Feed) Close() error { return f.db.Close() }

func each(db *sql.DB, query string, scan func(*sql.Rows) error) error {
	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (f *Feed) load() error {
	err := errors.Join(
		f.db.QueryRow(`SELECT (SELECT value FROM meta WHERE key='first'), (SELECT value FROM meta WHERE key='last')`).Scan(&f.First, &f.Last),
		each(f.db, `SELECT name, url, timezone FROM agencies ORDER BY id`, func(r *sql.Rows) error {
			var a Agency
			err := r.Scan(&a.Name, &a.URL, &a.Timezone)
			f.Agencies = append(f.Agencies, a)
			return err
		}),
		each(f.db, `SELECT id, route_id, agency, short, long, kind, color, text_color, url, sort FROM routes`, func(r *sql.Rows) error {
			var id int32
			var x Route
			err := r.Scan(&id, &x.ID, &x.Agency, &x.Short, &x.Long, &x.Kind, &x.Color, &x.TextColor, &x.URL, &x.Sort)
			f.routes[id], f.routeAt[x.ID] = &x, id
			return err
		}),
		each(f.db, `SELECT id, stop_id, code, name, platform, lat, lon, timezone, wheelchair, station FROM stops ORDER BY id`, func(r *sql.Rows) error {
			var id int32
			var s Stop
			err := r.Scan(&id, &s.ID, &s.Code, &s.Name, &s.Platform, &s.Lat, &s.Lon, &s.zone, &s.Wheelchair, &s.station)
			f.stops[id], f.stopAt[s.ID] = &s, id
			f.members[s.station] = append(f.members[s.station], id)
			return err
		}),
		each(f.db, `SELECT id, first, days FROM services`, func(r *sql.Rows) error {
			var id int32
			var first string
			var s serviceBits
			if err := r.Scan(&id, &first, &s.days); err != nil || first == "" {
				return err
			}
			var err error
			s.first, err = time.Parse(time.DateOnly, first)
			f.services[id] = s
			return err
		}),
		each(f.db, `SELECT id, route, direction, headsign, shape, trips, stops FROM patterns ORDER BY id`, func(r *sql.Rows) error {
			var id int32
			var p pattern
			var b []byte
			if err := r.Scan(&id, &p.route, &p.direction, &p.headsign, &p.shape, &p.trips, &b); err != nil {
				return err
			}
			for d := (reader{b: b}); d.more(); {
				c := call{stop: int32(d.uint()), noBoarding: d.uint() == 1, seq: d.int(), lo: int64(d.uint())}
				c.hi = c.lo + int64(d.uint())
				f.at[c.stop] = append(f.at[c.stop], visitAt{id, int32(len(p.calls))})
				p.calls = append(p.calls, c)
			}
			f.patterns[id] = &p
			return nil
		}),
		each(f.db, `SELECT t.pattern, f.trip, f.first, f.last, f.every, f.exact FROM frequencies f JOIN trips t ON t.id = f.trip`, func(r *sql.Rows) error {
			var p int32
			var x frequency
			err := r.Scan(&p, &x.trip, &x.first, &x.last, &x.every, &x.exact)
			f.frequent[p] = append(f.frequent[p], x)
			return err
		}))
	if err != nil {
		return err
	}
	if len(f.Agencies) == 0 {
		return errors.New("no agency")
	}
	f.loc, err = time.LoadLocation(f.Agencies[0].Timezone) // GTFS wants one zone for all of a feed's agencies
	return err
}

type reader struct{ b []byte }

func (r *reader) more() bool { return len(r.b) > 0 }

func (r *reader) uint() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.b = nil
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) int() int64 {
	v, n := binary.Varint(r.b)
	if n <= 0 {
		r.b = nil
		return 0
	}
	r.b = r.b[n:]
	return v
}

// ---------------------------------------------------------------- looking up

// Location is the time zone of a stop.
func (f *Feed) location(s *Stop) *time.Location {
	for _, z := range []string{s.zone, f.stops[s.station].zone} {
		if z != "" {
			if l, err := time.LoadLocation(z); err == nil {
				return l
			}
		}
	}
	return f.loc
}

func (f *Feed) Route(id string) (*Route, bool) {
	i, ok := f.routeAt[id]
	return f.routes[i], ok
}

// Kinds lists the kinds of transit in the feed, the most prominent first.
func (f *Feed) Kinds() []string {
	out := []string{}
	for _, k := range Kinds {
		for _, r := range f.routes {
			if r.Kind == k {
				out = append(out, k)
				break
			}
		}
	}
	return out
}

func (f *Feed) AgencyOf(r *Route) Agency {
	if int(r.Agency) < len(f.Agencies) {
		return f.Agencies[r.Agency]
	}
	return f.Agencies[0]
}

// Shown is the stop or station that the stop with this id is shown as.
func (f *Feed) Shown(id string) (*Stop, bool) {
	i, ok := f.stopAt[id]
	if !ok {
		return nil, false
	}
	return f.stops[f.stops[i].station], true
}

func byProminence(a, b *Route) int {
	return cmp.Or(cmp.Compare(slices.Index(Kinds, a.Kind), slices.Index(Kinds, b.Kind)), cmp.Compare(a.Sort, b.Sort), natural(a.Label(), b.Label()), cmp.Compare(a.ID, b.ID))
}

// natural puts 9 before 10.
func natural(a, b string) int {
	num := func(s string) (n int) {
		for _, c := range s {
			if c < '0' || c > '9' || n > 1e6 {
				break
			}
			n = n*10 + int(c-'0')
		}
		return n
	}
	return cmp.Or(cmp.Compare(num(a), num(b)), strings.Compare(a, b))
}

// Members are the ids of the stops shown as this one: the platforms of a station.
func (f *Feed) Members(id string) []string {
	var out []string
	if i, ok := f.stopAt[id]; ok {
		for _, m := range f.members[f.stops[i].station] {
			out = append(out, f.stops[m].ID)
		}
	}
	return out
}

// RoutesAt lists the routes that serve a stop or station, the most prominent first.
func (f *Feed) RoutesAt(id string) []*Route {
	i, ok := f.stopAt[id]
	if !ok {
		return nil
	}
	return f.routesAt(f.stops[i].station)
}

func (f *Feed) routesAt(station int32) []*Route {
	seen := map[int32]bool{}
	var out []*Route
	for _, m := range f.members[station] {
		for _, v := range f.at[m] {
			if r := f.patterns[v.pattern].route; !seen[r] {
				seen[r] = true
				out = append(out, f.routes[r])
			}
		}
	}
	slices.SortFunc(out, byProminence)
	return out
}

// Direction is one way of a route: the stops of its most usual course.
type Direction struct {
	Headsign string
	Stops    []*Stop
	Variants int // other courses of the same direction and destination
}

// Course lists a route's directions, the usual ones first, and the lines it runs on.
func (f *Feed) Course(ctx context.Context, id string) ([]Direction, [][]Point, error) {
	i, ok := f.routeAt[id]
	if !ok {
		return nil, nil, ErrNotFound
	}
	type key struct {
		direction int
		headsign  string
	}
	groups := map[key][]*pattern{}
	total := map[key]int{}
	shapes := map[int32]bool{}
	for _, p := range f.patterns {
		if p.route == i {
			k := key{p.direction, p.headsign}
			groups[k] = append(groups[k], p)
			total[k] += p.trips
			shapes[p.shape] = true
		}
	}
	keys := make([]key, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b key) int {
		return cmp.Or(cmp.Compare(total[b], total[a]), cmp.Compare(a.direction, b.direction), cmp.Compare(a.headsign, b.headsign))
	})
	var out []Direction
	for _, k := range keys {
		best := slices.MaxFunc(groups[k], func(a, b *pattern) int {
			return cmp.Or(cmp.Compare(a.trips, b.trips), cmp.Compare(len(a.calls), len(b.calls)), cmp.Compare(b.shape, a.shape))
		})
		d := Direction{Headsign: f.destination(best), Variants: len(groups[k]) - 1}
		for _, c := range best.calls {
			d.Stops = append(d.Stops, f.stops[f.stops[c.stop].station])
		}
		out = append(out, d)
	}
	var lines [][]Point
	for _, s := range sortedKeys(shapes) {
		var b []byte
		if err := f.db.QueryRowContext(ctx, `SELECT line FROM shapes WHERE id=?`, s).Scan(&b); err != nil {
			return nil, nil, err
		}
		lines = append(lines, thin(unpack(b), 4))
	}
	return out, lines, nil
}

func sortedKeys[V any](m map[int32]V) []int32 {
	out := make([]int32, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (f *Feed) destination(p *pattern) string {
	if p.headsign != "" {
		return p.headsign
	}
	return f.stops[f.stops[p.calls[len(p.calls)-1].stop].station].Name
}

// ---------------------------------------------------------------- times

// serviceStart is when a service day begins: noon minus twelve hours, which is not midnight
// on the days the clocks change.
func (f *Feed) serviceStart(d time.Time) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, f.loc).Add(-12 * time.Hour)
}

// Trip is one run of a trip on one day.
type Trip struct {
	ID       string
	Name     string // some railways number their trains
	Date     string // service day, YYYYMMDD
	Start    string // H:MM:SS, tells runs by frequency apart
	Route    *Route
	Headsign string
	Loose    bool // runs every so many minutes, not at set times
	pattern  int32
}

// Call is a trip's stop at a place.
type Call struct {
	Stop       *Stop
	Seq        int64
	Arrive     time.Time
	Depart     time.Time
	NoBoarding bool
	Last       bool
}

// Departure is a trip calling at a stop.
type Departure struct {
	Trip
	Call
	Before []Call // the calls before this one, for passing on delays
	Zone   *time.Location
}

const lookback = 90 * time.Minute // trips this late may still come

// Departures lists what is planned to leave a stop or station from a while before now until
// the end of the window, in order of time.
func (f *Feed) Departures(ctx context.Context, id string, now time.Time, window time.Duration) ([]Departure, error) {
	i, ok := f.stopAt[id]
	if !ok {
		return nil, ErrNotFound
	}
	from, to := now.Add(-lookback), now.Add(window)
	var out []Departure
	for back := range 4 { // a trip can end days after its service day began
		date := from.In(f.loc).AddDate(0, 0, 2-back)
		date = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
		zero := f.serviceStart(date)
		if zero.After(to) {
			continue
		}
		lo, hi := int64(from.Sub(zero)/time.Second), int64(to.Sub(zero)/time.Second)
		for _, m := range f.members[f.stops[i].station] {
			for _, v := range f.at[m] {
				p := f.patterns[v.pattern]
				c := p.calls[v.pos]
				if c.noBoarding || int(v.pos) == len(p.calls)-1 {
					continue
				}
				err := f.runs(ctx, v.pattern, date, lo-c.hi, hi-c.lo, func(t Trip, start int64, profile []byte) {
					calls := f.calls(p, zero, start, profile)
					if d := calls[v.pos]; !d.Depart.Before(from) && !d.Depart.After(to) {
						out = append(out, Departure{t, d, calls[:v.pos], f.location(d.Stop)})
					}
				})
				if err != nil {
					return nil, err
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Departure) int { return a.Depart.Compare(b.Depart) })
	return out, nil
}

// runs calls each for the runs of a pattern that start between lo and hi on a service day.
func (f *Feed) runs(ctx context.Context, id int32, date time.Time, lo, hi int64, each func(t Trip, start int64, profile []byte)) error {
	if hi < 0 {
		return nil
	}
	p := f.patterns[id]
	trip := Trip{Date: date.Format(day), Route: f.routes[p.route], Headsign: f.destination(p), pattern: id}
	rows, err := f.db.QueryContext(ctx, `SELECT t.trip_id, t.name, t.service, t.start, p.times FROM trips t JOIN profiles p ON p.id = t.profile
		WHERE t.pattern = ? AND t.start BETWEEN ? AND ?`, id, max(lo, 0), hi)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var service int32
		var start int64
		var profile []byte
		t := trip
		if err := rows.Scan(&t.ID, &t.Name, &service, &start, &profile); err != nil {
			return err
		}
		if f.services[service].on(date) {
			t.Start = hms(start)
			each(t, start, profile)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, q := range f.frequent[id] {
		if q.last < lo || q.first > hi {
			continue
		}
		var service int32
		var profile []byte
		t := trip
		if err := f.db.QueryRowContext(ctx, `SELECT t.trip_id, t.name, t.service, p.times FROM trips t JOIN profiles p ON p.id = t.profile WHERE t.id = ?`, q.trip).
			Scan(&t.ID, &t.Name, &service, &profile); err != nil {
			return err
		}
		if !f.services[service].on(date) {
			continue
		}
		t.Loose = !q.exact
		start := q.first
		if start < lo {
			start += (lo - start + q.every - 1) / q.every * q.every
		}
		for ; start < q.last && start <= hi; start += q.every {
			t.Start = hms(start)
			each(t, start, profile)
		}
	}
	return nil
}

func hms(s int64) string { return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60) }

func (f *Feed) calls(p *pattern, zero time.Time, start int64, profile []byte) []Call {
	out := make([]Call, len(p.calls))
	r := reader{b: profile}
	at := start
	for i, c := range p.calls {
		arrive := at + r.int()
		at = arrive + int64(r.uint())
		out[i] = Call{f.stops[c.stop], c.seq, zero.Add(time.Duration(arrive) * time.Second), zero.Add(time.Duration(at) * time.Second), c.noBoarding, i == len(p.calls)-1}
	}
	return out
}

// FindTrip returns a run of a trip with all its calls. Without a date it is the one closest
// to now; start tells runs by frequency apart.
func (f *Feed) FindTrip(ctx context.Context, id, date, start string, now time.Time) (Trip, []Call, error) {
	var t Trip
	var service int32
	var at int64
	var profile []byte
	err := f.db.QueryRowContext(ctx, `SELECT t.trip_id, t.name, t.pattern, t.service, t.start, p.times FROM trips t JOIN profiles p ON p.id = t.profile WHERE t.trip_id = ?`, id).
		Scan(&t.ID, &t.Name, &t.pattern, &service, &at, &profile)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return t, nil, err
	}
	p := f.patterns[t.pattern]
	t.Route, t.Headsign, t.Loose = f.routes[p.route], f.destination(p), at < 0
	if at < 0 || start != "" && t.Loose {
		s, err := clock(start)
		if err != nil {
			return t, nil, ErrNotFound
		}
		at = int64(s)
	}
	t.Start = hms(at)
	if date != "" {
		d, err := time.Parse(day, date)
		if err != nil {
			return t, nil, ErrNotFound
		}
		t.Date = date
		return t, f.calls(p, f.serviceStart(d), at, profile), nil
	}
	best := time.Duration(1<<63 - 1)
	var calls []Call
	for off := -2; off <= 1; off++ {
		d := now.In(f.loc).AddDate(0, 0, off)
		d = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
		if !f.services[service].on(d) {
			continue
		}
		c := f.calls(p, f.serviceStart(d), at, profile)
		far := max(c[0].Depart.Sub(now), now.Sub(c[len(c)-1].Arrive), 0)
		if far < best {
			best, calls, t.Date = far, c, d.Format(day)
		}
	}
	if calls == nil {
		return t, nil, ErrNotFound
	}
	return t, calls, nil
}

// TripRoute is what a map needs to know about the trip a vehicle is on.
func (f *Feed) TripRoute(ctx context.Context, id string) (*Route, string, bool) {
	var p int32
	if f.db.QueryRowContext(ctx, `SELECT pattern FROM trips WHERE trip_id = ?`, id).Scan(&p) != nil {
		return nil, "", false
	}
	return f.routes[f.patterns[p].route], f.destination(f.patterns[p]), true
}

// Platform is what the feed calls the platform with this id, if it is one.
func (f *Feed) Platform(id string) string {
	if i, ok := f.stopAt[id]; ok {
		return f.stops[i].Platform
	}
	return ""
}

// Zone is the feed's time zone.
func (f *Feed) Zone() *time.Location { return f.loc }

func (f *Feed) Location(s *Stop) *time.Location { return f.location(s) }

// EachRoute calls each with every route that has trips, and where it stops.
func (f *Feed) EachRoute(each func(r *Route, stops [][2]float64)) {
	at := map[int32]map[int32]bool{}
	for _, p := range f.patterns {
		m := at[p.route]
		if m == nil {
			m = map[int32]bool{}
			at[p.route] = m
		}
		for _, c := range p.calls {
			m[c.stop] = true
		}
	}
	for id, m := range at {
		r := f.routes[id]
		if r == nil {
			continue
		}
		stops := make([][2]float64, 0, len(m))
		for s := range m {
			if st := f.stops[s]; st != nil {
				stops = append(stops, [2]float64{st.Lat, st.Lon})
			}
		}
		each(r, stops)
	}
}
