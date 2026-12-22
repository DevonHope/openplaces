// Package closures follows the road closures and works that authorities publish, keeps cars
// off closed roads (in the router's live traffic file), and shows them on the map.
package closures

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"openplaces/internal/fetch"
	"openplaces/internal/routing"
)

const (
	refreshAfter = 5 * time.Minute  // a copy older than this is renewed when somebody needs it
	waitAfter    = 30 * time.Minute // and waited for when it is older than this
	waitAtMost   = 6 * time.Second
	forgetAfter  = 12 * time.Hour // a copy nobody could renew no longer counts
	maxBackoff   = time.Hour
	feedLimit    = 64 << 20
	downloadMax  = time.Minute
	matchAgain   = 5 * time.Minute // after the router could not answer for a closure
	maxEvents    = 50000
	longClosure  = 365 * 24 * time.Hour // such entries are often forgotten ones, so they only slow a road down
	avoidSpeed   = 5                    // km/h
)

// Closure is a closed road or a place where people work on the road.
type Closure struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"` // "closed" or "works"
	Road        string          `json:"road"`
	From        string          `json:"from,omitempty"`
	To          string          `json:"to,omitempty"`
	Description string          `json:"description,omitempty"`
	Directions  string          `json:"directions"` // "both" or "one"
	Start       time.Time       `json:"start"`
	End         *time.Time      `json:"end"`
	Hours       string          `json:"hours"`   // in the road's own time zone
	InForce     bool            `json:"inForce"` // right now
	Routing     string          `json:"routing"` // "closed": cars are led around it; "avoided": only if there is a better way; "no"
	Line        []routing.Point `json:"line"`    // one point when the road isn't known
	Source      string          `json:"source"`
	UpdatedAt   *time.Time      `json:"updatedAt"`
}

// Event tells maps that closures in an area changed.
type Event struct {
	BBox [4]float64 `json:"bbox"`
}

type item struct {
	event
	key   string // identifies the event in this feed
	id    string
	box   [4]float64
	edges []routing.Edge
	graph string    // for which edges were looked up; "" when not yet
	tried time.Time // when that failed
}

type feedState struct {
	Feed
	items    []*item
	etag     string
	modified string
	fetched  time.Time
	retryAt  time.Time
	failures int
	busy     chan struct{} // closed when the download under way is done
}

type Service struct {
	router *routing.Router
	fetch  *fetch.Fetcher
	now    func() time.Time

	work    sync.Mutex // held while matching and writing
	traffic *routing.Traffic
	graph   string
	written map[uint64]routing.Speed

	mu      sync.Mutex
	ctx     context.Context
	feeds   []*feedState
	ready   string            // the graph the traffic file was written for
	catchUp chan struct{}     // closed when writing it for new road data is done; nil when nobody is
	shown   map[string]string // state of what is current, to notice changes
	subs    map[chan Event]bool
}

func New(router *routing.Router, feeds []Feed) *Service {
	s := &Service{router: router, now: time.Now, ctx: context.Background(), written: map[uint64]routing.Speed{}, shown: map[string]string{}, subs: map[chan Event]bool{},
		fetch: fetch.New()}
	for _, f := range feeds {
		s.feeds = append(s.feeds, &feedState{Feed: f})
	}
	return s
}

// Enabled tells whether the owner named any feed.
func (s *Service) Enabled() bool { return len(s.feeds) > 0 }

// Start follows the clock and the router's road data: closures begin and end by the hour, and
// new road data needs them written again. It fetches nothing.
func (s *Service) Start(ctx context.Context) {
	if !s.Enabled() {
		return
	}
	s.mu.Lock()
	s.ctx = ctx
	s.mu.Unlock()
	go func() {
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		for {
			s.apply(ctx)
			select {
			case <-tick.C:
			case <-ctx.Done():
				return
			}
		}
	}()
}

// Subscribe delivers an Event whenever closures begin, end or change.
func (s *Service) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.subs[ch] = true
	return ch, func() { s.mu.Lock(); defer s.mu.Unlock(); delete(s.subs, ch) }
}

