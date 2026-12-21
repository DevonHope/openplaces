package gtfs

import (
	"math"
	"strconv"
	"strings"
)

// Kinds of transit, from the most to the least prominent on a map.
const (
	Rail   = "rail"
	Subway = "subway"
	Ferry  = "ferry"
	Tram   = "tram"
	Lift   = "lift" // cable cars, gondolas and funiculars
	Bus    = "bus"
)

var Kinds = []string{Rail, Subway, Ferry, Tram, Lift, Bus}

// kindOf reads route_type, with the extended types some countries use.
func kindOf(t int) string {
	switch {
	case t == 0 || t == 5 || t >= 900 && t < 1000:
		return Tram
	case t == 1 || t == 12 || t >= 400 && t < 500:
		return Subway
	case t == 2 || t >= 100 && t < 200:
		return Rail
	case t == 4 || t == 1000 || t == 1200:
		return Ferry
	case t == 6 || t == 7 || t >= 1300 && t < 1500:
		return Lift
	}
	return Bus
}

var fromZoom = map[string]int{Rail: 8, Subway: 8, Ferry: 8, Tram: 11, Lift: 11, Bus: 13}

// FromZoom is where a kind appears on the map.
func FromZoom(kind string) int { return fromZoom[kind] }

var plainColor = map[string]string{Rail: "#475569", Subway: "#1d4ed8", Ferry: "#0369a1", Tram: "#b91c1c", Lift: "#7e22ce", Bus: "#0f766e"}

func light(hex string) float64 { // relative luminance, 0 to 1
	n, _ := strconv.ParseUint(hex[1:], 16, 32)
	l := func(v uint64) float64 {
		c := float64(v&255) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*l(n>>16) + 0.7152*l(n>>8) + 0.0722*l(n)
}

func contrast(a, b string) float64 {
	x, y := light(a), light(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

func hexColor(s string) (string, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if _, err := strconv.ParseUint(s, 16, 32); err != nil || len(s) != 6 {
		return "", false
	}
	return "#" + strings.ToLower(s), true
}

// colors picks a line colour that shows on a light map and a text colour that shows on it.
// Missing ones, and white, which is what many feeds say for "none", become the kind's own.
func colors(kind, line, text string) (string, string) {
	c, ok := hexColor(line)
	if !ok || light(c) > 0.85 || light(c) == 0 && text == "" {
		c = plainColor[kind]
	}
	t, ok := hexColor(text)
	if !ok || contrast(c, t) < 3 {
		t = "#ffffff"
		if contrast(c, "#000000") > contrast(c, t)*1.5 {
			t = "#000000"
		}
	}
	return c, t
}
