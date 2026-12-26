package store

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func seed(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	tx, _ := st.Begin(context.Background())
	add := func(key, name, cat string, lat, lon float64, reviews int) {
		c := cat
		p := Place{Summary: Summary{Name: name, Category: &c, Lat: lat, Lon: lon, ReviewCount: reviews}, Detail: Detail{Categories: []string{cat}}}
		if _, err := tx.Upsert(key, p, json.RawMessage(`{}`), "test"); err != nil {
			t.Fatal(err)
		}
	}
	add("a", "Near Cafe", "Cafe", 51.500, -0.120, 10)
	add("b", "Far Cafe", "Cafe", 51.750, 0.280, 5000)
	add("c", "Big Bookshop", "Book store", 51.501, -0.121, 50)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestSearchStemsAndBiasesByDistance(t *testing.T) {
	st := seed(t)
	near := [2]float64{51.500, -0.120}
	got, err := st.Search(context.Background(), SearchParams{Text: "cafes", Near: &near, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "Near Cafe" {
		t.Fatalf("want Near Cafe first of 2, got %+v", got)
	}
	got, _ = st.Search(context.Background(), SearchParams{Text: "book", Limit: 10})
	if len(got) != 1 || got[0].Name != "Big Bookshop" {
		t.Fatalf("prefix/category search: %+v", got)
	}
}

func TestSearchNeutralisesIndexSyntax(t *testing.T) {
	st := seed(t)
	for _, q := range []string{`"cafe" OR name:x*`, `NEAR(a b)`, `cafe -book`, `)(*^"`, `'; DROP TABLE places;--`} {
		if _, err := st.Search(context.Background(), SearchParams{Text: q, Limit: 5}); err != nil {
			t.Errorf("query %q errored: %v", q, err)
		}
	}
	if got, err := st.Search(context.Background(), SearchParams{Text: `  ***  `, Limit: 5}); err != nil || len(got) != 0 {
		t.Errorf("punctuation only: %v %v", got, err)
	}
}

func TestInBBoxOrdersByReviewsAndTruncates(t *testing.T) {
	st := seed(t)
	got, truncated, err := st.InBBox(context.Background(), BBox{-1, 51, 1, 52}, "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated || len(got) != 2 || got[0].Name != "Far Cafe" {
		t.Fatalf("got %+v truncated=%v", got, truncated)
	}
	got, _, _ = st.InBBox(context.Background(), BBox{-1, 51, 1, 52}, "cafe", 10)
	if len(got) != 2 {
		t.Fatalf("category filter (case-insensitive): %+v", got)
	}
}

func TestTokensAreScopedToTheirUser(t *testing.T) {
	st := seed(t)
	ctx := context.Background()
	plain, err := st.CreateToken(ctx, "alice", "phone")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := st.CheckToken(ctx, plain)
	if err != nil || tok.User != "alice" {
		t.Fatalf("check: %+v %v", tok, err)
	}
	if err := st.RevokeToken(ctx, "mallory", tok.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user revoked alice's token: %v", err)
	}
	if err := st.RevokeToken(ctx, "alice", tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CheckToken(ctx, plain); !errors.Is(err, ErrNotFound) {
		t.Fatal("revoked token still works")
	}
	if _, err := st.CheckToken(ctx, "op_wrong"); !errors.Is(err, ErrNotFound) {
		t.Fatal("unknown token accepted")
	}
}

// The three ways to look for the best in an area have to agree with looking at every place.
func TestInBBoxEveryWay(t *testing.T) {
	st, ctx := empty(t), context.Background()
	r := rand.New(rand.NewPCG(1, 2))
	kinds := []string{"Restaurant", "Restaurant", "Restaurant", "Cafe", "Cafe", "Park", "Museum"}
	tx, err := st.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var all []Summary
	for i := range 800 {
		p := listed("Place", kinds[r.IntN(len(kinds))], 50+r.Float64()*3, -1+r.Float64()*2)
		if i%2 == 0 { // a city
			p.Lat, p.Lon = 51.5+r.Float64()/10, -0.05+r.Float64()/10
		}
		if i%100 == 0 {
			p.Category, p.Categories = new("Yarn store"), []string{"Yarn store"}
		}
		p.ReviewCount = r.IntN(5000)
		if p.ID, err = tx.Upsert(fmt.Sprint(i), p, json.RawMessage(`{}`), "test"); err != nil {
			t.Fatal(err)
		}
		all = append(all, p.Summary)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(all, func(a, b Summary) int { return cmp.Or(b.ReviewCount-a.ReviewCount, int(a.ID-b.ID)) })
	ways := map[string]bool{}
	for _, b := range []BBox{{-180, -85, 180, 85}, {-1, 50, 1, 53}, {-0.05, 51.5, 0.05, 51.6}, {-0.011, 51.52, 0.012, 51.53}, {0.5, 52, 0.9, 52.5}, {-0.5, 50, 0.5, 50.1}, {5, 5, 6, 6}} {
		for _, kind := range []string{"", "Restaurant", "yarn store", "Museum", "Nothing"} {
			for _, limit := range []int{3, 40} {
				var want []int64
				for _, p := range all {
					if p.Lat >= b.MinLat && p.Lat <= b.MaxLat && p.Lon >= b.MinLon && p.Lon <= b.MaxLon && (kind == "" || strings.EqualFold(kind, *p.Category)) {
						want = append(want, p.ID)
					}
				}
				got, truncated, err := st.InBBox(ctx, b, kind, limit)
				if err != nil {
					t.Fatal(err)
				}
				var ids []int64
				for _, p := range got {
					ids = append(ids, p.ID)
				}
				// Without a kind, the order is that of the mix, which has a test of its own.
				if len(got) != min(limit, len(want)) || truncated != (len(want) > limit) || kind != "" && !slices.Equal(ids, want[:len(ids)]) {
					t.Errorf("%v %q %d: %d places %v, want %d", b, kind, limit, len(got), truncated, len(want))
				}
				names, n, err := st.categories(ctx, kind)
				if err != nil {
					t.Fatal(err)
				}
				if kind == "" {
					names = nil
				}
				from, _, err := st.bestIn(ctx, b, names, n, limit)
				if err != nil {
					t.Fatal(err)
				}
				ways[regexp.MustCompile(`places_\w+`).FindString(strings.Replace(from, "place_categories", "", 1))] = true
			}
		}
	}
	if len(ways) != 3 {
		t.Errorf("only tried %v", ways)
	}
}
