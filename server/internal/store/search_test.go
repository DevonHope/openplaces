package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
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
	add("Trapezium Private Dining", "Event venue", 51.560, -0.200, 3)
	add("Quiet Cabins", "Office furniture store", 51.500, -0.120, 3)
	add("Bright Desks", "Office furniture store", 51.500, -0.120, 3)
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
		"trapezium restaurant": "Trapezium Private Dining", "quiet hotel": "Example Inn", "somewhere bright to stay": "Example Inn",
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

func TestAirportsAreReachedAtTheirTerminal(t *testing.T) {
	st, ctx := seed(t), context.Background()
	tx, _ := st.Begin(ctx)
	ids := map[string]int64{}
	for _, p := range []struct {
		name, cat string
		lat, lon  float64
		reviews   int
	}{{"Example Airport", "Airport", 51.47, -0.45, 900}, {"Terminal 1", "Airport terminal", 51.475, -0.44, 50}, {"Terminal 9", "Airport terminal", 51.471, -0.451, 5},
		{"Field", "Airport", 52.5, -1.2, 5}, {"Old Park", "Park", 51.47, -0.45, 5}} {
		id, err := tx.Upsert("x:"+p.name, Place{Summary: Summary{Name: p.name, Category: &p.cat, Lat: p.lat, Lon: p.lon, ReviewCount: p.reviews}}, json.RawMessage(`{}`), "test")
		if err != nil {
			t.Fatal(err)
		}
		ids[p.name] = id
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]float64{"Example Airport": 51.475, "Field": 52.5, "Old Park": 51.47} {
		p, err := st.Get(ctx, ids[name])
		if err != nil {
			t.Fatal(err)
		}
		if lat, _, err := st.Door(ctx, p); err != nil || lat != want {
			t.Errorf("%s: %v %v, want %v", name, lat, err, want)
		}
	}
}

func TestSearchReachesAsFarAsItMust(t *testing.T) {
	st, ctx := empty(t), context.Background()
	tx, err := st.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	add := func(name, cat string, lat, lon float64, reviews int) {
		p := listed(name, cat, lat, lon)
		p.ReviewCount = reviews
		if _, err := tx.Upsert(fmt.Sprint(name, lat, lon), p, json.RawMessage(`{}`), "test"); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 320 { // more than are ever compared, in a city far away
		add("Corner Diner", "Diner", 45+float64(i)/10000, 10, 3000)
		add("Diner on Main Street", "Diner", 45, 10+float64(i)/10000, 3000)
	}
	for i := range 5 {
		add("Corner Diner", "Diner", 51.5+float64(i)/100, -0.12, 1)
		add("Village Diner", "Diner", 54+float64(i)/100, -2, 1)
	}
	add("Springfield Tower", "Tourist attraction", 45, 10, 9000)
	add("Zebra Yarns", "Yarn store", 45, 10, 1)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	near := &[2]float64{51.5, -0.12}
	for q, want := range map[string]string{"corner diner": "51.500", "diner": "51.500", "springfield tower": "45.000", "zebra": "45.000", "zebra yarn shop": "45.000", "tower": "45.000"} {
		got, err := st.Search(ctx, SearchParams{Text: q, Near: near, Limit: 10})
		if err != nil || len(got) == 0 || fmt.Sprintf("%.3f", got[0].Lat) != want {
			t.Errorf("%q: %+v %v", q, got, err)
		}
	}
	// Without a position, and in a box: the best known.
	for _, box := range []*BBox{nil, {-20, 40, 20, 60}} {
		if got, err := st.Search(ctx, SearchParams{Text: "diner", BBox: box, Limit: 10}); err != nil || len(got) != 10 || got[0].ReviewCount != 3000 {
			t.Errorf("%v %v", got, err)
		}
	}
	small := &BBox{-3, 53, -1, 55}
	if got, err := st.Search(ctx, SearchParams{Text: "diner", BBox: small, Limit: 10}); err != nil || len(got) != 5 || got[0].Name != "Village Diner" {
		t.Errorf("%v %v", got, err)
	}
}

func TestSearchWordsAreKept(t *testing.T) {
	st := seed(t)
	first, err := st.words(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st.vocab = vocabulary{}
	if _, err := st.db.Exec(`DELETE FROM place_categories`); err != nil { // so reading them anew would be noticed
		t.Fatal(err)
	}
	again, err := st.words(ctx)
	if err != nil || len(again.Cats) != 2 || len(again.Wishes) != len(first.Wishes) || !slices.Equal(again.V.Correct([]string{"bookshoop"}), []string{"bookshoop"}) {
		t.Errorf("%+v %v", again, err)
	}
}
