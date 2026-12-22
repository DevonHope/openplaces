package transit

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"unicode"

	"openplaces/internal/ask"
	"openplaces/internal/gtfs"
	"openplaces/internal/store"
)

// RouteFound is a line that fits what somebody typed.
type RouteFound struct {
	Route
	Agency   string `json:"agency"`
	Distance *int   `json:"distance"` // metres from the point given to its nearest stop
	Vehicles int    `json:"vehicles"` // on the road now, as far as known
	score    float64
}

// RoutesFound is likely when the text names a line and hardly anything else.
type RoutesFound struct {
	Likely  bool         `json:"likely"`
	Results []RouteFound `json:"results"`
}

type routeEntry struct {
	route  *gtfs.Route
	agency string
	short  string   // in lower case
	words  []string // of its name
	owner  []string // of the agency's name and its initials
	stops  [][2]float64
}

func entriesOf(f *gtfs.Feed, name string) []routeEntry {
	var out []routeEntry
	f.EachRoute(func(r *gtfs.Route, stops [][2]float64) {
		e := routeEntry{route: r, agency: f.AgencyOf(r).Name, short: strings.ToLower(r.Short), words: ask.Words(r.Long), stops: stops}
		if e.agency == "" {
			e.agency = name
		}
		e.owner = append(ask.Words(e.agency), ask.Words(name)...)
		out = append(out, e)
	})
	return out
}

// What people call the kinds of lines. A streetcar can be a tram or, when replaced, a bus.
var kindWords = map[string][]string{
	"bus": {"bus"}, "buses": {"bus"}, "streetcar": {"tram"}, "streetcars": {"tram"}, "tram": {"tram"}, "trams": {"tram"}, "lrt": {"tram"},
	"subway": {"subway"}, "metro": {"subway"}, "underground": {"subway"}, "tube": {"subway"},
	"train": {"rail", "subway"}, "trains": {"rail", "subway"}, "rail": {"rail"}, "ferry": {"ferry"}, "ferries": {"ferry"},
}

// Words that only say that a line is meant.
var routeWords = map[string]bool{"route": true, "routes": true, "line": true, "lines": true, "number": true, "no": true, "the": true, "transit": true, "towards": true, "to": true}

// SearchRoutes finds lines by number, name, kind and agency: "26", "king streetcar", "line 1", "go lakeshore".
// Every word must fit, so that "26 Example St" stays an address.
func (s *Service) SearchRoutes(ctx context.Context, text string, near *[2]float64, limit int) (RoutesFound, error) {
	out := RoutesFound{Results: []RouteFound{}}
	if err := s.current(ctx); err != nil {
		return out, err
	}
	var words []string
	kinds, named := []string(nil), false
	all := ask.Words(text)
	for _, w := range all {
		if k := kindWords[w]; k != nil {
			kinds = append(kinds, k...)
		} else if routeWords[w] {
			named = true
		} else if w != "and" && w != "at" {
			words = append(words, w)
		}
	}
	// "subway" alone lists its few lines; "bus" would list everything.
	onlyKind := len(words) == 0
	if onlyKind && (len(kinds) == 0 || slices.Contains(kinds, "bus")) || len(all) > 8 {
		return out, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.order {
		f := s.feeds[id]
		if f.lines == nil {
			f.lines = entriesOf(f.data, f.conf.Name)
		}
		var running map[string]int
		for _, e := range f.lines {
			score, exact := e.fit(words, kinds)
			if onlyKind {
				score = 1
				if !slices.Contains(kinds, e.route.Kind) {
					score = 0
				}
			}
			if score == 0 {
				continue
			}
			r := RouteFound{Route: routeOf(id, e.route), Agency: e.agency, score: score}
			if near != nil && len(e.stops) > 0 {
				best := math.Inf(1)
				for _, p := range e.stops {
					best = min(best, store.DistanceKm(near[0], near[1], p[0], p[1]))
				}
				m := int(best * 1000)
				r.Distance = &m
				r.score /= 1 + best/15 // of several lines 26, the one around here
			}
			if running == nil {
				running = map[string]int{}
				if f.now != nil {
					for _, v := range f.now.vehicles {
						running[v.Route]++
					}
				}
			}
			r.Vehicles = running[e.route.ID]
			if r.Vehicles > 0 { // by day rather the 504 than its night line
				r.score *= 1.1
			}
			out.Likely = out.Likely || exact && (len(words) == 1 || named || len(kinds) > 0) || onlyKind
			out.Results = append(out.Results, r)
		}
	}
	slices.SortFunc(out.Results, func(a, b RouteFound) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.Short, b.Short), cmp.Compare(a.Feed, b.Feed), cmp.Compare(a.ID, b.ID))
	})
	out.Results = out.Results[:min(len(out.Results), limit)]
	return out, nil
}

// fit scores a line from 0 (a word doesn't fit) to about 10. exact: a word is its number.
func (e *routeEntry) fit(words, kinds []string) (score float64, exact bool) {
	if len(words) == 0 {
		return 0, false
	}
	name := false
	for i, w := range words {
		last := i == len(words)-1
		switch {
		case e.short != "" && w == e.short:
			score += 5
			exact = true
		case slices.Contains(e.words, w):
			score += 3
			name = true
		case e.short != "" && w == e.short+strings.TrimLeftFunc(w, unicode.IsDigit) && len(w) == len(e.short)+1: // 504a, a branch of the 504
			score += 4
			exact = true
		case last && (len(w) >= 3 || i > 0) && slices.ContainsFunc(e.words, func(x string) bool { return strings.HasPrefix(x, w) }):
			score += 2
			name = true
		case slices.Contains(e.owner, w):
			score += 0.5
		default:
			return 0, false
		}
	}
	if !exact && !name { // only the agency fits
		return 0, false
	}
	if len(kinds) > 0 {
		if slices.Contains(kinds, e.route.Kind) {
			score *= 1.5
		} else {
			score *= 0.4
		}
	}
	if !exact { // the more of its name was said, the better
		score *= 0.6 + 0.4*float64(len(words))/float64(max(len(words), len(e.words)))
	}
	return score, exact
}
