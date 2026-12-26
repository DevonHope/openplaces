package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

func TestSync(t *testing.T) {
	s, h := setup(t)
	tok := newToken(t, s, "alice")
	call := func(query string) (int, []string) {
		r := httptest.NewRequest("GET", "/api/v1/sync"+query, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, strings.Split(strings.TrimSpace(w.Body.String()), "\n")
	}
	type end struct {
		After string
		More  *bool
	}
	seen, after := 0, ""
	for range 100 {
		code, lines := call("?limit=1&after=" + url.QueryEscape(after))
		var e end
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &e); code != 200 || err != nil || e.After == "" || e.More == nil {
			t.Fatalf("%d %v %q", code, err, lines)
		}
		seen, after = seen+len(lines)-1, e.After
		if !*e.More {
			break
		}
	}
	st, _ := s.st.Stats(context.Background())
	if seen != st.Places || seen == 0 {
		t.Errorf("got %d of %d places", seen, st.Places)
	}
	if code, lines := call("?after=" + url.QueryEscape(after)); code != 200 || len(lines) != 1 {
		t.Errorf("nothing changed, but: %d %q", code, lines)
	}
	if code, _ := call("?after=somewhere-else"); code != 410 {
		t.Errorf("another database: %d", code)
	}
	if code, _ := call("?limit=0"); code != 400 {
		t.Errorf("limit 0: %d", code)
	}
}

func TestServiceAPI(t *testing.T) {
	s, h := setup(t)
	svc := s.ServiceHandler()
	key, err := s.st.CreateServiceKey(context.Background(), "dashboard")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.CreateServiceKey(context.Background(), "dashboard"); !errors.Is(err, store.ErrNameTaken) {
		t.Errorf("same name twice: %v", err)
	}
	do := func(h http.Handler, method, path, header, value string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set(header, value)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	get := func(path string) (int, map[string]any) { return do(svc, "GET", path, "X-Api-Key", key) }

	// Its keys open nothing else, and nobody else's open it.
	if c, _ := do(h, "GET", "/api/v1/places/search?q=x", "Authorization", "Bearer "+key); c != 401 {
		t.Errorf("a service key in the app's API: %d", c)
	}
	if c, _ := do(svc, "GET", "/v1/stats", "Authorization", "Bearer "+newToken(t, s, "alice")); c != 401 {
		t.Errorf("a phone's token in the service API: %d", c)
	}
	if c, _ := do(svc, "GET", "/v1/stats", "X", ""); c != 401 {
		t.Errorf("no key: %d", c)
	}
	r := httptest.NewRequest("GET", "http://dashboard.example.org:6221/v1/guide", nil)
	w := httptest.NewRecorder()
	if svc.ServeHTTP(w, r); w.Code != 200 || strings.Contains(w.Body.String(), "{{") || !strings.Contains(w.Body.String(), "http://dashboard.example.org:6221/v1/stats") {
		t.Errorf("guide: %d", w.Code)
	}
	for path, params := range queryParams() {
		if c, b := get("/v1" + path + "?categry=parks"); c != 400 || !strings.Contains(fmt.Sprint(b["error"]), params[0]) {
			t.Errorf("a misspelled parameter of %s: %d %v", path, c, b)
		}
	}
	if c, _ := do(svc, "GET", "/v1/openapi.json", "X", ""); c != 200 {
		t.Errorf("the description needs a key: %d", c)
	}
	for _, path := range []string{"/v1/lists", "/v1/places/1/contributions", "/v1/me", "/api/v1/config", "/admin"} {
		if c, _ := get(path); c != 404 {
			t.Errorf("%s: %d", path, c)
		}
	}
	if c, _ := do(svc, "DELETE", "/v1/regions/1", "X-Api-Key", key); c != 404 {
		t.Errorf("delete: %d", c)
	}

	// Complete, page by page.
	st, _ := s.st.Stats(context.Background())
	seen, after := map[float64]bool{}, "0"
	for range 100 {
		c, page := get("/v1/places?limit=2&after=" + after)
		if c != 200 {
			t.Fatal(c, page)
		}
		for _, p := range page["places"].([]any) {
			seen[p.(map[string]any)["id"].(float64)] = true
		}
		if page["after"] == nil {
			break
		}
		after = strconv.Itoa(int(page["after"].(float64)))
	}
	if len(seen) != st.Places || st.Places == 0 {
		t.Errorf("%d of %d places", len(seen), st.Places)
	}
	// The nearest first.
	one := getOne(t, s)
	c, page := get(fmt.Sprintf("/v1/places?near=%f,%f&radius_km=50", one.Lat, one.Lon))
	list, _ := page["places"].([]any)
	if c != 200 || len(list) == 0 || list[0].(map[string]any)["distanceKm"].(float64) > 0.01 {
		t.Fatalf("near: %d %v", c, page)
	}
	for i := 1; i < len(list); i++ {
		if list[i].(map[string]any)["distanceKm"].(float64)+0.05 < list[i-1].(map[string]any)["distanceKm"].(float64) {
			t.Error("not by distance")
		}
	}
	for _, q := range []string{"near=1,2&bbox=1,2,3,4", "near=x", "near=1,2&radius_km=51", "limit=0", "min_rating=9", "since=yesterday", "after=-1", "bbox=1"} {
		if c, _ := get("/v1/places?" + q); c != 400 {
			t.Errorf("%s: %d", q, c)
		}
	}
	// What the description lists is there.
	var doc struct{ Paths map[string]map[string]any }
	if err := json.Unmarshal(openAPI, &doc); err != nil || len(doc.Paths) < 15 {
		t.Fatal(err, len(doc.Paths))
	}
	for path, methods := range doc.Paths {
		for m := range methods {
			c, out := do(svc, strings.ToUpper(m), "/v1"+strings.NewReplacer("{id}", "1", "{z}", "12", "{x}", "1", "{y}", "1").Replace(path), "X-Api-Key", key)
			if msg, _ := out["error"].(string); c == 401 || strings.HasPrefix(msg, "no such endpoint") {
				t.Errorf("%s %s: %d %s", m, path, c, msg)
			}
		}
	}
}

func getOne(t *testing.T, s *Server) store.Place {
	t.Helper()
	ps, err := s.st.List(context.Background(), store.Filter{Limit: 1})
	if err != nil || len(ps) != 1 {
		t.Fatal(err, len(ps))
	}
	return ps[0]
}
