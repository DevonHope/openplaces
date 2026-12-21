package mobility

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"openplaces/internal/store"
)

func TestOnlyPublicAddresses(t *testing.T) {
	for a, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true, "127.0.0.1": false, "169.254.169.254": false, "0.0.0.0": false,
		"::1": false, "fe80::1": false, "fd00::1": false, "64:ff9b::7f00:1": false, "224.0.0.1": false, "255.255.255.255": false,
	} {
		if got := publicAddr(netip.MustParseAddr(a)); got != want {
			t.Errorf("%s: public = %v", a, got)
		}
	}
	for _, p := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10"} {
		if a := netip.MustParsePrefix(p).Addr().Next(); publicAddr(a) {
			t.Errorf("%s is not public", a)
		}
	}
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	f := newFetcher(publicAddr)
	if _, err := f.get(context.Background(), srv.URL, 100); err == nil || !strings.Contains(err.Error(), "non-public") {
		t.Errorf("connected to this machine: %v", err)
	}
}

func TestURLs(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.org/gbfs.json": "https://example.org/gbfs.json", "http://example.org/a?b=c": "https://example.org/a?b=c",
		"http://example.org:81/": "", "ftp://example.org/": "", "file:///etc/passwd": "", "https://u:p@example.org/": "", "": "",
	} {
		if got, ok := httpsURL(in); got != want || ok != (want != "") {
			t.Errorf("httpsURL(%q) = %q", in, got)
		}
	}
	if webURL("javascript:alert(1)") != "" || webURL("app://open") != "" {
		t.Error("only web links may reach a page")
	}
}

func TestReadsAllVersions(t *testing.T) {
	feeds, err := parseFeeds([]byte(`{"data":{"fr":{"feeds":[{"name":"station_status","url":"https://example.org/fr"}]},"en":{"feeds":[{"name":"station_status","url":"http://example.org/en"}]}}}`))
	if err != nil || feeds["station_status"] != "https://example.org/en" {
		t.Errorf("2.x list: %v %v", feeds, err)
	}
	feeds, err = parseFeeds([]byte(`{"data":{"feeds":[{"name":"vehicle_status","url":"https://example.org/v"}]}}`))
	if err != nil || feeds["vehicle_status"] != "https://example.org/v" {
		t.Errorf("3.x list: %v %v", feeds, err)
	}

	types, err := parseTypes([]byte(`{"data":{"vehicle_types":[
		{"vehicle_type_id":"b","form_factor":"bicycle","propulsion_type":"human","name":[{"text":"Velo","language":"fr"},{"text":"Bike","language":"en"}]},
		{"vehicle_type_id":"e","form_factor":"bicycle","propulsion_type":"electric_assist"},
		{"vehicle_type_id":"s","form_factor":"scooter_standing","propulsion_type":"electric"},
		{"vehicle_type_id":"c","form_factor":"car","propulsion_type":"electric"}]}}`))
	if err != nil || types["b"].Name != "Bike" || types["b"].Kind != kindBike || types["e"].Kind != kindEBike || types["s"].Kind != kindScooter || types["c"].Kind != kindCar {
		t.Errorf("types: %+v %v", types, err)
	}

	st, e, err := parseStatus([]byte(`{"last_updated":1750000000,"ttl":"60","data":{"stations":[
		{"station_id":1,"num_bikes_available":8,"num_bikes_available_types":[{"mechanical":6},{"ebike":2}],"num_docks_available":26,"is_installed":1,"is_renting":1,"is_returning":0},
		{"station_id":"2","num_vehicles_available":5,"is_renting":true,"is_returning":true,"vehicle_types_available":[{"vehicle_type_id":"b","count":1},{"vehicle_type_id":"e","count":2},{"vehicle_type_id":"c","count":2}]},
		{"station_id":"3","num_vehicles_available":2,"vehicle_types_available":[{"vehicle_type_id":"c","count":2}]}]}}`), types)
	if err != nil || e.TTL.v != 60 || e.LastUpdated.Year() != 2025 {
		t.Fatalf("status: %+v %v", e, err)
	}
	if s := st["1"]; s == nil || s.Vehicles != 8 || s.Kinds[kindEBike] != 2 || s.Docks != 26 || !s.Renting || s.Returned {
		t.Errorf("1.x station: %+v", s)
	}
	if s := st["2"]; s == nil || s.Vehicles != 3 || s.Kinds[kindEBike] != 2 || s.HasDocks {
		t.Errorf("mixed station: %+v", s)
	}
	if st["3"] != nil {
		t.Error("a car-sharing station is shown")
	}

	v, _, err := parseVehicles([]byte(`{"data":{"bikes":[
		{"bike_id":"a","lat":51.5,"lon":-0.1,"is_reserved":0,"is_disabled":0,"vehicle_type_id":"s","current_range_meters":5000},
		{"bike_id":"b","lat":51.5,"lon":-0.1,"is_reserved":1,"is_disabled":0},
		{"bike_id":"c","lat":51.5,"lon":-0.1,"station_id":"1"},
		{"bike_id":"d","lat":0,"lon":0},{"bike_id":"e","lat":51.5,"lon":-0.1,"vehicle_type_id":"c"}]}}`), types, map[string]station{"1": {}})
	if err != nil || len(v) != 1 || v[0].ID != "a" || v[0].Kind != kindScooter {
		t.Errorf("vehicles: %+v %v", v, err)
	}

	plans, err := parsePlans([]byte(`{"data":{"plans":[{"plan_id":"p","name":"Ride","currency":"EUR","price":"1.00","url":"javascript:x","per_min_pricing":[{"start":5,"rate":0.25,"interval":1}]}]}}`))
	if err != nil || len(plans) != 1 || plans[0].Price != "EUR 1 + 0.25/min after 5 min" || plans[0].URL != "" {
		t.Errorf("plans: %+v %v", plans, err)
	}
}

