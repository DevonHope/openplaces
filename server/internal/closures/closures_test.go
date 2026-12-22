package closures

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"openplaces/internal/fetch"
	"openplaces/internal/routing"
)

func london(t *testing.T) *time.Location {
	z, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	return z
}

const sample = `{"Closure":[
 {"id":"a","road":"Example St","fromRoad":"First Ave","toRoad":"Second Ave","type":"ROAD_CLOSED","directionsAffected":"BOTH_DIRECTIONS","expired":0,
  "description":"  Water\n main ","startTime":"1797000000000","endTime":1799000000000,"lastUpdated":null,"workPeriod":"Weekdays",
  "scheduleMonday":"07:00-17:00","scheduleTuesday":"07:00-17:00","scheduleWednesday":"07:00-17:00","scheduleThursday":"07:00-17:00","scheduleFriday":"22:00-05:00","scheduleEveryday":null,
  "geoPolyline":"[-0.127600,51.507200],[-0.127600,51.508200]","latitude":"51.5072","longitude":"-0.1276"},
 {"id":"b","road":"Other St","type":"CONSTRUCTION","startTime":"1797000000000","workPeriod":"Continuous","scheduleEveryday":"00:00-23:59","geoPolyline":null,"latitude":"51.5","longitude":"-0.12"},
 {"id":"c","road":"Unknown hours","type":"ROAD_CLOSED","startTime":"1797000000000","workPeriod":"Activity Schedule","geoPolyline":"[0.1,51]"},
 {"id":"d","road":"Over","type":"ROAD_CLOSED","expired":1,"startTime":"1797000000000","geoPolyline":"[0.1,51]"}]}`

func TestRestrictions(t *testing.T) {
	z := london(t)
	es, err := parseRestrictions([]byte(sample), z)
	if err != nil || len(es) != 3 {
		t.Fatal(len(es), err)
	}
	a := es[0]
	if !a.closed || a.directions != both || len(a.line) != 2 || !a.updated.IsZero() || a.end.IsZero() {
		t.Errorf("%+v", a)
	}
	if s := a.schedule.String(); s != "Mon-Thu 07:00-17:00; Fri 22:00-05:00" {
		t.Error(s)
	}
	for at, want := range map[string]bool{
		"2026-12-21 06:59": false, "2026-12-21 07:00": true, "2026-12-21 16:59": true, "2026-12-21 17:00": false, // Monday
		"2026-12-25 12:00": false, "2026-12-25 22:00": true, "2026-12-26 04:59": true, "2026-12-26 05:00": false, "2026-12-26 23:00": false, // Friday into Saturday
	} {
		m, _ := time.ParseInLocation("2006-01-02 15:04", at, z)
		if got := a.schedule.now(m.UTC()); got != want {
			t.Errorf("%s: %v", at, got)
		}
	}
	if es[1].schedule.String() != "all day" || es[1].closed || len(es[1].line) != 1 {
		t.Errorf("%+v", es[1])
	}
	if !es[2].schedule.unknown || es[2].schedule.now(time.Now()) {
		t.Error("unknown hours must not count as closed")
	}
	if _, err := parseRestrictions([]byte(`{"error":"x"}`), z); err == nil {
		t.Error("an answer without the list was accepted")
	}
}

func TestWZDx(t *testing.T) {
	es, err := parseWZDx([]byte(`{"features":[
	 {"id":"1","properties":{"core_details":{"event_type":"work-zone","road_names":["I-35"],"direction":"northbound"},"start_date":"2026-12-01T00:00:00Z","end_date":"2026-12-30T00:00:00Z","vehicle_impact":"all-lanes-closed"},"geometry":{"type":"LineString","coordinates":[[-93,41],[-93,41.1]]}},
	 {"id":"2","properties":{"core_details":{"event_type":"work-zone","road_names":["I-35"]},"start_date":"2026-12-01T00:00:00Z","vehicle_impact":"some-lanes-closed"},"geometry":{"type":"MultiPoint","coordinates":[[-93,41],[-93,41.1]]}},
	 {"id":"3","properties":{"core_details":{"event_type":"detour","road_names":["X"]},"start_date":"2026-12-01T00:00:00Z"},"geometry":{"type":"LineString","coordinates":[[-93,41],[-93,41.1]]}}]}`), time.UTC)
	if err != nil || len(es) != 2 || !es[0].closed || es[0].directions != along || len(es[1].line) != 1 || es[1].closed {
		t.Fatalf("%+v %v", es, err)
	}
}

func TestSameRoad(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{{"Main Street", "Main St", true}, {"Main Street West", "Main St W", true}, {"Main Street West", "Main St", true}, {"Main Street West", "Main St E", false},
		{"Main Avenue", "Main St", false}, {"Rue Élysée", "rue Elysee", true}, {"I 35", "I-35", true}, {"I 35", "I-36", false}, {"", "", false},
		{"King's Road", "Kings Rd", true}, {"St. Clair Avenue East", "St Clair Ave E", true}, {"Dr. Smith Way", "Dr Smith Way", true}, {"North Road", "South Rd", false}} {
		if got := sameRoad(c.a, c.b); got != c.same {
			t.Errorf("%q and %q: %v", c.a, c.b, got)
		}
	}
}

