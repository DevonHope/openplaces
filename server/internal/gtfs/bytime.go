package gtfs

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"
)

// Some operators, of metros mostly, tell well when each vehicle reaches which platform, but not which
// planned trip it makes: they name trips planned for another hour, or from another edition of the timetable.
// Taken at their word, trains would be hours early. ByTime goes by the times only.

const (
	farOff  = 20 * time.Minute // a run further from every planned trip than this is one of its own
	keepFor = 3 * time.Minute  // how much closer another trip must be for a vehicle to change to it
	lying   = time.Minute      // times that long ago are left over
	rounded = time.Minute      // operators give whole minutes
	standBy = 45 * time.Second // vehicles due at one platform within this are one that goes and others that wait
)

// course is a way of a route: its patterns, and how long after the start of the longest each stop comes.
type course struct {
	patterns []int32
	after    map[int32]time.Duration
}

type runAt struct {
	*TripUpdate
	stops []int32       // of what is left of its updates
	order time.Duration // when it would have started, against now
	name  string
}

type planned struct {
	Trip
	calls []Call
	stops []int32
	order time.Duration
}

// Named is what a vehicle's trip was called last time, so that it doesn't change names back and forth.
type Named map[string]string

func (t *Trip) key() string { return t.ID + "\x00" + t.Date + "\x00" + t.Start }

// ByTime gives each run the planned trip it is closest to, in order: vehicles of a line don't overtake.
// Planned trips that would be among the runs but that no vehicle makes come out as deleted, and runs
// without a planned trip as new ones with all their stops. It also estimates where the vehicles are.
func (f *Feed) ByTime(ctx context.Context, at time.Time, all []TripUpdate, last Named, now time.Time) ([]TripUpdate, []VehicleAt, Named, error) {
	courses := map[int32][]*course{} // by route
	runs := map[*course][]*runAt{}
	var order []*course
	for i := range all {
		route, ok := f.routeAt[all[i].Route]
		if !ok {
			continue
		}
		r := f.clean(&all[i], at)
		if r == nil {
			continue
		}
		if courses[route] == nil {
			courses[route] = f.courses(route)
		}
		for _, c := range courses[route] {
			if r.sort(c) && slices.ContainsFunc(c.patterns, func(p int32) bool { return f.goes(f.patterns[p], r.stops) >= 0 }) {
				if runs[c] == nil {
					order = append(order, c)
				}
				r.order = r.Stops[0].Arrive.Time.Sub(now) - c.after[r.stops[0]]
				runs[c] = append(runs[c], r)
				break
			}
		}
	}
	var out []TripUpdate
	var where []VehicleAt
	named := Named{}
	for _, c := range order {
		trips, err := f.around(ctx, c, now)
		if err != nil {
			return nil, nil, nil, err
		}
		going := moving(runs[c])
		match := pair(going, trips, last)
		used := make([]bool, len(trips))
		for i, r := range going {
			t := &TripUpdate{TripRef: TripRef{Route: r.Route}, Vehicle: r.Vehicle, ByTime: true}
			var p *pattern
			var calls []Call
			if j := match[i]; j >= 0 {
				x := &trips[j]
				used[j] = true
				p, calls = f.patterns[x.pattern], x.calls
				t.ID, t.Date, t.Direction = x.ID, x.Date, p.direction
				t.Start = f.startOf(&x.Trip)
				if r.name != "" {
					named[r.name] = x.key()
				}
			} else {
				p = f.usual(c, r.stops)
				calls = p.from(f, r)
				t.ID, t.Date, t.Direction, t.Status = "run-"+r.name+"-"+r.ID, now.In(f.loc).Format(day), p.direction, TripNew
			}
			n := f.goes(p, r.stops)
			t.Stops = updates(calls[n:], r, t.Status == TripNew)
			out = append(out, *t)
			if v, ok, err := f.estimate(ctx, p, calls, n, r, at, now); err != nil {
				return nil, nil, nil, err
			} else if ok {
				v.TripRef = t.TripRef
				where = append(where, v)
			}
		}
		out = append(out, f.missing(trips, used, now)...)
	}
	// One that turns around is reported at both platforms; it is where it is due first.
	slices.SortStableFunc(where, func(a, b VehicleAt) int { return cmp.Or(cmp.Compare(a.ID, b.ID), a.due.Compare(b.due)) })
	where = slices.CompactFunc(where, func(a, b VehicleAt) bool { return a.ID == b.ID })
	return out, where, named, nil
}

// startOf tells the runs of a trip by frequency apart; others go by their id.
func (f *Feed) startOf(t *Trip) string {
	if len(f.frequent[t.pattern]) > 0 {
		return t.Start
	}
	return ""
}

