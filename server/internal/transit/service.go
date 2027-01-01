package transit

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"math/rand/v2"
	"sort"
	"sync"
	"time"

	"openplaces/internal/fetch"
	"openplaces/internal/gtfs"
	"openplaces/internal/live"
	"openplaces/internal/mvt"
	"openplaces/internal/store"
)

const (
	minPoll    = 15 * time.Second // most publishers make a new message every 15 to 60 s
	maxPoll    = 2 * time.Minute  // for one that seldom changes
	alertsPoll = time.Minute
	maxBackoff = 30 * time.Minute
	stale      = 5 * time.Minute // live data older than this is not shown
	liveLimit  = 64 << 20
	closeAfter = time.Minute // a replaced file stays open this long, for requests that use it
)

// Service answers from the imported timetables and follows live data while somebody looks.
type Service struct {
	st    *store.Store
	dir   string
	fetch *fetch.Fetcher
	views *live.Views[Event]
	ctx   context.Context

	mu       sync.Mutex
	feeds    map[string]*feed
	order    []string
	drawn    *gtfs.Map
	drawnAt  int64
	complain map[string]int64 // versions already reported as unreadable
	round    int64            // counts changes of the live data
	turned   chan struct{}    // closed at the next one
}

// feed is one timetable with its live data. The live part is replaced, never changed in place, under Service.mu.
type feed struct {
	conf    store.TransitFeed
	sum     gtfs.Summary
	data    *gtfs.Feed
	running bool
	now     *liveNow
	failed  bool         // the first try brought nothing
	lines   []routeEntry // to search in; made when first needed
	wanted  time.Time    // a trip was planned: follow it until then, map or no map
}

// liveNow is the latest from all of a feed's live addresses.
type liveNow struct {
	at       time.Time                   // what it is from
	trips    map[string]*gtfs.TripUpdate // by trip id, date and start; see tripKey
	byID     map[string]*gtfs.TripUpdate
	extra    []*gtfs.TripUpdate // runs that are not in the timetable
	vehicles []Vehicle
	alerts   []gtfs.Alert
	raw      []byte // the trip updates, for a trip planner
}

// Event tells a page about its view.
type Event struct {
	Changed bool                 `json:"changed"`
	Feeds   map[string]time.Time `json:"feeds"` // when each feed's live data is from
}

func merge(old, new Event) Event {
	out := Event{Changed: old.Changed || new.Changed, Feeds: map[string]time.Time{}}
	maps.Copy(out.Feeds, old.Feeds)
	maps.Copy(out.Feeds, new.Feeds)
	return out
}

func New(st *store.Store, dir string) *Service {
	return &Service{st: st, dir: dir, fetch: fetch.New(), views: live.New(merge), ctx: context.Background(), feeds: map[string]*feed{}, complain: map[string]int64{}, turned: make(chan struct{})}
}

// Start ties the work to ctx. Nothing is fetched until somebody opens the layer.
func (s *Service) Start(ctx context.Context) { s.ctx = ctx }

// Views are the maps that show this layer now.
func (s *Service) Views() *live.Views[Event] { return s.views }

func later(close func() error) { time.AfterFunc(closeAfter, func() { close() }) }

