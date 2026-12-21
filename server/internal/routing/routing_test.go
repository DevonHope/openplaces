package routing

import (
	"archive/tar"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeRouter answers like Valhalla. It keeps the last request.
func fakeRouter(t *testing.T, status int, answer string) (*Router, *map[string]any) {
	t.Helper()
	last := map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		clear(last)
		json.Unmarshal(b, &last)
		if r.URL.Path == "/status" {
			return
		}
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "active.json"), []byte(`{"graph":"G1","port":`+port+`}`), 0o600)
	return New(dir, host), &last
}

// encode writes a line the way Valhalla does.
func encode(l []Point) string {
	var b strings.Builder
	var lat, lon int64
	put := func(v int64) {
		v <<= 1
		if v < 0 {
			v = ^v
		}
		for ; v >= 32; v >>= 5 {
			b.WriteByte(byte(v&31|32) + 63)
		}
		b.WriteByte(byte(v) + 63)
	}
	for _, p := range l {
		y, x := int64(math.Round(p[1]*1e6)), int64(math.Round(p[0]*1e6))
		put(y - lat)
		put(x - lon)
		lat, lon = y, x
	}
	return b.String()
}

var london = []Point{{-0.1276, 51.5072}, {-0.1276, 51.5100}, {-0.1200, 51.5100}}

