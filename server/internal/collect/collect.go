// Package collect decides what to scrape next: what people search for right now,
// then the area someone is looking at, then regions they chose, then background
// regions. It stores the results and tells open pages about them.
package collect

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"math/rand/v2"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"openplaces/internal/importer"
	"openplaces/internal/scrape"
	"openplaces/internal/store"
)

//go:embed queries.txt
var queryList string

// Queries are the searches that make up "everything here", most wanted first.
var Queries = strings.Split(strings.TrimSpace(queryList), "\n")

//go:embed scouts.txt
var scoutList string

// Scouts are broad searches that come first in every tile of a region. In a village they find
// about half of everything; how much they find says how closely a tile is worth looking at.
var Scouts = strings.Split(strings.TrimSpace(scoutList), "\n")

//go:embed towns.txt
var townList string

// closer are the searches of a region after the Scouts: first those that found most of what was
// left in three small towns searched in full, then the other Queries. (The Scouts alone found
// half of everything there, with the next 12 two thirds.)
var closer = func() []string {
	out := strings.Split(strings.TrimSpace(townList), "\n")
	for _, q := range Queries {
		if !slices.Contains(out, q) && !slices.Contains(Scouts, q) {
			out = append(out, q)
		}
	}
	return out
}()

const (
	fresh          = 30 * 24 * time.Hour // searched areas count as known this long
	freshDetail    = 90 * 24 * time.Hour
	freshLive      = 24 * time.Hour
	liveLimit      = 90 * time.Second
	pages          = 3    // per search; the source gives at most ~60 places
	fullAnswer     = 45   // from this many results on, a search may have been cut off
	busyTile       = 15   // ... if at least this many of them lie in the tile itself
	viewTiles      = 6    // tiles that make up a view, if small enough ones exist
	maxRegionTiles = 4000 // of zoom minZoom; tiles get small near the poles
	maxViewTile    = 12   // a view with more of the largest tiles is too large to collect
	MaxSideKm      = 150
	perRun         = 12 // searches in one run of the scraper
)

var (
	ErrTooLarge = fmt.Errorf("a region may be at most %d km wide and high", MaxSideKm)
	ErrTooMany  = errors.New("wait for one of your 10 unfinished regions first")
)

// Runner runs scraper jobs (scrape.Client, or a fake in tests).
type Runner interface {
	Run(ctx context.Context, j scrape.Job) ([]byte, error)
	Available(ctx context.Context) bool
}

type Event struct {
	Name string // places, region or view
	Data any
}

type View struct {
	Status string `json:"status"` // collecting, done or too-large
	Done   int    `json:"done"`
	Total  int    `json:"total"`
}

type view struct {
	user        string
	box         store.BBox
	tasks       []store.Task
	done, total int
}

type sub struct {
	user string
	web  bool
	ch   chan Event
}

// asked is a live search under way; done is closed once ids and err are set.
type asked struct {
	done chan struct{}
	ids  []int64
	err  error
}

type Collector struct {
	st     *store.Store
	run    Runner
	pause  func(background bool) time.Duration
	retry  time.Duration // first wait after a failed run; doubles each time
	wakeV  chan struct{}
	wakeR  chan struct{}
	livers chan struct{}
	asked  map[string]*asked // live searches under way
	turn   bool              // whose turn it is in the region lane: the backlog's or a background region's

	mu       sync.Mutex
	views    []*view // most recent last
	subs     map[*sub]bool
	failures int
	blocked  time.Time
}

func New(st *store.Store, run Runner) *Collector {
	return &Collector{st: st, run: run, retry: time.Minute,
		pause: func(background bool) time.Duration {
			avg := 8.0
			if background {
				avg = 15
			}
			return time.Duration((0.5 + rand.Float64()) * avg * float64(time.Second))
		},
		wakeV: make(chan struct{}, 1), wakeR: make(chan struct{}, 1), livers: make(chan struct{}, 2), asked: map[string]*asked{}, subs: map[*sub]bool{}}
}