// clean keeps the updates of a run that say when it comes to a stop of ours; nil if none does.
func (f *Feed) clean(t *TripUpdate, at time.Time) *runAt {
	r := &runAt{TripUpdate: &TripUpdate{TripRef: t.TripRef, Vehicle: t.Vehicle}, name: t.Vehicle}
	if r.name == "" {
		r.name = t.ID
	}
	if t.Status == TripCancelled || t.Status == TripDeleted {
		return nil
	}
	for _, u := range t.Stops {
		stop, ok := f.stopAt[u.Stop]
		if u.Arrive.Time.IsZero() {
			u.Arrive = u.Depart
		}
		if !ok || u.Skipped || u.NoData || u.Arrive.Time.Before(at.Add(-lying)) || u.Arrive.Time.After(at.Add(3*time.Hour)) {
			continue // also when no time is given at all
		}
		r.Stops, r.stops = append(r.Stops, u), append(r.stops, stop)
	}
	if len(r.stops) == 0 {
		return nil
	}
	return r
}

// sort puts a run's stops in the order of a course: with times in whole minutes, neighbours can come in
// any. It fails when the run goes elsewhere, or the other way.
func (r *runAt) sort(c *course) bool {
	n := make([]int, len(r.stops))
	for i, s := range r.stops {
		if _, ok := c.after[s]; !ok {
			return false
		}
		n[i] = i
	}
	slices.SortStableFunc(n, func(a, b int) int { return cmp.Compare(c.after[r.stops[a]], c.after[r.stops[b]]) })
	updates, stops := make([]StopUpdate, len(n)), make([]int32, len(n))
	for to, from := range n {
		updates[to], stops[to] = r.Stops[from], r.stops[from]
		if to > 0 && updates[to].Arrive.Time.Before(updates[to-1].Arrive.Time.Add(-rounded)) {
			return false
		}
	}
	r.Stops, r.stops = updates, stops
	return true
}

// courses groups a route's patterns by direction.
func (f *Feed) courses(route int32) []*course {
	by := map[int]*course{}
	var out []*course
	for _, i := range sortedKeys(f.patterns) {
		p := f.patterns[i]
		if p.route != route {
			continue
		}
		if by[p.direction] == nil {
			by[p.direction] = &course{after: map[int32]time.Duration{}}
			out = append(out, by[p.direction])
		}
		by[p.direction].patterns = append(by[p.direction].patterns, i)
	}
	for _, c := range out {
		slices.SortStableFunc(c.patterns, func(a, b int32) int {
			return cmp.Or(cmp.Compare(len(f.patterns[b].calls), len(f.patterns[a].calls)), cmp.Compare(f.patterns[b].trips, f.patterns[a].trips))
		})
		for _, i := range c.patterns {
			calls := f.patterns[i].calls
			var shift time.Duration // a branch or a shorter course joins at the first stop it shares
			for _, x := range calls {
				if t, ok := c.after[x.stop]; ok {
					shift = t - time.Duration(x.lo)*time.Second
					break
				}
			}
			for _, x := range calls {
				if _, ok := c.after[x.stop]; !ok {
					c.after[x.stop] = shift + time.Duration(x.lo)*time.Second
				}
			}
		}
	}
	return out
}

// goes returns where in a pattern the stops begin, if it calls at all of them in this order, or else -1.
func (f *Feed) goes(p *pattern, stops []int32) int {
	first, n := -1, 0
	for i, c := range p.calls {
		if n < len(stops) && c.stop == stops[n] {
			if n == 0 {
				first = i
			}
			n++
		}
	}
	if n < len(stops) {
		return -1
	}
	return first
}

func (f *Feed) usual(c *course, stops []int32) *pattern {
	var best *pattern
	for _, i := range c.patterns {
		if p := f.patterns[i]; f.goes(p, stops) >= 0 && (best == nil || p.trips > best.trips) {
			best = p
		}
	}
	return best
}

// around lists the planned trips under way about now, in the order in which they run.
func (f *Feed) around(ctx context.Context, c *course, now time.Time) ([]planned, error) {
	var out []planned
	for back := range 3 {
		date := now.In(f.loc).AddDate(0, 0, 1-back)
		date = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
		zero := f.serviceStart(date)
		for _, i := range c.patterns {
			p := f.patterns[i]
			stops := make([]int32, len(p.calls))
			for n, x := range p.calls {
				stops[n] = x.stop
			}
			sec := int64(now.Sub(zero) / time.Second)
			long := p.calls[len(p.calls)-1].hi
			err := f.runs(ctx, i, date, sec-long-int64(farOff/time.Second), sec+int64((time.Hour)/time.Second), func(t Trip, start int64, profile []byte) {
				calls := f.calls(p, zero, start, profile)
				out = append(out, planned{t, calls, stops, calls[0].Depart.Sub(now) - c.after[stops[0]]})
			})
			if err != nil {
				return nil, err
			}
		}
	}
	slices.SortStableFunc(out, func(a, b planned) int { return cmp.Compare(a.order, b.order) })
	return out, nil
}

