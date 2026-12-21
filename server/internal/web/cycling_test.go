package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCyclingEndpointsCheckWhoAndWhat(t *testing.T) {
	s, h := setup(t)
	view := func(body, origin string) int {
		r := asUser(httptest.NewRequest("POST", "/web/api/v1/shared-mobility/view", strings.NewReader(body)), "alice")
		r.Header.Set("Origin", origin)
		return do(h, r).Code
	}
	const here = "https://maps.example.org"
	// Stopping needs no download, so it shows that a valid request gets through.
	if c := view(`{"client":"abcdefgh","bbox":null}`, here); c != http.StatusNoContent {
		t.Errorf("stop: %d", c)
	}
	if c := view(`{"client":"abcdefgh","bbox":null}`, "https://evil.example.com"); c != http.StatusForbidden {
		t.Errorf("from another site: %d", c)
	}
	for _, bad := range []string{`{"client":"x","bbox":null}`, `{"client":"abcdefgh","bbox":[0,0,3,3],"zoom":9}`, `{"client":"abcdefgh","bbox":[1,1],"zoom":9}`, `{"client":"abcdefgh","bbox":[0,0,1,1],"zoom":99}`} {
		if c := view(bad, here); c != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, c)
		}
	}
	tok := newToken(t, s, "alice")
	get := func(path string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/v1"+path, nil)
		if auth {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		return do(h, r)
	}
	for path, want := range map[string]int{
		"/bike-lanes": 200, "/bike-lanes/tiles/12/2046/1362": 204, "/bike-lanes/tiles/16/0/0": 400, "/bike-lanes/tiles/3/9/0": 400,
		"/shared-mobility/details?system=x": 400, "/shared-mobility/details?system=x&station=y": 404,
	} {
		if w := get(path, true); w.Code != want {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
		if w := get(path, false); w.Code != http.StatusUnauthorized {
			t.Errorf("%s without a token: %d", path, w.Code)
		}
	}
	if b := get("/bike-lanes", true).Body.String(); !strings.Contains(b, `"areas":[]`) || !strings.Contains(b, `"/api/v1/bike-lanes/tiles/{z}/{x}/{y}?v=0"`) {
		t.Errorf("bike lanes: %s", b)
	}
}
