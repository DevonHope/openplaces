// Package mobility shows shared bikes and scooters: it finds the systems that operate
// where people are looking (from the public GBFS catalogue) and follows their live
// numbers while somebody has the layer open.
package mobility

import (
	"context"
	"errors"
	"log"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"openplaces/internal/store"
)

const (
	minPoll     = 30 * time.Second // even when a feed says it changes faster
	maxPoll     = time.Hour
	maxBackoff  = 30 * time.Minute
	infoAge     = 6 * time.Hour       // station lists, prices and vehicle types
	areaAge     = 30 * 24 * time.Hour // where a system operates, when nobody loaded it since
	keepIdle    = 20 * time.Minute    // numbers stay in memory this long after the last viewer left
	graceNoPage = 45 * time.Second    // a view outlives its event stream this long, so a reconnect goes unnoticed
	pushEvery   = 10 * time.Second
	hostGap     = 600 * time.Millisecond // between two requests to one host; more once it complains
	maxHostGap  = 5 * time.Second
	feedLimit   = 48 << 20
	maxViews    = 500
	maxPerUser  = 20
	maxTiles    = 4000
	maxPoints   = 200000 // stations or vehicles of one system
)

type Service struct {
	st                     *store.Store
	fetch                  *fetcher
	catalogueURL, townsURL string
	slots                  chan struct{} // limits downloads at the same time
	probes                 chan struct{} // limits first visits, so that systems known to be here come first

	ctx context.Context

	mu       sync.Mutex
	views    map[string]*view // by user and client id
	subs     map[*sub]bool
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

type view struct {
	key    string
	lo, hi store.XY
	box    store.BBox
	until  time.Time // when it lapses, unless a page is connected
}

// Event tells a page about its view: Changed means the numbers in it differ, otherwise
// they were only confirmed.
type Event struct {
	Changed bool                 `json:"changed"`
	Systems map[string]time.Time `json:"systems"` // when each system's numbers are from
}

type sub struct {
	key     string
	ch      chan Event
	pending Event
	timer   bool
	last    time.Time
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
	return &Service{st: st, fetch: newFetcher(func(a netip.Addr) bool { return publicAddr(a) }), catalogueURL: catalogueURL, townsURL: townsURL,
		slots: make(chan struct{}, 6), probes: make(chan struct{}, 3), ctx: context.Background(),
		views: map[string]*view{}, subs: map[*sub]bool{}, systems: map[int64]*system{}, hosts: map[string]*host{}}
}

// Start ties the work to ctx. Nothing is fetched until somebody opens the layer.
func (s *Service) Start(ctx context.Context) { s.ctx = ctx }

func key(user, client string) string { return user + "\x00" + client }

// Subscribe delivers news about the view that the same user's client set.
func (s *Service) Subscribe(user, client string) (<-chan Event, func()) {
	n := &sub{key: key(user, client), ch: make(chan Event, 1)}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.subs[n] = true
	return n.ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs, n)
		if v := s.views[n.key]; v != nil {
			v.until = time.Now().Add(graceNoPage)
		}
	}
}

// Unwatch ends a client's interest.
func (s *Service) Unwatch(user, client string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.views, key(user, client))
}

var ErrBusy = errors.New("too many open maps")

// Watch sets what a client looks at and returns what is known there now. Whatever has to
// be fetched first is announced by an Event.
func (s *Service) Watch(ctx context.Context, user, client string, box store.BBox, zoom float64) (Answer, error) {
	v := &view{key: key(user, client), box: box, lo: tileOf(box.MaxLat, box.MinLon, store.MobilityZoom),
		hi: tileOf(box.MinLat, box.MaxLon, store.MobilityZoom), until: time.Now().Add(graceNoPage)}
	s.mu.Lock()
	s.dropLapsed()
	mine := 0
	for k := range s.views {
		if strings.HasPrefix(k, key(user, "")) {
			mine++
		}
	}
	if s.views[v.key] == nil && (len(s.views) >= maxViews || mine >= maxPerUser) {
		s.mu.Unlock()
		return Answer{}, ErrBusy
	}
	s.views[v.key] = v
	s.mu.Unlock()
	s.prepareCatalogue()
	if err := s.follow(ctx, v); err != nil {
		return Answer{}, err
	}
	return s.answer(v, zoom), nil
}

