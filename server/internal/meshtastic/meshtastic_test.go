package meshtastic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var t0 = time.Unix(1_800_000_000, 0)

// list has made-up nodes around London; %d are the times they were heard.
func list(ages ...time.Duration) string {
	at := func(i int) int64 { return t0.Add(-ages[i]).Unix() }
	return fmt.Sprintf(`{
	"1":{"longName":"Hill \u202erouter\n","shortName":"HILL","hwModel":"RAK4631","role":"ROUTER","latitude":515112960,"longitude":-1310720,"precision":13,
	     "batteryLevel":101,"voltage":4.1,"region":"EU_868","modemPreset":"LONG_FAST","lastMapReport":%d,"seenBy":{"msh/EU_868/2/map/":%d}},
	"2":{"longName":"Garden","shortName":"GRDN","role":"CLIENT","latitude":515112960,"longitude":-1310720,"precision":13,"batteryLevel":80,"altitude":35,
	     "seenBy":{"msh/EU_868/2/e/LongFast/!1":%d,"msh/EU_868/2/e/LongFast/!0000ffff":%d}},
	"3":{"longName":"Exact","shortName":"EX","role":"CLIENT","latitude":515000001,"longitude":-1200001,"precision":32,"seenBy":{"msh/EU_868/2/map/":%d}},
	"4":{"longName":"Unsaid","shortName":"U","role":"CLIENT","latitude":515000000,"longitude":-1200000,"seenBy":{"msh/EU_868/2/map/":%d}},
	"5":{"longName":"Hidden","shortName":"H","role":"CLIENT_HIDDEN","latitude":515000000,"longitude":-1200000,"precision":13,"seenBy":{"msh/EU_868/2/map/":%d}},
	"6":{"longName":17},
	"nonsense":{}}`, at(0), at(0), at(1), at(1), at(2), at(0), at(0))
}

func testSource(t *testing.T, h http.HandlerFunc) (*Source, *time.Time) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	now := t0
	s := New(srv.URL)
	s.now = func() time.Time { return now }
	return s, &now
}

func all(t *testing.T, s *Source) []Summary {
	t.Helper()
	l, _, err := s.InBox(context.Background(), -1, 51, 1, 52, 100)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestNodes(t *testing.T) {
	s, now := testSource(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, list(time.Minute, 3*time.Hour, 5*time.Hour))
	})
	got := all(t, s)
	if len(got) != 3 {
		t.Fatalf("got %d nodes, want 3 (unsaid precision, hidden and broken ones left out): %+v", len(got), got)
	}
	for i, want := range []string{"router online", "client recent", "client stale"} {
		if g := got[i].Kind + " " + got[i].Status; g != want {
			t.Errorf("node %d is %s, want %s", i, g, want)
		}
	}
	if got[0].Name != "Hill router" {
		t.Errorf("name not cleaned: %q", got[0].Name)
	}

	hill, _, _ := s.Get(context.Background(), "00000001")
	if !hill.ExternalPower || hill.BatteryLevel != nil || hill.PrecisionMeters != 2918 {
		t.Errorf("hill: %+v", hill)
	}
	if len(hill.Links) != 1 || hill.Links[0].ID != "00000002" || hill.Links[0].Direction != "from" {
		t.Errorf("hill links: %+v", hill.Links)
	}
	garden, _, _ := s.Get(context.Background(), "00000002")
	if len(garden.Links) != 1 || garden.Links[0].Direction != "via" || len(garden.Channels) != 1 || *garden.BatteryLevel != 80 {
		t.Errorf("garden: %+v", garden)
	}
	exact, _, _ := s.Get(context.Background(), "00000003")
	if exact.PrecisionBits != 16 || exact.Lat == 51.5000001 || exact.Lat < 51.49 || exact.Lat > 51.51 || exact.Lon > -0.11 || exact.Lon < -0.13 {
		t.Errorf("an exact position must be rounded: %+v", exact.Summary)
	}

	if _, truncated, _ := s.InBox(context.Background(), -1, 51, 1, 52, 1); !truncated {
		t.Error("want truncated")
	}
	if l, _, _ := s.InBox(context.Background(), 10, 51, 11, 52, 10); len(l) != 0 {
		t.Errorf("outside the area: %+v", l)
	}
	*now = now.Add(4 * time.Hour)
	if _, ok, _ := s.Get(context.Background(), "00000003"); ok {
		t.Error("a node unheard for 9 hours is still shown")
	}
}

func TestRefresh(t *testing.T) {
	var requests, unchanged atomic.Int32
	var body, fail atomic.Value
	body.Store(list(0, 0, 0))
	fail.Store(false)
	s, now := testSource(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		tag := fmt.Sprintf(`"%d"`, len(body.Load().(string)))
		switch {
		case fail.Load().(bool):
			w.WriteHeader(http.StatusBadGateway)
		case r.Header.Get("If-None-Match") == tag:
			unchanged.Add(1)
			w.WriteHeader(http.StatusNotModified)
		default:
			w.Header().Set("ETag", tag)
			io.WriteString(w, body.Load().(string))
		}
	})
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { s.InBox(context.Background(), -1, 51, 1, 52, 100) })
	}
	wg.Wait()
	if n := requests.Load(); n != 1 {
		t.Fatalf("%d requests for 20 users, want 1", n)
	}
	*now = now.Add(refreshAfter)
	if len(all(t, s)) != 3 || unchanged.Load() != 1 {
		t.Error("want a conditional request that keeps the list")
	}

	// A node that leaves the source is gone.
	body.Store(`{"2":{"longName":"Garden","shortName":"G","role":"CLIENT","latitude":515112960,"longitude":-1310720,"precision":13,"seenBy":{"msh/EU_868/2/map/":1800000000}}}`)
	*now = now.Add(refreshAfter)
	if l := all(t, s); len(l) != 1 {
		t.Errorf("got %+v", l)
	}

	// Failures keep the last list and back off.
	fail.Store(true)
	*now = now.Add(refreshAfter)
	before := requests.Load()
	for range 60 { // an hour of use
		if len(all(t, s)) != 1 {
			t.Fatal("lost the list")
		}
		*now = now.Add(time.Minute)
	}
	if n := requests.Load() - before; n != 6 { // after 0, 1, 3, 7, 15 and 31 minutes
		t.Errorf("%d requests during an hour of failures, want 6", n)
	}
	*now = now.Add(8 * time.Hour)
	if len(all(t, s)) != 0 {
		t.Error("old nodes must disappear when the source stays away")
	}
}

func TestBadSource(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"error":    func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) },
		"html":     func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "<html>") },
		"empty":    func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "{}") },
		"redirect": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/elsewhere", 302) },
		"huge":     func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, strings.Repeat(" ", maxBytes+2)) },
	} {
		s, _ := testSource(t, h)
		if _, _, err := s.InBox(context.Background(), -1, 51, 1, 52, 10); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
