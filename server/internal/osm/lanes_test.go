package osm

import (
	"slices"
	"testing"
)

func TestLaneClass(t *testing.T) {
	for _, c := range []struct {
		want  string
		route bool
		tags  map[string]string
	}{
		{Protected, false, map[string]string{"highway": "primary", "cycleway:right": "track"}},
		{Protected, false, map[string]string{"highway": "primary", "cycleway:right": "lane", "cycleway:right:separation:left": "kerb;flex_post"}},
		{Painted, false, map[string]string{"highway": "primary", "cycleway": "lane", "cycleway:separation:left": "no"}},
		{Painted, false, map[string]string{"highway": "residential", "cycleway:left": "lane", "cycleway:right": "shared_lane"}},
		{Shared, false, map[string]string{"highway": "residential", "cycleway": "shared_lane"}},
		{Shared, true, map[string]string{"highway": "residential"}},
		{Trail, false, map[string]string{"highway": "cycleway", "foot": "designated"}},
		{Protected, false, map[string]string{"highway": "cycleway", "foot": "designated", "segregated": "yes"}},
		{Protected, false, map[string]string{"highway": "cycleway"}},
		{Trail, false, map[string]string{"highway": "path", "bicycle": "designated"}},
		{Path, false, map[string]string{"highway": "footway", "bicycle": "yes"}},
		{Path, false, map[string]string{"highway": "path", "surface": "asphalt"}},
		{"", false, map[string]string{"highway": "path", "surface": "asphalt", "bicycle": "no"}},
		{"", false, map[string]string{"highway": "path", "surface": "dirt"}},
		{"", false, map[string]string{"highway": "footway", "surface": "asphalt"}},
		{"", false, map[string]string{"highway": "footway", "footway": "sidewalk", "bicycle": "yes"}},
		{"", false, map[string]string{"highway": "residential", "cycleway": "no"}},
		{"", false, map[string]string{"highway": "residential", "cycleway:both": "separate"}},
		{"", true, map[string]string{"highway": "steps"}},
		{"", false, map[string]string{"highway": "cycleway", "access": "private"}},
	} {
		if got := laneClass(c.tags, c.route); got != c.want {
			t.Errorf("%v (route %v) = %q, want %q", c.tags, c.route, got, c.want)
		}
	}
}

func TestReadBikeLanes(t *testing.T) {
	e := &extract{strings: []string{""}}
	e.nodes([]int64{1, 2, 3, 4, 5, 6, 7, 8}, [][2]float64{{51.5, -0.1}, {51.505, -0.1}, {51.5052, -0.1}, {51.5, -0.11}, {51.51, -0.11}, {51.5, -0.12}, {53, -0.12}, {53, -0.13}}, nil)
	e.way(1, []int64{1, 2}, "highway", "path", "bicycle", "designated")
	e.way(2, []int64{2, 3}, "highway", "cycleway", "cycleway", "crossing")
	e.way(3, []int64{4, 5}, "highway", "primary", "cycleway", "lane")
	e.way(4, []int64{6, 7}, "highway", "residential") // leaves the area
	e.way(5, []int64{7, 8}, "highway", "cycleway")    // is not in it
	e.way(6, []int64{4, 6}, "highway", "residential")
	e.relation(9, []int64{4}, []string{""}, "type", "route", "route", "bicycle")
	features, lanes, _, err := Read(e.write(t), springfield)
	if err != nil || len(features) != 0 {
		t.Fatalf("%v %v", features, err)
	}
	slices.SortFunc(lanes, func(a, b Lane) int { return int(a.ID - b.ID) })
	var got []string
	for _, l := range lanes {
		got = append(got, l.Class)
	}
	if !slices.Equal(got, []string{Trail, Trail, Painted, Shared}) {
		t.Fatalf("lanes: %+v", lanes)
	}
	if l := lanes[3].Line; len(l) != 2 || l[1].Lat < 52999990 || l[1].Lat > 53000010 {
		t.Errorf("the part outside the area is missing: %v", l)
	}
	if lanes[0].Line[1] != lanes[1].Line[0] {
		t.Error("lines that share a node don't meet")
	}
}
