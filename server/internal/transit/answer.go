package transit

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"openplaces/internal/gtfs"
	"openplaces/internal/live"
	"openplaces/internal/store"
)

func webURL(s string) string { // only ordinary web links reach people's browsers
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || len(s) > 2000 {
		return ""
	}
	return u.String()
}

// Vehicle is a bus, tram or train on its way.
type Vehicle struct {
	Feed      string    `json:"feed"`
	ID        string    `json:"id"`
	Label     string    `json:"label,omitempty"`
	Route     string    `json:"route"`
	Line      string    `json:"line"` // the route's number or name
	Kind      string    `json:"kind"`
	Color     string    `json:"color"`
	TextColor string    `json:"textColor"`
	Headsign  string    `json:"headsign,omitempty"`
	Trip      string    `json:"trip,omitempty"`
	Date      string    `json:"date,omitempty"`
	Start     string    `json:"start,omitempty"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	Bearing   *int      `json:"bearing"`             // degrees from north
	Delay     *int      `json:"delay"`               // seconds; negative is early
	Occupancy *int      `json:"occupancy"`           // as in GTFS-Realtime: 0 empty to 6 not taking anybody
	Estimated bool      `json:"estimated,omitempty"` // worked out from when it is due at the next stop
	At        time.Time `json:"at"`
}

// Answer is what is on the move in a view.
type Answer struct {
	Loading  bool        `json:"loading"` // live data is being fetched; an event follows
	Feeds    []LiveState `json:"feeds"`
	Vehicles []Vehicle   `json:"vehicles"`
}

type LiveState struct {
	ID        string     `json:"id"`
	UpdatedAt *time.Time `json:"updatedAt"` // null: nothing yet
}

// answer needs s.mu.
func (s *Service) answer(v *live.View, zoom float64, estimated bool) Answer {
	a := Answer{Feeds: []LiveState{}, Vehicles: []Vehicle{}}
	for _, id := range s.order {
		f := s.feeds[id]
		if len(f.conf.Realtime) == 0 || !sees(v, f) {
			continue
		}
		st := LiveState{ID: id}
		if f.now == nil {
			a.Loading = a.Loading || !f.failed
		} else {
			t := f.now.at.UTC()
			st.UpdatedAt = &t
			for _, x := range f.now.vehicles {
				if (estimated || !x.Estimated) && zoom+0.01 >= float64(gtfs.FromZoom(x.Kind)) && x.Lat >= v.Box.MinLat && x.Lat <= v.Box.MaxLat && x.Lon >= v.Box.MinLon && x.Lon <= v.Box.MaxLon {
					x.Feed = id
					a.Vehicles = append(a.Vehicles, x)
				}
			}
		}
		a.Feeds = append(a.Feeds, st)
	}
	return a
}

// ---------------------------------------------------------------- details

type Route struct {
	Feed      string `json:"feed"`
	ID        string `json:"id"`
	Short     string `json:"short,omitempty"`
	Long      string `json:"long,omitempty"`
	Kind      string `json:"kind"`
	Color     string `json:"color"`
	TextColor string `json:"textColor"`
}

func routeOf(feed string, r *gtfs.Route) Route {
	return Route{feed, r.ID, r.Short, r.Long, r.Kind, r.Color, r.TextColor}
}

type Alert struct {
	Title string     `json:"title"`
	Text  string     `json:"text,omitempty"`
	URL   string     `json:"url,omitempty"`
	Until *time.Time `json:"until"`
}

type Departure struct {
	Route    Route   `json:"route"`
	Headsign string  `json:"headsign"`
	Trip     string  `json:"trip"`
	Date     string  `json:"date"`
	Start    string  `json:"start"`
	Number   string  `json:"number,omitempty"` // of a train
	Platform string  `json:"platform,omitempty"`
	Planned  string  `json:"planned"`         // RFC 3339, in the stop's time zone; "" for a run that is not in the timetable
	Expected *string `json:"expected"`        // null: no live data
	Delay    *int    `json:"delay"`           // seconds; null also when it isn't known which planned run this is
	Status   string  `json:"status"`          // scheduled, live, cancelled, skipped, or added
	Loose    bool    `json:"loose,omitempty"` // about then: it runs every so many minutes
	at       time.Time
}

type StopInfo struct {
	Feed       string  `json:"feed"`
	ID         string  `json:"id"`
	Code       string  `json:"code,omitempty"`
	Name       string  `json:"name"`
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	Wheelchair *bool   `json:"wheelchair"`
	Platforms  int     `json:"platforms"` // how many stops it stands for
}

type StopDetails struct {
	Stop       StopInfo    `json:"stop"`
	Timezone   string      `json:"timezone"`
	Routes     []Route     `json:"routes"`
	Departures []Departure `json:"departures"`
	Alerts     []Alert     `json:"alerts"`
	Source     Source      `json:"source"`
	LiveAt     *time.Time  `json:"liveAt"` // what the live data is from; null: none
}

const window = 24 * time.Hour // how far ahead departures are looked for when few leave soon

func (s *Service) feed(ctx context.Context, id string) (*gtfs.Feed, *liveNow, Source, error) {
	if err := s.current(ctx); err != nil {
		return nil, nil, Source{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.feeds[id]
	if f == nil {
		return nil, nil, Source{}, store.ErrNotFound
	}
	now := f.now
	if now != nil && time.Since(now.at) > stale {
		now = nil
	}
	return f.data, now, f.source(), nil
}

func info(feed string, f *gtfs.Feed, s *gtfs.Stop) StopInfo {
	out := StopInfo{Feed: feed, ID: s.ID, Code: s.Code, Name: s.Name, Lat: s.Lat, Lon: s.Lon, Platforms: len(f.Members(s.ID))}
	if s.Wheelchair == 1 || s.Wheelchair == 2 {
		yes := s.Wheelchair == 1
		out.Wheelchair = &yes
	}
	return out
}

// Stop describes a stop or station with what leaves it next.
func (s *Service) Stop(ctx context.Context, feedID, id string, limit int, now time.Time) (StopDetails, error) {
	f, lv, src, err := s.feed(ctx, feedID)
	if err != nil {
		return StopDetails{}, err
	}
	st, ok := f.Shown(id)
	if !ok {
		return StopDetails{}, store.ErrNotFound
	}
	zone := f.Location(st)
	out := StopDetails{Stop: info(feedID, f, st), Timezone: zone.String(), Routes: []Route{}, Departures: []Departure{}, Source: src}
	routes := map[string]bool{}
	for _, r := range f.RoutesAt(st.ID) {
		routes[r.ID] = true
	}
	members := map[string]bool{}
	for _, m := range f.Members(st.ID) {
		members[m] = true
	}
	if lv != nil {
		t := lv.at.UTC()
		out.LiveAt = &t
	}
	for _, span := range []time.Duration{2 * time.Hour, window} {
		planned, err := f.Departures(ctx, st.ID, now, span)
		if err != nil {
			return out, err
		}
		out.Departures = departures(feedID, planned, lv, now)
		if len(out.Departures) >= limit {
			break
		}
	}
	if lv != nil {
		out.Departures = append(out.Departures, added(feedID, f, lv, members, zone, now)...)
	}
	slices.SortStableFunc(out.Departures, func(a, b Departure) int { return a.at.Compare(b.at) })
	out.Departures = out.Departures[:min(len(out.Departures), limit)]
	out.Routes = linesAt(feedID, f.RoutesAt(st.ID), out.Departures)
	// What is about the stop itself comes first, then what is about its routes, then the rest.
	out.Alerts = lv.alertsFor(now, func(x gtfs.Selector) bool {
		return members[x.Stop] && x.Trip == "" && (x.Route == "" || routes[x.Route])
	}, func(x gtfs.Selector) bool {
		return x.Stop == "" && x.Trip == "" && routes[x.Route]
	}, func(x gtfs.Selector) bool {
		return x.Stop == "" && x.Trip == "" && x.Route == "" && x.RouteType < 0
	})
	return out, nil
}

// linesAt lists each line once: agencies give the same line another id for the next period, in one
// timetable. Of those, the one that leaves next counts.
func linesAt(feed string, all []*gtfs.Route, next []Departure) []Route {
	out := []Route{}
	for _, r := range all {
		x := routeOf(feed, r)
		i := slices.IndexFunc(out, func(o Route) bool { return o.Short == x.Short && o.Long == x.Long && o.Kind == x.Kind })
		if i < 0 {
			out = append(out, x)
		} else if leaves := func(id string) bool {
			return slices.ContainsFunc(next, func(d Departure) bool { return d.Route.ID == id })
		}; !leaves(out[i].ID) && leaves(x.ID) {
			out[i] = x
		}
	}
	return out
}

// number is a train's number. Bus feeds put other things into that field, such as the branch.
func number(r *gtfs.Route, name string) string {
	if r.Kind == gtfs.Rail || r.Kind == gtfs.Ferry {
		return name
	}
	return ""
}

func stamp(t time.Time, zone *time.Location) string { return t.In(zone).Format(time.RFC3339) }

func departures(feed string, planned []gtfs.Departure, lv *liveNow, now time.Time) []Departure {
	out := []Departure{}
	soon := now.Add(-30 * time.Second)
	for _, p := range planned {
		d := Departure{Route: routeOf(feed, p.Route), Headsign: p.Headsign, Trip: p.ID, Date: p.Date, Start: p.Start, Number: number(p.Route, p.Name), Platform: p.Stop.Platform,
			Planned: stamp(p.Depart, p.Zone), Status: "scheduled", Loose: p.Loose, at: p.Depart}
		if u := lv.find(&p.Trip, p.Depart.Sub(now).Abs() < 12*time.Hour); u != nil {
			if u.Status == gtfs.TripDeleted { // not to be shown, as the specification has it
				continue
			}
			if u.Status == gtfs.TripCancelled {
				d.Status = "cancelled"
			} else {
				calls := u.Apply(append(slices.Clone(p.Before), p.Call))
				switch e := calls[len(calls)-1]; {
				case e.Gone:
					continue
				case e.Skipped:
					d.Status = "skipped"
				case e.Live:
					when, late := stamp(e.DepartAt, p.Zone), int(e.DepartAt.Sub(p.Depart).Seconds())
					d.Status, d.Expected, d.Delay, d.at = "live", &when, &late, e.DepartAt
					if u.ByTime {
						d.Delay = nil
					}
				}
			}
		}
		if !d.at.Before(soon) {
			out = append(out, d)
		}
	}
	return out
}

// added lists runs that only the live data knows.
func added(feed string, f *gtfs.Feed, lv *liveNow, members map[string]bool, zone *time.Location, now time.Time) []Departure {
	var out []Departure
	for _, t := range lv.extra {
		r, ok := f.Route(t.Route)
		if !ok || len(t.Stops) == 0 {
			continue
		}
		last := t.Stops[len(t.Stops)-1]
		for i, u := range t.Stops {
			if !members[u.Stop] || u.Skipped || i == len(t.Stops)-1 {
				continue
			}
			at := u.Depart.Time
			if at.IsZero() {
				at = u.Arrive.Time
			}
			if at.Before(now.Add(-30*time.Second)) || at.Sub(now) > window {
				continue
			}
			when := stamp(at, zone)
			d := Departure{Route: routeOf(feed, r), Trip: t.ID, Date: t.Date, Start: t.Start, Expected: &when, Status: "added", at: at}
			if s, ok := f.Shown(last.Stop); ok {
				d.Headsign = s.Name
			}
			out = append(out, d)
		}
	}
	return out
}

// alertsFor lists the notices in force that fit, those that fit the first condition first.
func (n *liveNow) alertsFor(now time.Time, fits ...func(gtfs.Selector) bool) []Alert {
	out := []Alert{}
	if n == nil {
		return out
	}
	for _, fit := range fits {
		for i := range n.alerts {
			a := &n.alerts[i]
			if !a.On(now) || !slices.ContainsFunc(a.About, fit) {
				continue
			}
			x := Alert{Title: a.Title, Text: a.Text, URL: webURL(a.URL)}
			for _, p := range a.Active {
				if !p[1].IsZero() && p[1].After(now) {
					t := p[1].UTC()
					x.Until = &t
				}
			}
			if !slices.ContainsFunc(out, func(y Alert) bool { return y.Title == x.Title && y.Text == x.Text }) {
				out = append(out, x)
			}
		}
	}
	return out[:min(len(out), 20)]
}

type RouteDetails struct {
	Route      Route          `json:"route"`
	URL        string         `json:"url,omitempty"`
	Agency     string         `json:"agency"`
	AgencyURL  string         `json:"agencyUrl,omitempty"`
	Directions []Direction    `json:"directions"`
	Lines      [][][2]float64 `json:"lines"` // its courses, as lists of longitude and latitude
	Alerts     []Alert        `json:"alerts"`
	Vehicles   int            `json:"vehicles"` // on the road now, as far as is known
	Source     Source         `json:"source"`
}

type Direction struct {
	Headsign string     `json:"headsign"`
	Variants int        `json:"variants"` // other courses to the same place
	Stops    []StopInfo `json:"stops"`
}

// Route describes a route with its stops and course.
func (s *Service) Route(ctx context.Context, feedID, id string, now time.Time) (RouteDetails, error) {
	f, lv, src, err := s.feed(ctx, feedID)
	if err != nil {
		return RouteDetails{}, err
	}
	r, ok := f.Route(id)
	if !ok {
		return RouteDetails{}, store.ErrNotFound
	}
	a := f.AgencyOf(r)
	out := RouteDetails{Route: routeOf(feedID, r), URL: webURL(r.URL), Agency: a.Name, AgencyURL: webURL(a.URL), Directions: []Direction{}, Lines: [][][2]float64{}, Source: src}
	dirs, lines, err := f.Course(ctx, id)
	if err != nil {
		return out, err
	}
	for _, d := range dirs[:min(len(dirs), 12)] {
		x := Direction{Headsign: d.Headsign, Variants: d.Variants, Stops: []StopInfo{}}
		for _, st := range d.Stops {
			x.Stops = append(x.Stops, info(feedID, f, st))
		}
		out.Directions = append(out.Directions, x)
	}
	for _, l := range lines {
		g := make([][2]float64, len(l))
		for i, p := range l {
			g[i] = [2]float64{float64(p.Lon) / 1e6, float64(p.Lat) / 1e6}
		}
		out.Lines = append(out.Lines, g)
	}
	if lv != nil {
		for _, v := range lv.vehicles {
			if v.Route == id {
				out.Vehicles++
			}
		}
	}
	out.Alerts = lv.alertsFor(now, func(x gtfs.Selector) bool { return x.Route == id && x.Stop == "" && x.Trip == "" })
	return out, nil
}

type TripDetails struct {
	Route    Route      `json:"route"`
	Headsign string     `json:"headsign"`
	Number   string     `json:"number,omitempty"`
	Timezone string     `json:"timezone"`
	Status   string     `json:"status"` // scheduled, live or cancelled
	Calls    []TripCall `json:"calls"`
	Alerts   []Alert    `json:"alerts"`
	LiveAt   *time.Time `json:"liveAt"`
	Source   Source     `json:"source"`
}

type TripCall struct {
	Stop     StopInfo `json:"stop"`
	Platform string   `json:"platform,omitempty"`
	Planned  string   `json:"planned"`
	Expected *string  `json:"expected"`
	Delay    *int     `json:"delay"`
	Skipped  bool     `json:"skipped,omitempty"`
	Passed   bool     `json:"passed"`
}

// Trip lists the stops of one run with their times.
func (s *Service) Trip(ctx context.Context, feedID, id, date, start string, now time.Time) (TripDetails, error) {
	f, lv, src, err := s.feed(ctx, feedID)
	if err != nil {
		return TripDetails{}, err
	}
	t, calls, err := f.FindTrip(ctx, id, date, start, now)
	if err != nil {
		if err == gtfs.ErrNotFound {
			err = store.ErrNotFound
		}
		return TripDetails{}, err
	}
	out := TripDetails{Route: routeOf(feedID, t.Route), Headsign: t.Headsign, Number: number(t.Route, t.Name), Timezone: f.Location(calls[0].Stop).String(), Status: "scheduled", Calls: []TripCall{}, Source: src}
	u := lv.find(&t, true)
	expected := (&gtfs.TripUpdate{}).Apply(calls)
	if u != nil {
		at := lv.at.UTC()
		out.LiveAt, out.Status = &at, "live"
		expected = u.Apply(calls)
		if u.Status == gtfs.TripCancelled || u.Status == gtfs.TripDeleted {
			out.Status = "cancelled"
		}
	}
	for _, e := range expected {
		shown, _ := f.Shown(e.Stop.ID)
		planned, when := e.Depart, e.DepartAt
		if e.Last {
			planned, when = e.Arrive, e.ArriveAt
		}
		zone := f.Location(e.Stop)
		c := TripCall{Stop: info(feedID, f, shown), Platform: e.Stop.Platform, Planned: stamp(planned, zone), Skipped: e.Skipped, Passed: e.Gone || when.Before(now)}
		if e.Live && !e.Skipped {
			w, d := stamp(when, zone), int(when.Sub(planned).Seconds())
			c.Expected, c.Delay = &w, &d
			if u.ByTime {
				c.Delay = nil
			}
		}
		out.Calls = append(out.Calls, c)
	}
	// Vehicles leave some stops they passed out of their reports; what lies before a passed stop was passed too.
	for i := len(out.Calls) - 2; i >= 0; i-- {
		out.Calls[i].Passed = out.Calls[i].Passed || out.Calls[i+1].Passed
	}
	out.Alerts = lv.alertsFor(now, func(x gtfs.Selector) bool {
		return x.Trip == id || x.Trip == "" && x.Stop == "" && x.Route == t.Route.ID
	})
	return out, nil
}