func wake(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Start works through views and regions until ctx ends.
func (c *Collector) Start(ctx context.Context) {
	go c.loop(ctx, c.wakeV, c.viewStep)
	go c.loop(ctx, c.wakeR, c.regionStep)
}

// loop runs step again after the wait it asks for; a negative wait means there is
// nothing to do until something new is asked.
func (c *Collector) loop(ctx context.Context, wakeup chan struct{}, step func(context.Context) (time.Duration, error)) {
	for ctx.Err() == nil {
		c.mu.Lock()
		wait := time.Until(c.blocked)
		c.mu.Unlock()
		if wait <= 0 {
			var err error
			if wait, err = step(ctx); err != nil && ctx.Err() == nil {
				log.Printf("collect: %v", err)
				wait = max(wait, 5*time.Second)
			}
		}
		if wait < 0 {
			select {
			case <-wakeup:
			case <-ctx.Done():
			}
			continue
		}
		select {
		case <-time.After(wait):
		case <-wakeup: // something new was asked: look again now
		case <-ctx.Done():
		}
	}
}

// ---------------------------------------------------------------- running searches

// failed is for a run that failed, was empty or could not be stored: slow everything down, longer each time.
func (c *Collector) failed(err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	wait := min(2*time.Hour, c.retry<<min(c.failures, 10))
	c.failures++
	c.blocked = time.Now().Add(wait)
	return fmt.Errorf("run failed, waiting %s: %w", wait.Round(time.Second), err)
}

func (c *Collector) store(ctx context.Context, out []byte, source string) ([]importer.Found, error) {
	res, err := importer.Import(ctx, c.st, bytes.NewReader(out), source)
	return res.Found, err
}

// search runs tasks that share one tile and returns, per task, whether to look closer.
func (c *Collector) search(ctx context.Context, tasks []store.Task, hurry bool) ([]bool, error) {
	box := tileBBox(tasks[0].Tile)
	lat, lon := center(box)
	job := scrape.Job{Lat: lat, Lon: lon, Zoom: tasks[0].Z + 1, Pages: pages, Hurry: hurry}
	for _, t := range tasks {
		job.Inputs = append(job.Inputs, t.Query)
	}
	out, err := c.run.Run(ctx, job)
	if err != nil {
		return nil, c.failed(err)
	}
	found, err := c.store(ctx, out, "collect")
	if err != nil {
		return nil, c.failed(err)
	}
	// The source always offers something, however far away, unless it is blocking us.
	if len(found) == 0 {
		return nil, c.failed(errors.New("empty answer"))
	}
	total, here := make([]int, len(tasks)), make([]int, len(tasks))
	for _, f := range found {
		i, err := strconv.Atoi(f.Input)
		if err != nil || i < 0 || i >= len(tasks) {
			continue
		}
		total[i]++
		if f.Lat >= box.MinLat && f.Lat < box.MaxLat && f.Lon >= box.MinLon && f.Lon < box.MaxLon {
			here[i]++
		}
	}
	split := make([]bool, len(tasks))
	for i, t := range tasks {
		split[i] = total[i] >= fullAnswer && here[i] >= busyTile && t.Z < maxZoom && slices.Contains(Queries, t.Query) // not for the broad ones
		if err := c.st.SetCovered(ctx, t, split[i]); err != nil {
			return nil, c.failed(err)
		}
	}
	c.mu.Lock()
	c.failures = 0
	c.mu.Unlock()
	c.publish(Event{"places", map[string]any{"bbox": [4]float64{box.MinLon, box.MinLat, box.MaxLon, box.MaxLat}}}, "")
	return split, nil
}

// Live searches the source right now around a point. The answer keeps its order.
func (c *Collector) Live(ctx context.Context, text string, lat, lon float64) ([]store.Summary, error) {
	text = scrape.CleanQuery(text)
	if text == "" {
		return []store.Summary{}, nil
	}
	key := searchKey(text, lat, lon)
	ids, ok := c.st.CachedSearch(ctx, key, time.Now().Add(-freshLive))
	if !ok {
		// Whoever searches here will want the rest of this area too.
		if err := c.remember(ctx, tileAt(lat, lon, minZoom)); err != nil {
			return nil, err
		}
		c.mu.Lock()
		a := c.asked[key]
		if a == nil {
			a = &asked{done: make(chan struct{})}
			c.asked[key] = a
			// It goes on when nobody waits any more: the answer is there when they ask again.
			go func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), liveLimit)
				defer cancel()
				a.ids, a.err = c.askSource(ctx, key, text, lat, lon)
				c.mu.Lock()
				delete(c.asked, key)
				c.mu.Unlock()
				close(a.done)
			}()
		}
		c.mu.Unlock()
		select {
		case <-a.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if a.err != nil {
			return nil, a.err
		}
		ids = a.ids
	}
	return c.st.Summaries(ctx, ids)
}

