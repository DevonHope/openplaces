package transit

import (
	"archive/zip"
	"context"
	"encoding/binary"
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
	"openplaces/internal/gtfs"
	"openplaces/internal/mvt"
	"openplaces/internal/store"
)

var ctx = context.Background()

// agency is a made-up publisher.
type agency struct {
	mu    sync.Mutex
	calls map[string]int
	etag  string
	late  int // seconds
	gone  bool
	zip   []byte
}

func timetable(t *testing.T, stop string) []byte { return period(t, stop, -3, 30) }

// period is a timetable from one day to another, counted from today.
func period(t *testing.T, stop string, first, last int) []byte {
	t.Helper()
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format("20060102") }
	var b strings.Builder
	z := zip.NewWriter(&b)
	// A bus every ten minutes, all day.
	trips, times := "route_id,service_id,trip_id,trip_headsign\n", "trip_id,arrival_time,departure_time,stop_id,stop_sequence\n"
	for m := 0; m < 24*60; m += 10 {
		id := time.Unix(int64(m)*60, 0).UTC().Format("1504")
		trips += "R,S,x" + id + ",Beach\n"
		times += "x" + id + "," + time.Unix(int64(m)*60, 0).UTC().Format("15:04:05") + ",,A,1\nx" + id + "," + time.Unix(int64(m)*60+300, 0).UTC().Format("15:04:05") + ",,B,2\n"
	}
	for n, s := range map[string]string{
		"agency.txt": "agency_name,agency_url,agency_timezone\nSpringfield Transit,https://example.org,UTC\n", "routes.txt": "route_id,route_short_name,route_type\nR,5,3\n",
		"calendar.txt": "service_id,monday,tuesday,wednesday,thursday,friday,saturday,sunday,start_date,end_date\nS,1,1,1,1,1,1,1," + day(first) + "," + day(last) + "\n",
		"stops.txt":    "stop_id,stop_name,stop_lat,stop_lon\nA," + stop + ",51.5,-0.1\nB,Beach,51.51,-0.1\n", "trips.txt": trips, "stop_times.txt": times,
	} {
		w, _ := z.Create(n)
		w.Write([]byte(s))
	}
	z.Close()
	return []byte(b.String())
}

func field(b []byte, n int, v []byte) []byte {
	return append(binary.AppendUvarint(binary.AppendUvarint(b, uint64(n)<<3|2), uint64(len(v))), v...)
}

func num(b []byte, n int, v uint64) []byte {
	return binary.AppendUvarint(binary.AppendUvarint(b, uint64(n)<<3), v)
}

func next() string { // the trip that leaves A at the next full ten minutes
	return "x" + time.Now().UTC().Truncate(10*time.Minute).Add(10*time.Minute).Format("1504")
}

func (a *agency) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls[r.URL.Path]++
	switch {
	case r.URL.Path == "/gtfs.zip" && !a.gone || r.URL.Path == "/mirror.zip":
		w.Header().Set("ETag", a.etag)
		if r.Header.Get("If-None-Match") == a.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Write(a.zip)
	case r.URL.Path == "/live":
		trip := field(nil, 1, []byte(next()))
		update := field(field(nil, 1, trip), 2, field(num(nil, 1, 1), 3, num(nil, 1, uint64(a.late))))
		m := field(nil, 1, num(nil, 3, uint64(time.Now().Unix())))
		w.Write(field(m, 2, field(nil, 3, update)))
	case r.URL.Path == "/metro": // says when, but under a wrong name; only with a key
		if r.URL.Query().Get("key") != "s&cret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		m := field(nil, 1, num(nil, 3, uint64(time.Now().Unix())))
		if a.calls["with the key"]++; a.calls["with the key"] == 1 { // later it has lapses
			t := field(field(nil, 1, []byte("x0000")), 5, []byte("R"))
			update := field(nil, 1, t)
			for i, stop := range []string{"A", "B"} {
				due := time.Now().UTC().Truncate(10 * time.Minute).Add(time.Duration(11+5*i) * time.Minute)
				update = field(update, 2, field(field(nil, 2, num(nil, 2, uint64(due.Unix()))), 4, []byte(stop)))
			}
			update = field(update, 3, field(nil, 2, []byte("Bus 1")))
			m = field(m, 2, field(nil, 3, update))
		}
		w.Write(m)
	default:
		http.NotFound(w, r)
	}
}

func (a *agency) count(p string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls[p]
}

func start(t *testing.T) (*agency, *Keeper, *Service, string) {
	t.Helper()
	a := &agency{calls: map[string]int{}, etag: `"1"`, late: 120, zip: timetable(t, "Station Road")}
	srv := httptest.NewTLSServer(a)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := fetch.NewFor(func(netip.Addr) bool { return true })
	f.Client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	k := &Keeper{Store: st, Dir: filepath.Join(dir, "transit"), Fetch: f, Log: t.Logf}
	s := New(st, k.Dir)
	s.fetch = f
	run, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	s.Start(run)
	return a, k, s, srv.URL
}

