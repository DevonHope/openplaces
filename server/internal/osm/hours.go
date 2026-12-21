package osm

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Week holds the opening times per day, Monday first. A nil day is not known.
type Week [7][]Span

// Span is a time of day range in minutes; To may pass 1440 for "after midnight".
type Span struct{ From, To int }

var dayNames = []string{"mo", "tu", "we", "th", "fr", "sa", "su"}

var timeRange = regexp.MustCompile(`^(\d{1,2}):(\d{2})\s*-\s*(\d{1,2}):(\d{2})$`)

// ParseHours reads the usual forms of the opening_hours tag. ok is false for
// anything it does not fully understand (seasons, sunset, "by appointment"):
// better no hours than wrong ones.
func ParseHours(s string) (w Week, ok bool) {
	s = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(s, "–", "-")))
	if s == "" {
		return w, false
	}
	known := false
	for _, r := range splitRules(s) {
		days, rest, valid := parseDays(r)
		if !valid {
			return Week{}, false
		}
		if len(days) == 0 { // only public or school holidays, which a weekly table can't show
			continue
		}
		var spans []Span
		switch rest {
		case "24/7", "00:00-24:00", "0:00-24:00", "open":
			if rest == "open" && len(days) == 7 && !strings.Contains(r, "mo") {
				return Week{}, false // plain "open" says nothing about when
			}
			spans = []Span{{0, 1440}}
		case "off", "closed":
			spans = []Span{}
		default:
			for _, t := range strings.Split(rest, ",") {
				m := timeRange.FindStringSubmatch(strings.TrimSpace(t))
				if m == nil {
					return Week{}, false
				}
				n := [4]int{}
				for i := range n {
					n[i], _ = strconv.Atoi(m[i+1])
				}
				from, to := n[0]*60+n[1], n[2]*60+n[3]
				if from >= 1440 || to > 2880 || n[1] > 59 || n[3] > 59 {
					return Week{}, false
				}
				if to <= from {
					to += 1440
				}
				spans = append(spans, Span{from, to})
			}
		}
		for _, d := range days {
			w[d] = spans
			known = true
		}
	}
	return w, known
}

// splitRules cuts at ";" and at commas that are followed by a day.
func splitRules(s string) []string {
	var out []string
	for _, r := range strings.Split(s, ";") {
		start, seenTime := 0, false
		for i := range r {
			switch {
			case r[i] == ':':
				seenTime = true
			case r[i] == ',' && seenTime:
				next := strings.TrimSpace(r[i+1:])
				if len(next) >= 2 && (slices.Contains(dayNames, next[:2]) || next[:2] == "ph" || next[:2] == "sh") {
					out = append(out, strings.TrimSpace(r[start:i]))
					start, seenTime = i+1, false
				}
			}
		}
		if last := strings.TrimSpace(r[start:]); last != "" {
			out = append(out, last)
		}
	}
	return out
}

var dayPart = regexp.MustCompile(`^((?:mo|tu|we|th|fr|sa|su|ph|sh)(?:\s*[-,]\s*(?:mo|tu|we|th|fr|sa|su|ph|sh))*)\s*:?\s+(.*)$`)

func parseDays(r string) (days []int, rest string, ok bool) {
	m := dayPart.FindStringSubmatch(r)
	if m == nil {
		return []int{0, 1, 2, 3, 4, 5, 6}, r, true
	}
	for _, part := range strings.Split(m[1], ",") {
		from, to, isRange := strings.Cut(strings.ReplaceAll(part, " ", ""), "-")
		a := slices.Index(dayNames, from)
		if a < 0 {
			if isRange {
				return nil, "", false
			}
			continue // ph, sh
		}
		b := a
		if isRange {
			if b = slices.Index(dayNames, to); b < 0 {
				return nil, "", false
			}
		}
		for d := a; ; d = (d + 1) % 7 {
			days = append(days, d)
			if d == b {
				break
			}
		}
	}
	return days, strings.TrimSpace(m[2]), true
}

const narrowSpace = "\u202f" // what the scraped listings put before am and pm

func clock(min int) (string, string) {
	h, half := min/60%24, "am"
	if h >= 12 {
		half = "pm"
	}
	if h %= 12; h == 0 {
		h = 12
	}
	if min%60 == 0 {
		return strconv.Itoa(h), half
	}
	return fmt.Sprintf("%d:%02d", h, min%60), half
}

// Text writes one day the way scraped listings do: "9 am–5 pm", "Closed", "Open 24 hours".
func Text(day []Span) []string {
	if len(day) == 0 {
		return []string{"Closed"}
	}
	var out []string
	for _, s := range day {
		if s.To-s.From == 1440 && s.From == 0 {
			return []string{"Open 24 hours"}
		}
		a, ha := clock(s.From)
		b, hb := clock(s.To)
		if ha != hb || s.To >= 1440 && s.To-s.From >= 720 {
			a += narrowSpace + ha
		}
		out = append(out, a+"–"+b+narrowSpace+hb)
	}
	return out
}

var listed = regexp.MustCompile(`^(\d{1,2})(?::(\d{2}))?\s*(am|pm)?\s*[–-]\s*(\d{1,2})(?::(\d{2}))?\s*(am|pm)$`)

// ParseText reads a day written like Text does, dots and other spaces allowed.
func ParseText(lines []string) ([]Span, bool) {
	out := []Span{}
	for _, l := range lines {
		l = strings.ToLower(strings.TrimSpace(l))
		switch l {
		case "closed":
			continue
		case "open 24 hours":
			out = append(out, Span{0, 1440})
			continue
		}
		l = strings.NewReplacer(".", "", narrowSpace, "", "\u00a0", "", "\u2009", "", " ", "").Replace(l)
		m := listed.FindStringSubmatch(l)
		if m == nil {
			return nil, false
		}
		if m[3] == "" {
			m[3] = m[6]
		}
		at := func(h, min, half string) int {
			a, _ := strconv.Atoi(h)
			b, _ := strconv.Atoi(min)
			a %= 12
			if half == "pm" {
				a += 12
			}
			return a*60 + b
		}
		from, to := at(m[1], m[2], m[3]), at(m[4], m[5], m[6])
		if to <= from {
			to += 1440
		}
		out = append(out, Span{from, to})
	}
	return out, true
}