// askSource runs a live search and stores what it finds.
func (c *Collector) askSource(ctx context.Context, key, text string, lat, lon float64) (ids []int64, err error) {
	select {
	case c.livers <- struct{}{}:
		defer func() { <-c.livers }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// The same search may have ended between the look at the cache and this one.
	if ids, ok := c.st.CachedSearch(ctx, key, time.Now().Add(-freshLive)); ok {
		return ids, nil
	}
	for _, browse := range []bool{false, true} { // the name of just one place needs the browser
		out, err := c.run.Run(ctx, scrape.Job{Inputs: []string{text}, Lat: lat, Lon: lon, Zoom: 14, Pages: 1, Browse: browse, Private: true})
		if err != nil {
			return nil, err
		}
		found, err := c.store(ctx, out, "search")
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			ids = append(ids, f.ID)
		}
		if len(ids) > 0 {
			return ids, c.st.CacheSearch(ctx, key, ids)
		}
	}
	return nil, nil
}

func searchKey(text string, lat, lon float64) string {
	t := tileAt(lat, lon, minZoom)
	return fmt.Sprintf("%d/%d/%s", t.X, t.Y, strings.ToLower(text))
}

// Remembered returns what the source last answered to this search around here, however
// long ago: its answers often don't contain the words that were searched for.
func (c *Collector) Remembered(ctx context.Context, text string, lat, lon float64) ([]store.Summary, error) {
	ids, _ := c.st.CachedSearch(ctx, searchKey(scrape.CleanQuery(text), lat, lon), time.Time{})
	return c.st.Summaries(ctx, ids)
}

// remember puts everything not yet known about a tile on the backlog.
func (c *Collector) remember(ctx context.Context, t store.Tile) error {
	v := &view{box: tileBBox(t)}
	for _, q := range Queries {
		if err := c.addView(ctx, v, store.Task{Tile: t, Query: q}, time.Now().Add(-fresh)); err != nil {
			return err
		}
	}
	if err := c.st.AddBacklog(ctx, v.tasks); err != nil {
		return err
	}
	wake(c.wakeR)
	return nil
}

// ---------------------------------------------------------------- the area on screen

// SetView makes box the area user is looking at; it replaces their previous one.
func (c *Collector) SetView(ctx context.Context, user string, box store.BBox) (View, error) {
	z := maxZoom
	for countIn(box, z) > viewTiles && z > minZoom {
		z--
	}
	v := &view{user: user, box: box}
	status := View{Status: "too-large"}
	if countIn(box, z) <= maxViewTile {
		tiles := tilesIn(box, z)
		since := time.Now().Add(-fresh)
		const group = 4 // searches per run: small, so places appear quickly
		for i := 0; i < len(Queries); i += group {
			for _, t := range tiles {
				for _, q := range Queries[i:min(i+group, len(Queries))] {
					if err := c.addView(ctx, v, store.Task{Tile: t, Query: q}, since); err != nil {
						return View{}, err
					}
				}
			}
		}
		v.total = len(v.tasks)
		// Kept for later too, in case the user moves on before it is finished.
		if err := c.st.AddBacklog(ctx, v.tasks); err != nil {
			return View{}, err
		}
		status = v.status()
	}
	c.mu.Lock()
	c.dropView(user)
	if len(v.tasks) > 0 {
		c.views = append(c.views, v)
	}
	c.mu.Unlock()
	wake(c.wakeV)
	wake(c.wakeR)
	return status, nil
}

