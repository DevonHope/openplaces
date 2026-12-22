// Package mobility shows shared bikes and scooters: it finds the systems that operate
// where people are looking (from the public GBFS catalogue) and follows their live
// numbers while somebody has the layer open.
package mobility

import (
	"context"
	"errors"
	"log"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sync"
	"time"

	"openplaces/internal/fetch"
	"openplaces/internal/live"
	"openplaces/internal/store"
)

const (
	minPoll    = 30 * time.Second // even when a feed says it changes faster
	maxPoll    = time.Hour
	maxBackoff = 30 * time.Minute
	infoAge    = 6 * time.Hour          // station lists, prices and vehicle types
	areaAge    = 30 * 24 * time.Hour    // where a system operates, when nobody loaded it since
	keepIdle   = 20 * time.Minute       // numbers stay in memory this long after the last viewer left
	hostGap    = 600 * time.Millisecond // between two requests to one host; more once it complains
	maxHostGap = 5 * time.Second
	feedLimit  = 48 << 20
	maxTiles   = 4000
	maxPoints  = 200000 // stations or vehicles of one system
)

type Service struct {
	st                     *store.Store
	fetch                  *fetch.Fetcher
	catalogueURL, townsURL string
	slots                  chan struct{} // limits downloads at the same time
	probes                 chan struct{} // limits first visits, so that systems known to be here come first

	views *live.Views[Event]
	ctx   context.Context

	mu       sync.Mutex
	systems  map[int64]*system
	hosts    map[string]*host
	catalog  catalogState
	catWait  time.Time
	catFails int
}

type host struct {
	next time.Time // earliest next request
	gap  time.Duration
}

type catalogState int

const (
	catalogUnchecked catalogState = iota
	catalogLoading
	catalogReady
)

// Event tells a page about its view: Changed means the numbers in it differ, otherwise
// they were only confirmed.
type Event struct {
	Changed bool                 `json:"changed"`
	Systems map[string]time.Time `json:"systems"` // when each system's numbers are from
}

func merge(old, new Event) Event {
	out := Event{Changed: old.Changed || new.Changed, Systems: map[string]time.Time{}}
	maps.Copy(out.Systems, old.Systems)
	maps.Copy(out.Systems, new.Systems)
	return out
}

// system is one operator's service. Its fields are replaced, never changed in place, under Service.mu.
type system struct {
	store.MobilitySystem
	info     sysInfo
	types    map[string]vehicleType
	plans    []Plan
	stations map[string]station
	status   map[string]*status
	vehicles []vehicle
	tiles    map[store.XY]bool
	at       time.Time // what the numbers are from
	polled   time.Time
	loaded   bool // the first load finished, well or not
	running  bool
	idle     time.Time // since nobody looks

	feeds       map[string]string // only used by its own goroutine
	infoAt      time.Time
	describedAt time.Time
	ttl         time.Duration
	failures    int
	retryAt     time.Time
}

func New(st *store.Store) *Service {
	return &Service{st: st, fetch: fetch.New(), catalogueURL: catalogueURL, townsURL: townsURL,
		slots: make(chan struct{}, 6), probes: make(chan struct{}, 3), ctx: context.Background(),
		views: live.New(merge), systems: map[int64]*system{}, hosts: map[string]*host{}}
}

// Start ties the work to ctx. Nothing is fetched until somebody opens the layer.
func (s *Service) Start(ctx context.Context) { s.ctx = ctx }

// Views are the maps that show this layer now.
func (s *Service) Views() *live.Views[Event] { return s.views }

// Watch sets what a client looks at and returns what is known there now. Whatever has to
// be fetched first is announced by an Event.
func (s *Service) Watch(ctx context.Context, user, client string, box store.BBox, zoom float64) (Answer, error) {
	v, err := s.views.Set(user, client, box, nil)
	if err != nil {
		return Answer{}, err
	}
	s.mu.Lock()
	s.dropIdle()
	s.mu.Unlock()
	s.prepareCatalogue()
	if err := s.follow(ctx, v); err != nil {
		return Answer{}, err
	}
	return s.answer(v, zoom), nil
}