// moving puts runs in order and leaves out vehicles that stand by: several due at once at one platform, and nowhere else.
func moving(all []*runAt) []*runAt {
	slices.SortStableFunc(all, func(a, b *runAt) int {
		return cmp.Or(cmp.Compare(len(b.stops), len(a.stops)), cmp.Compare(a.order, b.order))
	})
	var out []*runAt
	for _, r := range all {
		if !slices.ContainsFunc(out, func(o *runAt) bool {
			return len(r.stops) == 1 && o.stops[0] == r.stops[0] && o.Stops[0].Arrive.Time.Sub(r.Stops[0].Arrive.Time).Abs() < standBy
		}) {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b *runAt) int { return cmp.Compare(a.order, b.order) })
	return out
}

// pair finds the planned trip of each run, or -1, with the least time between them in all and nobody overtaking.
func pair(runs []*runAt, trips []planned, last Named) []int {
	gap := func(r *runAt, t *planned) time.Duration {
		n, from := 0, 0
		for i, s := range t.stops {
			if n < len(r.stops) && s == r.stops[n] {
				if n == 0 {
					from = i
				}
				n++
			}
		}
		if n < len(r.stops) {
			return farOff
		}
		d := r.Stops[0].Arrive.Time.Sub(t.calls[from].Arrive).Abs()
		if last[r.name] == t.key() {
			d -= keepFor
		}
		return min(d, farOff)
	}
	w := len(trips) + 1
	cost := make([]time.Duration, (len(runs)+1)*w)
	const ( // what was best
		alone = iota + 1
		skip
		both
	)
	how := make([]byte, len(cost))
	for i := 1; i <= len(runs); i++ {
		cost[i*w], how[i*w] = time.Duration(i)*farOff, alone
		for j := 1; j < w; j++ {
			best, by := cost[(i-1)*w+j]+farOff, byte(alone)
			if c := cost[i*w+j-1]; c < best {
				best, by = c, skip
			}
			if g := gap(runs[i-1], &trips[j-1]); g < farOff && cost[(i-1)*w+j-1]+g < best {
				best, by = cost[(i-1)*w+j-1]+g, both
			}
			cost[i*w+j], how[i*w+j] = best, by
		}
	}
	out := make([]int, len(runs))
	for i, j := len(runs), len(trips); i > 0; {
		switch how[i*w+j] {
		case both:
			i, j = i-1, j-1
			out[i] = j
		case skip:
			j--
		default:
			i--
			out[i] = -1
		}
	}
	return out
}

// updates says when a run comes to its stops. A trip in the timetable gets only what is known; the rest
// follows from it. One that isn't needs them all.
func updates(calls []Call, r *runAt, full bool) []StopUpdate {
	var out []StopUpdate
	n := 0
	var shift time.Duration
	for _, c := range calls {
		at := c.Arrive.Add(shift)
		if n < len(r.Stops) && r.Stops[n].Stop == c.Stop.ID {
			at = r.Stops[n].Arrive.Time
			shift = at.Sub(c.Arrive)
			n++
		} else if !full {
			continue
		}
		if len(out) > 0 && at.Before(out[len(out)-1].Arrive.Time) {
			at = out[len(out)-1].Arrive.Time
		}
		m := Moment{Time: at, OK: true}
		out = append(out, StopUpdate{Seq: c.Seq, Stop: c.Stop.ID, Arrive: m, Depart: m})
	}
	return out
}

// from are the calls of a pattern as if a run made it.
func (p *pattern) from(f *Feed, r *runAt) []Call {
	n := f.goes(p, r.stops)
	start := r.Stops[0].Arrive.Time.Add(-time.Duration(p.calls[n].lo) * time.Second)
	out := make([]Call, len(p.calls))
	for i, c := range p.calls {
		t := start.Add(time.Duration(c.lo) * time.Second)
		out[i] = Call{f.stops[c.stop], c.seq, t, t, c.noBoarding, i == len(p.calls)-1}
	}
	return out
}

