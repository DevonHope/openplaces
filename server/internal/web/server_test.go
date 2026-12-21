package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"openplaces/internal/importer"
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
	s, err := New(cfg, st)
	if err != nil {
		t.Fatal(err)
	}
	return s, s.Handler()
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
	if w := get("/api/v1/places/in-bbox?bbox=-2,51,1,52"); w.Code != 400 {
		t.Fatalf("3-degree bbox allowed: %d", w.Code)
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
