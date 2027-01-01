package trips

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"openplaces/internal/fetch"
	"openplaces/internal/routing"
	"openplaces/internal/store"
	"openplaces/internal/transit"
)

var ctx = context.Background()

func TestInputForTheBuild(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	all := []Timetable{
		{ID: "big_city", Version: 7, Until: "2027-02-01", Routes: []string{"1", `x"]=nil os.exit()--`, "-99"}, Realtime: true},
		{ID: "ended", Version: 3, Until: "2026-12-20"},
		{ID: "new", Until: "2027-02-01"}, // not imported yet
	}
	write := func() bool {
		t.Helper()
		changed, err := WriteInput(dir, "https://example.org/x.osm.pbf\n evil: 1", all, now)
		if err != nil {
			t.Fatal(err)
		}
		return changed
	}
	if !write() || write() {
		t.Error("the input is written once, and then only when something changed")
	}
	b, err := os.ReadFile(filepath.Join(dir, "input", "config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	c := string(b)
	for _, want := range []string{"big.city: # version 7", "/transit/big_city/gtfs.zip", "script: big.city.lua", "/live/INSTANCE/big.city", "# https://example.org/x.osm.pbf evil: 1\n", "num_days: 91"} {
		if !strings.Contains(c, want) {
			t.Errorf("no %q in\n%s", want, c)
		}
	}
	if strings.Contains(c, "ended") || strings.Contains(c, "new:") {
		t.Error("a timetable that can't be used is in it")
	}
	lua, _ := os.ReadFile(filepath.Join(dir, "input", "big.city.lua"))
	if !strings.Contains(string(lua), `{["1"]=true,["x\034\093\061nil\032os\046exit\040\041\045\045"]=true,}, {["99"]=true,}, true`) {
		t.Errorf("filter: %s", lua)
	}
	all[0].Version = 8
	if !write() {
		t.Error("a new timetable is nothing new")
	}
	all = nil
	if !write() {
		t.Error("no timetables left")
	}
	if _, err := os.Stat(filepath.Join(dir, "input", "config.yml")); err == nil {
		t.Error("a planner without timetables")
	}
}

func TestRoads(t *testing.T) {
	asked, body := 0, "roads 1"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		w.Header().Set("ETag", `"`+body+`"`)
		if r.Header.Get("If-None-Match") == `"`+body+`"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		io.WriteString(w, body)
	}))
	defer srv.Close()
	f := fetch.NewFor(func(netip.Addr) bool { return true })
	f.Client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	dir := t.TempDir()
	get := func(from string) (string, error) { return FetchRoads(ctx, f, dir, from, t.Logf) }
	a, err := get(srv.URL + "/a.osm.pbf")
	if err != nil {
		t.Fatal(err)
	}
	if b, err := get(srv.URL + "/a.osm.pbf"); err != nil || b != a || asked != 1 {
		t.Errorf("asked %d times in a month: %v", asked, err)
	}
	note := filepath.Join(dir, "roads.json")
	b, _ := os.ReadFile(note)
	var n roadsFile
	json.Unmarshal(b, &n)
	n.CheckedAt = time.Now().Add(-roadsAge - time.Hour)
	b, _ = json.Marshal(n)
	os.WriteFile(note, b, 0o600)
	if c, err := get(srv.URL + "/a.osm.pbf"); err != nil || c != a || asked != 2 {
		t.Errorf("not changed: %q %v", c, err)
	}
	if c, err := get(srv.URL + "/b.osm.pbf"); err != nil || c == a {
		t.Errorf("another area: %q %v", c, err)
	}
	for _, bad := range []string{"", srv.URL + "/a " + srv.URL + "/b"} {
		if _, err := get(bad); err == nil || !strings.Contains(err.Error(), "TRIPS_EXTRACT") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// city is a made-up timetable with live data, a planner that answers from a file, and a Planner that talks to it.
type city struct {
	mu     sync.Mutex
	asked  []url.Values
	answer func(url.Values) string
	*Planner
}

func (c *city) last() url.Values {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.asked[len(c.asked)-1]
}

func newCity(t *testing.T) *city {
	t.Helper()
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format("20060102") }
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	file := filepath.Join(dir, "gtfs.zip")
	w, _ := os.Create(file)
	z := zip.NewWriter(w)
	for n, s := range map[string]string{
		"agency.txt":     "agency_name,agency_url,agency_timezone\nSpringfield Transit,https://example.org,Europe/London\n",
		"routes.txt":     "route_id,route_short_name,route_type,route_color\nR,5,0,CC0000\n",
		"calendar.txt":   "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1," + day(-3) + "," + day(30) + "\n",
		"stops.txt":      "stop_id,stop_name,stop_lat,stop_lon\nA1,Central - Platform 1,51.5,-0.1\nA2,Central - Platform 2,51.5001,-0.1\nB,Beach,51.51,-0.1\n",
		"trips.txt":      "route_id,service_id,trip_id,trip_headsign\nR,S,t1,Beach\nR,S,t2,Beach\n",
		"stop_times.txt": "trip_id,arrival_time,departure_time,stop_id,stop_sequence\nt1,08:00:00,08:00:00,A1,1\nt1,08:10:00,08:10:00,B,2\nt2,09:00:00,09:00:00,A2,1\nt2,09:10:00,09:10:00,B,2\n",
	} {
		f, _ := z.Create(n)
		io.WriteString(f, s)
	}
	z.Close()
	w.Close()
	k := &transit.Keeper{Store: st, Dir: filepath.Join(dir, "transit"), Fetch: fetch.New(), Log: t.Logf}
	if err := k.Update(ctx, []store.TransitFeed{{ID: "spring_field", Name: "Springfield", Source: file}}, true); err != nil {
		t.Fatal(err)
	}
	c := &city{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v6/plan" {
			return
		}
		c.mu.Lock()
		c.asked = append(c.asked, r.URL.Query())
		answer := c.answer(r.URL.Query())
		c.mu.Unlock()
		io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	os.WriteFile(filepath.Join(dir, "active.json"), []byte(`{"set":"S1","port":`+port+`,"instance":"I1"}`), 0o600)
	c.Planner = New(dir, host, transit.New(st, k.Dir))
	return c
}

func line(p ...routing.Point) string {
	b, _ := json.Marshal(routing.EncodeLine(p))
	return string(b)
}

// ways is an answer with a ride of the given start, after a walk.
func ways(changes int, starts ...time.Time) string {
	var all []string
	for _, s := range starts {
		at := func(m int) string { return s.Add(time.Duration(m) * time.Minute).UTC().Format(time.RFC3339) }
		all = append(all, fmt.Sprintf(`{"duration":1200,"startTime":%q,"endTime":%q,"transfers":%d,"legs":[
			{"mode":"WALK","from":{"name":"START","lat":51.499,"lon":-0.1},"to":{"name":"x","stopId":"spring.field_A1","lat":51.5,"lon":-0.1},"startTime":%q,"endTime":%q,"distance":110,
			 "legGeometry":{"points":%s,"precision":6},"steps":[{"relativeDirection":"CONTINUE","distance":50,"streetName":"High Street","polyline":{"points":%s,"precision":6}},
			 {"relativeDirection":"STAIRS","distance":10,"streetName":"","polyline":{"points":"","precision":6}},{"relativeDirection":"CONTINUE","distance":50,"streetName":"","polyline":{"points":"","precision":6}}]},
			{"mode":"TRAM","tripId":"20261222_08:00_spring.field_t1","routeId":"spring.field_R","headsign":"Beach","agencyName":"Springfield Transit","realTime":true,"startTime":%q,"endTime":%q,
			 "from":{"name":"Central - Platform 1","stopId":"spring.field_A1","tz":"Europe/London","departure":%q,"scheduledDeparture":%q,"departureTimestampReason":"ESTIMATED"},
			 "to":{"name":"Beach","stopId":"spring.field_B","tz":"Europe/London","arrival":%q,"scheduledArrival":%q,"arrivalTimestampReason":"NO_RT_DATA"},"intermediateStops":[],
			 "legGeometry":{"points":%s,"precision":6}}]}`, at(0), at(20), changes, at(0), at(5), line(routing.Point{-0.1, 51.499}, routing.Point{-0.1, 51.5}), line(routing.Point{-0.1, 51.499}, routing.Point{-0.1, 51.4995}),
			at(7), at(20), at(7), at(5), at(20), at(20), line(routing.Point{-0.1, 51.5}, routing.Point{-0.1, 51.51})))
	}
	return `{"itineraries":[` + strings.Join(all, ",") + `],"direct":[],"previousPageCursor":"EARLIER|1797899580","nextPageCursor":"LATER|1797901440"}`
}

var here, there = routing.Stop{Lat: 51.499, Lon: -0.1}, routing.Stop{Lat: 51.51, Lon: -0.1}

func TestPlan(t *testing.T) {
	c := newCity(t)
	start := time.Now().Add(20 * time.Hour).Truncate(time.Minute)
	c.answer = func(url.Values) string { return ways(0, start, start.Add(30*time.Minute)) }
	a, err := c.Plan(ctx, Request{From: here, To: there, Time: start, Bike: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Routes) != 2 || a.Best != 0 || a.Earlier != "EARLIER|1797899580" || a.Later == "" || a.Timezone != "Europe/London" {
		t.Errorf("answer: %+v", a)
	}
	r := a.Routes[0]
	london, _ := time.LoadLocation("Europe/London")
	if r.Departs != start.In(london).Format(time.RFC3339) || r.Duration != 1200 || *r.Changes != 0 || *r.Walking != 110 || len(r.Legs) != 2 {
		t.Errorf("route: %+v", r)
	}
	if s := r.Legs[0].Steps; len(s) != 3 || s[0].Text != "Start on High Street." || s[1].Kind != "steps" || s[1].At != 1 {
		t.Errorf("walk: %+v", s)
	}
	x := r.Legs[1].Ride.(*Ride)
	if r.Legs[1].Mode != "transit" || x.Route.ID != "R" || x.Route.Color != "#cc0000" || x.Route.Feed != "spring_field" || x.Trip != "t1" || x.Date != "20261222" || x.Start != "08:00:00" {
		t.Errorf("ride: %+v", x)
	}
	if x.From.Stop.Name != "Central" || x.From.Platform != "Platform 1" || x.From.Delay == nil || *x.From.Delay != 120 || x.To.Expected != nil {
		t.Errorf("stops: %+v %+v", x.From, x.To)
	}
	q := c.last()
	if q.Get("preTransitModes") != "WALK,BIKE" || q.Get("arriveBy") != "false" || q.Get("fromPlace") != "51.499000,-0.100000" {
		t.Errorf("asked: %v", q)
	}

	// To arrive by a time, the last one that does is the best.
	if a, err = c.Plan(ctx, Request{From: here, To: there, Time: start.Add(time.Hour), ArriveBy: true}); err != nil || a.Best != 1 {
		t.Errorf("arrive by: %d %v", a.Best, err)
	}
}

func TestSensible(t *testing.T) {
	t0 := time.Now()
	trip := func(from, to int) itinerary {
		return itinerary{StartTime: t0.Add(time.Duration(from) * time.Minute), EndTime: t0.Add(time.Duration(to) * time.Minute)}
	}
	got := sensible([]itinerary{trip(0, 900), trip(0, 60), trip(10, 80), trip(5, 95)})
	if len(got) != 3 || got[0].EndTime != trip(0, 60).EndTime {
		t.Errorf("%d trips left", len(got))
	}
	// Leaving the evening before to wait all night, for a few minutes.
	if got = sensible([]itinerary{trip(0, 540), trip(420, 545)}); len(got) != 1 || got[0].StartTime != trip(420, 545).StartTime {
		t.Errorf("a night of waiting: %d trips left", len(got))
	}
	if got = sensible([]itinerary{trip(0, 540), trip(420, 600)}); len(got) != 2 {
		t.Error("the one that arrives an hour earlier is gone")
	}
}

func TestTheBestTripIsNotANightAtAStop(t *testing.T) {
	now := time.Now()
	trip := func(from, to int) itinerary {
		return itinerary{StartTime: now.Add(time.Duration(from) * time.Hour), EndTime: now.Add(time.Duration(to) * time.Hour)}
	}
	if n := best([]itinerary{trip(30, 40), trip(38, 42)}, Request{Time: now}); n != 1 {
		t.Error("ten hours on the way, to arrive two hours earlier")
	}
	if n := best([]itinerary{trip(0, 2), trip(2, 3)}, Request{Time: now}); n != 0 {
		t.Error("the one that arrives first")
	}
}

func TestSaysWhenTheFirstTripIsFarOff(t *testing.T) {
	c := newCity(t)
	asked := time.Now().Add(20 * time.Hour).Truncate(time.Minute)
	for _, x := range []struct {
		wait time.Duration
		want string
	}{{10 * time.Minute, ""}, {40 * time.Hour, "The best trip known here leaves on "}} {
		c.answer = func(url.Values) string { return ways(0, asked.Add(x.wait)) }
		a, err := c.Plan(ctx, Request{From: here, To: there, Time: asked})
		if err != nil || (x.want == "") != (len(a.Notes) == 0) || x.want != "" && !strings.HasPrefix(a.Notes[0], x.want) {
			t.Errorf("after %s: %q %v", x.wait, a.Notes, err)
		}
	}
	s := transit.Source{Agency: "Springfield", From: "2027-01-03", Until: "2027-02-13"}
	for day, want := range map[string]string{"2027-01-01": "starts on 3 January 2027", "2027-01-03": "", "2027-02-13": "", "2027-02-14": "ends on 13 February 2027"} {
		if got := missing(s, day); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q", day, got)
		}
	}
}

func TestLessWalkingGoesFartherWhenItMust(t *testing.T) {
	c := newCity(t)
	start := time.Now().Add(20 * time.Hour)
	c.answer = func(q url.Values) string {
		if q.Get("maxPreTransitTime") == "480" {
			return `{"itineraries":[]}`
		}
		return ways(1, start)
	}
	a, err := c.Plan(ctx, Request{From: here, To: there, Time: start, Prefer: "walking"})
	if err != nil || len(a.Routes) != 1 || len(a.Notes) != 1 {
		t.Errorf("%+v %v", a, err)
	}
}

func TestSaysWhyThereIsNoTrip(t *testing.T) {
	c := newCity(t)
	c.answer = func(url.Values) string { return `{"itineraries":[],"direct":[]}` }
	soon := time.Now().Add(20 * time.Hour)
	for want, q := range map[string]Request{
		"end on":                              {From: here, To: there, Time: time.Now().AddDate(1, 0, 0)},
		"in the past":                         {From: here, To: there, Time: time.Now().AddDate(0, 0, -3)},
		"walking distance of the start":       {From: routing.Stop{Lat: 51.6, Lon: -0.1}, To: there, Time: soon},
		"walking distance of the destination": {From: here, To: routing.Stop{Lat: 51.6, Lon: -0.1}, Time: soon},
		"Try another time":                    {From: here, To: there, Time: soon},
		"No step-free way":                    {From: here, To: there, Time: soon, Wheelchair: true},
	} {
		_, err := c.Plan(ctx, q)
		var none routing.NoRoute
		if !errors.As(err, &none) || !strings.Contains(none.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	os.Remove(filepath.Join(c.dir, "active.json"))
	if _, err := c.Plan(ctx, Request{From: here, To: there, Time: soon}); !errors.Is(err, routing.ErrUnavailable) || c.Available(ctx) {
		t.Errorf("no planner: %v", err)
	}
}

func TestRelayAnswersWhenThereIsNews(t *testing.T) {
	c := newCity(t)
	r := c.Relay()
	srv := httptest.NewServer(r.Handler())
	defer srv.Close()
	get := func(path string) string {
		res, err := http.Get(srv.URL + path)
		if err != nil {
			return err.Error()
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return fmt.Sprint(res.StatusCode, " ", string(b))
	}
	if got := get("/live/I1/spring.field"); got != "200 "+string(nothing) {
		t.Errorf("first: %q", got)
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if r.Knows(short, "I1", 0) {
		t.Error("the planner hasn't come back, so it may still be at work")
	}
	again := make(chan string, 1)
	go func() { again <- get("/live/I1/spring.field") }()
	long, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if !r.Knows(long, "I1", 0) {
		t.Error("it came back")
	}
	select {
	case got := <-again:
		t.Errorf("answered without news: %q", got)
	case <-time.After(100 * time.Millisecond):
	}
	if got := get("/live/I2/spring.field"); !strings.HasPrefix(got, "200") {
		t.Errorf("a new planner waits for its first answer: %q", got)
	}
	for _, bad := range []string{"/live/I1/..%2Fx", "/live/I%201/spring.field"} {
		if got := get(bad); !strings.HasPrefix(got, "404") {
			t.Errorf("%s: %s", bad, got)
		}
	}
	srv.CloseClientConnections()
}
