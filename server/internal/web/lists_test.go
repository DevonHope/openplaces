package web

import (
	"net/http/httptest"
	"strings"
	"testing"

	"openplaces/internal/store"
)

func TestLists(t *testing.T) {
	s, _, alice, bob, admin, place := contribSetup(t)
	read := func(c client) []store.List {
		t.Helper()
		var a struct{ Lists []store.List }
		c.want(200, "GET", "/lists", "", &a)
		return a.Lists
	}
	kinds := ""
	mine := read(alice)
	for _, l := range mine {
		kinds += l.Kind + " "
	}
	if kinds != "home work want been " || len(read(alice)) != 4 {
		t.Fatalf("lists at first: %s", kinds)
	}
	home, want := "/lists/"+jsonID(mine[0].ID), "/lists/"+jsonID(mine[2].ID)

	// A home is an address with a name; a point without either says nothing.
	var it store.ListItem
	alice.want(201, "POST", home+"/items", `{"lat":51.5,"lon":-0.12,"address":"88 Harbour St, Springfield","name":" Mum's "}`, &it)
	if it.Name != "Mum's" || it.PlaceID != nil || *it.Address != "88 Harbour St, Springfield" {
		t.Fatalf("home: %+v", it)
	}
	alice.want(400, "POST", home+"/items", `{"lat":51.5,"lon":-0.13}`, nil)
	alice.want(400, "POST", home+"/items", `{"lat":151.5,"lon":-0.13,"name":"x"}`, nil)
	alice.want(409, "POST", home+"/items", `{"lat":51.5,"lon":-0.12,"name":"again"}`, nil)

	// A place keeps its own name until its owner gives it another.
	var p store.ListItem
	body := `{"placeId":` + jsonID(place) + `,"note":"try the ramen"}`
	alice.want(201, "POST", want+"/items", body, &p)
	if p.PlaceID == nil || *p.PlaceID != place || p.Name != *p.PlaceName || p.Note != "try the ramen" {
		t.Fatalf("place: %+v", p)
	}
	alice.want(409, "POST", want+"/items", body, nil)
	alice.want(404, "POST", want+"/items", `{"placeId":999999}`, nil)
	item := "/list-items/" + jsonID(p.ID)
	alice.want(400, "PATCH", item, `{"date":"31/12/2026"}`, nil)
	var moved store.ListItem
	alice.want(200, "PATCH", item, `{"listId":`+jsonID(mine[3].ID)+`,"date":"2026-12-20","name":"Ours"}`, &moved)
	if moved.ListID != mine[3].ID || *moved.Date != "2026-12-20" || moved.Name != "Ours" || moved.Note != "try the ramen" {
		t.Fatalf("moved: %+v", moved)
	}
	var plain store.ListItem
	alice.want(200, "PATCH", item, `{"date":"","name":""}`, &plain)
	if plain.Date != nil || plain.Name != *p.PlaceName {
		t.Fatalf("back to its own name: %+v", plain)
	}

	// Lists of one's own.
	var trip store.List
	alice.want(201, "POST", "/lists", `{"name":"Summer trip","icon":"🏖️"}`, &trip)
	alice.want(409, "POST", "/lists", `{"name":"summer TRIP"}`, nil)
	alice.want(400, "POST", "/lists", `{"name":"x","icon":"<b>"}`, nil)
	alice.want(400, "POST", "/lists", `{"name":" "}`, nil)
	alice.want(204, "PATCH", "/lists/"+jsonID(trip.ID), `{"name":"Winter trip"}`, nil)
	alice.want(409, "DELETE", home, "", nil)

	// Nobody else gets near any of it.
	for _, c := range []client{bob, admin} {
		for _, l := range read(c) {
			if len(l.Items) > 0 || l.Kind == "custom" {
				t.Fatalf("%s sees %+v", c.user, l)
			}
		}
		c.want(404, "PATCH", "/lists/"+jsonID(trip.ID), `{"name":"x"}`, nil)
		c.want(404, "DELETE", "/lists/"+jsonID(trip.ID), "", nil)
		c.want(404, "POST", home+"/items", body, nil)
		c.want(404, "PATCH", item, `{"note":"x"}`, nil)
		c.want(404, "DELETE", item, "", nil)
		own := read(c)[0].ID
		c.want(404, "PATCH", item, `{"listId":`+jsonID(own)+`}`, nil)
		var theirs store.ListItem
		c.want(201, "POST", "/lists/"+jsonID(own)+"/items", body, &theirs)
		c.want(404, "PATCH", "/list-items/"+jsonID(theirs.ID), `{"listId":`+jsonID(trip.ID)+`}`, nil)
	}

	// Another site can't change them through a signed-in browser.
	r := asUser(httptest.NewRequest("POST", "/web/api/v1/lists", strings.NewReader(`{"name":"x"}`)), "bob")
	r.Header.Set("Origin", "https://evil.example.org")
	if w := do(bob.h, r); w.Code != 403 {
		t.Fatalf("cross-site: %d", w.Code)
	}

	// The owner's pages hear of changes, without what changed.
	events, cancel := s.col.Subscribe("alice", false)
	defer cancel()
	others, cancel2 := s.col.Subscribe("bob", true)
	defer cancel2()
	alice.want(204, "DELETE", item, "", nil)
	alice.want(204, "DELETE", "/lists/"+jsonID(trip.ID), "", nil)
	if len(events) != 2 || len(others) != 0 {
		t.Fatalf("events: %d and %d", len(events), len(others))
	}
	if now := read(alice); len(now) != 4 || len(now[0].Items) != 1 || len(now[3].Items) != 0 {
		t.Fatalf("at the end: %+v", now)
	}
}
