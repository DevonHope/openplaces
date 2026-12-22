package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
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
	if !strings.Contains(page, "ends in WXYZ") || strings.Contains(page, good) || !strings.Contains(page, "The key works") {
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
