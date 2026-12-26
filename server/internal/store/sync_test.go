package store

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// changes returns the lines after a number, and the last number.
func changes(t *testing.T, st *Store, after int64) ([]string, int64) {
	t.Helper()
	var out []string
	next, more, err := st.Changes(ctx, after, 100, func(l []byte) error { out = append(out, string(l)); return nil })
	if err != nil || more {
		t.Fatal(more, err)
	}
	return out, next
}

func TestSyncSendsWhatChanged(t *testing.T) {
	st := empty(t)
	p := cafe()
	p.Categories = []string{"Coffee shop", "Bakery"}
	rating, site := 4.5, "https://cafe.example.org"
	p.Rating, p.Website, p.Hours = &rating, &site, []DayHours{{"Monday", []string{"9–11 a.m.", "1–5 p.m."}}, {"Sunday", []string{"Closed"}}}
	id := upsert(t, st, "pid:a", p)
	upsert(t, st, "pid:b", listed("Old Mill", "Museum", 51.6, 0))
	got, at := changes(t, st, 0)
	want := []string{`{"id":1,"n":"Cafe Exemple","c":"Coffee shop","k":["Bakery"],"y":51.5,"x":-0.12,"r":4.5,"v":9,"w":9,"t":"+44 20 7946 0099","u":"https://cafe.example.org","h":[[1,"9–11 a.m., 1–5 p.m."],[7,"Closed"]]}`,
		`{"id":2,"n":"Old Mill","c":"Museum","y":51.6,"x":0,"v":9,"w":9}`}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %s\nwant %s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Collected again, with nothing new but what isn't sent.
	p.Reviews, p.Images = []Review{{Author: "Bob", Text: "Nice"}}, []Image{{"Front", "https://example.org/1.jpg"}}
	upsert(t, st, "pid:a", p)
	if err := st.MarkDetailed(ctx, []int64{id}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ := changes(t, st, at); got != nil {
		t.Errorf("sent again: %s", got)
	}
	for what, change := range map[string]func(){"phone": func() { s := "+44 20 7946 0001"; p.Phone = &s }, "reviews": func() { p.ReviewCount++ }, "hours": func() { p.Hours = p.Hours[:1] }} {
		change()
		upsert(t, st, "pid:a", p)
		if got, next := changes(t, st, at); len(got) != 1 || next <= at {
			t.Errorf("%s: %s", what, got)
		} else {
			at = next
		}
	}

	// OpenStreetMap: one is the cafe, the others are places of their own.
	importOSM(t, st, features())
	got, at = changes(t, st, at)
	if len(got) != 3 || !strings.Contains(strings.Join(got, "\n"), `"o":1000000000004`) {
		t.Errorf("%s", got)
	}
	importOSM(t, st, features())
	if got, _ := changes(t, st, at); got != nil {
		t.Errorf("the same extract: %s", got)
	}
	fs := features()
	fs[0].Tags["addr:street"], fs[0].Tags["addr:housenumber"] = "Mill Road", "5"
	importOSM(t, st, fs[:2])
	got, at = changes(t, st, at)
	if len(got) != 2 || !slices.ContainsFunc(got, func(l string) bool { return strings.Contains(l, `"a":"5 Mill Road"`) }) || !slices.Contains(got, `{"id":1000000000012,"gone":true}`) {
		t.Errorf("a new address, and one gone: %s", got)
	}

	// In parts.
	var n int
	next, more, err := st.Changes(ctx, 0, 2, func([]byte) error { n++; return nil })
	if err != nil || !more || n != 2 || next >= at {
		t.Errorf("%d, next %d, more %v, %v", n, next, more, err)
	}
}

func TestSyncKnowsItsDatabase(t *testing.T) {
	st, other := seed(t), seed(t)
	_, last := changes(t, st, 0)
	after, err := st.SyncAfter(ctx, last)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := st.SyncStart(ctx, after); err != nil || n != last {
		t.Errorf("%d %v", n, err)
	}
	if n, err := st.SyncStart(ctx, ""); err != nil || n != 0 {
		t.Errorf("%d %v", n, err)
	}
	if _, err := other.SyncStart(ctx, after); !errors.Is(err, ErrOtherDatabase) {
		t.Errorf("another database: %v", err)
	}
	later, _ := st.SyncAfter(ctx, last+1) // a backup was put back
	for _, bad := range []string{later, "4211", after + "x", "-", "a-b-c"} {
		if _, err := st.SyncStart(ctx, bad); !errors.Is(err, ErrOtherDatabase) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestOlderDatabaseIsBroughtUpToDate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	upsert(t, st, "pid:a", cafe())
	importOSM(t, st, features())
	for _, q := range []string{`DROP TRIGGER place_added; DROP TRIGGER place_deleted; DROP TRIGGER place_changed; DROP TRIGGER place_osm_changed; DROP TABLE place_changes; DROP TABLE sync_id; DROP TABLE search_words`,
		`DROP INDEX places_spot; DROP INDEX places_known; DROP INDEX places_narrow; CREATE INDEX places_rank ON places(max(review_count, prominence) DESC, id)`,
		`CREATE VIRTUAL TABLE old USING fts5(name, categories, address, description, tokenize = 'porter unicode61 remove_diacritics 2');
			INSERT INTO old(rowid, name, categories, address, description) SELECT rowid, name, categories, address, description FROM places_fts; DROP TABLE places_fts; ALTER TABLE old RENAME TO places_fts`} {
		if _, err := st.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()
	for range 2 {
		if st, err = Open(path); err != nil {
			t.Fatal(err)
		}
		got, _ := changes(t, st, 0)
		if len(got) != 3 {
			t.Errorf("%d places to send", len(got))
		}
		found, err := st.Search(ctx, SearchParams{Text: "cafe", Near: &[2]float64{51.5, -0.12}, Limit: 5})
		if err != nil || len(found) != 1 || !slices.Contains(names(t, st), "Town Hall") {
			t.Errorf("%v %v", found, err)
		}
		var n int
		if err := st.db.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name='places_rank'`).Scan(&n); err != nil || n != 0 {
			t.Errorf("the old index is still there: %v", err)
		}
		st.Close()
	}
}

func TestSyncLinesAreJSON(t *testing.T) {
	st := empty(t)
	upsert(t, st, "pid:a", listed("A \"quoted\"\nname", "Cafe", 51.123456789, 0.1))
	got, _ := changes(t, st, 0)
	var l map[string]any
	if len(got) != 1 || strings.Contains(got[0], "\n") || json.Unmarshal([]byte(got[0]), &l) != nil || l["y"] != 51.123457 {
		t.Errorf("%s", got)
	}
}