func TestPlacesTownsByNameAndState(t *testing.T) {
	row := func(name, alt, lat, lon, cc, state string) string {
		return strings.Join([]string{"1", name, name, alt, lat, lon, "P", "PPL", cc, "", state, "", "", "", "1000"}, "\t")
	}
	towns := strings.Join([]string{row("Springfield", "", "44.05", "-123.02", "US", "OR"), row("Springfield", "", "39.8", "-89.6", "US", "IL"),
		row("Exampleburg", "Exempelstadt,Bourg", "50", "8", "DE", "05")}, "\n")
	g, countries, err := place(strings.NewReader(towns), []store.MobilitySystem{
		{ID: 1, Country: "US", Location: "Springfield, OR"}, {ID: 2, Country: "US", Location: "Springfield"},
		{ID: 3, Country: "DE", Location: "Exempelstadt (West)"}, {ID: 4, Country: "DE", Location: "Germany"}, {ID: 5, Country: "FR", Location: "Springfield"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(g[1]) != 9 || len(g[2]) != 18 || len(g[3]) != 9 || g[1][4] != tileOf(44.05, -123.02, store.MobilityZoom) {
		t.Errorf("guesses: %v", g)
	}
	if x, ok := g[4]; !ok || x != nil || len(countries["DE"]) != 1 {
		t.Errorf("a whole country is not left open: %v %v", x, countries)
	}
}

// world is a made-up internet: a catalogue, a list of towns, and the feeds of one system near the
// view, one far away and one that needs a key.
type world struct {
	mu    sync.Mutex
	calls map[string]int
	bikes int
}

func (w *world) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls[r.URL.Path]++
	base := "https://" + r.Host
	switch r.URL.Path {
	case "/systems.csv":
		fmt.Fprintf(rw, "Country Code,Name,Location,System ID,URL,Auto-Discovery URL,Supported Versions,Authentication Info URL,Authentication Type,Authentication Parameter Name\n"+
			"GB,Example Bikes,\"Oldtown, GB\",near,https://example.org,%[1]s/near/gbfs.json,3.0,,,\nGB,Far Bikes,Farville,far,,%[1]s/far/gbfs.json,2.3,,,\nGB,Key Bikes,Oldtown,key,,%[1]s/key/gbfs.json,2.3,x,1,k\n", base)
	case "/towns.zip":
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		f, _ := z.Create("towns.txt")
		fmt.Fprint(f, "1\tOldtown\tOldtown\t\t51.5\t-0.1\tP\tPPL\tGB\t\tENG\n2\tFarville\tFarville\t\t57\t-3\tP\tPPL\tGB\t\tSCT\n")
		z.Close()
		rw.Write(b.Bytes())
	case "/near/gbfs.json":
		fmt.Fprintf(rw, `{"data":{"feeds":[{"name":"station_information","url":"%[1]s/near/info"},{"name":"station_status","url":"%[1]s/near/status"},{"name":"vehicle_status","url":"%[1]s/near/vehicles"},{"name":"system_pricing_plans","url":"%[1]s/near/broken"}]}}`, base)
	case "/near/info":
		fmt.Fprint(rw, `{"data":{"stations":[{"station_id":"s1","name":"High Street","lat":51.5,"lon":-0.1,"capacity":10},{"station_id":"s2","name":"Outpost","lat":52.4,"lon":0.9}]}}`)
	case "/near/status":
		fmt.Fprintf(rw, `{"ttl":0,"data":{"stations":[{"station_id":"s1","num_vehicles_available":%d,"num_docks_available":3,"is_renting":true,"is_returning":true},{"station_id":"s2","num_vehicles_available":1}]}}`, w.bikes)
	case "/near/vehicles":
		fmt.Fprint(rw, `{"data":{"vehicles":[{"vehicle_id":"v1","lat":51.501,"lon":-0.101},{"vehicle_id":"v2","lat":51.5011,"lon":-0.1011}]}}`)
	default:
		http.NotFound(rw, r)
	}
}

func (w *world) count(path string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.calls[path]
}

func TestFollowsWhatIsInView(t *testing.T) {
	w := &world{calls: map[string]int{}, bikes: 4}
	srv := httptest.NewTLSServer(w)
	defer srv.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st)
	s.fetch = newFetcher(func(netip.Addr) bool { return true })
	s.fetch.client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	s.catalogueURL, s.townsURL = srv.URL+"/systems.csv", srv.URL+"/towns.zip"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Start(ctx)

	box := store.BBox{MinLon: -0.2, MinLat: 51.4, MaxLon: 0, MaxLat: 51.6}
	ask := func(user string, zoom float64) Answer {
		t.Helper()
		a, err := s.Watch(ctx, user, "client-1", box, zoom)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	events, stop := s.Subscribe("alice", "client-1")
	defer stop()
	other, stopOther := s.Subscribe("alice", "client-2") // same user, another page without the layer
	defer stopOther()
	a := ask("alice", 17)
	if !a.Loading {
		t.Error("the first answer doesn't say that more follows")
	}
	for deadline := time.After(30 * time.Second); a.Loading || len(a.Stations) == 0; a = ask("alice", 17) {
		select {
		case <-events:
		case <-deadline:
			t.Fatalf("nothing arrived: %+v", a)
		}
	}
	if len(a.Stations) != 1 || a.Stations[0].Vehicles != 4 || *a.Stations[0].Docks != 3 || len(a.Vehicles) != 2 || len(a.Groups) != 0 {
		t.Errorf("answer: %+v", a)
	}
	if g := ask("bob", 11); len(g.Groups) != 1 || g.Groups[0].Bikes != 6 || g.Groups[0].Stations != 1 || len(g.Stations) != 0 {
		t.Errorf("from afar: %+v", g)
	}
	if n := w.count("/near/status"); n != 1 {
		t.Errorf("two viewers, %d requests", n)
	}
	if w.count("/far/gbfs.json")+w.count("/key/gbfs.json") != 0 {
		t.Error("asked a system that isn't here, or that needs a key")
	}
	select {
	case <-other:
		t.Error("a page without the layer got news")
	default:
	}
	d, err := s.Details("near", "s1", "")
	if err != nil || d.Station == nil || d.Station.Capacity != 10 || d.System.Name != "Example Bikes" {
		t.Errorf("details: %+v %v", d, err)
	}
	if _, err := s.Details("near", "", "gone"); err != store.ErrNotFound {
		t.Errorf("a vehicle that left: %v", err)
	}

	// The area is remembered as what the feeds say: both stations, not what lies between.
	known, _, err := st.MobilityNear(ctx, tileOf(52.4, 0.9, store.MobilityZoom), tileOf(52.4, 0.9, store.MobilityZoom))
	if err != nil || len(known) != 1 {
		t.Errorf("outpost: %v %v", known, err)
	}
	mid := tileOf(51.95, 0.4, store.MobilityZoom)
	if known, _, _ = st.MobilityNear(ctx, mid, mid); len(known) != 0 {
		t.Errorf("between the stations: %v", known)
	}
}

func TestChanges(t *testing.T) {
	old := &system{vehicles: []vehicle{{ID: "a", Kind: kindBike, Lat: 1, Lon: 1}, {ID: "b", Kind: kindBike, Lat: 2, Lon: 2}}}
	now := &system{vehicles: []vehicle{{ID: "renamed", Kind: kindBike, Lat: 1, Lon: 1}, {ID: "b", Kind: kindBike, Lat: 3, Lon: 3}}}
	if c := changes(old, now); len(c) != 2 {
		t.Errorf("one bike moved, another only got a new id: %v", c)
	}
}

func TestStopsWithoutViewers(t *testing.T) {
	s := New(nil)
	m := &system{loaded: true, running: true, tiles: map[store.XY]bool{{X: 1, Y: 1}: true}}
	s.systems[1] = m
	s.run(m) // returns, because no view sees it
	if m.running {
		t.Error("still running without a viewer")
	}
}

func TestSlowsDownWhenAskedTo(t *testing.T) {
	n := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n++; n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	s := New(nil)
	s.fetch = newFetcher(func(netip.Addr) bool { return true })
	s.fetch.client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	b, err := s.download(srv.URL + "/feed")
	if err != nil || string(b) != "ok" || n != 2 {
		t.Errorf("%q %v after %d requests", b, err, n)
	}
	for _, h := range s.hosts {
		if h.gap <= hostGap {
			t.Error("the next requests come as fast as before")
		}
	}
}
