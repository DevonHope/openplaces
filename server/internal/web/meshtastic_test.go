package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"openplaces/internal/meshtastic"
)

func TestMeshtastic(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"2712847316":{"longName":"Springfield","shortName":"SPR","role":"ROUTER","latitude":515112960,"longitude":-1310720,"precision":13,"seenBy":{"msh/EU_868/2/map/":%d}}}`, time.Now().Unix())
	}))
	defer src.Close()
	s, h := setup(t)
	s.mesh = meshtastic.New(src.URL)

	for path, want := range map[string]struct {
		code int
		body string
	}{
		"/nodes?bbox=-1,51,1,52":         {200, `"id":"a1b2c3d4"`},
		"/nodes?bbox=10,51,11,52":        {200, `{"nodes":[],"truncated":false}`},
		"/nodes?bbox=1,2":                {400, "bbox"},
		"/nodes?bbox=-1,51,1,52&limit=0": {400, "limit"},
		"/nodes/a1b2c3d4":                {200, `"precisionMeters":2918`},
		"/nodes/00000001":                {404, "no such node"},
		"/nodes/!a1b2c3d4":               {400, "hex"},
	} {
		w := do(h, asUser(httptest.NewRequest("GET", "/web/api/v1/meshtastic"+path, nil), "alice"))
		if w.Code != want.code || !strings.Contains(w.Body.String(), want.body) {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if w := do(h, httptest.NewRequest("GET", "/api/v1/meshtastic/nodes?bbox=-1,51,1,52", nil)); w.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d", w.Code)
	}

	s.mesh = meshtastic.New("http://127.0.0.1:1")
	if w := do(h, asUser(httptest.NewRequest("GET", "/web/api/v1/meshtastic/nodes?bbox=-1,51,1,52", nil), "alice")); w.Code != http.StatusServiceUnavailable {
		t.Errorf("source down: %d", w.Code)
	}
}