func (k *Keeper) feeds(t *testing.T) []store.TransitFeed {
	t.Helper()
	l, err := k.Store.TransitFeeds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestRefreshSwapsInWhatChanged(t *testing.T) {
	a, k, s, url := start(t)
	if err := k.Update(ctx, []store.TransitFeed{{ID: "spring", Name: "Springfield", Source: url + "/gtfs.zip", Mirror: url + "/mirror.zip"}}, true); err != nil {
		t.Fatal(err)
	}
	name := func() string {
		t.Helper()
		d, err := s.Stop(ctx, "spring", "A", 5, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Departures) != 5 || d.Departures[0].Status != "scheduled" || d.Source.Over {
			t.Errorf("departures: %+v", d)
		}
		return d.Stop.Name
	}
	if name() != "Station Road" {
		t.Error("the stop's name is wrong")
	}
	first := k.feeds(t)[0]

	k.Update(ctx, k.feeds(t), false) // the same day: doesn't even ask
	if a.count("/gtfs.zip") != 1 {
		t.Errorf("asked %d times in a day", a.count("/gtfs.zip"))
	}
	old := first
	old.CheckedAt = time.Now().Add(-25 * time.Hour)
	k.Store.PutTransitFeed(ctx, old)
	if err := k.Update(ctx, k.feeds(t), false); err != nil || k.feeds(t)[0].Version != first.Version {
		t.Errorf("not changed, but imported again: %v", err)
	}

	a.mu.Lock()
	a.etag, a.zip, a.gone = `"2"`, timetable(t, "New Road"), true
	a.mu.Unlock()
	k.Store.PutTransitFeed(ctx, old)
	if err := k.Update(ctx, k.feeds(t), false); err != nil {
		t.Fatal(err)
	}
	if a.count("/mirror.zip") != 1 || name() != "New Road" {
		t.Error("the running service doesn't show the new timetable from the copy")
	}
	files, _ := filepath.Glob(filepath.Join(k.Dir, "*", "*"))
	if len(files) != 2 { // the zip and its database
		t.Errorf("left over: %v", files)
	}

	a.mu.Lock()
	a.etag, a.zip = `"3"`, []byte("<html>We have moved")
	a.mu.Unlock()
	if err := k.Update(ctx, k.feeds(t), true); err == nil || name() != "New Road" {
		t.Errorf("a broken file replaced a good one: %v", err)
	}
	if b, err := s.Tile(ctx, mvt.ID{Z: 14, X: 8187, Y: 5447}); err != nil || !strings.Contains(string(b), "Beach") {
		t.Errorf("tile: %d bytes, %v", len(b), err)
	}
	if err := k.Remove(ctx, "spring"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stop(ctx, "spring", "A", 5, time.Now()); err != store.ErrNotFound {
		t.Errorf("removed, but still there: %v", err)
	}
	if _, err := os.Stat(k.folder("spring")); err == nil {
		t.Error("its files stay")
	}
}

func TestTheNextTimetableWaitsForItsFirstDay(t *testing.T) {
	a, k, s, url := start(t)
	if err := k.Update(ctx, []store.TransitFeed{{ID: "spring", Name: "Springfield", Source: url + "/gtfs.zip"}}, true); err != nil {
		t.Fatal(err)
	}
	tomorrow := func(etag string, zip []byte) { // the next look at the publisher's file
		t.Helper()
		a.mu.Lock()
		a.etag, a.zip = etag, zip
		a.mu.Unlock()
		f := k.feeds(t)[0]
		f.CheckedAt = time.Now().Add(-25 * time.Hour)
		k.Store.PutTransitFeed(ctx, f)
		if err := k.Update(ctx, k.feeds(t), false); err != nil {
			t.Fatal(err)
		}
	}
	shown := func(want string) {
		t.Helper()
		if d, err := s.Stop(ctx, "spring", "A", 5, time.Now()); err != nil || d.Stop.Name != want || len(d.Departures) != 5 {
			t.Errorf("want %s with 5 departures, got %+v %v", want, d, err)
		}
	}
	tomorrow(`"2"`, period(t, "New Road", 3, 60))
	tomorrow(`"3"`, period(t, "Newer Road", 2, 60)) // they corrected it
	shown("Station Road")
	waits, _ := filepath.Glob(filepath.Join(k.folder("spring"), "next-*.zip"))
	if len(waits) != 1 {
		t.Fatalf("waiting: %v", waits)
	}
	tomorrow(`"3"`, nil) // not changed, and not its day yet
	shown("Station Road")

	// Its first day comes, and the publisher can't be reached.
	os.WriteFile(waits[0], period(t, "Newer Road", 0, 60), 0o644)
	os.Rename(waits[0], filepath.Join(k.folder("spring"), "next-"+time.Now().Format(time.DateOnly)+".zip"))
	a.mu.Lock()
	a.gone = true
	a.mu.Unlock()
	if err := k.Update(ctx, k.feeds(t), false); err != nil { // although it looked today
		t.Fatal(err)
	}
	shown("Newer Road")
	if files, _ := filepath.Glob(filepath.Join(k.folder("spring"), "*")); len(files) != 2 {
		t.Errorf("left over: %v", files)
	}

	// One that has ended doesn't hold up the next.
	a.mu.Lock()
	a.gone = false
	a.mu.Unlock()
	tomorrow(`"4"`, period(t, "Old Road", -9, -1))
	tomorrow(`"5"`, period(t, "Next Road", 2, 60))
	if f := k.feeds(t)[0]; !strings.Contains(string(f.Summary), time.Now().UTC().AddDate(0, 0, 2).Format(time.DateOnly)) {
		t.Errorf("still the ended one: %s", f.Summary)
	}
}

func TestFollowsLiveDataWhileWatched(t *testing.T) {
	a, k, s, url := start(t)
	if err := k.Update(ctx, []store.TransitFeed{{ID: "spring", Name: "Springfield", Source: url + "/gtfs.zip", Realtime: []string{url + "/live"}}}, true); err != nil {
		t.Fatal(err)
	}
	if a.count("/live") != 0 {
		t.Error("asked for live data with nobody looking")
	}
	news, stop := s.Views().Subscribe("alice", "client-1")
	defer stop()
	here, away := store.BBox{MinLon: -0.2, MinLat: 51.4, MaxLon: 0, MaxLat: 51.6}, store.BBox{MinLon: 10, MinLat: 40, MaxLon: 11, MaxLat: 41}
	if x, err := s.Watch(ctx, "alice", "client-1", away, 14, nil, false); err != nil || x.Loading || len(x.Feeds) != 0 {
		t.Errorf("elsewhere: %+v %v", x, err)
	}
	for _, u := range []string{"alice", "bob"} {
		if x, err := s.Watch(ctx, u, "client-1", here, 14, nil, false); err != nil || !x.Loading && x.Feeds[0].UpdatedAt == nil {
			t.Errorf("%+v %v", x, err)
		}
	}
	select {
	case e := <-news:
		if !e.Changed || e.Feeds["spring"].IsZero() {
			t.Errorf("event: %+v", e)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no news")
	}
	if a.count("/live") != 1 {
		t.Errorf("two viewers, %d requests", a.count("/live"))
	}
	trip := next()
	d, err := s.Stop(ctx, "spring", "A", 10, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range d.Departures {
		if x.Trip == trip && x.Status == "live" {
			found = *x.Delay == 120 && *x.Expected != x.Planned
			break
		}
	}
	if !found && trip == next() {
		t.Errorf("no delay: %+v", d.Departures)
	}
	if y, err := s.Trip(ctx, "spring", trip, "", "", time.Now()); err != nil || trip == next() && (y.Status != "live" || y.Calls[1].Delay == nil || *y.Calls[1].Delay != 120) {
		t.Errorf("trip: %+v %v", y, err)
	}
}

func TestCatalogue(t *testing.T) {
	const csv = "id,data_type,location.country_code,provider,name,static_reference,urls.direct_download,urls.authentication_type,urls.latest,urls.license,location.bounding_box.minimum_latitude,location.bounding_box.maximum_latitude,location.bounding_box.minimum_longitude,location.bounding_box.maximum_longitude,status,redirect.id\n" +
		"far,gtfs,GB,Coaches,,,https://example.org/far.zip,0,,,50,58,-5,1,active,\n" +
		"near,gtfs,GB,Springfield,Buses,,https://example.org/near.zip,0,,,51.4,51.6,-0.2,0,active,\n" +
		"old,gtfs,GB,Springfield,,,https://example.org/old.zip,0,,,51.4,51.6,-0.2,0,deprecated,near\n" +
		"zero,gtfs,GB,Oops,,,https://example.org/z.zip,0,,,0,60,-5,0,active,\n" +
		"live,gtfs_rt,GB,Springfield,,near|far,http://example.org/live,0,,,,,,,active,\n" +
		"key,gtfs_rt,GB,Springfield,,far,https://example.org/key,1,,,,,,,active,\n" +
		"bad,gtfs_rt,GB,Springfield,,near,https://example.org/?x={here_api_key},0,,,,,,,active,\n" // nobody but the owner gets keys
	all, err := parseCatalogue([]byte(csv))
	if err != nil || len(all) != 3 {
		t.Fatalf("%+v %v", all, err)
	}
	got := Suggest(all, store.BBox{MinLon: -0.3, MinLat: 51.3, MaxLon: 0.1, MaxLat: 51.7})
	if len(got) != 2 || got[0].ID != "near" || got[0].Share < 0.99 || got[1].Share > 0.01 {
		t.Errorf("suggested: %+v", got)
	}
	if len(got[0].Realtime) != 1 || got[0].Realtime[0] != "https://example.org/live" || !got[1].RealtimeKeys {
		t.Errorf("live data: %+v", got)
	}
}

func TestLiveDataByTimeWithAKey(t *testing.T) {
	_, k, s, url := start(t)
	live := url + "/metro?key={spring_key}#by-time"
	if err := ParseAddress(live).Check(); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"ftp://example.org", "https://example.org/#fast", "https://example.org/{Key}", "/file"} {
		if ParseAddress(bad).Check() == nil {
			t.Errorf("%s passes", bad)
		}
	}
	if err := k.Update(ctx, []store.TransitFeed{{ID: "spring", Name: "Springfield", Source: url + "/gtfs.zip", Realtime: []string{live}}}, true); err != nil {
		t.Fatal(err)
	}
	data, err := k.Open(k.feeds(t)[0])
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	a := ParseAddress(live)
	if _, err := a.Try(ctx, k.Fetch, data, k.Store.Setting); err == nil || !strings.Contains(err.Error(), "spring_key") {
		t.Errorf("without a key: %v", err)
	}
	if _, err := a.Try(ctx, k.Fetch, data, func(context.Context, string) (string, error) { return "wrong", nil }); err == nil || strings.Contains(err.Error(), "wrong") {
		t.Errorf("with a wrong key: %v", err)
	}
	down := ParseAddress("https://127.0.0.1:1/?key={spring_key}")
	if _, err := down.Try(ctx, k.Fetch, data, func(context.Context, string) (string, error) { return "s&cret", nil }); err == nil || strings.Contains(err.Error(), "cret") {
		t.Errorf("an error shows the key: %v", err)
	}
	if err := k.Store.SetSetting(ctx, "spring_key", "s&cret", "alice"); err != nil {
		t.Fatal(err)
	}

	trip := next()
	here := store.BBox{MinLon: -0.2, MinLat: 51.4, MaxLon: 0, MaxLat: 51.6}
	if _, err := s.Want(ctx, here); err != nil {
		t.Fatal(err)
	}
	d, err := s.Stop(ctx, "spring", "A", 10, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if trip != next() {
		t.Skip("the next bus left meanwhile")
	}
	for _, x := range d.Departures {
		if x.Trip == trip && (x.Status != "live" || x.Expected == nil || x.Delay != nil) || x.Trip == "x0000" && x.Status == "live" && trip != "x0000" {
			t.Errorf("departure: %+v", x)
		}
	}
	if y, err := s.Trip(ctx, "spring", trip, "", "", time.Now()); err != nil || y.Status != "live" || y.Calls[1].Expected == nil || y.Calls[1].Delay != nil {
		t.Errorf("trip: %+v %v", y, err)
	}
	if !s.OnlyByTime("spring", trip) || s.OnlyByTime("spring", "x0001") {
		t.Error("it isn't told that the trip was only guessed")
	}
	if x, err := s.Watch(ctx, "alice", "client-1", here, 14, nil, true); err != nil || len(x.Vehicles) != 1 || !x.Vehicles[0].Estimated || x.Vehicles[0].Label != "Bus 1" || x.Vehicles[0].Trip != trip || x.Vehicles[0].Delay != nil {
		t.Errorf("vehicles: %+v %v", x, err)
	}
	if x, err := s.Watch(ctx, "alice", "client-1", here, 14, nil, false); err != nil || len(x.Vehicles) != 0 {
		t.Errorf("an estimate given to one who doesn't know of them: %+v %v", x, err)
	}

	// A lapse: the next answer is empty, and what was known stays.
	own := &address{Address: a, last: &gtfs.Realtime{At: time.Now().Add(-time.Minute), Trips: make([]gtfs.TripUpdate, 3)}}
	if news, err := s.ask(own); err != nil || news || len(own.last.Trips) != 3 {
		t.Errorf("%v %v", news, err)
	}
}

func TestALineOfTwoPeriodsIsListedOnce(t *testing.T) {
	route := func(id, short, long string) *gtfs.Route {
		return &gtfs.Route{ID: id, Short: short, Long: long, Kind: "bus"}
	}
	all := []*gtfs.Route{route("old-1", "1", "Main Street"), route("new-1", "1", "Main Street"), route("1x", "1", "Express")}
	got := linesAt("spring", all, []Departure{{Route: Route{ID: "new-1"}}})
	if len(got) != 2 || got[0].ID != "new-1" || got[1].ID != "1x" {
		t.Errorf("got %+v", got)
	}
}