type fakeMatch func([]routing.Point) []routing.Edge

func (f fakeMatch) Match(_ context.Context, l []routing.Point) ([]routing.Edge, error) {
	return f(l), nil
}

func TestEdgesOf(t *testing.T) {
	line := []routing.Point{{-0.1276, 51.5072}, {-0.1276, 51.5082}} // 111 m north
	twoWay := fakeMatch(func(l []routing.Point) []routing.Edge {
		id := uint64(1)
		if l[0][1] > l[1][1] {
			id = 2
		}
		return []routing.Edge{{ID: id, Names: []string{"Example Street"}, Covered: 100, Length: 200},
			{ID: id + 10, Names: []string{"Example Street"}, Covered: 5, Length: 150}, // only touched
			{ID: id + 20, Names: []string{"Cross Road"}, Covered: 50, Length: 60}}
	})
	oneWay := fakeMatch(func(l []routing.Point) []routing.Edge {
		if l[0][1] > l[1][1] {
			return nil
		}
		return []routing.Edge{{ID: 1, Names: []string{"Example Street"}, Covered: 100, Length: 200}}
	})
	ramp := fakeMatch(func([]routing.Point) []routing.Edge {
		return []routing.Edge{{ID: 5, Ramp: true, Covered: 100, Length: 100}}
	})
	for name, c := range map[string]struct {
		m          matcher
		road, dirs string
		closed     bool
		want       int
	}{
		"both sides": {twoWay, "Example St", both, true, 2}, "along the line": {twoWay, "Example St", along, true, 1},
		"one side, not said which": {twoWay, "Example St", oneSide, true, 0}, "one-way street": {oneWay, "Example St", oneSide, true, 1},
		"another road": {twoWay, "Different Rd", both, true, 0}, "only works": {twoWay, "Example St", both, false, 0},
		"ramp": {ramp, "Example St N Ramp", along, true, 1}, "ramp next to a street": {ramp, "Example St", along, true, 0},
	} {
		es, err := edgesOf(context.Background(), c.m, event{road: c.road, directions: c.dirs, closed: c.closed, line: line})
		if err != nil || len(es) != c.want {
			t.Errorf("%s: %d edges, %v", name, len(es), err)
		}
	}
}

func TestParseFeeds(t *testing.T) {
	fs, err := ParseFeeds("wzdx | https://example.org/a?b=c | Example roads | Europe/London; restrictions-v3|https://example.org|Town|UTC;")
	if err != nil || len(fs) != 2 || fs[0].Credit != "Example roads" || fs[0].Zone.String() != "Europe/London" {
		t.Fatal(fs, err)
	}
	if fs, err := ParseFeeds(""); err != nil || fs != nil {
		t.Error(fs, err)
	}
	for _, bad := range []string{"wzdx|https://example.org|x", "wzdx|http://example.org|x|UTC", "other|https://example.org|x|UTC", "wzdx|https://example.org||UTC", "wzdx|https://example.org|x|Nowhere", "wzdx|https://example.org|x|"} {
		if _, err := ParseFeeds(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// local may ask srv, which is on this machine.
func local(srv *httptest.Server) *fetch.Fetcher {
	f := fetch.NewFor(func(netip.Addr) bool { return true })
	f.Client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	return f
}

func TestService(t *testing.T) {
	asked, broken := 0, false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if broken {
			w.WriteHeader(500)
			return
		}
		if r.Header.Get("If-None-Match") == `"1"` {
			w.WriteHeader(304)
			return
		}
		w.Header().Set("ETag", `"1"`)
		w.Write([]byte(sample))
	}))
	defer srv.Close()
	s := New(routing.New(t.TempDir(), "x"), []Feed{{"restrictions-v3", srv.URL, "Town", london(t)}})
	s.fetch = local(srv)
	now, _ := time.Parse(time.RFC3339, "2026-12-21T12:00:00Z") // a Monday
	s.now = func() time.Time { return now }
	events, cancel := s.Subscribe()
	defer cancel()
	ctx := context.Background()
	all := [4]float64{-1, 50, 1, 52}

	s.Need(ctx)
	list, _, updated := s.InBox(all, 100)
	if len(list) != 3 || !updated.Equal(now) || list[0].Road != "Example St" || !list[0].InForce || list[0].Routing != "no" || list[0].Description != "Water main" {
		t.Fatalf("%+v %v", list, updated)
	}
	if e := <-events; e.BBox[0] > -0.12 || e.BBox[2] < 0.1 {
		t.Errorf("event: %+v", e)
	}
	s.Need(ctx)
	if asked != 1 {
		t.Errorf("asked %d times at once", asked)
	}

	// The hours are over: everybody is told, without asking the source.
	now = now.Add(6 * time.Hour)
	s.apply(ctx)
	if e := <-events; e.BBox != [4]float64{-0.1276, 51.5072, -0.1276, 51.5082} {
		t.Errorf("event: %+v", e)
	}
	s.Need(ctx)
	if list, _, _ := s.InBox(all, 100); asked != 2 || len(list) != 3 || list[0].InForce && list[0].Road == "Example St" {
		t.Errorf("after hours: asked %d, %+v", asked, list)
	}
	if list, cut, _ := s.InBox(all, 1); len(list) != 1 || !cut {
		t.Error("limit")
	}

	// The source is gone: the list stays for a while, then it no longer counts.
	broken = true
	now = now.Add(time.Hour)
	s.Need(ctx)
	s.Need(ctx) // backs off
	if list, _, _ := s.InBox(all, 100); asked != 3 || len(list) != 3 {
		t.Errorf("broken: asked %d, %d entries", asked, len(list))
	}
	now = now.Add(forgetAfter)
	if list, _, updated := s.InBox(all, 100); len(list) != 0 || !updated.IsZero() {
		t.Errorf("a stale list still counts: %d", len(list))
	}
}