// Need is called when somebody looks at closures or asks for directions. The authorities offer
// nothing but polling, so this is the only thing that makes the server ask them: once for
// everybody, only on demand, and not again within refreshAfter. Failures back off.
func (s *Service) Need(ctx context.Context) {
	var wait []chan struct{}
	s.mu.Lock()
	now := s.now()
	for _, f := range s.feeds {
		if f.busy == nil && now.Sub(f.fetched) > refreshAfter && !now.Before(f.retryAt) {
			f.busy = make(chan struct{})
			go s.refresh(s.ctx, f)
		}
		if f.busy != nil && now.Sub(f.fetched) > waitAfter {
			wait = append(wait, f.busy)
		}
	}
	s.mu.Unlock()
	late := time.NewTimer(waitAtMost)
	defer late.Stop()
	for _, w := range wait {
		select {
		case <-w:
		case <-late.C:
			return
		case <-ctx.Done():
			return
		}
	}
	s.mu.Lock()
	if s.catchUp == nil && s.ready != s.router.Graph() { // it has just moved to new road data, where nothing is closed yet
		done := make(chan struct{})
		s.catchUp = done
		go func(ctx context.Context) {
			s.apply(ctx)
			s.mu.Lock()
			s.catchUp = nil
			s.mu.Unlock()
			close(done)
		}(s.ctx)
	}
	done := s.catchUp
	s.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-late.C:
	case <-ctx.Done():
	}
}

func (s *Service) refresh(ctx context.Context, f *feedState) {
	items, etag, modified, err := s.load(ctx, f)
	s.mu.Lock()
	now := s.now()
	if err != nil {
		f.failures++
		f.retryAt = now.Add(min(time.Minute<<min(f.failures-1, 10), maxBackoff))
		log.Printf("closures from %s: %v", f.Credit, err)
	} else {
		f.failures, f.fetched, f.etag, f.modified = 0, now, etag, modified
		if items != nil {
			f.items = items
		}
	}
	busy := f.busy
	s.mu.Unlock()
	if err == nil {
		s.apply(ctx)
	}
	s.mu.Lock()
	f.busy = nil
	s.mu.Unlock()
	close(busy)
}

