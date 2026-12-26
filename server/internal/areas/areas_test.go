package areas

import (
	"context"
	"errors"
	"net/url"
	"testing"
)

const sample = `{"features":[
 {"geometry":{"coordinates":[-0.12,51.5]},"properties":{"osm_type":"R","osm_id":7,"osm_value":"administrative","name":"Springfield (city)","state":"England","country":"United Kingdom","extent":[-0.3,51.6,0.1,51.4]}},
 {"geometry":{"coordinates":[-0.12,51.5]},"properties":{"osm_type":"N","osm_id":8,"osm_value":"town","name":"Springfield","county":"Exampleshire","state":"England","country":"United Kingdom"}},
 {"geometry":{"coordinates":[-2,53]},"properties":{"osm_type":"R","osm_id":9,"osm_value":"county","name":"Exampleshire","state":"England","country":"United Kingdom","extent":[-4,54,-0.5,52]}},
 {"geometry":{"coordinates":[-2,53]},"properties":{"osm_type":"N","osm_id":10,"osm_value":"county","name":"No outline"}},
 {"geometry":{"coordinates":[-2,53]},"properties":{"osm_type":"N","osm_id":11,"osm_value":"bus_stop","name":"Springfield"}}]}`

func TestFind(t *testing.T) {
	asked := 0
	var last string
	s := newWith("https://names.example.org/api/", 150, func(_ context.Context, a string) ([]byte, error) {
		asked++
		last = a
		return []byte(sample), nil
	})
	got, err := s.Find(context.Background(), "  spring ", &[2]float64{51.4871, -0.1234})
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %+v", err, got)
	}
	// The town and the municipality of the same name are one: a town, with the outline.
	town := got[0]
	if town.Kind != "town" || town.In != "Exampleshire, England, United Kingdom" || town.TooLarge || town.BBox != [4]float64{-0.3, 51.4, 0.1, 51.6} || town.Name != "Springfield" {
		t.Errorf("town: %+v", town)
	}
	if got[1].Kind != "region" || !got[1].TooLarge || got[1].BBox != [4]float64{-4, 52, -0.5, 54} {
		t.Errorf("county: %+v", got[1])
	}
	u, _ := url.Parse(last)
	if q := u.Query(); q.Get("q") != "spring" || q.Get("lat") != "51" || q.Get("lon") != "-0" && q.Get("lon") != "0" {
		t.Errorf("asked %s", last)
	}
	if s.Find(context.Background(), "Spring", &[2]float64{51.4871, -0.1234}); asked != 1 {
		t.Errorf("asked %d times", asked)
	}
	if got, err := s.Find(context.Background(), "x", nil); err != nil || got == nil || len(got) != 0 || asked != 1 {
		t.Error("one letter was asked")
	}
}

func TestFindAway(t *testing.T) {
	fail := true
	s := newWith("https://names.example.org/api/", 150, func(context.Context, string) ([]byte, error) {
		if fail {
			return nil, errors.New("answered 500")
		}
		return []byte(sample), nil
	})
	if _, err := s.Find(context.Background(), "spring", nil); !errors.Is(err, ErrAway) {
		t.Fatal(err)
	}
	fail = false
	if got, err := s.Find(context.Background(), "spring", nil); err != nil || len(got) != 2 {
		t.Fatal("a failure was kept", err, got)
	}
}
