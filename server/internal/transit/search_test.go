package transit

import (
	"testing"

	"openplaces/internal/ask"
	"openplaces/internal/gtfs"
)

func TestLinesFitWhatPeopleType(t *testing.T) {
	line := func(short, long, kind, agency string) routeEntry {
		return routeEntry{route: &gtfs.Route{Short: short, Long: long, Kind: kind}, short: lower(short), words: ask.Words(long), owner: ask.Words(agency)}
	}
	all := map[string]routeEntry{
		"26":    line("26", "Old Mill", "bus", "Springfield Transit"),
		"126":   line("126", "Harbour", "bus", "Springfield Transit"),
		"504":   line("504", "King", "tram", "Springfield Transit"),
		"1":     line("1", "Line 1 (North-South)", "subway", "Springfield Transit"),
		"LW":    line("LW", "Lakeshore West", "rail", "Example Trains"),
		"other": line("26", "Station Road", "bus", "Shelbyville Buses"),
	}
	for _, c := range []struct {
		words string
		kinds []string
		best  string // "" when nothing may fit
	}{
		{"26", nil, "26"}, {"26 old mill", nil, "26"}, {"26 shelbyville", nil, "other"}, {"504a", nil, "504"}, {"king", []string{"tram"}, "504"},
		{"1", nil, "1"}, {"lakeshore we", nil, "LW"}, {"example lakeshore", nil, "LW"}, {"26 old mill st", nil, ""}, {"shelbyville", nil, ""}, {"6", nil, ""}, {"pizza", nil, ""},
	} {
		best, top := "", 0.0
		for name, e := range all {
			if s, _ := e.fit(ask.Words(c.words), c.kinds); s > top || s == top && s > 0 && name < best {
				best, top = name, s
			}
		}
		if best != c.best {
			t.Errorf("%q: %q, want %q", c.words, best, c.best)
		}
	}
}

func lower(s string) string { return ask.Words(s)[0] }