func TestLine(t *testing.T) {
	got, err := decodeLine(encode(london))
	if err != nil || len(got) != 3 {
		t.Fatal(got, err)
	}
	for i := range got {
		if Metres(got[i], london[i]) > 0.2 {
			t.Errorf("%v became %v", london[i], got[i])
		}
	}
	for _, bad := range []string{"_", "_p~iF~ps|U_", strings.Repeat("~", 30)} {
		if _, err := decodeLine(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func answer(line string) string {
	return `{"trip":{"legs":[{"shape":` + strconv.Quote(line) + `,"elevation":[10,10.5,30,29,5],"elevation_interval":30,
		"summary":{"length":2,"time":125.4},"maneuvers":[
		{"type":1,"instruction":"Head north.","begin_shape_index":0,"length":1,"time":60,"street_names":["Example Road"]},
		{"type":20,"instruction":"Take exit 4.","verbal_pre_transition_instruction":"Exit 4","begin_shape_index":1,"length":1,"time":65,
		 "sign":{"exit_number_elements":[{"text":"4"}],"exit_toward_elements":[{"text":"Springfield"}]},"lanes":[{"directions":2},{"directions":66,"valid":64,"active":64}]},
		{"type":4,"instruction":"You have arrived.","begin_shape_index":99,"length":0,"time":0}]}],
		"summary":{"length":2,"time":125.4,"has_toll":true}}}`
}

func TestDirections(t *testing.T) {
	r, asked := fakeRouter(t, 200, answer(encode(london)))
	stops := []Stop{{Lat: 51.5072, Lon: -0.1276}, {Lat: 51.51, Lon: -0.12}}
	got, err := r.Directions(context.Background(), Request{Stops: stops, Mode: "bike", Avoid: []string{"tolls", "ferries"}, Hills: "avoid", Miles: true, Alternatives: 2, Language: "en-US"})
	if err != nil {
		t.Fatal(err)
	}
	rt := got[0]
	if rt.Distance != 3219 || rt.Duration != 125 || !rt.Has.Tolls || len(rt.Legs) != 1 {
		t.Errorf("route: %+v", rt)
	}
	st := rt.Legs[0].Steps
	if st[1].Kind != "exit-right" || strings.Join(st[1].Signs, " ") != "4 Springfield" || st[1].Spoken.Before != "Exit 4" || st[0].Spoken != nil || st[1].Lat != 51.51 {
		t.Errorf("step: %+v", st[1])
	}
	if l := st[1].Lanes; len(l) != 2 || l[0].Allowed || !l[1].Recommended || strings.Join(l[1].Directions, " ") != "straight right" {
		t.Errorf("lanes: %+v", l)
	}
	if st[2].At != 2 {
		t.Errorf("an index beyond the line gave %d", st[2].At)
	}
	if e := rt.Elevation; e == nil || e.Climb != 20 || e.Descent != 25 || len(e.Heights) != 5 {
		t.Errorf("elevation: %+v", e)
	}
	options := (*asked)["costing_options"].(map[string]any)["bicycle"].(map[string]any)
	if options["use_ferry"] != 0.0 || options["use_hills"] != 0.0 || options["use_tolls"] != nil || (*asked)["alternates"] != 2.0 {
		t.Errorf("asked: %v", *asked)
	}

	// The road used is far from where somebody wants to go.
	stops[1].Lat = 51.6
	var none NoRoute
	if _, err := r.Directions(context.Background(), Request{Stops: stops, Mode: "car"}); !errors.As(err, &none) {
		t.Errorf("far from any road: %v", err)
	}
}

func TestErrors(t *testing.T) {
	stops := []Stop{{Lat: 51.5072, Lon: -0.1276}, {Lat: 51.51, Lon: -0.12}}
	r, _ := fakeRouter(t, 400, `{"error_code":442,"error":"No path could be found for input"}`)
	var none NoRoute
	if _, err := r.Directions(context.Background(), Request{Stops: stops, Mode: "car"}); !errors.As(err, &none) {
		t.Errorf("no path: %v", err)
	}
	if !r.Available(context.Background()) {
		t.Error("the router answers, so it is available")
	}
	r = New(t.TempDir(), "router.invalid")
	if _, err := r.Directions(context.Background(), Request{Stops: stops, Mode: "car"}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("no road data: %v", err)
	}
	if r.Available(context.Background()) {
		t.Error("available without road data")
	}
}

func TestPasses(t *testing.T) {
	rt := Route{line: london}
	north := Edge{Middle: Point{-0.1276, 51.5085}, Bearing: 0}
	if !rt.Passes(north) {
		t.Error("on the way")
	}
	if rt.Passes(Edge{Middle: north.Middle, Bearing: 180}) {
		t.Error("the other direction of the street")
	}
	if rt.Passes(Edge{Middle: Point{-0.1277, 51.5085}, Bearing: 0}) {
		t.Error("a parallel street 7 m away")
	}
	if rt.Passes(Edge{Middle: north.Middle, Bearing: 90}) {
		t.Error("a street crossing over")
	}
}

func TestLanguage(t *testing.T) {
	for in, want := range map[string]string{"": "en-US", "en-gb": "en-GB", "en-CA": "en-US", "fr-CA": "fr-FR", "pt": "pt-BR", "xx": "en-US", "f": "en-US"} {
		if got := Language(in); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
}

// trafficFile writes the skeleton Valhalla makes: one tile with some edges.
func trafficFile(t *testing.T, r *Router, name string, version uint32, edges int) string {
	t.Helper()
	dir := filepath.Join(r.dir, "graphs", "G1")
	os.MkdirAll(dir, 0o700)
	body := make([]byte, tileHeader+8*edges)
	binary.LittleEndian.PutUint64(body, 1|47980<<3)
	binary.LittleEndian.PutUint32(body[16:], uint32(edges))
	binary.LittleEndian.PutUint32(body[20:], version)
	for i := range edges {
		binary.LittleEndian.PutUint64(body[tileHeader+8*i:], math.MaxUint64) // left over from before
	}
	path := filepath.Join(dir, "traffic.tar")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := tar.NewWriter(f)
	w.WriteHeader(&tar.Header{Name: "index.bin", Size: 5, Mode: 0o600})
	w.Write([]byte("index"))
	w.WriteHeader(&tar.Header{Name: name, Size: int64(len(body)), Mode: 0o600})
	w.Write(body)
	w.Close()
	return path
}

func TestTraffic(t *testing.T) {
	r := New(t.TempDir(), "x")
	path := trafficFile(t, r, "1/047/980.gph", 3, 10)
	tr, err := r.OpenTraffic("G1")
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	edge := uint64(1 | 47980<<3 | 7<<25)
	at := func(i int) uint64 {
		b, _ := os.ReadFile(path)
		return binary.LittleEndian.Uint64(b[3*512+tileHeader+8*i:])
	}
	if at(7) != 0 || at(0) != 0 || at(9) != 0 {
		t.Error("old values were kept")
	}
	if err := tr.Set(edge, Closed); err != nil || at(7) != 255<<28 {
		t.Errorf("closed: %x %v", at(7), err)
	}
	if err := tr.Set(edge, Slow(60)); err != nil || at(7) != 255<<28|30<<7|30 {
		t.Errorf("slow: %x %v", at(7), err)
	}
	if at(6) != 0 || at(8) != 0 {
		t.Error("a neighbour was changed")
	}
	if tr.Set(1|47980<<3|10<<25, Closed) == nil || tr.Set(2|47980<<3, Closed) == nil {
		t.Error("an edge outside the file was accepted")
	}
	for _, bad := range []struct {
		name    string
		version uint32
	}{{"1/047/981.gph", 3}, {"1/047/980.gph", 4}, {"../x.gph", 3}} {
		trafficFile(t, r, bad.name, bad.version, 10)
		if _, err := r.OpenTraffic("G1"); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	if _, err := r.OpenTraffic("../G1"); err == nil {
		t.Error("a path was accepted as a name")
	}
}
