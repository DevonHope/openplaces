package bikelanes

import (
	"bytes"
	"context"
	"encoding/binary"
	"path/filepath"
	"testing"

	"openplaces/internal/mvt"
	"openplaces/internal/osm"
	"openplaces/internal/store"
)

func TestTile(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	shop := osm.Feature{Type: 'n', OSMID: 1, Name: "Example", Lat: 51.5, Lon: -0.1, Tags: map[string]string{"shop": "bakery"}}
	if _, err := st.ReplaceOSM(ctx, store.OSMArea{Name: "Springfield"}, []osm.Feature{shop}, func(int, int) {}); err != nil {
		t.Fatal(err)
	}
	line := func(lon int32) []osm.LanePoint {
		return []osm.LanePoint{{Lon: lon, Lat: 51500000}, {Lon: lon, Lat: 51510000}}
	}
	if err := st.ReplaceBikeLanes(ctx, "Springfield", []osm.Lane{{ID: 1, Class: osm.Trail, Line: line(-100000)}, {ID: 2, Class: osm.Painted, Line: line(-110000)}, {ID: 3, Class: osm.Path, Line: line(-120000)}}); err != nil {
		t.Fatal(err)
	}
	b, err := Tile(ctx, st, mvt.ID{Z: 12, X: 2046, Y: 1362})
	if err != nil {
		t.Fatal(err)
	}
	if id, n := binary.Uvarint(b); id != 3<<3|2 || n != 1 || !bytes.Contains(b, []byte("lanes")) || !bytes.Contains(b, []byte(osm.Painted)) {
		t.Errorf("not the vector tile expected: %x", b)
	}
	if b, err := Tile(ctx, st, mvt.ID{Z: 12}); err != nil || b != nil {
		t.Errorf("an empty tile has %d bytes, %v", len(b), err)
	}
}
