package store

import (
	"context"
	"encoding/json"
	"testing"
)

func TestContributionsSurviveTheirPlace(t *testing.T) {
	st, ctx := seed(t), context.Background()
	find := func() Summary {
		ps, err := st.Search(ctx, SearchParams{Text: "bookshop", Limit: 1})
		if err != nil || len(ps) != 1 {
			t.Fatal(ps, err)
		}
		return ps[0]
	}
	store := func(key, name string) int64 {
		tx, _ := st.Begin(ctx)
		id, err := tx.Upsert(key, Place{Summary: Summary{Name: name, Lat: 51.5, Lon: -0.12}}, json.RawMessage(`{}`), "test")
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return id
	}
	count := func(place int64) int {
		c, err := st.PlaceContributions(ctx, "bob", place)
		if err != nil {
			t.Fatal(err)
		}
		return len(c.Notes) + len(c.Media)
	}
	place := find().ID
	if _, err := st.AddNote(ctx, "alice", place, "Nice", false); err != nil {
		t.Fatal(err)
	}
	u, err := st.AddUpload(ctx, "alice", Upload{PlaceID: &place, Size: 5}, 100, 100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.FinishUpload(ctx, "alice", u.ID, Media{Type: "image/jpeg", Bytes: 5}); err != nil {
		t.Fatal(err)
	}

	// Imported again: same record, same id.
	if id := store("c", "Big Bookshop renamed"); id != place || count(id) != 2 {
		t.Fatalf("after import: place %d, %d contributions", id, count(id))
	}
	// Deleted: kept, and not picked up by a new place that gets the same number.
	if _, err := st.db.Exec(`DELETE FROM places_fts WHERE rowid = ?1; DELETE FROM places WHERE id = ?1`, place); err != nil {
		t.Fatal(err)
	}
	if id := store("new", "Another shop"); count(id) != 0 {
		t.Fatalf("place %d took over the contributions of %d", id, place)
	}
	c, err := st.UserContributions(ctx, "alice")
	if err != nil || len(c.Notes) != 1 || len(c.Media) != 1 || c.Notes[0].PlaceID != nil || c.Notes[0].PlaceName != "Big Bookshop" {
		t.Fatalf("%+v %v", c, err)
	}
	// Back under its key: linked again.
	if id := store("c", "Big Bookshop"); count(id) != 2 {
		t.Fatalf("place %d has %d contributions", id, count(id))
	}
	// Replaced in one statement.
	if _, err := st.db.Exec(`INSERT OR REPLACE INTO places SELECT * FROM places WHERE place_key = 'c'`); err != nil {
		t.Fatal(err)
	}
	if n := count(find().ID); n != 2 {
		t.Fatalf("after REPLACE: %d contributions", n)
	}
}

func TestNoteLimit(t *testing.T) {
	st, ctx := seed(t), context.Background()
	for i := range MaxPerPlace + 1 {
		_, err := st.AddNote(ctx, "alice", 1, "x", false)
		if want := i == MaxPerPlace; (err == ErrTooManyHere) != want {
			t.Fatalf("note %d: %v", i, err)
		}
	}
	if _, err := st.AddNote(ctx, "bob", 1, "x", false); err != nil {
		t.Fatal(err)
	}
}