// addView queues t unless it is known already; a known full one queues its quarters.
func (c *Collector) addView(ctx context.Context, v *view, t store.Task, since time.Time) error {
	if !overlaps(tileBBox(t.Tile), v.box) {
		return nil
	}
	cov, err := c.st.Covered(ctx, t, minZoom, since)
	if err != nil {
		return err
	}
	if !cov.Known {
		v.tasks = append(v.tasks, t)
		return nil
	}
	if cov.Split && t.Z < maxZoom {
		for _, k := range children(t.Tile) {
			if err := c.addView(ctx, v, store.Task{Tile: k, Query: t.Query}, since); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v *view) status() View {
	if len(v.tasks) == 0 {
		return View{"done", v.done, v.total}
	}
	return View{"collecting", v.done, v.total}
}

func (c *Collector) dropView(user string) { // needs c.mu
	for i, v := range c.views {
		if v.user == user {
			c.views = append(c.views[:i:i], c.views[i+1:]...)
			return
		}
	}
}

func (c *Collector) viewStep(ctx context.Context) (time.Duration, error) {
	c.mu.Lock()
	if len(c.views) == 0 {
		c.mu.Unlock()
		return -1, nil
	}
	v := c.views[len(c.views)-1]
	n := 1
	for n < len(v.tasks) && n < 4 && v.tasks[n].Tile == v.tasks[0].Tile {
		n++
	}
	batch := append([]store.Task(nil), v.tasks[:n]...)
	c.mu.Unlock()

	split, err := c.search(ctx, batch, true)
	if err != nil {
		return 0, err
	}
	c.mu.Lock()
	v.tasks = v.tasks[n:]
	v.done += n
	for i, t := range batch {
		if split[i] {
			for _, k := range children(t.Tile) {
				if overlaps(tileBBox(k), v.box) {
					v.tasks = append(v.tasks, store.Task{Tile: k, Query: t.Query})
					v.total++
				}
			}
		}
	}
	status := v.status()
	current := slices.Contains(c.views, v) // the user may have moved on meanwhile
	if current && len(v.tasks) == 0 {
		c.dropView(v.user)
	}
	idle := len(c.views) == 0
	c.mu.Unlock()
	if current {
		c.publish(Event{"view", status}, v.user)
	}
	if idle {
		wake(c.wakeR)
	}
	return time.Second, nil
}

// ---------------------------------------------------------------- regions

func sideKm(b store.BBox) float64 {
	lat, lon := center(b)
	// Along the parallel: the shortest way between the sides would go around the back of a wide box.
	width := (b.MaxLon - b.MinLon) * math.Pi / 180 * 6371 * math.Cos(lat*math.Pi/180)
	return max(store.DistanceKm(b.MinLat, lon, b.MaxLat, lon), width)
}

// AddRegion queues a user's rectangle.
func (c *Collector) AddRegion(ctx context.Context, user, name string, b store.BBox, details bool) (store.Region, error) {
	if sideKm(b) > MaxSideKm+0.5 || countIn(b, minZoom) > maxRegionTiles {
		return store.Region{}, ErrTooLarge
	}
	n, err := c.st.UnfinishedRegions(ctx, user)
	if err != nil {
		return store.Region{}, err
	}
	if n >= 10 {
		return store.Region{}, ErrTooMany
	}
	id, err := QueueRegion(ctx, c.st, store.Region{User: user, Name: name, BBox: [4]float64{b.MinLon, b.MinLat, b.MaxLon, b.MaxLat}, Details: details})
	if err != nil {
		return store.Region{}, err
	}
	wake(c.wakeR)
	return c.st.Region(ctx, user, id)
}

// QueueRegion stores r with the first searches for its tiles; regionStep adds the rest.
func QueueRegion(ctx context.Context, st *store.Store, r store.Region) (int64, error) {
	var tiles []store.Tile
	for _, t := range tilesIn(r.Box(), minZoom) {
		if touches(tileBBox(t), r.Box(), r.Outline) {
			tiles = append(tiles, t)
		}
	}
	return queueTiles(ctx, st, r, tiles)
}

func queueTiles(ctx context.Context, st *store.Store, r store.Region, tiles []store.Tile) (int64, error) {
	var tasks []store.Task
	for _, t := range tiles {
		for _, q := range Scouts {
			tasks = append(tasks, store.Task{Tile: t, Query: q})
		}
	}
	return st.AddRegion(ctx, r, tasks)
}

// worth is how many of the closer searches a tile with n known places gets.
func worth(n int) int {
	switch {
	case n == 0:
		return 0
	case n < 20:
		return 24
	case n < 60:
		return 72
	}
	return len(closer)
}

// grow adds the searches a tile is worth by what is known of it now. They are added in groups, so that the most
// wanted ones come first in the whole region.
func (c *Collector) grow(ctx context.Context, r *store.Region, t store.Tile) error {
	n, err := c.st.CountIn(ctx, tileBBox(t))
	if err != nil {
		return err
	}
	return c.st.GrowRegion(ctx, r.ID, t, closer[:worth(n)], perRun)
}

func (c *Collector) regionStep(ctx context.Context) (time.Duration, error) {
	c.mu.Lock()
	watching := len(c.views) > 0
	c.mu.Unlock()
	if watching {
		return -1, nil // woken when the last view is done or gone
	}
	c.turn = !c.turn
	r, err := c.st.NextRegion(ctx, c.turn)
	if err != nil || r == nil {
		return -1, err
	}
	batch, err := c.st.PendingTasks(ctx, r.ID, perRun)
	if err != nil {
		return 0, err
	}
	if len(batch) == 0 {
		return c.detailStep(ctx, r)
	}
	if r.Status != "collecting" {
		if err := c.st.SetRegionStatus(ctx, r.ID, "collecting"); err != nil {
			return 0, err
		}
	}
	var open []store.Task
	finish := func(t store.Task, split bool) error {
		var more []store.Tile
		if split && t.Z < maxZoom {
			for _, k := range children(t.Tile) {
				if touches(tileBBox(k), r.Box(), r.Outline) {
					more = append(more, k)
				}
			}
		}
		return c.st.FinishTask(ctx, r.ID, t, more)
	}
	split := make([]bool, len(batch))
	var at []int // of the open ones in batch
	for i, t := range batch {
		cov, err := c.st.Covered(ctx, t, minZoom, time.Now().Add(-fresh))
		if err != nil {
			return 0, err
		}
		if split[i] = cov.Split; !cov.Known {
			open, at = append(open, t), append(at, i)
		}
	}
	if len(open) > 0 {
		full, err := c.search(ctx, open, false)
		if err != nil {
			return 0, err
		}
		for i, f := range full {
			split[at[i]] = f
		}
	}
	// After every round, as each may show that the tile is worth more. Before the searches are
	// ticked off, so that a stop in between only repeats this.
	if batch[0].Z == minZoom && r.User != "" { // the backlog knows what it wants
		if err := c.grow(ctx, r, batch[0].Tile); err != nil {
			return 0, err
		}
	}
	for i, t := range batch {
		if err := finish(t, split[i]); err != nil {
			return 0, err
		}
	}
	if len(open) == 0 {
		return 0, nil
	}
	c.regionChanged(ctx, r)
	return c.pause(r.Background), nil
}

var dataID = regexp.MustCompile(`^0x[0-9a-f]+:0x[0-9a-f]+$`)

// listingLink addresses one listing by its own id. Links that carry
// only a name and place id are searched by name, which finds other branches of a chain.
func listingLink(l store.Listing) string {
	if !dataID.MatchString(l.DataID) {
		return ""
	}
	return "https://www.google.com/maps/place/" + url.QueryEscape(l.Name) + "/data=!4m2!3m1!1s" + l.DataID
}

// detailStep opens a few places for their reviews, or closes the region.
func (c *Collector) detailStep(ctx context.Context, r *store.Region) (time.Duration, error) {
	var todo []store.Listing
	if r.Details {
		var err error
		if todo, err = c.st.NeedDetails(ctx, r.Box(), time.Now().Add(-freshDetail), 10); err != nil {
			return 0, err
		}
	}
	if len(todo) == 0 {
		err := c.st.SetRegionStatus(ctx, r.ID, "done")
		c.regionChanged(ctx, r)
		return 0, err
	}
	if r.Status != "details" {
		if err := c.st.SetRegionStatus(ctx, r.ID, "details"); err != nil {
			return 0, err
		}
	}
	job := scrape.Job{Detailed: true}
	missed := map[int64]bool{}
	for _, l := range todo {
		missed[l.ID] = true
		if link := listingLink(l); link != "" {
			job.Inputs = append(job.Inputs, link)
		}
	}
	var opened []int64
	if len(job.Inputs) > 0 {
		out, err := c.run.Run(ctx, job)
		if err != nil {
			return 0, c.failed(err)
		}
		found, err := c.store(ctx, out, "details")
		if err != nil {
			return 0, c.failed(err)
		}
		if len(found) == 0 {
			return 0, c.failed(errors.New("empty answer"))
		}
		for _, f := range found {
			if missed[f.ID] {
				delete(missed, f.ID)
				opened = append(opened, f.ID)
			}
		}
	}
	if err := c.st.MarkDetailed(ctx, opened, time.Now()); err != nil {
		return 0, c.failed(err)
	}
	// The rest didn't open. Set them aside for a week, or they would block the others.
	if len(missed) > 0 {
		log.Printf("collect: %d of %d places did not open", len(missed), len(todo))
	}
	if err := c.st.MarkDetailed(ctx, slices.Collect(maps.Keys(missed)), time.Now().Add(7*24*time.Hour-freshDetail)); err != nil {
		return 0, c.failed(err)
	}
	if len(job.Inputs) > 0 {
		c.mu.Lock()
		c.failures = 0
		c.mu.Unlock()
	}
	c.regionChanged(ctx, r)
	return c.pause(r.Background), nil
}

func (c *Collector) regionChanged(ctx context.Context, r *store.Region) {
	c.mu.Lock()
	watched := false
	for s := range c.subs {
		watched = watched || s.user == r.User
	}
	c.mu.Unlock()
	if watched {
		if now, err := c.st.Region(ctx, r.User, r.ID); err == nil {
			c.publish(Event{"region", now}, r.User)
		}
	}
}

func (c *Collector) Available(ctx context.Context) bool { return c.run.Available(ctx) }

// ---------------------------------------------------------------- push

// Subscribe delivers events for user until cancel is called. When a user's last
// web page closes, their view is no longer collected.
func (c *Collector) Subscribe(user string, web bool) (<-chan Event, func()) {
	s := &sub{user, web, make(chan Event, 32)}
	c.mu.Lock()
	c.subs[s] = true
	c.mu.Unlock()
	return s.ch, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.subs, s)
		for o := range c.subs {
			if o.web && o.user == user {
				return
			}
		}
		if web {
			c.dropView(user)
			wake(c.wakeR)
		}
	}
}

// Publish sends other news over the same streams, to one user or (with "") to all.
func (c *Collector) Publish(e Event, user string) { c.publish(e, user) }

// publish sends to one user's pages, or to everyone's when user is "". A page
// that can't keep up misses events; the next one brings it up to date.
func (c *Collector) publish(e Event, user string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for s := range c.subs {
		if user == "" || s.user == user {
			select {
			case s.ch <- e:
			default:
			}
		}
	}
}
