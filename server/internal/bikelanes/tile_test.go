package bikelanes

import (
	"bytes"
	"context"
	"encoding/binary"
	"path/filepath"
	"testing"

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
	b, err := Tile(ctx, st, 12, 2046, 1362)
	if err != nil {
		t.Fatal(err)
	}
	if id, n := binary.Uvarint(b); id != 3<<3|2 || n != 1 || !bytes.Contains(b, []byte("lanes")) || !bytes.Contains(b, []byte(osm.Painted)) {
		t.Errorf("not the vector tile expected: %x", b)
	}
	if b, err := Tile(ctx, st, 12, 0, 0); err != nil || b != nil {
		t.Errorf("an empty tile has %d bytes, %v", len(b), err)
	}
}

func TestGeometry(t *testing.T) {
	p := func(x, y int32) osm.LanePoint { return osm.LanePoint{Lon: x, Lat: y} }
	j := join([][]osm.LanePoint{{p(0, 0), p(1, 0)}, {p(2, 0), p(1, 0)}, {p(2, 0), p(3, 0)}, {p(3, 0), p(4, 1)}, {p(3, 0), p(4, -1)}})
	if len(j) != 3 || len(j[0]) != 4 {
		t.Errorf("join: %v", j)
	}
	if l := join([][]osm.LanePoint{{p(0, 0), p(1, 0), p(0, 0)}}); len(l) != 1 { // a loop ends where it starts
		t.Errorf("loop: %v", l)
	}
	if s := simplify([]pt{{0, 0}, {5, 0.1}, {10, 0}, {10, 10}}, 1); len(s) != 3 {
		t.Errorf("simplify: %v", s)
	}
	c := clip([]pt{{-1000, 10}, {100, 10}, {5000, 10}, {5000, 20}, {100, 20}})
	if len(c) != 2 || c[0][0].x != -buffer || c[0][len(c[0])-1].x != extent+buffer || c[1][0].y != 20 {
		t.Errorf("clip: %v", c)
	}
}