// current brings the open files in line with what the owner's commands imported. It is one
// small query, so every request can start with it.
func (s *Service) current(ctx context.Context) error {
	confs, err := s.st.TransitFeeds(ctx)
	if err != nil {
		return err
	}
	drawn, err := s.st.TransitMap(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	s.order = s.order[:0]
	for _, c := range confs {
		if c.Version == 0 {
			continue
		}
		f := s.feeds[c.ID]
		if f == nil || f.conf.Version != c.Version {
			data, err := gtfs.Open(feedFile(s.dir, c.ID, c.Version))
			if err != nil {
				if s.complain[c.ID] != c.Version {
					s.complain[c.ID] = c.Version
					log.Printf("transit: %v", err)
				}
				if f != nil { // keep the one it had
					seen[c.ID] = true
					s.order = append(s.order, c.ID)
				}
				continue
			}
			if f == nil {
				f = &feed{}
				s.feeds[c.ID] = f
			} else {
				later(f.data.Close)
			}
			f.data, f.now, f.lines = data, nil, nil
			if err := json.Unmarshal(c.Summary, &f.sum); err != nil {
				return err
			}
		}
		f.conf = c
		seen[c.ID] = true
		s.order = append(s.order, c.ID)
	}
	for id, f := range s.feeds {
		if !seen[id] {
			later(f.data.Close)
			delete(s.feeds, id)
		}
	}
	if drawn != s.drawnAt {
		m, err := gtfs.OpenMap(mapFile(s.dir, drawn))
		if err != nil {
			return err
		}
		if s.drawn != nil {
			later(s.drawn.Close)
		}
		s.drawn, s.drawnAt = m, drawn
	}
	return nil
}

// Tile draws one tile of lines and stops.
func (s *Service) Tile(ctx context.Context, id mvt.ID) ([]byte, error) {
	if err := s.current(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	m := s.drawn
	s.mu.Unlock()
	if m == nil {
		return nil, nil
	}
	return m.Tile(ctx, id)
}

// Source is a timetable as people see it credited.
type Source struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Agency   string     `json:"-"` // as people call it
	URL      string     `json:"url,omitempty"`
	Licence  string     `json:"licence,omitempty"`
	BBox     [4]float64 `json:"bbox"`
	From     string     `json:"from"`  // the first day it knows
	Until    string     `json:"until"` // the last one
	Over     bool       `json:"over"`  // that day has passed
	Kinds    []string   `json:"kinds"`
	Realtime bool       `json:"realtime"`
}

func (f *feed) source() Source {
	last, _ := time.ParseInLocation(time.DateOnly, f.sum.Last, time.Local)
	out := Source{ID: f.conf.ID, Name: f.conf.Name, Agency: f.data.Agencies[0].Name, Licence: webURL(f.conf.Licence), BBox: [4]float64{f.sum.MinLon, f.sum.MinLat, f.sum.MaxLon, f.sum.MaxLat},
		From: f.sum.First, Until: f.sum.Last, Over: time.Since(last) > 30*time.Hour, Kinds: f.data.Kinds(), Realtime: len(f.conf.Realtime) > 0}
	out.URL = webURL(f.data.Agencies[0].URL)
	return out
}

// Sources lists the timetables and the version of the map.
func (s *Service) Sources(ctx context.Context) ([]Source, int64, error) {
	if err := s.current(ctx); err != nil {
		return nil, 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Source{}
	for _, id := range s.order {
		out = append(out, s.feeds[id].source())
	}
	return out, s.drawnAt, nil
}

// ---------------------------------------------------------------- following live data

func sees(v *live.View, f *feed) bool {
	for _, id := range v.Also {
		if id == f.conf.ID {
			return true
		}
	}
	return v.Box.MinLon <= f.sum.MaxLon && v.Box.MaxLon >= f.sum.MinLon && v.Box.MinLat <= f.sum.MaxLat && v.Box.MaxLat >= f.sum.MinLat
}

// Watch sets what a client looks at, starts the live data it needs, and returns the vehicles there.
// also names feeds to follow although they are elsewhere. Estimated positions are for those who ask for them,
// so that nobody takes them for measured ones.
func (s *Service) Watch(ctx context.Context, user, client string, box store.BBox, zoom float64, also []string, estimated bool) (Answer, error) {
	if err := s.current(ctx); err != nil {
		return Answer{}, err
	}
	v, err := s.views.Set(user, client, box, also)
	if err != nil {
		return Answer{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.order {
		if f := s.feeds[id]; !f.running && len(f.conf.Realtime) > 0 && sees(v, f) {
			f.running, f.failed = true, false
			go s.run(id)
		}
	}
	return s.answer(v, zoom, estimated), nil
}

// turn tells those who wait that the live data changed. Needs s.mu.
func (s *Service) turn() {
	s.round++
	close(s.turned)
	s.turned = make(chan struct{})
}

const planned = 5 * time.Minute // how long a feed is followed after somebody planned a trip

// Want follows the live data around a trip for some minutes, and waits a moment for what
// isn't there yet. It returns the round a planner has to know to know it.
func (s *Service) Want(ctx context.Context, box store.BBox) (int64, error) {
	if err := s.current(ctx); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	v := &live.View{Box: box}
	for {
		s.mu.Lock()
		missing := false
		for _, id := range s.order {
			f := s.feeds[id]
			if len(f.conf.Realtime) == 0 || !sees(v, f) {
				continue
			}
			f.wanted = time.Now().Add(planned)
			missing = missing || f.now == nil && !f.failed
			if !f.running {
				f.running, f.failed = true, false
				missing = true
				go s.run(id)
			}
		}
		round, turned := s.round, s.turned
		s.mu.Unlock()
		if !missing {
			return round, nil
		}
		select {
		case <-turned:
		case <-ctx.Done():
			return round, nil
		}
	}
}

// Updates is what a trip planner needs of a feed's live data, as one GTFS-Realtime message;
// nothing when it isn't followed or known. turned is closed when there is something newer.
func (s *Service) Updates(id string) (raw []byte, round int64, turned <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f := s.feeds[id]; f != nil && f.now != nil && time.Since(f.now.at) < stale {
		raw = f.now.raw
	}
	return raw, s.round, s.turned
}

// address is one of a feed's live addresses, and when to ask it next.
type address struct {
	Address
	named          gtfs.Named
	next           time.Time
	pace           time.Duration
	etag, modified string
	failures       int
	last           *gtfs.Realtime
}

// run follows a feed's live data until nobody looks at its area. GTFS-Realtime offers
// nothing but polling, so this one loop asks on behalf of every viewer.
func (s *Service) run(id string) {
	var all []*address
	var known int64
	for {
		s.mu.Lock()
		f := s.feeds[id]
		watched := f != nil && time.Now().Before(f.wanted)
		if f != nil {
			for _, v := range s.views.Open() {
				watched = watched || sees(v, f)
			}
		}
		if !watched || s.ctx.Err() != nil {
			if f != nil {
				f.running, f.now = false, nil
				s.turn()
			}
			s.mu.Unlock()
			return
		}
		conf, data := f.conf, f.data
		s.mu.Unlock()
		if all == nil || known != conf.Version {
			all, known = nil, conf.Version
			for _, u := range conf.Realtime {
				all = append(all, &address{Address: ParseAddress(u), pace: 30 * time.Second})
			}
		}

		news := false
		var wg sync.WaitGroup
		var mu sync.Mutex
		for _, a := range all {
			if time.Until(a.next) > time.Second {
				continue
			}
			wg.Go(func() {
				got, err := s.ask(a)
				if err != nil && a.failures == 1 && s.ctx.Err() == nil && !errors.Is(err, errNoKey) { // "transit list" tells about keys
					log.Printf("transit: %s: live data: %v", id, err)
				}
				mu.Lock()
				news = news || got
				mu.Unlock()
			})
		}
		wg.Wait()
		if news {
			now := s.gather(data, all)
			s.mu.Lock()
			if f := s.feeds[id]; f != nil && f.data == data {
				first := f.now == nil
				f.now = now
				s.turn()
				for _, v := range s.views.Open() {
					if sees(v, f) {
						s.views.Notify(v, Event{Changed: true, Feeds: map[string]time.Time{id: now.at.UTC()}}, first)
					}
				}
			}
			s.mu.Unlock()
		} else {
			s.mu.Lock()
			if f := s.feeds[id]; f != nil && f.now == nil && !f.failed {
				f.failed = true
				s.turn()
			}
			s.mu.Unlock()
		}
		next := time.Now().Add(maxPoll)
		for _, a := range all {
			if a.next.Before(next) {
				next = a.next
			}
		}
		select {
		case <-s.ctx.Done():
		case <-time.After(max(time.Until(next), time.Second)):
		}
	}
}

// ask gets one address and tells whether it had anything new. It learns the publisher's pace from the
// time its messages carry.
func (s *Service) ask(a *address) (bool, error) {
	fail := func(err error) (bool, error) {
		a.failures++
		wait := min(maxBackoff, 30*time.Second<<min(a.failures-1, 7))
		var se *fetch.StatusError
		if errors.As(err, &se) && se.Wait > wait {
			wait = se.Wait
		}
		if errors.Is(err, errNoKey) { // this asked nobody, and an admin may enter it any moment
			wait = maxPoll
		}
		a.next = time.Now().Add(wait + rand.N(wait/4))
		return false, err
	}
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()
	msg, header, err := a.get(ctx, s.fetch, s.st.Setting, map[string]string{"If-None-Match": a.etag, "If-Modified-Since": a.modified})
	if err != nil {
		return fail(err)
	}
	same := msg == nil || a.last != nil && msg.At.Equal(a.last.At)
	if a.ByTime && msg != nil && a.last != nil && len(msg.Trips) == 0 && len(a.last.Trips) > 0 && time.Since(a.last.At) < stale {
		same = true // a line doesn't empty at once: a lapse of theirs, and what they said before still holds
	}
	a.failures = 0
	switch {
	case same:
		a.pace = min(a.pace*3/2, maxPoll)
	case a.last != nil:
		a.pace = min(max(msg.At.Sub(a.last.At), minPoll), a.pace, maxPoll)
	default:
		a.pace = minPoll
	}
	if msg != nil {
		if len(msg.Trips) == 0 && len(msg.Vehicles) == 0 {
			a.pace = max(a.pace, alertsPoll)
		}
		a.etag, a.modified = header.Get("ETag"), header.Get("Last-Modified")
		if !same {
			a.last = msg
		}
	}
	a.next = time.Now().Add(a.pace)
	return !same, nil
}

func tripKey(id, date, start string) string { return id + "\x00" + date + "\x00" + start }

// gather joins what a feed's addresses said last.
func (s *Service) gather(data *gtfs.Feed, all []*address) *liveNow {
	now := &liveNow{trips: map[string]*gtfs.TripUpdate{}, byID: map[string]*gtfs.TripUpdate{}}
	var seen []gtfs.VehicleAt
	for _, a := range all {
		if a.last == nil || a.failures > 0 && time.Since(a.last.At) > stale {
			continue
		}
		if len(a.last.Trips)+len(a.last.Vehicles) > 0 && a.last.At.After(now.at) {
			now.at = a.last.At
		}
		now.alerts = append(now.alerts, a.last.Alerts...)
		trips := a.last.Trips
		if a.ByTime {
			var guessed []gtfs.VehicleAt
			var err error
			if trips, guessed, a.named, err = data.ByTime(s.ctx, a.last.At, trips, a.named, time.Now()); err != nil {
				if s.ctx.Err() == nil {
					log.Printf("transit: %v", err)
				}
				continue
			}
			if time.Since(a.last.At) < stale {
				seen = append(seen, guessed...)
			}
		}
		if len(trips) > 0 { // two messages in a row are one with both contents
			now.raw = append(now.raw, data.EncodeTrips(s.ctx, a.last.At, trips, time.Now())...)
		}
		for i := range trips {
			t := &trips[i]
			switch t.Status {
			case gtfs.TripAdded, gtfs.TripNew, gtfs.TripUnscheduled:
				now.extra = append(now.extra, t)
			}
			if t.ID != "" {
				now.trips[tripKey(t.ID, t.Date, t.Start)] = t
				now.byID[t.ID] = t
			}
		}
	}
	if now.at.IsZero() {
		now.at = time.Now()
	}
	for _, a := range all {
		if a.last == nil || time.Since(a.last.At) > stale {
			continue
		}
		for _, v := range a.last.Vehicles {
			if v.At.IsZero() {
				v.At = a.last.At
			}
			seen = append(seen, v)
		}
	}
	for _, v := range seen {
		if time.Since(v.At) > stale {
			continue
		}
		route, headsign, ok := data.TripRoute(s.ctx, v.TripRef.ID)
		if !ok { // a trip the timetable doesn't know can still name its route
			if route, ok = data.Route(v.Route); !ok {
				continue // not in service, or not a route of ours
			}
		}
		x := Vehicle{ID: v.ID, Label: v.Label, Trip: v.TripRef.ID, Date: v.Date, Start: v.Start, Route: route.ID, Line: route.Label(), Kind: route.Kind, Color: route.Color, TextColor: route.TextColor,
			Headsign: headsign, Lat: v.Lat, Lon: v.Lon, Estimated: v.Estimated, At: v.At.UTC()}
		if x.ID == "" {
			x.ID = x.Label
		}
		if x.ID == "" {
			x.ID = x.Trip
		}
		if v.Bearing >= 0 {
			b := int(v.Bearing+0.5) % 360
			x.Bearing = &b
		}
		if v.Occupancy >= 0 && v.Occupancy <= 6 {
			o := v.Occupancy
			x.Occupancy = &o
		}
		if t := now.byID[x.Trip]; t != nil {
			x.Delay = delayNow(s.ctx, data, t, time.Now())
		}
		now.vehicles = append(now.vehicles, x)
	}
	sort.Slice(now.vehicles, func(i, j int) bool { return now.vehicles[i].ID < now.vehicles[j].ID })
	return now
}

// delayNow is how late a trip is at its next stop.
func delayNow(ctx context.Context, data *gtfs.Feed, t *gtfs.TripUpdate, now time.Time) *int {
	if t.ByTime {
		return nil
	}
	if t.HasDelay {
		return &t.Delay
	}
	_, calls, err := data.FindTrip(ctx, t.ID, t.Date, t.Start, now)
	if err != nil {
		return nil
	}
	for _, e := range t.Apply(calls) {
		if e.Live && !e.Skipped && e.DepartAt.After(now) {
			d := int(e.DepartAt.Sub(e.Depart).Seconds())
			return &d
		}
	}
	return nil
}

// find returns the live side of a planned run.
func (n *liveNow) find(t *gtfs.Trip, near bool) *gtfs.TripUpdate {
	if n == nil {
		return nil
	}
	for _, k := range []string{tripKey(t.ID, t.Date, t.Start), tripKey(t.ID, t.Date, ""), tripKey(t.ID, "", t.Start)} {
		if u := n.trips[k]; u != nil {
			return u
		}
	}
	// Without a date it is about today's run, which the caller knows by its time.
	if u := n.trips[tripKey(t.ID, "", "")]; u != nil && near && !t.Loose {
		return u
	}
	return nil
}
