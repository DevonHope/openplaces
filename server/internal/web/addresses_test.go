package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openplaces/internal/address"
)

func TestAddressEndpoints(t *testing.T) {
	s, h := setup(t)
	tok := newToken(t, s, "alice")
	get := func(path string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/v1/"+path, nil)
		if auth {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		return do(h, r)
	}
	if w := get("geocode?q=1+Mill+Rd", true); w.Code != http.StatusServiceUnavailable {
		t.Errorf("without addresses: %d", w.Code)
	}
	if w := get("config", true); !strings.Contains(w.Body.String(), `"addresses":null`) {
		t.Errorf("config: %s", w.Body)
	}
	list := filepath.Join(t.TempDir(), "list.csv")
	if err := os.WriteFile(list, []byte("NO,ST,Y,X\n12,Mill Rd,51.5,-0.12\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	columns, _ := address.ParseColumns("number=NO,street=ST,lat=Y,lon=X")
	k := &address.Keeper{Dir: filepath.Join(s.cfg.DataDir, "addresses"), Log: t.Logf}
	unlock, err := k.Lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := k.Add(context.Background(), address.Source{ID: "a", Name: "Springfield", Credit: "© Springfield", From: list,
		Layout: address.Layout{Format: "csv", Columns: columns, City: "Springfield", Region: "EX"}}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{
		"geocode?q=12+mill+rd": 200, "geocode?q=12+mill&lat=51.5&lon=-0.1&limit=20": 200, "geocode": 400, "geocode?q=+": 400, "geocode?q=" + strings.Repeat("a", 201): 400, "geocode?q=%ff": 400,
		"geocode?q=a&limit=21": 400, "geocode?q=a&lat=91&lon=0": 400, "geocode?q=a&lat=1": 400, "geocode?q=a&lat=NaN&lon=0": 400,
		"reverse?lat=51.5&lon=-0.12": 200, "reverse?lat=0&lon=0": 200, "reverse": 400, "reverse?lat=x&lon=1": 400,
	} {
		if w := get(path, true); w.Code != want {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
		if w := get(path, false); w.Code != http.StatusUnauthorized {
			t.Errorf("%s without a token: %d", path, w.Code)
		}
	}
	var a address.Answer
	if err := json.Unmarshal(get("geocode?q=12+mill+road&lat=51.5&lon=-0.12", true).Body.Bytes(), &a); err != nil || !a.Likely || len(a.Results) != 1 || a.Results[0].Label != "12 Mill Rd, Springfield, EX" || *a.Results[0].Distance != 0 {
		t.Errorf("%+v %v", a, err)
	}
	if b := get("reverse?lat=0&lon=0", true).Body.String(); strings.TrimSpace(b) != `{"result":null}` {
		t.Errorf("nothing near: %s", b)
	}
	if b := get("config", true).Body.String(); !strings.Contains(b, `"credit":"© Springfield"`) {
		t.Errorf("config: %s", b)
	}
	if w := do(h, asUser(httptest.NewRequest("GET", "/web/api/v1/reverse?lat=51.5&lon=-0.12", nil), "alice")); w.Code != 200 {
		t.Errorf("the map page: %d", w.Code)
	}
}
