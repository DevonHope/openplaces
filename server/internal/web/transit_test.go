package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTransitEndpointsCheckWhoAndWhat(t *testing.T) {
	s, h := setup(t)
	tok := newToken(t, s, "alice")
	get := func(path string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/v1/transit"+path, nil)
		if auth {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		return do(h, r)
	}
	for path, want := range map[string]int{
		"": 200, "/tiles/12/2046/1362": 204, "/tiles/16/0/0": 400, "/stop?feed=x": 400, "/stop?feed=x&stop=1": 404, "/stop?feed=../x&stop=1": 400, "/stop?feed=x&stop=1&limit=999": 400,
		"/route?feed=x&route=1": 404, "/trip?feed=x&trip=1": 404,
	} {
		if w := get(path, true); w.Code != want {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
		if w := get(path, false); w.Code != http.StatusUnauthorized {
			t.Errorf("%s without a token: %d", path, w.Code)
		}
	}
	view := func(body, origin string) *httptest.ResponseRecorder {
		r := asUser(httptest.NewRequest("POST", "/web/api/v1/transit/view", strings.NewReader(body)), "alice")
		r.Header.Set("Origin", origin)
		return do(h, r)
	}
	const here = "https://maps.example.org"
	for body, want := range map[string]int{
		`{"client":"abcdefgh","bbox":[-1,51,1,52],"zoom":12}`: 200, `{"client":"abcdefgh","bbox":null}`: 204, `{"client":"x","bbox":null}`: 400,
		`{"client":"abcdefgh","bbox":[-1,51,1,52],"zoom":12,"feeds":["../x"]}`: 400,
	} {
		if w := view(body, here); w.Code != want {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := view(`{"client":"abcdefgh","bbox":null}`, "https://evil.example.com"); w.Code != http.StatusForbidden {
		t.Errorf("from another site: %d", w.Code)
	}
}
