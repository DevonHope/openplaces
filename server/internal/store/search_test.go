package store

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func TestSearchUnderstandsWishes(t *testing.T) {
	st, ctx := seed(t), context.Background()
	tx, _ := st.Begin(ctx)
	add := func(name, cat string, lat, lon float64, reviews int, more ...string) {
		p := Place{Summary: Summary{Name: name, Category: &cat, Lat: lat, Lon: lon, ReviewCount: reviews}, Detail: Detail{Categories: append([]string{cat}, more...)}}
		if _, err := tx.Upsert("x:"+name+fmt.Sprint(lat), p, json.RawMessage(`{}`), "test"); err != nil {
			t.Fatal(err)
		}
	}
	add("Example Inn", "Hotel", 51.501, -0.121, 200)
	add("Springfield Centre", "Shopping mall", 51.502, -0.122, 5000)
	add("Shoes at Springfield Center", "Shoe store", 51.502, -0.122, 20)
	add("Old Park", "Park", 51.560, -0.200, 800)
	add("Park Lane Dental", "Dentist", 51.500, -0.120, 900)
	add("Lot 5", "Parking lot", 51.500, -0.120, 900)
	add("Burger Barn", "Hamburger restaurant", 51.561, -0.201, 30)
	add("Burger Hut", "Hamburger restaurant", 51.500, -0.120, 3000)
	add("Big Grocer", "Supermarket", 51.500, -0.120, 9000, "Walk-in clinic")
	add("Town Clinic", "Walk-in clinic", 51.503, -0.120, 50)
	for i := range 25 {
		add("Starbucks", "Coffee shop", 51.6+float64(i)/100, -0.3, 10)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	near := &[2]float64{51.5, -0.12}
	for q, want := range map[string]string{
		"place to stay": "Example Inn", "hotels": "Example Inn", "mall": "Springfield Centre", "springfield center": "Springfield Centre", "park": "Old Park",
		"burger near old park": "Burger Barn", "burgers": "Burger Hut", "doctor": "Town Clinic", "starbuks": "Starbucks", "parking": "Lot 5",
	} {
		got, err := st.Search(ctx, SearchParams{Text: q, Near: near, Limit: 5})
		if err != nil || len(got) == 0 || got[0].Name != want {
			t.Errorf("%q: %v %v, want %s first", q, got, err, want)
		}
	}
}

func TestMapShowsEveryKind(t *testing.T) {
	food, park, hotel := "Restaurant", "Park", "Hotel"
	var ps []Summary
	for i := range 300 {
		ps = append(ps, Summary{ID: int64(i), Category: &food})
	}
	ps = append(ps, Summary{ID: 900, Category: &park}, Summary{ID: 901, Category: &hotel})
	got := mix(ps, 20)
	n := map[string]int{}
	for _, p := range got {
		n[*p.Category]++
	}
	if len(got) != 20 || n["Park"] != 1 || n["Hotel"] != 1 || got[0].Category == nil {
		t.Errorf("%v", n)
	}
}
