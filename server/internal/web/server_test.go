package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"openplaces/internal/collect"
	"openplaces/internal/importer"
	"openplaces/internal/scrape"
	"openplaces/internal/store"
)

const proxyIP = "192.0.2.10" // the only address allowed to assert a signed-in user

func setup(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := importer.ImportFile(context.Background(), st, "../importer/testdata/full.jsonl"); err != nil {
		t.Fatal(err)
	}
	cfg := Config{DataDir: dir, PublicURL: "https://maps.example.org", AuthProxies: []string{proxyIP},
		UserHeader: "X-Forwarded-Preferred-Username", GroupsHeader: "X-Forwarded-Groups",
		MapStyleURL: "https://tiles.example.org/style.json", DefaultZoom: 12}
	s, err := New(cfg, st, collect.New(st, fakeRunner{}))
	if err != nil {
		t.Fatal(err)
	}
	return s, s.Handler()
}

// fakeRunner is a collector that finds one made-up place for every search.
type fakeRunner struct{}

func (fakeRunner) Available(context.Context) bool { return true }
func (fakeRunner) Run(_ context.Context, j scrape.Job) ([]byte, error) {
	return []byte(`[{"input_id":"0","title":"Made-up Ramen","place_id":"LIVE1","latitude":51.5,"longitude":-0.12}]`), nil
}

