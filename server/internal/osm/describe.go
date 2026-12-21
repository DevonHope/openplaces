package osm

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Categories lists what a feature is, most telling first, in the wording other places use.
func Categories(tags map[string]string, main string) []string {
	out := []string{main}
	add := func(c string) {
		if c != "" && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	r := findRule(tags)
	if r == nil || r.key != "amenity" {
		return out
	}
	switch r.value {
	case "restaurant", "fast_food", "cafe":
		for i, c := range strings.Split(tags["cuisine"], ";") {
			if c = firstValue(c); i > 5 {
				break
			} else if name, ok := cuisines[c]; ok {
				add(name)
			} else if cuisineWords[c] {
				add(sentence(c) + " restaurant")
			}
		}
		add(r.Category)
	case "place_of_worship":
		add(r.Category)
	}
	return out
}

// Option is a yes or no fact, such as outdoor seating.
type Option struct {
	Name string
	Yes  bool
}

// Facts is a titled list of them.
type Facts struct {
	ID, Name string
	Options  []Option
}

type factTag struct {
	key, name string
}

var factGroups = []struct {
	id, name string
	tags     []factTag
}{
	{"service_options", "Service options", []factTag{{"takeaway", "Takeout"}, {"delivery", "Delivery"}, {"outdoor_seating", "Outdoor seating"}, {"drive_through", "Drive-through"}, {"self_service", "Self-service"}}},
	{"dietary", "Dietary options", []factTag{{"diet:vegetarian", "Vegetarian options"}, {"diet:vegan", "Vegan options"}, {"diet:halal", "Halal"}, {"diet:kosher", "Kosher"}, {"diet:gluten_free", "Gluten-free options"}}},
	{"amenities", "Amenities", []factTag{{"internet_access", "Wi-Fi"}, {"toilets", "Restroom"}, {"changing_table", "Changing table"}, {"air_conditioning", "Air conditioning"}, {"fee", "Entrance or usage fee"}, {"lit", "Lit at night"}, {"dog", "Dogs allowed"}}},
}

// Describe turns yes/no tags into facts.
func Describe(tags map[string]string) []Facts {
	var out []Facts
	switch tags["wheelchair"] {
	case "yes", "designated":
		out = append(out, Facts{"accessibility", "Accessibility", []Option{{"Wheelchair accessible", true}}})
	case "limited":
		out = append(out, Facts{"accessibility", "Accessibility", []Option{{"Partly wheelchair accessible", true}}})
	case "no":
		out = append(out, Facts{"accessibility", "Accessibility", []Option{{"Wheelchair accessible", false}}})
	}
	var food []Option
	for _, c := range strings.Split(tags["cuisine"], ";") {
		if c = sentence(strings.ToLower(c)); c != "" && len(food) < 8 {
			food = append(food, Option{c, true})
		}
	}
	if food != nil {
		out = append(out, Facts{"cuisine", "Cuisine", food})
	}
	for _, g := range factGroups {
		var opts []Option
		for _, t := range g.tags {
			switch tags[t.key] {
			case "yes", "only", "wlan", "wifi", "free", "designated":
				opts = append(opts, Option{t.name, true})
			case "no":
				opts = append(opts, Option{t.name, false})
			}
		}
		if opts != nil {
			out = append(out, Facts{g.id, g.name, opts})
		}
	}
	return out
}

// Phone, Website, Email and Address give a feature's contact details, "" when it has none.
func Phone(tags map[string]string) string {
	p, _, _ := strings.Cut(first(tags, "phone", "contact:phone"), ";")
	if p = strings.TrimSpace(p); len(nonDigits.ReplaceAllString(p, "")) < 5 || len(p) > 40 {
		return ""
	}
	return p
}

func Website(tags map[string]string) string {
	w, _, _ := strings.Cut(first(tags, "website", "contact:website", "url"), ";")
	w = strings.TrimSpace(w)
	if w != "" && !strings.Contains(w, "://") {
		w = "http://" + w
	}
	u, err := url.Parse(w)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.Contains(u.Host, ".") {
		return ""
	}
	return u.String()
}

var email = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

func Email(tags map[string]string) string {
	e, _, _ := strings.Cut(first(tags, "email", "contact:email"), ";")
	if e = strings.TrimSpace(e); !email.MatchString(e) {
		return ""
	}
	return e
}

// Street is the house number and street, e.g. "12 Example Street".
func Street(tags map[string]string) string {
	s := strings.TrimSpace(tags["addr:street"])
	if s == "" {
		return ""
	}
	return strings.TrimSpace(strings.TrimSpace(tags["addr:housenumber"]) + " " + s)
}

// SameSite tells whether two links lead to the same website.
func SameSite(a, b string) bool {
	host := func(s string) string {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		parts := strings.Split(strings.ToLower(u.Hostname()), ".")
		if len(parts) > 2 { // locations.example.com belongs to example.com
			n := 2
			if len(parts[len(parts)-2]) <= 3 { // example.co.uk
				n = 3
			}
			parts = parts[len(parts)-n:]
		}
		return strings.Join(parts, ".")
	}
	return host(a) == host(b)
}

// SameName tells whether two names say the same.
func SameName(a, b string) bool {
	x, y := PlaceItem(0, 0, 0, a, nil, "", ""), PlaceItem(0, 0, 0, b, nil, "", "")
	return slices.ContainsFunc(x.names, func(n []word) bool {
		return slices.ContainsFunc(y.names, func(m []word) bool { return nameLikeness(n, m, ^Group(0), ^Group(0), false) >= 0.8 })
	})
}

var plainNumber = regexp.MustCompile(`^\d+[a-zA-Z]?$`)

// SameStreet tells whether a full address contains the feature's number and
// street; true as well when the feature has no plain one to compare.
func SameStreet(tags map[string]string, address string) bool {
	if !plainNumber.MatchString(tags["addr:housenumber"]) || tags["addr:street"] == "" {
		return true
	}
	return strings.Contains(" "+strings.Join(Words(address), " ")+" ", " "+strings.Join(Words(Street(tags)), " ")+" ")
}
