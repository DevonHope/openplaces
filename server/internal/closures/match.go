package closures

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"openplaces/internal/routing"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

type matcher interface {
	Match(context.Context, []routing.Point) ([]routing.Edge, error)
}

const (
	minCovered = 12.0  // metres of an edge a closure must reach, so that one ending at a junction doesn't close the next block
	maxLine    = 50000 // metres
)

// edgesOf finds the road pieces an event closes. A piece counts only when its name agrees with
// the feed's; a wrong closure is worse than a missing one.
func edgesOf(ctx context.Context, m matcher, e event) ([]routing.Edge, error) {
	if !e.closed || len(e.line) < 2 || len(e.line) > 5000 || routing.Length(e.line) > maxLine || routing.Length(e.line) < 3 {
		return nil, nil
	}
	reversed := make([]routing.Point, len(e.line))
	for i, p := range e.line {
		reversed[len(e.line)-1-i] = p
	}
	there, err := roadEdges(ctx, m, e, e.line)
	if err != nil || e.directions == along {
		return there, err
	}
	back, err := roadEdges(ctx, m, e, reversed)
	if err != nil {
		return nil, err
	}
	if e.directions == oneSide && len(there) > 0 && len(back) > 0 {
		return nil, nil // a two-way street, and the feed doesn't say which side
	}
	return append(there, back...), nil
}

func roadEdges(ctx context.Context, m matcher, e event, line []routing.Point) ([]routing.Edge, error) {
	found, err := m.Match(ctx, line)
	if err != nil {
		return nil, err
	}
	ramp := slices.Contains(words(e.road), "ramp") // ramps rarely have a name of their own
	total := 0.0
	for _, x := range found {
		total += x.Covered
	}
	var out []routing.Edge
	for _, x := range found {
		// Short closures in the middle of a block close the block.
		if x.Covered < minCovered && x.Covered < x.Length/4 && x.Covered < total/2 {
			continue
		}
		if x.Ramp && ramp || slices.ContainsFunc(x.Names, func(n string) bool { return sameRoad(n, e.road) }) {
			out = append(out, x)
		}
	}
	return out, nil
}

var short = map[string]string{"street": "st", "avenue": "ave", "av": "ave", "road": "rd", "boulevard": "blvd", "drive": "dr", "crescent": "cres",
	"court": "ct", "crt": "ct", "place": "pl", "lane": "ln", "square": "sq", "terrace": "ter", "terr": "ter", "trail": "trl", "tr": "trl", "parkway": "pkwy", "pky": "pkwy", "circle": "cir", "crcl": "cir",
	"gardens": "gdns", "grdns": "gdns", "heights": "hts", "highway": "hwy", "expressway": "expy", "expwy": "expy", "mount": "mt", "saint": "st", "gate": "gt", "grove": "grv", "route": "rte",
	"north": "n", "south": "s", "east": "e", "west": "w", "northbound": "", "southbound": "", "eastbound": "", "westbound": "", "nb": "", "sb": "", "eb": "", "wb": ""}

// words of a road name, spelled one way.
func words(s string) []string {
	s, _, _ = transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), s)
	s = strings.NewReplacer("'", "", "’", "", ".", "").Replace(strings.ToLower(s))
	var out []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if v, ok := short[w]; ok {
			w = v
		}
		if w != "" {
			out = append(out, w)
		}
	}
	return out
}

// sameRoad compares names. "Main St" is "Main Street" and "Main Street West", but not "Main Avenue".
func sameRoad(a, b string) bool {
	x, y := words(a), words(b)
	if len(x) == 0 || len(y) == 0 {
		return false
	}
	side := func(w []string) ([]string, string) {
		if n := len(w); n > 1 && len(w[n-1]) == 1 && strings.Contains("nsew", w[n-1]) {
			return w[:n-1], w[n-1]
		}
		return w, ""
	}
	x, sx := side(x)
	y, sy := side(y)
	return strings.Join(x, " ") == strings.Join(y, " ") && (sx == sy || sx == "" || sy == "")
}