func TestTidy(t *testing.T) {
	e := event{text: strings.Repeat("é", 5000) + "\x00", line: []routing.Point{{1, 1}}}
	if !e.tidy() || len([]rune(e.text)) != 1001 {
		t.Error(len([]rune(e.text)))
	}
	for _, p := range []routing.Point{{0, 0}, {200, 1}, {1, 91}} {
		if e := (event{line: []routing.Point{p}}); e.tidy() {
			t.Errorf("%v was accepted", p)
		}
	}
}

// For the race detector.
func TestLoadWhileRoadsAreLookedUp(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(sample)) }))
	defer srv.Close()
	s := New(routing.New(t.TempDir(), "x"), []Feed{{"restrictions-v3", srv.URL, "Town", london(t)}})
	s.fetch = local(srv)
	now, _ := time.Parse(time.RFC3339, "2026-12-21T12:00:00Z")
	s.now = func() time.Time { return now }
	f := s.feeds[0]
	var err error
	if f.items, _, _, err = s.load(context.Background(), f); err != nil || len(f.items) != 3 {
		t.Fatal(len(f.items), err)
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() { // as apply does
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
			}
			for _, i := range f.items {
				s.mu.Lock()
				i.edges, i.graph = []routing.Edge{{ID: 1}}, "g"
				s.mu.Unlock()
			}
		}
	}()
	for range 5 {
		if _, _, _, err := s.load(context.Background(), f); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	<-stopped
	if items, _, _, _ := s.load(context.Background(), f); len(items) != 3 || items[0].graph != "g" || len(items[0].edges) != 1 {
		t.Error("the roads were not kept")
	}
}

func TestOneClosureTheRouterCannotDo(t *testing.T) {
	asked := map[bool]int{} // by whether it is the bad one
	var mu sync.Mutex
	hang := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			w.Write([]byte("{}"))
			return
		}
		b, _ := io.ReadAll(r.Body)
		bad := strings.Contains(string(b), "51.7")
		mu.Lock()
		asked[bad]++
		mu.Unlock()
		if bad {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		select {
		case <-hang:
		case <-r.Context().Done():
		}
		w.Write([]byte(`{"error_code":171}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	_, port, _ := strings.Cut(strings.TrimPrefix(srv.URL, "http://"), ":")
	if err := os.WriteFile(filepath.Join(dir, "active.json"), []byte(`{"graph":"g","port":`+port+`}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(routing.New(dir, "127.0.0.1"), []Feed{{Credit: "Town"}})
	s.graph, s.traffic = "g", new(routing.Traffic) // no road is found, so nothing is written
	bad := &item{event: event{id: "bad", closed: true, directions: along, line: []routing.Point{{-0.1, 51.7}, {-0.1, 51.701}}}}
	good := &item{event: event{id: "good", closed: true, directions: along, line: []routing.Point{{-0.1, 51.5}, {-0.1, 51.501}}}}
	s.feeds[0].items, s.feeds[0].fetched = []*item{bad, good}, time.Now()

	// Nobody waits for a slow router longer than they want to.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	s.Need(ctx)
	s.Need(ctx)
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("waited %s", d)
	}
	close(hang)
	s.Need(context.Background())
	s.mu.Lock()
	if good.graph != "g" || bad.graph != "" || bad.tried.IsZero() {
		t.Errorf("good %q, bad %q", good.graph, bad.graph)
	}
	s.mu.Unlock()
	s.apply(context.Background()) // not at once again
	now := time.Now().Add(matchAgain + time.Second)
	s.now = func() time.Time { return now }
	s.apply(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if asked[true] != 2 || asked[false] != 1 {
		t.Errorf("asked %v", asked)
	}
}
