package routing

import (
	"context"
	"errors"
	"math"
	"strings"
)

// Stop is where a trip starts, ends or passes.
type Stop struct {
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	Name string  `json:"name,omitempty"`
}

// Request is a trip somebody asks for. The caller checks and limits it.
type Request struct {
	Stops        []Stop
	Mode         string // a key of Modes
	Avoid        []string
	Hills        string // "", "avoid" or "welcome"; bikes only
	Miles        bool   // for the distances in texts
	Language     string
	Alternatives int
	// PastClosures finds the way there would be without closures.
	PastClosures bool
}

type mode struct {
	costing string
	MaxKm   float64 // between stops, as the crow flies, all together
}

// Modes are the ways of travelling this router knows. Package trips answers for transit.
var Modes = map[string]mode{"car": {"auto", 2500}, "bike": {"bicycle", 300}, "walk": {"pedestrian", 100}}

// Avoidable things, and the option that makes the router go out of its way to avoid them.
var Avoidable = map[string]string{"tolls": "use_tolls", "highways": "use_highways", "ferries": "use_ferry"}

type Route struct {
	Distance float64    `json:"distance"` // metres
	Duration float64    `json:"duration"` // seconds
	BBox     [4]float64 `json:"bbox"`
	Has      Has        `json:"has"`
	Legs     []Leg      `json:"legs"`
	// Elevation is null when it isn't known or doesn't matter.
	Elevation *Elevation `json:"elevation"`

	// Only for trips by public transit. Times are RFC 3339 in the zone of the place.
	Departs string   `json:"departs,omitempty"`
	Arrives string   `json:"arrives,omitempty"`
	Changes *int     `json:"changes,omitempty"`
	Walking *float64 `json:"walking,omitempty"` // metres in all

	line []Point
}

type Has struct {
	Tolls    bool `json:"tolls"`
	Highways bool `json:"highways"`
	Ferries  bool `json:"ferries"`
}

// Leg is the way from one stop to the next, in one mode.
type Leg struct {
	Mode     string  `json:"mode"`
	Distance float64 `json:"distance"`
	Duration float64 `json:"duration"`
	Line     string  `json:"line"` // encoded polyline with 6 decimals
	Steps    []Step  `json:"steps"`

	// Only for trips by public transit. Ride is there when Mode is "transit".
	Departs string `json:"departs,omitempty"`
	Arrives string `json:"arrives,omitempty"`
	Ride    any    `json:"ride,omitempty"`
}

type Step struct {
	Kind      string   `json:"kind"`
	Text      string   `json:"text"`
	Spoken    *Spoken  `json:"spoken"`
	Streets   []string `json:"streets"`
	Distance  float64  `json:"distance"`
	Duration  float64  `json:"duration"`
	At        int      `json:"at"` // index of the first point of the leg's line
	Lat       float64  `json:"lat"`
	Lon       float64  `json:"lon"`
	Signs     []string `json:"signs"`             // exit number, then where it leads
	RoundExit int      `json:"exit,omitempty"`    // which exit of a roundabout
	Lanes     []Lane   `json:"lanes,omitempty"`   // left to right
	Bearing   *float64 `json:"bearing,omitempty"` // direction after the step, degrees from north
}

