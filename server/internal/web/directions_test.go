package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openplaces/internal/routing"
)

func post(h http.Handler, path, user, body string) *httptest.ResponseRecorder {
	r := asUser(httptest.NewRequest("POST", path, strings.NewReader(body)), user)
	r.Header.Set("Origin", "https://maps.example.org")
	return do(h, r)
}

func TestDirectionsWithoutARouter(t *testing.T) {
	_, h := setup(t)
	if w := do(h, asUser(httptest.NewRequest("GET", "/web/api/v1/config", nil), "alice")); !strings.Contains(w.Body.String(), `"directions":null`) || !strings.Contains(w.Body.String(), `"trafficColors":null`) {
		t.Error(w.Body)
	}
	two := `{"mode":"car","points":[{"lat":51.5,"lon":-0.12},{"lat":51.6,"lon":-0.12}]}`
	if w := post(h, "/web/api/v1/directions", "alice", two); w.Code != 503 {
		t.Error(w.Code, w.Body)
	}
	if w := do(h, asUser(httptest.NewRequest("GET", "/web/api/v1/closures?bbox=0,50,1,51", nil), "alice")); w.Code != 503 {
		t.Error(w.Code)
	}
	r := asUser(httptest.NewRequest("POST", "/web/api/v1/directions", strings.NewReader(two)), "alice")
	r.Header.Set("Origin", "https://evil.example.com")
	if w := do(h, r); w.Code != 403 {
		t.Error("another site may ask:", w.Code)
	}
	if w := do(h, httptest.NewRequest("POST", "/api/v1/directions", strings.NewReader(two))); w.Code != 401 {
		t.Error("without a token:", w.Code)
	}
}

func TestDirectionsInput(t *testing.T) {
	s, h := setup(t)
	s.trips = newLimiter(1, 1000)
	a, b := `{"lat":51.5,"lon":-0.12}`, `{"lat":51.6,"lon":-0.12}`
	for body, want := range map[string]string{
		`{"mode":"plane","points":[` + a + `,` + b + `]}`:                         "mode",
		`{"mode":"car","points":[` + a + `]}`:                                     "2-10",
		`{"mode":"car","points":[` + strings.Repeat(a+`,`, 10) + b + `]}`:         "2-10",
		`{"mode":"car","points":[` + a + `,` + a + `]}`:                           "same place",
		`{"mode":"car","points":[` + a + `,{"lat":91,"lon":0}]}`:                  "valid lat",
		`{"mode":"car","points":[` + a + `,{"lat":51}]}`:                          "valid lat",
		`{"mode":"car","points":[` + a + `,{"placeId":999999}]}`:                  "exist",
		`{"mode":"car","points":[` + a + `,{"placeId":1,"lat":1,"lon":1}]}`:       "either",
		`{"mode":"walk","points":[` + a + `,{"lat":55,"lon":-3}]}`:                "too far",
		`{"mode":"car","points":[` + a + `,` + b + `],"avoid":["cities"]}`:        "avoid",
		`{"mode":"car","points":[` + a + `,` + b + `],"avoid":["tolls","tolls"]}`: "avoid",
		`{"mode":"car","points":[` + a + `,` + b + `],"alternatives":3}`:          "0-2",
		`{"mode":"bike","points":[` + a + `,` + b + `],"hills":"many"}`:           "hills",
		`{"mode":"car","points":[` + a + `,` + b + `],"units":"furlongs"}`:        "units",
		`{"mode":"car","points":` + strings.Repeat("[", 9000) + `}`:               "JSON",
	} {
		if w := post(h, "/web/api/v1/directions", "alice", body); w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%.80s: %d %s", body, w.Code, w.Body)
		}
	}
	s.trips = newLimiter(0.001, 2)
	for i, want := range []int{400, 400, 429} {
		if w := post(h, "/web/api/v1/directions", "bob", `{}`); w.Code != want {
			t.Errorf("request %d: %d", i, w.Code)
		}
	}
	if w := post(h, "/web/api/v1/directions", "carol", `{}`); w.Code != 400 {
		t.Error("one person's limit counts for another")
	}
}

func TestDirectionsAnswer(t *testing.T) {
	router := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/route" {
			io.WriteString(w, `{"trip":{"legs":[{"shape":"_}hfaB~odA_ibE?","summary":{"length":11,"time":600},"maneuvers":[{"type":1,"instruction":"Go.","begin_shape_index":0}]}],"summary":{"length":11,"time":600}}}`)
		}
	}))
	defer router.Close()
	s, h := setup(t)
	host, port, _ := strings.Cut(strings.TrimPrefix(router.URL, "http://"), ":")
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "active.json"), []byte(`{"graph":"G","port":`+port+`}`), 0o600)
	s.router = routing.New(dir, host)
	w := post(h, "/web/api/v1/directions", "alice", `{"mode":"car","points":[{"lat":51.5,"lon":-0.0356},{"lat":51.6,"lon":-0.0356}]}`)
	body := w.Body.String()
	for _, want := range []string{`"traffic":"none"`, `"avoidedClosures":[]`, `"crossedClosures":[]`, `"mode":"car"`, `"duration":600`, `"elevation":null`, `OpenStreetMap`} {
		if w.Code != 200 || !strings.Contains(body, want) {
			t.Fatalf("%d, no %s in %s", w.Code, want, body)
		}
	}
}

func TestTrafficTiles(t *testing.T) {
	const key = "example-key-0123456789"
	var asked []string
	status, cache := 200, "public, max-age=90"
	here := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.String())
		w.Header().Set("Cache-Control", cache)
		w.WriteHeader(status)
		io.WriteString(w, "\x89PNG\x0D\x0A\x1A\x0A...")
	}))
	defer here.Close()
	s, h := setup(t)
	get := func(path string) *httptest.ResponseRecorder {
		return do(h, asUser(httptest.NewRequest("GET", "/web/api/v1/traffic-colors/"+path, nil), "alice"))
	}
	if w := get("10/500/300"); w.Code != 404 {
		t.Error("without a key:", w.Code)
	}
	s.colours = newTrafficColours(Config{HereTiles: 3})
	s.colours.use(key)
	s.colours.address = here.URL
	w := get("10/500/300?at=5")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, max-age=90" || w.Header().Get("Content-Type") != "image/png" {
		t.Error(w.Code, w.Header())
	}
	if len(asked) != 1 || !strings.HasPrefix(asked[0], "/v3/flow/mc/10/500/300/png8?") || !strings.Contains(asked[0], "apiKey="+key) {
		t.Error(asked)
	}
	for _, bad := range []string{"3/1/1", "18/1/1", "10/1024/1", "10/-1/1", "10/a/1"} {
		if w := get(bad); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	cache = "no-store"
	if w := get("10/500/301"); w.Header().Get("Cache-Control") != "no-store" {
		t.Error(w.Header())
	}
	status = 401
	if w := get("10/500/302"); w.Code != 502 || strings.Contains(w.Body.String(), key) {
		t.Error(w.Code, w.Body)
	}
	if w := get("10/500/303"); w.Code != 503 || !strings.Contains(w.Body.String(), "used up") || len(asked) != 3 {
		t.Error("the allowance:", w.Code, w.Body, len(asked))
	}
	if w := do(h, asUser(httptest.NewRequest("GET", "/web/api/v1/config", nil), "alice")); strings.Contains(w.Body.String(), key) || !strings.Contains(w.Body.String(), "HERE") {
		t.Error(w.Body)
	}
}