// missing are planned trips that would run ahead of the last vehicle, but that nobody reports. When that is most
// of them, the reports are what is missing.
func (f *Feed) missing(trips []planned, used []bool, now time.Time) []TripUpdate {
	var out []TripUpdate
	made := 0
	for j := len(trips) - 1; j >= 0; j-- {
		switch t := &trips[j]; {
		case used[j]:
			made++
		case made > 0 && t.calls[len(t.calls)-1].Arrive.After(now):
			out = append(out, TripUpdate{TripRef: TripRef{ID: t.ID, Route: t.Route.ID, Date: t.Date, Start: f.startOf(&t.Trip), Status: TripDeleted}, ByTime: true})
		}
	}
	if len(out) > made {
		return nil
	}
	return out
}

// estimate places a vehicle between the stop it left and the one it comes to next, by the time it still needs.
func (f *Feed) estimate(ctx context.Context, p *pattern, calls []Call, next int, r *runAt, at, now time.Time) (VehicleAt, bool, error) {
	v := VehicleAt{ID: r.name, Label: r.Vehicle, At: at, Bearing: -1, Speed: -1, Occupancy: -1, Estimated: true, due: r.Stops[0].Arrive.Time, Stop: calls[next].Stop.ID}
	var b []byte
	if err := f.db.QueryRowContext(ctx, `SELECT line FROM shapes WHERE id=?`, p.shape).Scan(&b); err != nil {
		return v, false, err
	}
	line := measure(unpack(b))
	if len(line.points) < 2 {
		return v, false, nil
	}
	to := calls[next].Stop
	here := line.near(to.Lat, to.Lon, 0)
	if next > 0 {
		before := calls[next-1]
		from := line.near(before.Stop.Lat, before.Stop.Lon, 0)
		here = line.near(to.Lat, to.Lon, from)
		if ride := calls[next].Arrive.Sub(before.Depart); ride > 0 {
			left := min(max(float64(v.due.Sub(now))/float64(ride), 0), 1)
			here -= (here - from) * left
		}
	}
	v.Lat, v.Lon, v.Bearing = line.at(here)
	return v, true, nil
}

// ruler is a line with the way to each of its points in metres.
type ruler struct {
	points []Point
	way    []float64
	narrow float64 // a degree of longitude against one of latitude
}

const degree = 111320 / 1e6 // metres in a millionth of a degree of latitude

func measure(l []Point) ruler {
	r := ruler{points: l, way: make([]float64, len(l))}
	if len(l) > 0 {
		r.narrow = math.Cos(float64(l[0].Lat) / 1e6 * math.Pi / 180)
	}
	for i := 1; i < len(l); i++ {
		r.way[i] = r.way[i-1] + math.Hypot(float64(l[i].Lon-l[i-1].Lon)*r.narrow, float64(l[i].Lat-l[i-1].Lat))*degree
	}
	return r
}

// near returns how far along the line its closest point is, looking from a way on.
func (r *ruler) near(lat, lon, from float64) float64 {
	best, way := math.Inf(1), from
	for i := 1; i < len(r.points); i++ {
		if r.way[i] < from {
			continue
		}
		a, b := r.points[i-1], r.points[i]
		dx, dy := float64(b.Lon-a.Lon)*r.narrow, float64(b.Lat-a.Lat)
		x, y := (lon*1e6-float64(a.Lon))*r.narrow, lat*1e6-float64(a.Lat)
		t := 0.0
		if l := dx*dx + dy*dy; l > 0 {
			t = min(max((x*dx+y*dy)/l, 0), 1)
		}
		if d := math.Hypot(x-t*dx, y-t*dy); d < best {
			best, way = d, max(from, r.way[i-1]+t*(r.way[i]-r.way[i-1]))
		}
	}
	return way
}

func (r *ruler) at(way float64) (lat, lon, bearing float64) {
	i := min(max(1, func() int { n, _ := slices.BinarySearch(r.way, way); return n }()), len(r.points)-1)
	for i < len(r.points)-1 && r.way[i] == r.way[i-1] {
		i++
	}
	a, b := r.points[i-1], r.points[i]
	t := 0.0
	if l := r.way[i] - r.way[i-1]; l > 0 {
		t = min(max((way-r.way[i-1])/l, 0), 1)
	}
	lat = (float64(a.Lat) + t*float64(b.Lat-a.Lat)) / 1e6
	lon = (float64(a.Lon) + t*float64(b.Lon-a.Lon)) / 1e6
	bearing = math.Mod(math.Atan2(float64(b.Lon-a.Lon)*r.narrow, float64(b.Lat-a.Lat))*180/math.Pi+360, 360)
	return lat, lon, bearing
}