// dropLapsed forgets views without a page and systems without a view. Needs s.mu.
func (s *Service) dropLapsed() {
	now := time.Now()
	open := map[string]bool{}
	for n := range s.subs {
		open[n.key] = true
	}
	for k, v := range s.views {
		if !open[k] && now.After(v.until) {
			delete(s.views, k)
		}
	}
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
		var views []*view
		for _, v := range s.views {
			views = append(views, v)
		}
		s.mu.Unlock()
		for _, v := range views {
			if err := s.follow(s.ctx, v); err != nil {
				log.Printf("shared mobility: %v", err)
			}
		}
		s.mu.Lock()
		for _, v := range views { // let pages that wait for the catalogue ask again
			s.notify(v.key, Event{Changed: true})
		}
		s.mu.Unlock()
	}()
}

// follow starts the systems a view needs.
func (s *Service) follow(ctx context.Context, v *view) error {
	known, ask, err := s.st.MobilityNear(ctx, v.lo, v.hi)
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

func (v *view) sees(m *system) bool {
	for x := v.lo.X; x <= v.hi.X; x++ {
		for y := v.lo.Y; y <= v.hi.Y; y++ {
			if m.tiles[store.XY{X: x, Y: y}] {
				return true
			}
		}
	}
	return false
}

// watched tells whether somebody looks at where m operates. Needs s.mu.
func (s *Service) watched(m *system) bool {
	for _, v := range s.views {
		if v.sees(m) {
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
		s.dropLapsed()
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
			var se *statusError
			if errors.As(err, &se) && se.wait > back {
				back = se.wait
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
			for _, v := range s.views { // "loading" may be over
				s.notify(v.key, Event{Changed: true})
			}
		}
		s.mu.Unlock()
		if describe {
			s.describe(m)
		}
	}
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
		b, err := s.fetch.get(s.ctx, address, feedLimit)
		<-s.slots
		var se *statusError
		if !errors.As(err, &se) || se.status != http.StatusTooManyRequests || se.wait > time.Minute || try == 5 {
			return b, err
		}
		s.mu.Lock()
		h.gap = min(h.gap*3/2, maxHostGap)
		if t := time.Now().Add(max(se.wait, 5*time.Second)); h.next.Before(t) {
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
		if e.TTL.v > next.ttl.Seconds() {
			next.ttl = min(time.Duration(e.TTL.v*float64(time.Second)), maxPoll)
		}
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
	for _, v := range s.views {
		if !v.sees(m) {
			continue
		}
		e := Event{Changed: first, Systems: map[string]time.Time{m.SystemID: m.at}}
		for _, p := range changed {
			if e.Changed {
				break
			}
			e.Changed = p[0] >= v.box.MinLat && p[0] <= v.box.MaxLat && p[1] >= v.box.MinLon && p[1] <= v.box.MaxLon
		}
		s.notify(v.key, e)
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

// notify sends an event to a client's pages, bundling what comes within a few seconds. Needs s.mu.
func (s *Service) notify(key string, e Event) {
	for n := range s.subs {
		if n.key != key {
			continue
		}
		n.pending.Changed = n.pending.Changed || e.Changed
		if n.pending.Systems == nil {
			n.pending.Systems = map[string]time.Time{}
		}
		for k, t := range e.Systems {
			n.pending.Systems[k] = t
		}
		if n.timer {
			continue
		}
		n.timer = true
		wait := max(time.Second, time.Until(n.last.Add(pushEvery)))
		for _, m := range s.systems { // people are waiting for the first numbers
			if m.running && !m.loaded {
				wait = time.Second
			}
		}
		time.AfterFunc(wait, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			select {
			case n.ch <- n.pending:
				n.pending = Event{}
			default: // the page is behind; what is pending goes with the next one
			}
			n.timer, n.last = false, time.Now()
		})
	}
}
