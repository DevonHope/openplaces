package osm

import (
	"math"
	"strings"
)

// Lane is a way people cycle on.
type Lane struct {
	ID    int64 // of the OSM way
	Class string
	Line  []LanePoint
}

// LanePoint is a position in millionths of a degree.
type LanePoint struct{ Lon, Lat int32 }

// How separated from cars a lane is, which is what a rider wants to know.
const (
	Protected = "protected" // a way of its own beside the road, or a lane behind a barrier
	Painted   = "painted"   // a lane marked on the road
	Trail     = "trail"     // away from cars, shared with people on foot
	Path      = "path"      // a park path or the like that is also open to bikes
	Shared    = "shared"    // with cars or buses: signed routes, sharrows, cycle streets
)

// laneKeys are the keys that mark ways worth a look; the class then needs all their tags.
var laneKeys = []string{"highway", "route"}

func laneClass(t map[string]string, onRoute bool) string {
	hw := t["highway"]
	switch hw {
	case "", "proposed", "construction", "abandoned", "steps", "corridor", "platform":
		return ""
	}
	if t["access"] == "private" || t["access"] == "no" || t["bicycle"] == "no" || t["bicycle"] == "dismount" {
		return ""
	}
	switch hw {
	case "cycleway":
		walkers := t["foot"] == "yes" || t["foot"] == "designated" || t["foot"] == "permissive"
		if walkers && t["segregated"] != "yes" {
			return Trail
		}
		return Protected
	case "path", "footway", "track", "pedestrian", "bridleway":
		if t["bicycle"] == "designated" || onRoute {
			return Trail
		}
		if t["area"] == "yes" || t["footway"] != "" { // a square, a sidewalk or a crossing
			return ""
		}
		if t["bicycle"] == "yes" {
			return Path
		}
		// A "path" is open to bikes unless it says otherwise, a "footway" is not. Smooth ones
		// are often park trails whose signs nobody noted; the rest are mostly for hiking.
		if hw == "path" && t["bicycle"] == "" {
			switch t["surface"] {
			case "asphalt", "paved", "fine_gravel", "compacted":
				return Path
			}
		}
		return ""
	}
	// A road: the best of its two sides decides.
	best := ""
	for _, side := range []string{"cycleway", "cycleway:both", "cycleway:left", "cycleway:right"} {
		switch t[side] {
		case "track", "opposite_track":
			return Protected
		case "lane", "opposite_lane":
			for _, k := range []string{side + ":separation", side + ":separation:left", side + ":separation:right", side + ":separation:both"} {
				for _, v := range strings.Split(t[k], ";") {
					switch strings.TrimSpace(v) {
					case "bollard", "flex_post", "vertical_panel", "kerb", "planter", "separation_kerb", "bump", "jersey_barrier", "guard_rail", "fence", "greenery", "grass_verge", "tree_row", "structure":
						return Protected
					}
				}
			}
			best = Painted
		}
	}
	if best != "" {
		return best
	}
	for _, side := range []string{"cycleway", "cycleway:both", "cycleway:left", "cycleway:right"} {
		switch t[side] {
		case "shared_lane", "share_busway", "opposite_share_busway":
			return Shared
		}
	}
	if onRoute || t["lcn"] == "yes" || t["bicycle_road"] == "yes" || t["cyclestreet"] == "yes" {
		return Shared
	}
	return ""
}

// laneSet collects lanes while the extract is read.
type laneSet struct {
	routes map[int64]bool // ways on a signed cycle route
	ways   []laneWay
}

type laneWay struct {
	id     int64
	class  string
	unsure bool // a bit across a junction that doesn't say whether people walk there
	refs   []int64
}

func (s *laneSet) relation(r *relation) {
	if r.tags["type"] != "route" || r.tags["route"] != "bicycle" {
		return
	}
	for _, m := range r.members {
		if m.kind == 'w' {
			s.routes[m.id] = true
		}
	}
}

func (s *laneSet) lane(w *way) (laneWay, bool) {
	class := laneClass(w.tags, s.routes[w.id])
	c := w.tags["cycleway"]
	return laneWay{w.id, class, w.tags["highway"] == "cycleway" && w.tags["foot"] == "" && (c == "crossing" || c == "link"), w.refs}, class != ""
}

// lanes gives the ways their shape, and makes the crossings on a trail look like the trail.
func (s *laneSet) lanes(locate func([]int64) []point) []Lane {
	trail := map[int64]bool{} // end nodes
	for _, w := range s.ways {
		if w.class == Trail && len(w.refs) > 0 {
			trail[w.refs[0]], trail[w.refs[len(w.refs)-1]] = true, true
		}
	}
	out := make([]Lane, 0, len(s.ways))
	for _, w := range s.ways {
		l := Lane{ID: w.id, Class: w.class}
		for _, p := range locate(w.refs) {
			l.Line = append(l.Line, LanePoint{int32(math.Round(p.lon * 1e6)), int32(math.Round(p.lat * 1e6))})
		}
		if len(l.Line) < 2 {
			continue
		}
		if w.unsure && (trail[w.refs[0]] || trail[w.refs[len(w.refs)-1]]) {
			l.Class = Trail
		}
		out = append(out, l)
	}
	return out
}