// dropIdle forgets systems nobody looked at for a while. Needs s.mu.
func (s *Service) dropIdle() {
	now := time.Now()
	for id, m := range s.systems {
		if !m.running && now.Sub(m.idle) > keepIdle {
			delete(s.systems, id)
		}
	}
	for h, x := range s.hosts {
		if now.Sub(x.next) > time.Hour {
			delete(s.hosts, h)
		}
	}
}

// prepareCatalogue loads or refreshes the list of systems in the background.
func (s *Service) prepareCatalogue() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.catalog == catalogLoading || time.Now().Before(s.catWait) {
		return
	}
	s.catalog = catalogLoading
	go func() {
		err := s.updateCatalogue(s.ctx)
		s.mu.Lock()
		s.catalog = catalogReady
		if err != nil {
			s.catFails++
			s.catWait = time.Now().Add(min(6*time.Hour, time.Minute<<min(s.catFails, 9)))
			log.Printf("shared mobility: catalogue: %v", err)
		} else {
			s.catFails, s.catWait = 0, time.Now().Add(time.Hour) // the look itself is cheap: a week's age decides
		}
		s.mu.Unlock()
		views := s.views.Open()
		for _, v := range views {
			if err := s.follow(s.ctx, v); err != nil {
				log.Printf("shared mobility: %v", err)
			}
		}
		for _, v := range views { // let pages that wait for the catalogue ask again
			s.views.Notify(v, Event{Changed: true}, true)
		}
	}()
}

