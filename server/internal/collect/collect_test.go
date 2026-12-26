package collect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"openplaces/internal/scrape"
	"openplaces/internal/store"
)

// fake answers searches with made-up places around the asked point.
type fake struct {
	mu    sync.Mutex
	jobs  []scrape.Job
	count func(j scrape.Job, input string) int
	err   error
}

func (f *fake) Available(context.Context) bool { return true }
func (f *fake) Run(_ context.Context, j scrape.Job) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.jobs = append(f.jobs, j)
	if f.err != nil {
		return nil, f.err
	}
	var rows []map[string]any
	if j.Detailed {
		j.Lat, j.Lon = 10, 10 // answers with places nobody asked for
	}
	for i, in := range j.Inputs {
		for n := range f.count(j, in) {
			rows = append(rows, map[string]any{"input_id": fmt.Sprint(i), "title": "Made-up " + in,
				"place_id": fmt.Sprintf("%s-%.4f-%.4f-%d", in, j.Lat, j.Lon, n), "latitude": j.Lat, "longitude": j.Lon,
				"data_id": fmt.Sprintf("0x1:0x%x", n)})
		}
	}
	b, err := json.Marshal(rows)
	return b, err
}
func (f *fake) n() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.jobs) }

func setup(t *testing.T, count func(scrape.Job, string) int) (*Collector, *fake, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fake{count: count}
	c := New(st, f)
	c.pause = func(bool) time.Duration { return 0 }
	return c, f, st
}

func few(scrape.Job, string) int { return 2 }

var small = store.BBox{MinLon: -0.1280, MinLat: 51.5030, MaxLon: -0.1240, MaxLat: 51.5050}

func TestTiles(t *testing.T) {
	tile := tileAt(51.5, -0.12, 13)
	b := tileBBox(tile)
	if !(b.MinLat <= 51.5 && 51.5 < b.MaxLat && b.MinLon <= -0.12 && -0.12 < b.MaxLon) {
		t.Fatalf("tile %v = %v does not hold its point", tile, b)
	}
	kids := children(tile)
	if k := tileBBox(kids[0]); math.Abs(k.MaxLat-b.MaxLat) > 1e-9 || math.Abs(k.MinLon-b.MinLon) > 1e-9 {
		t.Fatalf("first child %v not in the corner of %v", k, b)
	}
}

