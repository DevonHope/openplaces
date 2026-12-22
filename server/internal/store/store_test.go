package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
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