// follow starts the systems a view needs.
func (s *Service) follow(ctx context.Context, v *live.View) error {
	known, ask, err := s.st.MobilityNear(ctx, corner(v, true), corner(v, false))
	if err != nil {
		return err
	}
	tiles := map[int64]map[store.XY]bool{}
	for _, m := range known {
		if tiles[m.ID], err = s.st.MobilityTiles(ctx, m.ID); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range append(known, ask...) {
		x := s.systems[m.ID]
		if x == nil {
			x = &system{MobilitySystem: m, tiles: tiles[m.ID]}
			s.systems[m.ID] = x
		}
		if !x.running {
			x.running = true
			go s.run(x)
		}
	}
	return nil
}

// corner is the north-west or south-east tile of a view.
func corner(v *live.View, first bool) store.XY {
	if first {
		return tileOf(v.Box.MaxLat, v.Box.MinLon, store.MobilityZoom)
	}
	return tileOf(v.Box.MinLat, v.Box.MaxLon, store.MobilityZoom)
}

func sees(v *live.View, m *system) bool {
	lo, hi := corner(v, true), corner(v, false)
	for x := lo.X; x <= hi.X; x++ {
		for y := lo.Y; y <= hi.Y; y++ {
			if m.tiles[store.XY{X: x, Y: y}] {
				return true
			}
		}
	}
	return false
}

// watched tells whether somebody looks at where m operates. Needs s.mu.
func (s *Service) watched(m *system) bool {
	for _, v := range s.views.Open() {
		if sees(v, m) {
			return true
		}
	}
	return false
}

// run follows one system until nobody looks at its area. GBFS offers nothing but
// polling, so this one loop asks on behalf of every viewer, at the feed's own pace.
func (s *Service) run(m *system) {
	for {
		wait := time.Until(m.retryAt)
		if due := time.Until(m.polled.Add(m.ttl)); due > wait {
			wait = due
		}
		if wait > 0 {
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(wait):
			}
		}
		s.mu.Lock()
		s.dropIdle()
		if m.loaded && !s.watched(m) { // the first load also finds out where it operates
			m.running, m.idle = false, time.Now()
			if len(m.tiles) == 0 { // never loaded: nothing worth keeping
				delete(s.systems, m.ID)
			}
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()

		probe := len(m.tiles) == 0
		if probe {
			s.probes <- struct{}{}
		}
		err := s.load(m)
		if probe {
			<-s.probes
		}
		if s.ctx.Err() != nil {
			return
		}
		first := !m.loaded
		if err != nil {
			m.failures++
			back := min(maxBackoff, minPoll<<min(m.failures, 7))
			var se *fetch.StatusError
			if errors.As(err, &se) && se.Wait > back {
				back = se.Wait
			}
			m.retryAt = time.Now().Add(back + rand.N(back/4))
			if first || m.failures == 5 {
				log.Printf("shared mobility: %s: %v", m.SystemID, err)
			}
			if first {
				if err := s.st.MobilityFailed(s.ctx, m.ID); err != nil {
					log.Printf("shared mobility: %v", err)
				}
			}
		} else {
			m.failures = 0
		}
		s.mu.Lock()
		m.loaded = true
		describe := err == nil && s.watched(m) && time.Since(m.describedAt) > infoAge
		if first {
			for _, v := range s.views.Open() { // "loading" may be over
				s.views.Notify(v, Event{Changed: true}, true)
			}
		}
		s.mu.Unlock()
		if describe {
			s.describe(m)
		}
	}
}

// pace makes the time between two looks as long as a feed's ttl asks, within reason. The limit comes
// before the conversion: a huge number doesn't fit in a Duration.
func pace(least time.Duration, ttl float64) time.Duration {
	if !(ttl > least.Seconds()) { // also when it isn't a number
		return least
	}
	return time.Duration(min(ttl, maxPoll.Seconds()) * float64(time.Second))
}

// download waits for the host's turn. Hosts that serve many systems often allow only a few
// requests a second, and say so: then all requests to it wait and slow down.
func (s *Service) download(address string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	for try := 1; ; try++ {
		s.mu.Lock()
		now := time.Now()
		h := s.hosts[u.Host]
		if h == nil {
			h = &host{gap: hostGap}
			s.hosts[u.Host] = h
		}
		if h.next.Before(now) {
			h.next = now
		}
		turn := h.next.Sub(now)
		h.next = h.next.Add(h.gap)
		s.mu.Unlock()
		select {
		case <-time.After(turn):
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		}
		select {
		case s.slots <- struct{}{}:
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		}
		b, err := s.fetch.Get(s.ctx, address, feedLimit)
		<-s.slots
		var se *fetch.StatusError
		if !errors.As(err, &se) || se.Status != http.StatusTooManyRequests || se.Wait > time.Minute || try == 5 {
			return b, err
		}
		s.mu.Lock()
		h.gap = min(h.gap*3/2, maxHostGap)
		if t := time.Now().Add(max(se.Wait, 5*time.Second)); h.next.Before(t) {
			h.next = t
		}
		s.mu.Unlock()
	}
}

// load fetches what is due: now and then the descriptions, every time the numbers.
func (s *Service) load(m *system) error {
	next := *m // changes are made to a copy, readers see the old one until the end
	if time.Since(m.infoAt) > infoAge {
		b, err := s.download(m.Feed)
		if err != nil {
			return err
		}
		if next.feeds, err = parseFeeds(b); err != nil {
			return err
		}
		if u := next.feeds["station_information"]; u != "" {
			if b, err = s.download(u); err != nil {
				return err
			}
			list, err := parseStations(b)
			if err != nil {
				return err
			}
			if len(list) > maxPoints {
				return errors.New("too many stations")
			}
			next.stations = make(map[string]station, len(list))
			for _, x := range list {
				next.stations[x.ID] = x
			}
		}
		if u := next.feeds["vehicle_types"]; u != "" {
			if b, err = s.download(u); err != nil {
				return err
			}
			if next.types, err = parseTypes(b); err != nil {
				return err
			}
		}
	}

	if carsOnly(next.types) {
		next.stations, next.feeds = nil, nil // nothing to show, so no numbers to fetch
	}
	next.at, next.ttl = time.Now(), minPoll
	numbers := func(e envelope) {
		if t := e.LastUpdated.Time; t.Year() > 2000 && t.Before(next.at) {
			next.at = t
		}
		next.ttl = pace(next.ttl, e.TTL.v)
	}
	if u := next.feeds["station_status"]; u != "" && len(next.stations) > 0 {
		b, err := s.download(u)
		if err != nil {
			return err
		}
		var e envelope
		if next.status, e, err = parseStatus(b, next.types); err != nil {
			return err
		}
		numbers(e)
	}
	u := next.feeds["vehicle_status"]
	if u == "" {
		u = next.feeds["free_bike_status"] // its name before 3.0
	}
	if u != "" {
		b, err := s.download(u)
		if err != nil {
			return err
		}
		var e envelope
		if next.vehicles, e, err = parseVehicles(b, next.types, next.stations); err != nil {
			return err
		}
		if len(next.vehicles) > maxPoints {
			return errors.New("too many vehicles")
		}
		numbers(e)
	}
	next.polled = time.Now()

	if time.Since(m.infoAt) > infoAge {
		if err := s.learnArea(&next); err != nil {
			return err
		}
		next.infoAt = next.polled
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	changed := changes(m, &next)
	first := m.polled.IsZero()
	next.running, next.idle, next.loaded = m.running, m.idle, m.loaded
	*m = next
	for _, v := range s.views.Open() {
		if !sees(v, m) {
			continue
		}
		e := Event{Changed: first, Systems: map[string]time.Time{m.SystemID: m.at}}
		for _, p := range changed {
			if e.Changed {
				break
			}
			e.Changed = p[0] >= v.Box.MinLat && p[0] <= v.Box.MaxLat && p[1] >= v.Box.MinLon && p[1] <= v.Box.MaxLon
		}
		s.views.Notify(v, e, first)
	}
	return nil
}

// describe fetches what is only read in the details, once the numbers are out. A system with
// a broken price list still has bikes, so errors here don't matter.
func (s *Service) describe(m *system) {
	info, plans := m.info, m.plans
	if b, err := s.optional(m.feeds["system_information"]); err == nil {
		if i, err := parseInfo(b); err == nil {
			info = i
		}
	}
	if b, err := s.optional(m.feeds["system_pricing_plans"]); err == nil {
		if p, err := parsePlans(b); err == nil {
			plans = p
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m.info, m.plans, m.describedAt = info, plans, time.Now()
}

func (s *Service) optional(u string) ([]byte, error) {
	if u == "" {
		return nil, errors.New("not offered")
	}
	return s.download(u)
}

// learnArea remembers where a system operates: where its stations and vehicles are, or
// else its zones. Systems with nothing to show (cars only) get no area and are left alone.
func (s *Service) learnArea(m *system) error {
	tiles := map[store.XY]bool{}
	add := func(lat, lon float64) {
		if len(tiles) < maxTiles {
			tiles[tileOf(lat, lon, store.MobilityZoom)] = true
		}
	}
	for id, x := range m.stations {
		if m.status[id] != nil {
			add(x.Lat, x.Lon)
		}
	}
	for _, x := range m.vehicles {
		add(x.Lat, x.Lon)
	}
	if len(tiles) == 0 {
		if b, err := s.optional(m.feeds["geofencing_zones"]); err == nil {
			if pts, err := parseZones(b); err == nil {
				for _, p := range pts {
					add(p[0], p[1])
				}
			}
		}
	}
	// What was seen before stays: at night a small system may have every scooter in a warehouse.
	for t := range m.tiles {
		tiles[t] = true
	}
	m.tiles = tiles
	list := make([]store.XY, 0, len(tiles))
	for t := range tiles {
		list = append(list, t)
	}
	return s.st.SetMobilityArea(s.ctx, m.ID, list, time.Now().Add(areaAge))
}

func carsOnly(types map[string]vehicleType) bool {
	for _, t := range types {
		if t.Kind != kindCar {
			return false
		}
	}
	return len(types) > 0
}

type spot struct {
	lat, lon float64
	kind     string
}

// changes lists the points where two states of a system differ. Vehicles are compared by
// place, because feeds give them new ids on purpose.
func changes(old, now *system) (out [][2]float64) {
	for id, x := range now.stations {
		if o, ok := old.stations[id]; !ok || o.Lat != x.Lat || o.Lon != x.Lon || !old.status[id].same(now.status[id]) {
			out = append(out, [2]float64{x.Lat, x.Lon})
		}
	}
	for id, x := range old.stations {
		if _, ok := now.stations[id]; !ok {
			out = append(out, [2]float64{x.Lat, x.Lon})
		}
	}
	count := map[spot]int{}
	for _, v := range old.vehicles {
		count[spot{v.Lat, v.Lon, v.Kind}]--
	}
	for _, v := range now.vehicles {
		count[spot{v.Lat, v.Lon, v.Kind}]++
	}
	for p, n := range count {
		if n != 0 {
			out = append(out, [2]float64{p.lat, p.lon})
		}
	}
	return out
}