func TestOutlineLimitsTiles(t *testing.T) {
	rings, err := ParseOutline([]byte(`{"type":"Feature","geometry":{"type":"Polygon","coordinates":[[[0,51],[0.3,51],[0,51.2],[0,51]]]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !inOutline(51.05, 0.05, rings) || inOutline(51.19, 0.29, rings) {
		t.Fatal("inOutline is wrong")
	}
	area := store.BBox{MinLon: 0, MinLat: 51, MaxLon: 0.3, MaxLat: 51.2}
	if touches(store.BBox{MinLon: 0.25, MinLat: 51.15, MaxLon: 0.29, MaxLat: 51.19}, area, rings) {
		t.Fatal("tile outside the triangle was kept")
	}
	if _, err := ParseOutline([]byte(`{"type":"Point","coordinates":[1,2]}`)); err == nil {
		t.Fatal("a point is not an outline")
	}
}

func TestLiveSearchIsStoredAndCached(t *testing.T) {
	c, f, _ := setup(t, few)
	for range 2 {
		got, err := c.Live(context.Background(), "ramen\nhttps://x.example.org #!#7", 51.5, -0.12)
		if err != nil || len(got) != 2 {
			t.Fatalf("live: %v %v", got, err)
		}
	}
	if f.n() != 1 {
		t.Fatalf("second search was not answered from the store (%d runs)", f.n())
	}
	if q := f.jobs[0].Inputs[0]; q != scrape.CleanQuery(q) || q != "ramen https: x.example.org 7" {
		t.Fatalf("unsafe scraper input %q", q)
	}
}

func TestLiveSearchFinishesWithoutItsUser(t *testing.T) {
	ctx, leave := context.WithCancel(context.Background())
	started, answer := make(chan struct{}, 9), make(chan struct{})
	c, f, _ := setup(t, func(scrape.Job, string) int {
		started <- struct{}{}
		<-answer
		return 1
	})
	first := make(chan error, 1)
	go func() { _, err := c.Live(ctx, "example dining", 51.5, -0.12); first <- err }()
	<-started
	leave()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("still waiting after leaving: %v", err)
	}
	close(answer)
	got, err := c.Live(context.Background(), "example dining", 51.5, -0.12)
	if err != nil || len(got) != 1 || f.n() != 1 {
		t.Fatalf("asked again: %v %v, %d runs", got, err, f.n())
	}
}

func TestViewIsCollectedOnceAndSplitsWhenFull(t *testing.T) {
	ctx := context.Background()
	c, f, _ := setup(t, func(j scrape.Job, in string) int {
		if in == Queries[0] && j.Zoom == 15 {
			return 60 // full
		}
		return 2
	})
	wide := store.BBox{MinLon: -0.15, MinLat: 51.495, MaxLon: -0.11, MaxLat: 51.515} // z14 tiles
	v, err := c.SetView(ctx, "alice", wide)
	if err != nil || v.Status != "collecting" || v.Total == 0 {
		t.Fatalf("view: %+v %v", v, err)
	}
	events, cancel := c.Subscribe("alice", true)
	defer cancel()
	for {
		wait, err := c.viewStep(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if wait < 0 {
			break
		}
		for len(events) > 0 {
			<-events
		}
	}
	closer := 0
	for _, j := range f.jobs {
		if j.Zoom == 16 {
			closer++
		}
	}
	if closer == 0 {
		t.Fatal("a full answer did not lead to closer searches")
	}
	n := f.n()
	if v, _ = c.SetView(ctx, "alice", wide); v.Status != "done" {
		t.Fatalf("known view is collected again: %+v", v)
	}
	if v, _ = c.SetView(ctx, "alice", store.BBox{MinLon: -1, MinLat: 51, MaxLon: 1, MaxLat: 52}); v.Status != "too-large" {
		t.Fatalf("huge view: %+v", v)
	}
	if f.n() != n {
		t.Fatal("searched again")
	}
}

func TestLeavingThePageStopsItsView(t *testing.T) {
	c, _, _ := setup(t, few)
	_, cancel := c.Subscribe("alice", true)
	c.SetView(context.Background(), "alice", small)
	if len(c.views) != 1 {
		t.Fatal("no view queued")
	}
	cancel()
	if len(c.views) != 0 {
		t.Fatal("view is still collected after the page closed")
	}
}

func TestRegionRunsToTheEndWithDetails(t *testing.T) {
	ctx := context.Background()
	c, f, st := setup(t, few)
	r, err := c.AddRegion(ctx, "alice", "Old Town", small, true)
	if err != nil || r.Status != "queued" || r.SearchesTotal != len(Scouts) {
		t.Fatalf("added %+v %v", r, err)
	}
	for i := 0; ; i++ {
		if wait, err := c.regionStep(ctx); err != nil || i > 500 {
			t.Fatal(i, err)
		} else if wait < 0 {
			break
		}
	}
	r, err = st.Region(ctx, "alice", r.ID)
	if err != nil || r.Status != "done" || r.SearchesDone != r.SearchesTotal || r.FinishedAt == nil {
		t.Fatalf("finished %+v %v", r, err)
	}
	if _, err := st.Region(ctx, "mallory", r.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("someone else can see the region")
	}
	// A second region over the same ground needs no new searches.
	n := f.n()
	if _, err := c.AddRegion(ctx, "bob", "Again", small, false); err != nil {
		t.Fatal(err)
	}
	for {
		if wait, err := c.regionStep(ctx); err != nil {
			t.Fatal(err)
		} else if wait < 0 {
			break
		}
	}
	if f.n() != n {
		t.Fatalf("%d repeated searches", f.n()-n)
	}
	if _, err := c.AddRegion(ctx, "bob", "Huge", store.BBox{MinLon: 0, MinLat: 51, MaxLon: 3, MaxLat: 51.1}, false); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("210 km region: %v", err)
	}
}

func TestOnlyPlacesThatOpenedCountAsDetailed(t *testing.T) {
	ctx := context.Background()
	c, f, st := setup(t, few)
	area := tileBBox(tileAt(51.5, -0.12, minZoom))
	c.AddRegion(ctx, "alice", "Old Town", area, true)
	for i := 0; f.n() == 0 || !f.jobs[f.n()-1].Detailed; i++ {
		if i > 200 {
			t.Fatal("details never started")
		}
		if _, err := c.regionStep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if link := f.jobs[f.n()-1].Inputs[0]; !strings.Contains(link, "/maps/place/Made-up+") || !strings.Contains(link, "!1s0x1:0x") {
		t.Fatalf("link %q does not name the listing", link)
	}
	// The fake answers details with other places, so every one asked for must come up again after a week.
	now, _ := st.NeedDetails(ctx, area, time.Now().Add(-freshDetail), 1000)
	later, _ := st.NeedDetails(ctx, area, time.Now().Add(8*24*time.Hour-freshDetail), 1000)
	if len(later)-len(now) != 10 {
		t.Fatalf("%d places set aside, want 10", len(later)-len(now))
	}
}

func TestFailuresBackOffAndKeepTheTask(t *testing.T) {
	ctx := context.Background()
	c, f, st := setup(t, few)
	f.err = errors.New("blocked")
	r, _ := c.AddRegion(ctx, "alice", "Old Town", small, false)
	for range 2 {
		if _, err := c.regionStep(ctx); err == nil {
			t.Fatal("failure not reported")
		}
	}
	if wait := time.Until(c.blocked); wait < 90*time.Second {
		t.Fatalf("second failure waits only %s", wait)
	}
	if r, _ = st.Region(ctx, "alice", r.ID); r.SearchesDone != 0 {
		t.Fatal("failed searches were ticked off")
	}
}

func TestAreasLeftEarlyAndSearchedAreFinishedLater(t *testing.T) {
	ctx := context.Background()
	c, f, _ := setup(t, few)
	_, leave := c.Subscribe("alice", true)
	c.SetView(ctx, "alice", small)
	if _, err := c.viewStep(ctx); err != nil {
		t.Fatal(err)
	}
	leave()
	if _, err := c.Live(ctx, "ramen", 51.6, 0.1); err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		if wait, err := c.regionStep(ctx); err != nil || i > 500 {
			t.Fatal(i, err)
		} else if wait < 0 {
			break
		}
	}
	n := f.n()
	for _, b := range []store.BBox{small, {MinLon: 0.0999, MinLat: 51.5999, MaxLon: 0.1001, MaxLat: 51.6001}} {
		if v, err := c.SetView(ctx, "bob", b); err != nil || v.Status != "done" {
			t.Fatalf("%v is not finished: %+v %v", b, v, err)
		}
	}
	if got, err := c.Remembered(ctx, "Ramen", 51.6, 0.1); err != nil || len(got) != 2 {
		t.Fatalf("remembered %v %v", got, err)
	}
	if f.n() != n {
		t.Fatal("searched again")
	}
}

func TestBacklogAndCityTakeTurns(t *testing.T) {
	ctx := context.Background()
	c, f, st := setup(t, few)
	far := store.BBox{MinLon: 1.001, MinLat: 52.001, MaxLon: 1.002, MaxLat: 52.002}
	if _, err := QueueRegion(ctx, st, store.Region{User: "alice", Name: "City", BBox: [4]float64{far.MinLon, far.MinLat, far.MaxLon, far.MaxLat}, Background: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.remember(ctx, tileAt(51.5, -0.12, minZoom)); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if _, err := c.regionStep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	city := 0
	for _, j := range f.jobs {
		if j.Lat > 51.9 {
			city++
		}
	}
	if city != 2 || f.n() != 4 {
		t.Errorf("%d of %d runs for the city", city, f.n())
	}
}

func TestNameOfASinglePlaceIsFoundInABrowser(t *testing.T) {
	c, f, _ := setup(t, func(j scrape.Job, _ string) int {
		if j.Browse {
			return 1
		}
		return 0 // the quick way misses a search that leads straight to one listing
	})
	got, err := c.Live(context.Background(), "Example Design", 51.5, -0.12)
	if err != nil || len(got) != 1 || f.n() != 2 {
		t.Fatalf("%v %v after %d runs", got, err, f.n())
	}
	if got, _ = c.Live(context.Background(), "example design", 51.5, -0.12); len(got) != 1 || f.n() != 2 {
		t.Error("asked again")
	}
}

func TestTownsOfAProvince(t *testing.T) {
	c, f, st := setup(t, few)
	ctx := context.Background()
	towns, err := ReadTowns(strings.NewReader(
		"1\tSmallville\tSmallville\t\t51.0\t-1.0\tP\tPPL\tEX\t\t08\t\t\t\t0\t\t\t\t\n" +
			"2\tSpringfield\tSpringfield\t\t51.5\t-0.12\tP\tPPLA\tEX\t\t08\t\t\t\t50000\t\t\t\t\n" +
			"3\tGhost Town\tGhost Town\t\t52.0\t-0.12\tP\tPPLQ\tEX\t\t08\t\t\t\t0\t\t\t\t\n" +
			"4\tBig Lake\tBig Lake\t\t52.0\t-0.12\tH\tLK\tEX\t\t08\t\t\t\t0\t\t\t\t\n"))
	if err != nil || len(towns) != 2 {
		t.Fatalf("%v %+v", err, towns)
	}
	tiles := townTiles(towns)
	home, small := tileAt(51.5, -0.12, minZoom), tileAt(51.0, -1.0, minZoom)
	if !overlaps(tileBBox(tiles[0]), store.BBox{MinLon: -0.3, MinLat: 51.4, MaxLon: 0.1, MaxLat: 51.6}) {
		t.Error("the largest town doesn't come first")
	}
	count := map[store.Tile]int{}
	for _, x := range tiles {
		count[x]++
	}
	if count[home] != 1 || count[small] != 1 || len(tiles) < 15 || len(tiles) > 60 {
		t.Errorf("%d tiles, home %d, small %d", len(tiles), count[home], count[small])
	}
	n, err := QueueTowns(ctx, st, "alice", "Exampleshire", towns)
	if err != nil || n != len(tiles) {
		t.Fatal(n, err)
	}
	if open, _ := st.UnfinishedRegions(ctx, "alice"); open != 0 {
		t.Error("a background region counts towards the ten of a user")
	}
	if _, err := c.regionStep(ctx); err != nil {
		t.Fatal(err)
	}
	if j := f.jobs[0]; len(j.Inputs) != len(Scouts) || j.Zoom != minZoom+1 {
		t.Errorf("first job %+v", j)
	}
}

func TestScoutsDecideHowMuchATileIsWorth(t *testing.T) {
	for _, busy := range []bool{false, true} {
		c, f, st := setup(t, func(j scrape.Job, in string) int {
			if !busy {
				return 0
			}
			return 9
		})
		if !busy { // the source answers with something from elsewhere
			f.count = func(scrape.Job, string) int { return 1 }
		}
		ctx := context.Background()
		r, err := c.AddRegion(ctx, "alice", "Village", small, false)
		if err != nil || r.SearchesTotal != len(Scouts) {
			t.Fatal(err, r.SearchesTotal)
		}
		if !busy {
			f.count = func(j scrape.Job, in string) int {
				if in == Scouts[0] {
					return 3
				}
				return 0
			}
		}
		for range 100 {
			if r, _ = st.Region(ctx, "alice", r.ID); r.Status == "done" {
				break
			}
			if _, err := c.regionStep(ctx); err != nil {
				t.Fatal(err)
			}
		}
		want := len(Scouts) + worth(3)
		if busy {
			want = len(Scouts) + len(Queries) // more after every round
		}
		if r.Status != "done" || r.SearchesDone != want {
			t.Errorf("busy %v: %s after %d searches, want %d", busy, r.Status, r.SearchesDone, want)
		}
	}
}

func TestHugeAreasCostNothing(t *testing.T) {
	ctx := context.Background()
	c, _, _ := setup(t, few)
	for _, b := range []store.BBox{{MinLon: -180, MinLat: -90, MaxLon: 180, MaxLat: 90}, {MinLon: -15, MinLat: 40, MaxLon: 15, MaxLat: 60}} {
		if v, err := c.SetView(ctx, "alice", b); err != nil || v.Status != "too-large" {
			t.Errorf("%+v: %+v %v", b, v, err)
		}
	}
	for _, b := range []store.BBox{
		{MinLon: -180, MinLat: 43, MaxLon: 180, MaxLat: 43.001}, // around the world
		{MinLon: 0, MinLat: 84.4, MaxLon: 4.5, MaxLat: 84.8},    // tiny tiles
	} {
		if _, err := c.AddRegion(ctx, "alice", "x", b, false); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%+v: %v", b, err)
		}
	}
	for z := minZoom; z <= maxZoom; z++ {
		if n := countIn(small, z); n != len(tilesIn(small, z)) {
			t.Errorf("zoom %d: %d", z, n)
		}
	}
}

func TestWhatCannotBeStoredBacksOff(t *testing.T) {
	ctx := context.Background()
	c, _, st := setup(t, few)
	tasks := []store.Task{{Tile: store.Tile{X: 1, Y: 1, Z: 14}, Query: "cafe"}}
	st.Close() // as good as a full disk
	for range 2 {
		if _, err := c.search(ctx, tasks, false); err == nil {
			t.Fatal("failure not reported")
		}
	}
	if wait := time.Until(c.blocked); c.failures != 2 || wait < 90*time.Second {
		t.Fatalf("%d failures, waits %s", c.failures, wait)
	}
}