func do(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func asUser(r *http.Request, user string) *http.Request {
	r.RemoteAddr = proxyIP + ":4180"
	r.Header.Set("X-Forwarded-Preferred-Username", user)
	return r
}

func newToken(t *testing.T, s *Server, user string) string {
	t.Helper()
	tok, err := s.st.CreateToken(context.Background(), user, "test")
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestPortalNeedsTheSignInProxy(t *testing.T) {
	_, h := setup(t)
	// Identity header from anywhere but the proxy is refused.
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "198.51.100.7:5555"
	r.Header.Set("X-Forwarded-Preferred-Username", "admin")
	if w := do(h, r); w.Code != http.StatusForbidden {
		t.Fatalf("spoofed header: got %d", w.Code)
	}
	// From the proxy but with no user: not signed in.
	r = httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = proxyIP + ":4180"
	if w := do(h, r); w.Code != http.StatusUnauthorized {
		t.Fatalf("no user: got %d", w.Code)
	}
	w := do(h, asUser(httptest.NewRequest("GET", "/", nil), "alice"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Connect your phone") {
		t.Fatalf("home: %d %s", w.Code, w.Body.String())
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf("missing CSP: %q", csp)
	}
}

func TestAPIIgnoresIdentityHeaders(t *testing.T) {
	_, h := setup(t)
	// Even from the proxy, the API wants a device token, not a header.
	r := asUser(httptest.NewRequest("GET", "/api/v1/config", nil), "alice")
	if w := do(h, r); w.Code != http.StatusUnauthorized {
		t.Fatalf("header-only API call: got %d", w.Code)
	}
	r = httptest.NewRequest("GET", "/api/v1/config", nil)
	r.Header.Set("Authorization", "Bearer op_notarealtoken")
	if w := do(h, r); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad token: got %d", w.Code)
	}
}

func TestAPIWithToken(t *testing.T) {
	s, h := setup(t)
	tok := newToken(t, s, "alice")
	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		return do(h, r)
	}
	var me map[string]string
	w := get("/api/v1/me")
	json.Unmarshal(w.Body.Bytes(), &me)
	if w.Code != 200 || me["user"] != "alice" {
		t.Fatalf("me: %d %s", w.Code, w.Body)
	}
	var cfg map[string]any
	w = get("/api/v1/config")
	json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg["placeCount"].(float64) != 3 || cfg["app"] != nil || cfg["mapStyleUrl"] != "https://tiles.example.org/style.json" {
		t.Fatalf("config: %s", w.Body)
	}
	var sr struct{ Places []store.Summary }
	w = get("/api/v1/places/search?q=pizza&lat=51.5&lon=-0.12")
	json.Unmarshal(w.Body.Bytes(), &sr)
	if w.Code != 200 || len(sr.Places) != 1 || sr.Places[0].Name != "Pizzeria Uno Due" {
		t.Fatalf("search: %d %s", w.Code, w.Body)
	}
	w = get("/api/v1/places/" + jsonID(sr.Places[0].ID))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"categories":["Pizza restaurant","Italian restaurant"]`) {
		t.Fatalf("place: %d %s", w.Code, w.Body)
	}
	if w := get("/api/v1/places/999999"); w.Code != 404 {
		t.Fatalf("missing place: %d", w.Code)
	}
	if w := get("/api/v1/places/in-bbox?bbox=-180,-90,180,90"); w.Code != 200 || !strings.Contains(w.Body.String(), "Pizzeria Uno Due") {
		t.Fatalf("whole world: %d %s", w.Code, w.Body)
	}
	var bb struct {
		Places    []store.Summary
		Truncated bool
	}
	w = get("/api/v1/places/in-bbox?bbox=-0.3,51.4,-0.05,51.6&limit=2")
	json.Unmarshal(w.Body.Bytes(), &bb)
	if len(bb.Places) != 2 || !bb.Truncated || bb.Places[0].Name != "Café Lumière" {
		t.Fatalf("in-bbox: %s", w.Body)
	}
	if w := get("/api/v1/places/search?q="); w.Code != 400 {
		t.Fatalf("empty q: %d", w.Code)
	}
	if w := get("/api/v1/app/apk"); w.Code != 404 {
		t.Fatalf("apk before publish: %d", w.Code)
	}
}

func jsonID(id int64) string { b, _ := json.Marshal(id); return string(b) }

func TestPublishedAPKIsOffered(t *testing.T) {
	s, h := setup(t)
	d := filepath.Join(s.cfg.DataDir, "downloads")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "openplaces.apk"), []byte("PK fake apk"), 0o644)
	os.WriteFile(filepath.Join(d, "info.json"), []byte(`{"versionName":"0.1.0","versionCode":1,"size":11,"sha256":"abc"}`), 0o644)
	tok := newToken(t, s, "bob")
	r := httptest.NewRequest("GET", "/api/v1/config", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	if w := do(h, r); !strings.Contains(w.Body.String(), `"downloadPath":"/api/v1/app/apk"`) {
		t.Fatalf("config app: %s", w.Body)
	}
	w := do(h, asUser(httptest.NewRequest("GET", "/download/openplaces.apk", nil), "bob"))
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/vnd.android.package-archive" {
		t.Fatalf("download: %d %v", w.Code, w.Header())
	}
	if w := do(h, asUser(httptest.NewRequest("GET", "/", nil), "bob")); !strings.Contains(w.Body.String(), "Download OpenPlaces 0.1.0") {
		t.Fatal("home page does not offer the APK")
	}
}

func TestTokenFormNeedsSameOrigin(t *testing.T) {
	s, h := setup(t)
	form := url.Values{"name": {"Pixel"}}.Encode()
	post := func(origin string) *httptest.ResponseRecorder {
		r := asUser(httptest.NewRequest("POST", "/tokens", strings.NewReader(form)), "carol")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		return do(h, r)
	}
	if w := post("https://evil.example.net"); w.Code != http.StatusForbidden {
		t.Fatalf("cross-site post: %d", w.Code)
	}
	if w := post(""); w.Code != http.StatusForbidden {
		t.Fatalf("post without origin: %d", w.Code)
	}
	if w := post("null"); w.Code != http.StatusForbidden {
		t.Fatalf("post with Origin: null: %d", w.Code)
	}
	// Browsers only send the real Origin on our own form posts if the referrer
	// policy allows it for same-origin requests (no-referrer makes it "null").
	page := do(h, asUser(httptest.NewRequest("GET", "/", nil), "carol"))
	if rp := page.Header().Get("Referrer-Policy"); rp != "same-origin" {
		t.Fatalf("Referrer-Policy = %q, want same-origin", rp)
	}
	w := post("https://maps.example.org")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("same-origin post: %d", w.Code)
	}
	tok := regexp.MustCompile(`op_[A-Za-z0-9_-]{43}`).FindString(w.Body.String())
	if tok == "" || !strings.Contains(w.Body.String(), "openplaces://connect?server=https%3A%2F%2Fmaps.example.org&amp;token=") {
		t.Fatalf("token page: %s", w.Body)
	}
	if got, err := s.st.CheckToken(context.Background(), tok); err != nil || got.User != "carol" || got.Name != "Pixel" {
		t.Fatalf("token not stored for carol: %+v %v", got, err)
	}
}

func TestRateLimit(t *testing.T) {
	s, h := setup(t)
	tok := newToken(t, s, "dave")
	var last int
	for i := 0; i < 80; i++ {
		r := httptest.NewRequest("GET", "/api/v1/me", nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := do(h, r)
		last = w.Code
		if last == http.StatusTooManyRequests {
			if w.Header().Get("Retry-After") == "" {
				t.Fatal("429 without Retry-After")
			}
			return
		}
	}
	t.Fatalf("80 rapid requests never limited (last %d)", last)
}

func TestLiveSearchAndRegions(t *testing.T) {
	s, h := setup(t)
	tok := newToken(t, s, "alice")
	call := func(token, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		return do(h, r)
	}
	if w := call(tok, "POST", "/api/v1/places/search/live", `{"q":"ramen","lat":51.5,"lon":-0.12}`); w.Code != 200 || !strings.Contains(w.Body.String(), "Made-up Ramen") {
		t.Fatalf("live: %d %s", w.Code, w.Body)
	}
	if w := call(tok, "POST", "/api/v1/places/search/live", `{"q":"ramen"}`); w.Code != 400 {
		t.Fatalf("live without position: %d", w.Code)
	}
	w := call(tok, "POST", "/api/v1/regions", `{"name":"Old Town","bbox":[-0.13,51.49,-0.10,51.51],"details":true}`)
	var reg store.Region
	json.Unmarshal(w.Body.Bytes(), &reg)
	if w.Code != 201 || reg.Status != "queued" || reg.ID == 0 {
		t.Fatalf("add region: %d %s", w.Code, w.Body)
	}
	path := "/api/v1/regions/" + jsonID(reg.ID)
	w = call(tok, "GET", path+"/places", "")
	lines := strings.Split(strings.TrimSpace(w.Body.String()), "\n")
	var p store.Place
	if w.Code != 200 || json.Unmarshal([]byte(lines[0]), &p) != nil || p.Name == "" {
		t.Fatalf("region places: %d %s", w.Code, w.Body)
	}
	other := newToken(t, s, "mallory")
	if a, b := call(other, "GET", path+"/places", "").Code, call(other, "DELETE", path, "").Code; a != 404 || b != 404 {
		t.Fatalf("another user reached the region: %d %d", a, b)
	}
	if w := call(tok, "POST", "/api/v1/regions", `{"name":"Huge","bbox":[-2,51,2,52]}`); w.Code != 400 {
		t.Fatalf("huge region: %d", w.Code)
	}
	if w := call(tok, "DELETE", path, ""); w.Code != 204 {
		t.Fatalf("delete: %d", w.Code)
	}
}

func TestWebViewNeedsSameOrigin(t *testing.T) {
	_, h := setup(t)
	for origin, want := range map[string]int{"https://evil.example.net": 403, "https://maps.example.org": 200} {
		r := asUser(httptest.NewRequest("POST", "/web/api/v1/view", strings.NewReader(`{"bbox":[-0.128,51.503,-0.124,51.505]}`)), "carol")
		r.Header.Set("Origin", origin)
		if w := do(h, r); w.Code != want || (want == 200 && !strings.Contains(w.Body.String(), `"collecting"`)) {
			t.Fatalf("%s: %d %s", origin, w.Code, w.Body)
		}
	}
}

func TestEventStream(t *testing.T) {
	s, h := setup(t)
	srv := httptest.NewServer(h)
	defer srv.Close()
	r, _ := http.NewRequest("GET", srv.URL+"/api/v1/events", nil)
	r.Header.Set("Authorization", "Bearer "+newToken(t, s, "alice"))
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b := make([]byte, 9)
	if _, err := io.ReadFull(resp.Body, b); err != nil || string(b) != ": hello\n\n" || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("%q %v", b, err)
	}
}

func TestEventStreamsEnd(t *testing.T) {
	s, h := setup(t)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the streams, for which it would wait
	open := func(token string) io.ReadCloser {
		t.Helper()
		r, _ := http.NewRequest("GET", srv.URL+"/api/v1/events", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if _, err := io.ReadFull(resp.Body, make([]byte, 9)); err != nil {
			t.Fatal(err)
		}
		return resp.Body
	}
	ended := func(b io.Reader) bool {
		done := make(chan struct{})
		go func() { io.Copy(io.Discard, b); close(done) }()
		select {
		case <-done:
			return true
		case <-time.After(300 * time.Millisecond):
			return false
		}
	}
	lost, kept, other := newToken(t, s, "alice"), newToken(t, s, "alice"), newToken(t, s, "bob")
	a, b, c := open(lost), open(kept), open(other)
	tokens, err := s.st.ListTokens(context.Background(), "alice")
	if err != nil || len(tokens) != 2 {
		t.Fatal(tokens, err)
	}
	r := asUser(httptest.NewRequest("POST", "/tokens/"+strconv.FormatInt(tokens[1].ID, 10)+"/revoke", nil), "alice")
	r.Header.Set("Origin", "https://maps.example.org")
	if w := do(h, r); w.Code != http.StatusSeeOther {
		t.Fatalf("revoke: %d %s", w.Code, w.Body)
	}
	if !ended(a) {
		t.Error("a revoked phone still listens")
	}
	if ended(b) || ended(c) {
		t.Error("another phone was cut off")
	}
	var second io.Reader
	for i := range maxStreams { // with b one too many
		x := open(kept)
		if i == 0 {
			second = x
		}
	}
	if !ended(b) || ended(second) || ended(c) {
		t.Error("only the oldest should end")
	}
}

func TestProxyAddressesAreLookedUpAgain(t *testing.T) {
	p := newProxyAllowList([]string{"auth"})
	now := "192.0.2.1"
	p.lookup = func(context.Context, string) ([]string, error) { return []string{now}, nil }
	if !p.allowed("192.0.2.1:1") || p.allowed("192.0.2.2:1") {
		t.Fatal("first look")
	}
	now = "192.0.2.2" // the proxy restarted, and another container got its address
	p.at = p.at.Add(-6 * time.Second)
	if !p.allowed("192.0.2.2:1") || p.allowed("192.0.2.1:1") {
		t.Error("the new address")
	}
	now = "192.0.2.3"
	p.at = p.at.Add(-2 * time.Minute)
	if p.allowed("192.0.2.2:1") {
		t.Error("an old address is trusted for ever")
	}
}
