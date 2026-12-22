package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"openplaces/internal/store"
)

func TestAdminPageAndKey(t *testing.T) {
	s, _ := setup(t)
	s.contrib.admins = []string{"keepers"}
	h := s.Handler()
	const good, bad = "abcdefghijklmnopqrstuvwxyz-0123456789_WXYZ", "zyxwvutsrqponmlkjihgfedcba-0123456789_ABCD"
	here := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("apiKey") != good {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer here.Close()
	s.colours.address = here.URL
	call := func(method, path, groups, origin string, form url.Values) *httptest.ResponseRecorder {
		r := asUser(httptest.NewRequest(method, path, strings.NewReader(form.Encode())), "carol")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Forwarded-Groups", groups)
		r.Header.Set("Origin", origin)
		return do(h, r)
	}
	const site = "https://maps.example.org"
	key := func(k string) url.Values { return url.Values{"key": {k}} }
	for _, c := range []struct{ method, path, groups, origin string }{
		{"GET", "/admin", "users", site}, {"POST", "/admin/keys/here", "users", site}, {"POST", "/admin/jobs/osm", "", site},
		{"POST", "/admin/keys/here", "keepers", "https://evil.example.net"},
	} {
		if w := call(c.method, c.path, c.groups, c.origin, key(good)); w.Code != http.StatusForbidden {
			t.Errorf("%+v: %d", c, w.Code)
		}
	}
	// A phone's token never makes an admin, whatever headers come along.
	r := httptest.NewRequest("GET", "/admin", nil)
	r.Header.Set("Authorization", "Bearer "+newToken(t, s, "carol"))
	r.Header.Set("X-Forwarded-Groups", "keepers")
	if w := do(h, r); w.Code != http.StatusForbidden {
		t.Errorf("token on the admin page: %d", w.Code)
	}
	for _, k := range []string{"", "short", bad, "x\r\nHost: y-aaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		if w := call("POST", "/admin/keys/here", "keepers", site, key(k)); w.Code != http.StatusUnprocessableEntity || (len(k) > 9 && strings.Contains(w.Body.String(), k)) {
			t.Errorf("key %q: %d", k, w.Code)
		}
	}
	config := func() string {
		return do(h, asUser(httptest.NewRequest("GET", "/web/api/v1/config", nil), "dave")).Body.String()
	}
	if !strings.Contains(config(), `"trafficColors":null`) {
		t.Error("a refused key turned the layer on")
	}
	if w := call("POST", "/admin/keys/here", "keepers", site, key(" "+good+"\n")); w.Code != http.StatusSeeOther {
		t.Fatalf("good key: %d %s", w.Code, w.Body)
	}
	if strings.Contains(config(), `"trafficColors":null`) || strings.Contains(config(), good) {
		t.Error("the layer isn't on, or the key is given away")
	}
	page := call("GET", "/admin?done=key-saved", "keepers", site, nil).Body.String()
	if !strings.Contains(page, "(…WXYZ)") || strings.Contains(page, good) || !strings.Contains(page, "The key works") {
		t.Error("admin page:", page)
	}
	if v, _ := s.st.Setting(context.Background(), hereSetting); v != good {
		t.Errorf("stored %q", v)
	}
	if w := call("POST", "/admin/keys/here", "keepers", site, url.Values{"remove": {"1"}}); w.Code != http.StatusSeeOther || !strings.Contains(config(), `"trafficColors":null`) {
		t.Error("not removed")
	}
	if w := call("POST", "/admin/jobs/rm", "keepers", site, nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown job: %d", w.Code)
	}
}

func TestKeysForLiveTransitData(t *testing.T) {
	s, _ := setup(t)
	s.contrib.admins = []string{"keepers"}
	h, ctx := s.Handler(), context.Background()
	call := func(method, path, groups string, form url.Values) *httptest.ResponseRecorder {
		r := asUser(httptest.NewRequest(method, path, strings.NewReader(form.Encode())), "carol")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Forwarded-Groups", groups)
		r.Header.Set("Origin", "https://maps.example.org")
		return do(h, r)
	}
	if strings.Contains(call("GET", "/admin", "keepers", nil).Body.String(), "Live data:") {
		t.Error("a key is asked for that nobody needs")
	}
	for _, id := range []string{"a", "b"} {
		if err := s.st.PutTransitFeed(ctx, store.TransitFeed{ID: id, Name: "Example Trains " + id, Realtime: []string{"https://live.example.org/" + id + "?key={example_key}", "https://live.example.org/open"}}); err != nil {
			t.Fatal(err)
		}
	}
	if page := call("GET", "/admin", "keepers", nil).Body.String(); !strings.Contains(page, "Live data: Example Trains a, Example Trains b") || !strings.Contains(page, "/admin/keys/transit/example_key") {
		t.Error("the key is not asked for:", page)
	}
	key := url.Values{"key": {"secret-value-12345"}}
	for path, want := range map[string]int{"/admin/keys/transit/example_key": 422, "/admin/keys/transit/here_api_key": 404, "/admin/keys/transit/other": 404} {
		if w := call("POST", path, "keepers", key); w.Code != want || strings.Contains(w.Body.String(), "secret-value") {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if w := call("POST", "/admin/keys/transit/example_key", "users", key); w.Code != http.StatusForbidden {
		t.Errorf("not an admin: %d", w.Code)
	}
	if v, _ := s.st.Setting(ctx, "example_key"); v != "" {
		t.Error("an untried key was saved")
	}
	s.st.SetSetting(ctx, "example_key", "secret-value-12345", "carol")
	if page := call("GET", "/admin", "keepers", nil).Body.String(); !strings.Contains(page, "(…2345)") || strings.Contains(page, "secret-value") {
		t.Error("the page gives the key away or hides that there is one")
	}
	if w := call("POST", "/admin/keys/transit/example_key", "keepers", url.Values{"remove": {"1"}}); w.Code != http.StatusSeeOther {
		t.Errorf("remove: %d", w.Code)
	}
	if v, _ := s.st.Setting(ctx, "example_key"); v != "" {
		t.Error("not removed")
	}
}
