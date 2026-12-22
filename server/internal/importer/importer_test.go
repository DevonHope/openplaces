package importer

import (
	"context"
	"path/filepath"
	"testing"

	"openplaces/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestImportFullThenFastMerges(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)

	res, err := ImportFile(ctx, st, "testdata/full.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if res.Places != 3 || res.Skipped != 2 {
		t.Fatalf("full: got %+v, want 3 places, 2 skipped", res)
	}
	res, err = ImportFile(ctx, st, "testdata/fast.json")
	if err != nil {
		t.Fatal(err)
	}
	if res.Places != 2 {
		t.Fatalf("fast: got %+v, want 2 places", res)
	}
	stats, _ := st.Stats(ctx)
	if stats.Places != 4 {
		t.Fatalf("want 4 distinct places, got %d", stats.Places)
	}

	hits, err := st.Search(ctx, store.SearchParams{Text: "lumiere", Limit: 5})
	if err != nil || len(hits) != 1 {
		t.Fatalf("search lumiere: %v %v", hits, err)
	}
	p, err := st.Get(ctx, hits[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	// Fast mode updated the counts and categories...
	if p.ReviewCount != 905 || len(p.Categories) != 3 {
		t.Errorf("fast-mode update not applied: reviews=%d categories=%v", p.ReviewCount, p.Categories)
	}
	// ...but kept what only the detailed scrape had.
	if len(p.Reviews) != 1 || p.Owner == nil || len(p.Images) != 1 || p.ReviewsPerRating["5"] != 600 || len(p.About) != 1 {
		t.Errorf("detailed fields lost on merge: %+v", p.Detail)
	}
	r := p.Reviews[0]
	if r.Text != "Lovely flat white." || r.Author != "Test Reviewer" || len(r.Images) != 1 {
		t.Errorf("review not normalised: %+v", r)
	}
	if len(p.Links.Reservations) != 1 || p.Links.Reservations[0].URL != "https://book.example.com/lumiere" {
		t.Errorf("redirect link not unwrapped: %+v", p.Links.Reservations)
	}
	if len(p.Links.OrderOnline) != 0 {
		t.Errorf("javascript: link kept: %+v", p.Links.OrderOnline)
	}
	if len(p.Hours) != 3 || p.Hours[0].Day != "Monday" || p.Hours[2].Day != "Sunday" {
		t.Errorf("hours not ordered Monday→Sunday: %+v", p.Hours)
	}

	hits, _ = st.Search(ctx, store.SearchParams{Text: "riverside", Limit: 5})
	if len(hits) != 1 {
		t.Fatal("riverside not found")
	}
	p, _ = st.Get(ctx, hits[0].ID)
	if p.Website != nil {
		t.Errorf("non-http website kept: %v", *p.Website)
	}
}

func TestCleanURL(t *testing.T) {
	cases := map[string]string{
		"https://a.example.com/x":              "https://a.example.com/x",
		"/url?q=https://b.example.com/y&opi=1": "https://b.example.com/y",
		"javascript:alert(1)":                  "",
		"data:text/html,hi":                    "",
		"//no-scheme.example.com":              "",
		"  http://c.example.com  ":             "http://c.example.com",
		"/url?q=javascript:alert(1)":           "",
	}
	for in, want := range cases {
		if got := CleanURL(in); got != want {
			t.Errorf("CleanURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestImportDirSkipsUnchanged(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	var logs []string
	logf := func(s string) { logs = append(logs, s) }
	if err := ImportDir(ctx, st, "testdata", logf); err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 {
		t.Fatalf("first run imported %d files, want 2: %v", len(logs), logs)
	}
	logs = nil
	if err := ImportDir(ctx, st, "testdata", logf); err != nil {
		t.Fatal(err)
	}
	if len(logs) != 0 {
		t.Fatalf("second run re-imported: %v", logs)
	}
}

func TestBareAddressesAreNotPlaces(t *testing.T) {
	r := rawPlace{Title: "2967 Example St W #26", PlaceID: "x", Latitude: 51.5, Longtitude: -0.1, Address: "Springfield"}
	if _, _, ok := Normalize(r); ok {
		t.Error("an address became a place")
	}
	for _, change := range []func(*rawPlace){func(r *rawPlace) { r.Category = "Restaurant" }, func(r *rawPlace) { r.Phone = "555 0100" }, func(r *rawPlace) { r.Title = "Example Lofts" }} {
		x := r
		change(&x)
		if _, _, ok := Normalize(x); !ok {
			t.Errorf("left out: %+v", x)
		}
	}
}
