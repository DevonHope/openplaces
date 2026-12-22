package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"openplaces/internal/osm"
)

var ctx = context.Background()

func empty(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func upsert(t *testing.T, st *Store, key string, p Place) int64 {
	t.Helper()
	tx, err := st.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id, err := tx.Upsert(key, p, json.RawMessage(`{}`), "collect")
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return id
}

func listed(name, category string, lat, lon float64) Place {
	return Place{Summary: Summary{Name: name, Category: &category, Lat: lat, Lon: lon, ReviewCount: 9}, Detail: Detail{Categories: []string{category}}}
}

func osmPoint(id int64, name, category string, group osm.Group, weight int, lat, lon float64, tags map[string]string) osm.Feature {
	return osm.Feature{Type: 'n', OSMID: id, Name: name, Kind: osm.Kind{Category: category, Group: group, Weight: weight}, Lat: lat, Lon: lon,
		Box: osm.Box{MinLon: lon, MinLat: lat, MaxLon: lon, MaxLat: lat}, Tags: tags, Edited: time.Unix(1700000000, 0).UTC()}
}

func features() []osm.Feature {
	return []osm.Feature{
		osmPoint(1, "Café Exemple", "Cafe", osm.Food, 30, 51.5001, -0.12, map[string]string{"amenity": "cafe", "name": "Café Exemple", "phone": "+44 20 7946 0001",
			"website": "example.org", "opening_hours": "Mo-Su 09:00-17:00", "wheelchair": "yes"}),
		osmPoint(2, "Town Hall", "City hall", osm.Civic, 4000, 51.51, -0.12, map[string]string{"amenity": "townhall", "name": "Town Hall", "addr:street": "Example Street", "addr:housenumber": "1"}),
		osmPoint(3, "Public toilet", "Public toilet", osm.Service, 2, 51.52, -0.12, map[string]string{"amenity": "toilets"}),
	}
}

func importOSM(t *testing.T, st *Store, fs []osm.Feature) OSMResult {
	t.Helper()
	res, err := st.ReplaceOSM(ctx, OSMArea{Name: "Springfield", Extract: "x.osm.pbf"}, fs, func(int, int) {})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func get(t *testing.T, st *Store, id int64) Place {
	t.Helper()
	p, err := st.Get(ctx, id)
	if err != nil {
		t.Fatalf("place %d: %v", id, err)
	}
	return p
}

var everywhere = BBox{-1, 51, 1, 52}

func names(t *testing.T, st *Store) []string {
	t.Helper()
	ps, _, err := st.InBBox(ctx, everywhere, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range ps {
		out = append(out, p.Name)
	}
	return out
}

func cafe() Place {
	p := listed("Cafe Exemple", "Coffee shop", 51.5, -0.12)
	phone := "+44 20 7946 0099"
	p.Phone = &phone
	return p
}

func TestOSMFillsAndNeverOverwrites(t *testing.T) {
	st := empty(t)
	id := upsert(t, st, "pid:a", cafe())
	if res := importOSM(t, st, features()); res.Matched != 1 || res.Own != 2 {
		t.Fatalf("%+v", res)
	}
	check := func(when string) {
		t.Helper()
		p := get(t, st, id)
		if p.OSM == nil || p.OSM.ID != "node/1" || !slices.Equal(p.Sources, []string{"google", "osm"}) {
			t.Fatalf("%s: not confirmed: %+v", when, p.OSM)
		}
		if p.Name != "Cafe Exemple" || *p.Phone != "+44 20 7946 0099" || p.Website == nil || *p.Website != "http://example.org" || len(p.Hours) != 7 {
			t.Errorf("%s: %+v", when, p)
		}
		if !slices.Equal(p.OSM.Filled, []string{"website", "hours", "about.accessibility"}) || len(p.OSM.Differs) != 1 || p.OSM.Differs[0] != (OSMDiff{"phone", "+44 20 7946 0001"}) {
			t.Errorf("%s: filled %v differs %v", when, p.OSM.Filled, p.OSM.Differs)
		}
	}
	check("import")
	upsert(t, st, "pid:a", cafe())
	check("scraped again")
	moved := cafe()
	moved.Lat += 0.00005
	upsert(t, st, "pid:a", moved)
	check("scraped at another spot")
	importOSM(t, st, features())
	check("refreshed")
	var detail string
	st.db.QueryRow(`SELECT detail FROM places WHERE id=?`, id).Scan(&detail)
	var d Detail
	json.Unmarshal([]byte(detail), &d)
	if d.Website != nil || d.Hours != nil {
		t.Error("OSM's facts leaked into the scraped record")
	}
}

func TestOSMPlacesOfTheirOwn(t *testing.T) {
	st := empty(t)
	upsert(t, st, "pid:z", listed("Kebab Corner", "Restaurant", 51.53, -0.12))
	importOSM(t, st, features())
	if got := names(t, st); !slices.Equal(slices.Sorted(slices.Values(got)), []string{"Café Exemple", "Kebab Corner", "Public toilet", "Town Hall"}) {
		t.Errorf("on the map: %v", got)
	}
	got, err := st.Search(ctx, SearchParams{Text: "town hall", Limit: 5})
	if err != nil || len(got) != 1 || !slices.Equal(got[0].Sources, []string{"osm"}) || *got[0].Address != "1 Example Street" {
		t.Fatalf("%+v %v", got, err)
	}
	hall := get(t, st, got[0].ID)
	if hall.OSM.URL != "https://www.openstreetmap.org/node/2" || hall.Categories[0] != "City hall" || hall.ReviewCount != 0 {
		t.Errorf("%+v", hall)
	}
	if ps, _, _ := st.InBBox(ctx, everywhere, "city hall", 5); len(ps) != 1 {
		t.Error("not found by category")
	}
	n, withOSM := 0, 0
	st.EachInBBox(ctx, everywhere, func(p Place) error {
		n++
		if p.OSM != nil {
			withOSM++
		}
		return nil
	})
	if n != 4 || withOSM != 3 {
		t.Errorf("download: %d places, %d from OSM", n, withOSM)
	}
	// Nothing to open for reviews there.
	if todo, _ := st.NeedDetails(ctx, everywhere, time.Now(), 10); len(todo) != 1 {
		t.Errorf("NeedDetails: %+v", todo)
	}
}

func TestOSMPlaceMergesWithLaterListing(t *testing.T) {
	st := empty(t)
	importOSM(t, st, features())
	old := osm.IDOf('n', 1)
	if get(t, st, old).Name != "Café Exemple" {
		t.Fatal("no place of its own")
	}
	if _, err := st.AddNote(ctx, "alice", old, "Try the soup", false); err != nil {
		t.Fatal(err)
	}
	lists, err := st.Lists(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddItem(ctx, "alice", lists[2].ID, ListItem{PlaceID: &old, Note: "soup"}); err != nil {
		t.Fatal(err)
	}
	id := upsert(t, st, "pid:a", cafe())
	if id >= osm.FirstID {
		t.Fatalf("a listed place got id %d", id)
	}
	if lists, err = st.Lists(ctx, "alice"); err != nil || len(lists[2].Items) != 1 || *lists[2].Items[0].PlaceID != id || lists[2].Items[0].Note != "soup" {
		t.Errorf("the saved place did not move with its place: %+v %v", lists, err)
	}
	if c, err := st.PlaceContributions(ctx, "bob", id); err != nil || len(c.Notes) != 1 {
		t.Errorf("the note did not move with its place: %+v %v", c, err)
	}
	if got := get(t, st, old); got.ID != id {
		t.Errorf("the old id leads to %d, want %d", got.ID, id)
	}
	if got := names(t, st); len(got) != 3 || slices.Contains(got, "Café Exemple") {
		t.Errorf("duplicate: %v", got)
	}
	if sum, _ := st.Summaries(ctx, []int64{id}); sum[0].OSMPlaceID == nil || *sum[0].OSMPlaceID != old {
		t.Errorf("osmPlaceId: %+v", sum)
	}
	// The listing turns out to be something else: OSM's place returns under its id.
	upsert(t, st, "pid:a", listed("Shoe Palace", "Shoe store", 51.5, -0.12))
	if got := get(t, st, old); got.ID != old || !slices.Contains(names(t, st), "Café Exemple") {
		t.Errorf("not back: %+v", got.Summary)
	}
	if get(t, st, id).OSM != nil {
		t.Error("still linked")
	}
}

func TestOSMRefreshRemovesAndChanges(t *testing.T) {
	st := empty(t)
	id := upsert(t, st, "pid:a", cafe())
	importOSM(t, st, features())
	next := features()[1:]
	next[0].Name = "Old Town Hall"
	next[0].Tags["name"] = "Old Town Hall"
	if res := importOSM(t, st, next); res.Removed != 1 || res.Total != 2 {
		t.Fatalf("%+v", res)
	}
	if p := get(t, st, id); p.OSM != nil || p.Website != nil {
		t.Errorf("removed from OSM but still confirmed: %+v", p.OSM)
	}
	if get(t, st, osm.IDOf('n', 2)).Name != "Old Town Hall" {
		t.Error("name not refreshed")
	}
	if got, _ := st.Search(ctx, SearchParams{Text: "old", Limit: 5}); len(got) != 1 {
		t.Error("search index not refreshed")
	}
	if _, err := st.ReplaceOSM(ctx, OSMArea{Name: "Springfield"}, nil, func(int, int) {}); err == nil {
		t.Error("an empty extract must not wipe an area")
	}
	areas, err := st.OSMAreas(ctx)
	if err != nil || len(areas) != 1 || areas[0].Extract != "x.osm.pbf" {
		t.Errorf("%+v %v", areas, err)
	}
}

func TestWhatPeopleAddedFollowsAnEditedPlace(t *testing.T) {
	st := empty(t)
	old := features()
	old[0].Name, old[0].Tags["name"] = "Old Name Diner", "Old Name Diner"
	delete(old[0].Tags, "phone")
	importOSM(t, st, old)
	to := upsert(t, st, "pid:a", cafe())
	from := osm.IDOf('n', 1)
	if get(t, st, from).Name != "Old Name Diner" {
		t.Fatal("not a place of its own")
	}
	if _, err := st.AddNote(ctx, "alice", from, "Nice", false); err != nil {
		t.Fatal(err)
	}
	lists, err := st.Lists(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddItem(ctx, "alice", lists[0].ID, ListItem{PlaceID: &from}); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		if c, err := st.PlaceContributions(ctx, "alice", to); err != nil || len(c.Notes) != 1 {
			t.Errorf("%s: %d notes, %v", when, len(c.Notes), err)
		}
		var n int
		if err := st.db.QueryRow(`SELECT count(*) FROM list_items WHERE place_id=? AND place_key='pid:a'`, to).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: %d list items, %v", when, n, err)
		}
	}
	edited := features() // now it is clearly the listed one
	edited[0].Edited = time.Unix(1700009999, 0).UTC()
	importOSM(t, st, edited)
	check("edited")

	// What an older version left loose is found again.
	for _, table := range []string{"place_notes", "list_items"} {
		if _, err := st.db.Exec(`UPDATE ` + table + ` SET place_id=NULL, place_key='osm:node/1'`); err != nil {
			t.Fatal(err)
		}
	}
	importOSM(t, st, edited)
	check("repaired")
}
