package store

import (
	"context"
	"testing"

	"openplaces/internal/osm"
)

func TestBikeLanesAreReplacedAsAWhole(t *testing.T) {
	st := empty(t)
	importOSM(t, st, features())
	lane := func(id int64) osm.Lane {
		return osm.Lane{ID: id, Class: osm.Trail, Line: []osm.LanePoint{{Lon: -120000, Lat: 51500000}, {Lon: -119000, Lat: 51501000}}}
	}
	shown := func() (out []int64) {
		t.Helper()
		got, err := st.BikeLanes(ctx, everywhere)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range got {
			out = append(out, l.ID)
			if l.Line[1] != (osm.LanePoint{Lon: -119000, Lat: 51501000}) {
				t.Errorf("shape: %v", l.Line)
			}
		}
		return out
	}
	areas := func() OSMArea {
		t.Helper()
		a, err := st.OSMAreas(ctx)
		if err != nil || len(a) != 1 {
			t.Fatal(a, err)
		}
		return a[0]
	}
	if !areas().LanesAt.IsZero() {
		t.Error("an area whose lanes were never read must say so")
	}
	if err := st.ReplaceBikeLanes(ctx, "Springfield", []osm.Lane{lane(1), lane(2)}); err != nil {
		t.Fatal(err)
	}
	if got := shown(); len(got) != 2 {
		t.Fatalf("lanes: %v", got)
	}
	at := areas().LanesAt
	importOSM(t, st, features()) // the places again
	if areas().LanesAt != at || len(shown()) != 2 {
		t.Error("importing the places lost the lanes")
	}

	// Rows an interrupted import left are not shown, and go with the next one.
	if _, err := st.db.Exec(`INSERT INTO osm_lanes(id, run, area, way, class, line) SELECT 99, 7, area, 99, class, line FROM osm_lanes LIMIT 1;
		INSERT INTO osm_lane_boxes VALUES (99, -0.12, -0.119, 51.5, 51.501)`); err != nil {
		t.Fatal(err)
	}
	if got := shown(); len(got) != 2 {
		t.Errorf("half an import is shown: %v", got)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if err := st.ReplaceBikeLanes(stopped, "Springfield", []osm.Lane{lane(3)}); err == nil || len(shown()) != 2 {
		t.Errorf("a stopped import changed something: %v", err)
	}
	if err := st.ReplaceBikeLanes(ctx, "Springfield", []osm.Lane{lane(3)}); err != nil {
		t.Fatal(err)
	}
	if got := shown(); len(got) != 1 || got[0] != 3 {
		t.Errorf("after the next import: %v", got)
	}
	for _, table := range []string{"osm_lanes", "osm_lane_boxes"} {
		var n int
		if err := st.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s keeps %d rows, %v", table, n, err)
		}
	}
}