// Spoken holds the texts for voice guidance: well before, right before, and after the step.
type Spoken struct {
	Early  string `json:"early,omitempty"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

type Lane struct {
	Directions  []string `json:"directions"`
	Allowed     bool     `json:"allowed"`     // leads where the route goes
	Recommended bool     `json:"recommended"` // and is the best one for what follows
}

// Elevation of the whole route, at equal distances along it.
type Elevation struct {
	Interval float64   `json:"interval"` // metres
	Heights  []float64 `json:"heights"`  // metres above the sea
	Climb    float64   `json:"climb"`
	Descent  float64   `json:"descent"`
}

const maxOff = 3000 // metres between a stop and the road used for it

const (
	sampleEvery = 30  // metres between heights asked for
	maxHeights  = 400 // sent to clients
	minClimb    = 3   // metres; smaller ups and downs are noise in the elevation data
)

var kinds = map[int]string{1: "start", 2: "start", 3: "start", 4: "arrive", 5: "arrive-right", 6: "arrive-left", 7: "continue", 8: "continue",
	9: "slight-right", 10: "right", 11: "sharp-right", 12: "u-turn-right", 13: "u-turn-left", 14: "sharp-left", 15: "left", 16: "slight-left",
	17: "ramp-straight", 18: "ramp-right", 19: "ramp-left", 20: "exit-right", 21: "exit-left", 22: "keep-straight", 23: "keep-right", 24: "keep-left",
	25: "merge", 26: "roundabout", 27: "roundabout-exit", 28: "ferry", 29: "ferry-exit", 37: "merge-right", 38: "merge-left",
	39: "elevator", 40: "steps", 41: "escalator", 42: "enter-building", 43: "leave-building"}

var laneDirections = []string{1: "straight", 2: "sharp-left", 3: "left", 4: "slight-left", 5: "slight-right", 6: "right", 7: "sharp-right",
	8: "u-turn", 9: "merge-left", 10: "merge-right"} // by bit; bit 0 means "no marking"

type trip struct {
	Legs []struct {
		Shape             string
		Elevation         []float64
		ElevationInterval float64 `json:"elevation_interval"`
		Summary           struct{ Length, Time float64 }
		Maneuvers         []struct {
			Type         int
			Instruction  string
			Alert        string   `json:"verbal_transition_alert_instruction"`
			Pre          string   `json:"verbal_pre_transition_instruction"`
			Post         string   `json:"verbal_post_transition_instruction"`
			Streets      []string `json:"street_names"`
			Begin        int      `json:"begin_shape_index"`
			RoundExit    int      `json:"roundabout_exit_count"`
			After        *float64 `json:"bearing_after"`
			Time, Length float64
			Sign         map[string][]struct{ Text string }
			Lanes        []struct{ Directions, Valid, Active int }
		}
	}
	Summary struct {
		Length, Time float64
		HasToll      bool `json:"has_toll"`
		HasHighway   bool `json:"has_highway"`
		HasFerry     bool `json:"has_ferry"`
	}
}

// Directions asks for routes, the best one first. Cars get the way that is open now.
func (r *Router) Directions(ctx context.Context, q Request) ([]Route, error) {
	m := Modes[q.Mode]
	options := map[string]any{}
	for _, a := range q.Avoid {
		if q.Mode == "car" || a == "ferries" {
			options[Avoidable[a]] = 0
		}
	}
	if q.PastClosures {
		options["speed_types"] = []string{"freeflow", "constrained", "predicted"} // all but the live ones, where closures are
	}
	if q.Mode == "bike" && q.Hills != "" {
		options["use_hills"] = map[string]float64{"avoid": 0, "welcome": 1}[q.Hills]
	}
	var places []map[string]any
	for _, s := range q.Stops {
		places = append(places, map[string]any{"lat": s.Lat, "lon": s.Lon, "type": "break"})
	}
	in := map[string]any{
		"locations": places, "costing": m.costing, "costing_options": map[string]any{m.costing: options},
		"units": "kilometers", "language": q.Language, "turn_lanes": true,
		// Live closures only count for a trip that starts now. Such a trip is
		// normally searched from one end only, which finds no alternatives.
		"date_time": map[string]any{"type": 0}, "prioritize_bidirectional": true,
	}
	if q.Miles {
		in["units"] = "miles"
	}
	if q.Alternatives > 0 && len(q.Stops) == 2 {
		in["alternates"] = q.Alternatives
	}
	if q.Mode != "car" {
		in["elevation_interval"] = sampleEvery
	}
	var out struct {
		Trip       trip
		Alternates []struct{ Trip trip }
	}
	if err := r.call(ctx, "/route", in, &out); err != nil {
		return nil, plain(err)
	}
	trips := []trip{out.Trip}
	for _, a := range out.Alternates {
		trips = append(trips, a.Trip)
	}
	var routes []Route
	for _, t := range trips {
		rt, err := toRoute(t, q)
		if err != nil {
			return nil, err
		}
		routes = append(routes, rt)
	}
	return routes, nil
}

const noRoad = NoRoute("There is no road or path near one of the places, or it is outside the area this server has roads for.")

// plain turns the router's error numbers into something people understand.
func plain(err error) error {
	var e valhallaError
	if !errors.As(err, &e) {
		return err
	}
	switch e.Code {
	case 170, 442, 443, 444:
		return NoRoute("There is no way to get there like this.")
	case 171:
		return noRoad
	case 154, 157:
		return NoRoute("That is too far for this way of travelling.")
	case 124, 125, 126, 127, 131, 132:
		return NoRoute("That trip can't be planned.")
	}
	return err
}

func toRoute(t trip, q Request) (Route, error) {
	unit := 1000.0
	if q.Miles {
		unit = 1609.344
	}
	s := t.Summary
	out := Route{Distance: math.Round(s.Length * unit), Duration: math.Round(s.Time), Has: Has{s.HasToll, s.HasHighway, s.HasFerry}, BBox: [4]float64{180, 90, -180, -90}}
	var heights []float64
	if len(t.Legs) != len(q.Stops)-1 {
		return Route{}, errors.New("unexpected number of legs")
	}
	for n, l := range t.Legs {
		line, err := DecodeLine(l.Shape)
		if err != nil {
			return out, err
		}
		if len(line) == 0 {
			return out, errors.New("a leg without a line")
		}
		for _, p := range line {
			out.BBox = [4]float64{min(out.BBox[0], p[0]), min(out.BBox[1], p[1]), max(out.BBox[2], p[0]), max(out.BBox[3], p[1])}
		}
		// The router takes the nearest road however far away it is.
		for i, end := range []Point{line[0], line[len(line)-1]} {
			if stop := q.Stops[n+i]; Metres(Point{stop.Lon, stop.Lat}, end) > maxOff {
				return out, noRoad
			}
		}
		out.line = append(out.line, line...)
		if l.ElevationInterval > 0 && math.Abs(l.ElevationInterval-sampleEvery) < 1 {
			heights = append(heights, l.Elevation...)
		}
		leg := Leg{Mode: q.Mode, Distance: math.Round(l.Summary.Length * unit), Duration: math.Round(l.Summary.Time), Line: l.Shape, Steps: []Step{}}
		for _, m := range l.Maneuvers {
			at := min(max(m.Begin, 0), len(line)-1)
			st := Step{Kind: kinds[m.Type], Text: m.Instruction, Streets: append([]string{}, m.Streets...), Distance: math.Round(m.Length * unit), Duration: math.Round(m.Time),
				At: at, Lat: line[at][1], Lon: line[at][0], RoundExit: m.RoundExit, Bearing: m.After, Signs: []string{}}
			if st.Kind == "" {
				st.Kind = "continue"
			}
			if m.Alert+m.Pre+m.Post != "" {
				st.Spoken = &Spoken{m.Alert, m.Pre, m.Post}
			}
			for _, k := range []string{"exit_number_elements", "exit_branch_elements", "exit_toward_elements", "exit_name_elements"} {
				for _, e := range m.Sign[k] {
					st.Signs = append(st.Signs, e.Text)
				}
			}
			for _, n := range m.Lanes {
				st.Lanes = append(st.Lanes, Lane{laneNames(n.Directions), n.Valid|n.Active != 0, n.Active != 0})
			}
			leg.Steps = append(leg.Steps, st)
		}
		out.Legs = append(out.Legs, leg)
	}
	if q.Mode == "bike" || q.Mode == "walk" {
		out.Elevation = elevation(heights)
	}
	return out, nil
}

func laneNames(mask int) []string {
	out := []string{}
	for bit, name := range laneDirections {
		if name != "" && mask&(1<<bit) != 0 {
			out = append(out, name)
		}
	}
	return out
}

func elevation(h []float64) *Elevation {
	if len(h) < 2 {
		return nil
	}
	e := &Elevation{Interval: sampleEvery}
	low, high := h[0], h[0]
	for _, x := range h {
		if x < -1000 || x > 9000 { // no data there
			return nil
		}
		// Count a climb once it is clearly more than noise, and likewise a descent.
		if x > low+minClimb {
			e.Climb += x - low
			low, high = x, x
		} else if x < high-minClimb {
			e.Descent += high - x
			low, high = x, x
		} else {
			low, high = min(low, x), max(high, x)
		}
	}
	e.Climb, e.Descent = math.Round(e.Climb), math.Round(e.Descent)
	step := (len(h) + maxHeights - 1) / maxHeights
	e.Interval *= float64(step)
	for i := 0; i < len(h); i += step {
		e.Heights = append(e.Heights, math.Round(h[i]*10)/10)
	}
	return e
}

// Edge is a piece of road between two junctions, in one direction.
type Edge struct {
	ID    uint64
	Names []string
	// How much of the matched line lies on it, and how long it is, in metres.
	Covered, Length float64
	Ramp            bool
	Middle          Point
	Bearing         float64
}

// Match finds the roads under a line, in its direction.
func (r *Router) Match(ctx context.Context, line []Point) ([]Edge, error) {
	shape := make([]map[string]float64, len(line))
	for i, p := range line {
		shape[i] = map[string]float64{"lon": p[0], "lat": p[1]}
	}
	var out struct {
		Shape string
		Edges []struct {
			ID    uint64
			Names []string
			Use   string
			From  *float64 `json:"source_percent_along"`
			To    *float64 `json:"target_percent_along"`
			Begin int      `json:"begin_shape_index"`
			End   int      `json:"end_shape_index"`
		}
	}
	err := r.call(ctx, "/trace_attributes", map[string]any{"shape": shape, "costing": "auto", "shape_match": "map_snap", "units": "kilometers",
		"costing_options": map[string]any{"auto": map[string]any{"ignore_closures": true}},
		"trace_options":   map[string]any{"search_radius": 25},
		"filters": map[string]any{"action": "include", "attributes": []string{"edge.id", "edge.names", "edge.use", "shape",
			"edge.source_percent_along", "edge.target_percent_along", "edge.begin_shape_index", "edge.end_shape_index"}}}, &out)
	var none valhallaError
	if errors.As(err, &none) {
		return nil, nil // no road there
	}
	if err != nil {
		return nil, err
	}
	pts, err := DecodeLine(out.Shape)
	if err != nil {
		return nil, err
	}
	var edges []Edge
	for _, e := range out.Edges {
		if e.Begin < 0 || e.End >= len(pts) || e.Begin >= e.End {
			continue
		}
		part := pts[e.Begin : e.End+1]
		x := Edge{ID: e.ID, Names: e.Names, Ramp: e.Use == "ramp", Covered: Length(part), Length: Length(part)}
		if e.From != nil || e.To != nil { // only the first and the last can be partly covered
			from, to := 0.0, 1.0
			if e.From != nil {
				from = *e.From
			}
			if e.To != nil {
				to = *e.To
			}
			if to > from {
				x.Length = x.Covered / (to - from)
			}
		}
		x.Middle, x.Bearing = along(part, x.Covered/2)
		edges = append(edges, x)
	}
	return edges, nil
}

// Passes tells whether the route runs along an edge, in its direction.
func (rt *Route) Passes(e Edge) bool {
	const near = 3.0 // metres; both lines come from the same road data
	for i := 1; i < len(rt.line); i++ {
		a, b := rt.line[i-1], rt.line[i]
		d := near * 2 / metresPerDegree
		if e.Middle[1] < min(a[1], b[1])-d || e.Middle[1] > max(a[1], b[1])+d {
			continue
		}
		k := math.Cos(a[1] * math.Pi / 180)
		ax, ay := (e.Middle[0]-a[0])*k, e.Middle[1]-a[1]
		bx, by := (b[0]-a[0])*k, b[1]-a[1]
		if l := bx*bx + by*by; l > 0 {
			f := min(1, max(0, (ax*bx+ay*by)/l))
			if math.Hypot(ax-f*bx, ay-f*by)*metresPerDegree > near {
				continue
			}
			if turn := math.Abs(math.Mod(bearing(a, b)-e.Bearing+540, 360) - 180); turn < 60 {
				return true
			}
		}
	}
	return false
}

// languages the router has texts for.
var languages = strings.Fields(`en-US en-GB en-AU ar-SA bg-BG ca-ES cs-CZ da-DK de-DE el-GR es-ES et-EE fi-FI fr-FR he-IL hi-IN hu-HU id-ID it-IT
	ja-JP ko-KR mn-MN nb-NO nl-NL pl-PL pt-BR pt-PT ro-RO ru-RU sk-SK sl-SI sv-SE tr-TR uk-UA vi-VN zh-CN`)

// Language picks the texts closest to a language tag; English when there are none.
func Language(tag string) string {
	main, _, _ := strings.Cut(tag, "-")
	best := languages[0]
	for i := len(languages) - 1; i >= 0; i-- {
		l := languages[i]
		if strings.EqualFold(l, tag) {
			return l
		}
		if strings.EqualFold(l[:2], main) {
			best = l
		}
	}
	return best
}