// load downloads a feed. items is nil when nothing has changed.
func (s *Service) load(ctx context.Context, f *feedState) (items []*item, etag, modified string, err error) {
	ctx, cancel := context.WithTimeout(ctx, downloadMax)
	defer cancel()
	head := map[string]string{}
	old := map[string]item{} // copies: apply may be looking up the roads of the ones in use
	s.mu.Lock()
	if f.items != nil {
		if f.etag != "" {
			head["If-None-Match"] = f.etag
		} else {
			head["If-Modified-Since"] = f.modified
		}
	}
	for _, i := range f.items {
		old[i.key] = item{edges: i.edges, graph: i.graph, tried: i.tried}
	}
	s.mu.Unlock()
	res, err := s.fetch.Request(ctx, f.URL, head)
	if status := (*fetch.StatusError)(nil); errors.As(err, &status) {
		return nil, "", "", status
	}
	if err != nil {
		return nil, "", "", errors.New("can't be reached") // the error itself would show the address, which may hold a key
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified {
		return nil, f.etag, f.modified, nil
	}
	b, err := fetch.ReadAll(res.Body, feedLimit)
	if err != nil {
		return nil, "", "", errors.New("the download broke off or is too large")
	}
	events, err := formats[f.Format](b, f.Zone)
	if err != nil {
		return nil, "", "", fmt.Errorf("unreadable: %w", err)
	}
	if len(events) > maxEvents {
		return nil, "", "", errors.New("too many entries")
	}
	items = []*item{}
	seen := map[string]bool{}
	for _, e := range events {
		if !e.tidy() || seen[e.id] || !e.end.IsZero() && e.end.Before(s.now()) {
			continue
		}
		seen[e.id] = true
		line, _ := json.Marshal(e.line)
		sum := sha256.Sum256([]byte(strings.Join([]string{e.id, e.road, e.directions, fmt.Sprint(e.closed), string(line)}, "\x00")))
		id := sha256.Sum256([]byte(f.URL + "\x00" + e.id))
		i := &item{event: e, key: string(sum[:]), id: hex.EncodeToString(id[:8]), box: boxOf(e.line)}
		if o, ok := old[i.key]; ok { // the same place: no need to look its roads up again
			i.edges, i.graph, i.tried = o.edges, o.graph, o.tried
		}
		items = append(items, i)
	}
	return items, res.Header.Get("ETag"), res.Header.Get("Last-Modified"), nil
}

// tidy bounds what strangers wrote, and refuses entries without a proper place.
func (e *event) tidy() bool {
	clean := func(s string, most int) string {
		s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
		if r := []rune(s); len(r) > most {
			s = string(r[:most]) + "…"
		}
		return s
	}
	e.road, e.from, e.to, e.text = clean(e.road, 120), clean(e.from, 120), clean(e.to, 120), clean(e.text, 1000)
	for _, p := range e.line {
		if !(p[0] >= -180 && p[0] <= 180 && p[1] >= -90 && p[1] <= 90) || p == (routing.Point{}) {
			return false
		}
	}
	return len(e.line) <= 5000
}

func boxOf(l []routing.Point) [4]float64 {
	b := [4]float64{180, 90, -180, -90}
	for _, p := range l {
		b = [4]float64{min(b[0], p[0]), min(b[1], p[1]), max(b[2], p[0]), max(b[3], p[1])}
	}
	return b
}

func overlap(a, b [4]float64) bool {
	return a[0] <= b[2] && a[2] >= b[0] && a[1] <= b[3] && a[3] >= b[1]
}

func (i *item) current(now time.Time) bool {
	return !now.Before(i.start) && (i.end.IsZero() || now.Before(i.end))
}
func (i *item) inForce(now time.Time) bool { return i.current(now) && i.schedule.now(now) }

// speed is what the router should be told while the event is in force.
func (i *item) speed(now time.Time) routing.Speed {
	if now.Sub(i.start) > longClosure {
		return routing.Slow(avoidSpeed)
	}
	return routing.Closed
}

// all returns the entries that still count.
func (s *Service) all() (out []*item) {
	for _, f := range s.feeds {
		if s.now().Sub(f.fetched) <= forgetAfter {
			out = append(out, f.items...)
		}
	}
	return
}

// apply looks up the roads of new closures, writes what is in force now into the router's traffic
// file, and tells open maps what changed.
func (s *Service) apply(ctx context.Context) {
	s.work.Lock()
	defer s.work.Unlock()
	s.mu.Lock()
	items := s.all()
	s.mu.Unlock()

	graph := s.router.Graph()
	if graph != s.graph || s.traffic == nil {
		if s.traffic != nil {
			s.traffic.Close()
		}
		s.traffic, s.written, s.graph = nil, map[uint64]routing.Speed{}, graph
		if graph != "" {
			var err error
			if s.traffic, err = s.router.OpenTraffic(graph); err != nil {
				s.graph = ""
				log.Printf("closures: %v", err)
			}
		}
	}
	if s.traffic != nil {
		for _, i := range items {
			s.mu.Lock()
			skip := i.graph == graph || s.now().Sub(i.tried) < matchAgain
			s.mu.Unlock()
			if skip {
				continue
			}
			edges, err := edgesOf(ctx, s.router, i.event)
			if err != nil && (ctx.Err() != nil || !s.router.Available(ctx)) {
				break // the router is away; the next round tries again
			}
			s.mu.Lock()
			if err == nil {
				i.edges, i.graph = edges, graph
			} else { // it is about this one closure, so the others go on
				i.tried = s.now()
			}
			s.mu.Unlock()
		}
		if s.router.Graph() == graph {
			s.write(items, graph)
		}
	}
	s.mu.Lock()
	s.ready = graph
	s.mu.Unlock()
	s.announce(items)
}

func (s *Service) write(items []*item, graph string) {
	want := map[uint64]routing.Speed{}
	now := s.now()
	for _, i := range items {
		if i.graph != graph || !i.inForce(now) {
			continue
		}
		for _, e := range i.edges {
			if v, ok := want[e.ID]; !ok || v != routing.Closed {
				want[e.ID] = i.speed(now)
			}
		}
	}
	for id := range s.written {
		if _, ok := want[id]; !ok {
			if err := s.traffic.Set(id, 0); err != nil {
				log.Printf("closures: %v", err)
				return
			}
			delete(s.written, id)
		}
	}
	for id, v := range want {
		if s.written[id] != v {
			if err := s.traffic.Set(id, v); err != nil {
				log.Printf("closures: %v", err)
				return
			}
			s.written[id] = v
		}
	}
}

func (s *Service) announce(items []*item) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	state := map[string]string{}
	changed := [4]float64{180, 90, -180, -90}
	grow := func(b [4]float64) {
		changed = [4]float64{min(changed[0], b[0]), min(changed[1], b[1]), max(changed[2], b[2]), max(changed[3], b[3])}
	}
	for _, i := range items {
		if !i.current(now) {
			continue
		}
		box, _ := json.Marshal(i.box)
		state[i.id] = string(box) + fmt.Sprint(i.inForce(now), len(i.edges), i.text, i.end.Unix())
		if s.shown[i.id] != state[i.id] {
			grow(i.box)
		}
	}
	for id, v := range s.shown {
		if _, ok := state[id]; !ok {
			var b [4]float64
			json.NewDecoder(strings.NewReader(v)).Decode(&b)
			grow(b)
		}
	}
	s.shown = state
	if changed[0] > changed[2] {
		return
	}
	for ch := range s.subs {
		e := Event{changed}
		select {
		case old := <-ch: // not read yet: say both at once
			e.BBox = [4]float64{min(old.BBox[0], changed[0]), min(old.BBox[1], changed[1]), max(old.BBox[2], changed[2]), max(old.BBox[3], changed[3])}
		default:
		}
		ch <- e
	}
}

