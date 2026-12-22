package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openplaces/internal/osm"
	"openplaces/internal/store"
	"openplaces/internal/transit"
)

func setup(t *testing.T) (string, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	st, err := store.Open(filepath.Join(dir, "openplaces.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return dir, st
}

func TestTransitCommandsTakeTurns(t *testing.T) {
	dir, st := setup(t)
	ctx := context.Background()
	if err := st.PutTransitFeed(ctx, store.TransitFeed{ID: "a", Name: "Springfield Transit", Summary: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	waits := make(chan struct{}, 1)
	k := &transit.Keeper{Store: st, Dir: filepath.Join(dir, "transit"), Log: func(string, ...any) { waits <- struct{}{} }}
	left := filepath.Join(k.Dir, "a", "new-1.zip")
	if err := os.MkdirAll(filepath.Dir(left), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(left, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	unlock, err := k.Lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); err == nil {
		t.Error("what a killed command left is still there")
	}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := k.Lock(short); err == nil {
		t.Error("two commands at once")
	}
	<-waits

	done := make(chan error)
	go func() { done <- transitCommand([]string{"remove", "a"}) }()
	select {
	case err := <-done:
		t.Fatalf("did not wait: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := st.DeleteTransitFeed(ctx, "a"); err != nil { // the command before it did this
		t.Fatal(err)
	}
	unlock()
	if err := <-done; err == nil || !strings.HasPrefix(err.Error(), "which one?") {
		t.Errorf("worked with an old list: %v", err)
	}
}

func TestOSMRefreshGoesOnAfterAFailure(t *testing.T) {
	dir, st := setup(t)
	for i, name := range []string{"Springfield", "Shelbyville"} {
		a := store.OSMArea{Name: name, Extract: filepath.Join(dir, name+".osm.pbf")}
		place := osm.Feature{Type: 'n', OSMID: int64(i + 1), Name: "Town Hall", Kind: osm.Kind{Category: "City hall", Group: osm.Civic, Weight: 4000}, Lat: 51.5 + float64(i), Lon: -0.12}
		if _, err := st.ReplaceOSM(context.Background(), a, []osm.Feature{place}, func(int, int) {}); err != nil {
			t.Fatal(err)
		}
	}
	os.Mkdir(filepath.Join(dir, "osm"), 0o755)
	left, own := filepath.Join(dir, "osm", "download-1.part"), filepath.Join(dir, "osm", "own.osm.pbf")
	os.WriteFile(left, nil, 0o644)
	os.WriteFile(own, nil, 0o644)
	err := osmRefresh()
	if err == nil || !strings.Contains(err.Error(), "Springfield: ") || !strings.Contains(err.Error(), "Shelbyville: ") {
		t.Errorf("%v", err)
	}
	if _, err := os.Stat(left); err == nil {
		t.Error("what a killed command left is still there")
	}
	if _, err := os.Stat(own); err != nil {
		t.Error("the owner's extract is gone")
	}
}