func (i *item) public(now time.Time, credit string) Closure {
	c := Closure{ID: i.id, Kind: "works", Road: i.road, From: i.from, To: i.to, Description: i.text, Directions: both, Start: i.start.UTC(), Hours: i.schedule.String(),
		InForce: i.inForce(now), Routing: "no", Line: i.line, Source: credit}
	if i.closed {
		c.Kind = "closed"
	}
	if i.directions != both {
		c.Directions = "one"
	}
	if !i.end.IsZero() {
		t := i.end.UTC()
		c.End = &t
	}
	if !i.updated.IsZero() {
		t := i.updated.UTC()
		c.UpdatedAt = &t
	}
	if len(i.edges) > 0 {
		c.Routing = "closed"
		if i.speed(now) != routing.Closed {
			c.Routing = "avoided"
		}
	}
	return c
}

// each calls f for the entries that are current, under s.mu.
func (s *Service) each(f func(*item, *feedState)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for _, fd := range s.feeds {
		if now.Sub(fd.fetched) > forgetAfter {
			continue
		}
		for _, i := range fd.items {
			if i.current(now) {
				f(i, fd)
			}
		}
	}
}

// InBox returns what is current in an area: closed roads first, then works, those in force
// before the others. updated is when the oldest list was read; zero means some can't be had.
func (s *Service) InBox(box [4]float64, limit int) (list []Closure, truncated bool, updated time.Time) {
	list = []Closure{}
	now := s.now()
	s.each(func(i *item, f *feedState) {
		if overlap(i.box, box) {
			list = append(list, i.public(now, f.Credit))
		}
	})
	rank := func(c Closure) (n int) {
		if c.Kind != "closed" {
			n += 2
		}
		if !c.InForce {
			n++
		}
		return
	}
	sort.SliceStable(list, func(a, b int) bool { return rank(list[a]) < rank(list[b]) })
	if len(list) > limit {
		list, truncated = list[:limit], true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, f := range s.feeds {
		t := f.fetched
		if now.Sub(t) > forgetAfter {
			t = time.Time{}
		}
		if k == 0 || t.Before(updated) {
			updated = t
		}
	}
	return
}

// Credits names the authorities.
func (s *Service) Credits() []string {
	out := []string{}
	for _, f := range s.feeds {
		out = append(out, f.Credit)
	}
	return out
}

// On returns the closures in force that a route runs through.
func (s *Service) On(rt *routing.Route) []Closure {
	out := []Closure{}
	now := s.now()
	var near []*item
	credit := map[*item]string{}
	s.each(func(i *item, f *feedState) {
		if len(i.edges) > 0 && i.inForce(now) && overlap(i.box, rt.BBox) {
			near = append(near, i)
			credit[i] = f.Credit
		}
	})
	for _, i := range near {
		for _, e := range i.edges {
			if rt.Passes(e) {
				out = append(out, i.public(now, credit[i]))
				break
			}
		}
	}
	return out
}

// Around tells whether any closure in force lies in the area of a route or close to it, so
// that the route may have been led around it.
func (s *Service) Around(rt *routing.Route) (found bool) {
	const margin = 0.05
	b := rt.BBox
	dx, dy := math.Max(margin, (b[2]-b[0])/4), math.Max(margin, (b[3]-b[1])/4)
	b = [4]float64{b[0] - dx, b[1] - dy, b[2] + dx, b[3] + dy}
	now := s.now()
	s.each(func(i *item, _ *feedState) { found = found || len(i.edges) > 0 && i.inForce(now) && overlap(i.box, b) })
	return
}
