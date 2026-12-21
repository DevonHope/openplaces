package osm

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Deciding whether an OSM feature and a listed place are the same. A wrong match
// is worse than none, so a pair needs a shared kind, a close position and a name
// that says the same, and must clearly beat every other pairing on both sides.

// Reach is how far around a feature or place candidates are looked for, in metres.
const Reach = 300

const (
	margin   = 0.08 // how much better than the runner-up the best has to be
	perMeter = 1.0 / 300
)

// Item is what matching needs to know about one side.
type Item struct {
	ID       int64
	Lat, Lon float64
	Box      Box // features only
	Group    Group
	main     Group // of the first category, places only
	names    [][]word
	loose    [][]word // brand and former name, features only
	parts    [][]word // in brackets or after a dash; places only
	care     bool     // a hospital, clinic or doctor
	label    string   // of a feature without a name: its category
	kinds    []string // categories, places only
	phones   []string
	numbers  []string // house number and street as words, features only
	address  string   // as words, places only
}

type word struct {
	text   string
	weight float64
}

// FeatureItem prepares a feature for matching.
func FeatureItem(id int64, lat, lon float64, box Box, group Group, name string, tags map[string]string) *Item {
	it := &Item{ID: id, Lat: lat, Lon: lon, Box: box, Group: group, phones: phones(first(tags, "phone", "contact:phone"))}
	if r := findRule(tags); r != nil && r.unnamed && name == r.Category {
		it.label = name
		return it
	}
	switch tags["amenity"] {
	case "hospital", "clinic", "doctors", "dentist":
		it.care = true
	}
	for _, n := range append([]string{name}, AltNames(tags)...) {
		if ws := weigh(n); ws == nil {
			continue
		} else if n != name && (n == tags["brand"] || n == tags["old_name"]) {
			it.loose = append(it.loose, ws)
		} else {
			it.names = append(it.names, ws)
		}
	}
	if n, s := tags["addr:housenumber"], tags["addr:street"]; n != "" && s != "" {
		if w := Words(s); len(w) > 0 {
			it.numbers = []string{strings.ToLower(strings.TrimSpace(n)), w[0]}
		}
	}
	return it
}

// PlaceItem prepares a listed place for matching. Its main category comes first.
func PlaceItem(id int64, lat, lon float64, name string, categories []string, phone, address string) *Item {
	it := &Item{ID: id, Lat: lat, Lon: lon, phones: phones(phone), address: " " + strings.Join(Words(address), " ") + " ", kinds: categories}
	for i, c := range categories {
		it.Group |= groupOf(c)
		if i == 0 {
			it.main = it.Group
		}
	}
	if ws := weigh(name); ws != nil {
		it.names = append(it.names, ws)
	}
	// "Bella's (Centre)" is also just "Bella's". What is in brackets or after a
	// dash can be another name for it, but is often only where it is.
	if parts := nameParts.Split(strings.TrimSpace(name), -1); len(parts) > 1 {
		for i, p := range parts {
			if ws := weigh(p); i == 0 && ws != nil && sameTrade(weigh(strings.TrimPrefix(name, p)), it.main) {
				it.names = append(it.names, ws)
			} else if len(ws) > 1 {
				it.parts = append(it.parts, ws)
			}
		}
	}
	return it
}

// AltNames lists a feature's other names.
func AltNames(tags map[string]string) []string {
	var out []string
	for _, k := range []string{"name:en", "name:fr", "alt_name", "official_name", "short_name", "loc_name", "brand", "old_name"} {
		for _, v := range strings.Split(tags[k], ";") {
			if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

func first(tags map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(tags[k]); v != "" {
			return v
		}
	}
	return ""
}

var nonDigits = regexp.MustCompile(`\D+`)

func phones(s string) (out []string) {
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == ',' || r == '/' }) {
		if d := nonDigits.ReplaceAllString(p, ""); len(d) >= 7 {
			out = append(out, d)
		}
	}
	return out
}

// SamePhone tells whether two phone fields share a number, with or without country code.
func SamePhone(a, b string) bool { return samePhones(phones(a), phones(b)) }

func samePhones(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if len(x) > len(y) {
				x, y = y, x
			}
			if strings.HasSuffix(y, strings.TrimLeft(x, "0")) {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------- names

var shortWords = map[string]string{ // one spelling for words written in several ways
	"saint": "st", "sainte": "st", "ste": "st", "street": "st", "avenue": "av", "ave": "av", "road": "rd", "boulevard": "blvd", "drive": "dr",
	"centre": "center", "ctr": "center", "theatre": "theater", "mount": "mt", "north": "n", "south": "s", "east": "e", "west": "w",
	"crescent": "cres", "court": "ct", "square": "sq", "place": "pl", "highway": "hwy", "parkway": "pkwy", "building": "bldg",
	"catholic": "cath", "elementary": "elem", "secondary": "sec", "collegiate": "ci", "university": "univ",
	"community": "comm", "department": "dept", "brothers": "bros", "company": "co", "jewellers": "jewelers", "jewellery": "jewelry",
	"one": "1", "two": "2", "three": "3", "four": "4", "five": "5", "colour": "color", "harbour": "harbor", "neighbourhood": "neighborhood",
	"mkt": "market", "intl": "international", "natl": "national",
}

var fillers = map[string]bool{
	"the": true, "a": true, "an": true, "of": true, "and": true, "at": true, "in": true, "for": true, "by": true, "de": true, "du": true, "la": true,
	"le": true, "les": true, "et": true, "des": true, "inc": true, "ltd": true, "co": true, "corp": true, "llc": true, "limited": true, "llp": true,
}

// Words that say what a place is, not which one: they count little.
var commonWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`restaurant ristorante cafe coffee bar pub grill grille kitchen eatery bistro diner house bakery
		pizza pizzeria sushi noodle noodles store shop shoppe market mart supermarket grocery foods food express center plaza mall
		park playground garden gardens school elem sec cath public college univ campus church temple mosque clinic dental dentist dentistry
		medical health pharmacy hospital physiotherapy rehab wellness spa salon hair nail nails beauty barber barbershop studio
		gym fitness hotel inn suites motel bank branch station st av rd blvd dr cres ct sq pl hwy n s e w library comm
		services service group office law insurance realty auto car repair tire gas parking lot garage cleaners cleaner laundry laundromat
		international national canada canadian british american australian takeout takeaway cuisine chinese indian japanese korean thai italian
		vietnamese mexican halal lounge club art gallery museum theater lake pond creek river beach island dog wine beer liquor
		convenience variety atm fashion shoes clothing jewelers jewelry furniture electronics mobile phone wireless flowers florist books pet`) {
		m[w] = true
	}
	return m
}()

var initials = regexp.MustCompile(`\b(\pL) ?& ?(\pL)\b`) // A&W, H & M

// Words cuts a name into comparable words: no accents, case, punctuation or
// filler words, and one spelling for common abbreviations.
func Words(s string) []string {
	var b strings.Builder
	var last rune
	for _, r := range norm.NFKD.String(initials.ReplaceAllString(strings.ToLower(s), "$1$2")) {
		if unicode.Is(unicode.Han, r) != unicode.Is(unicode.Han, last) {
			b.WriteByte(' ') // "Pearl Food珍珠" is two names in one
		}
		last = r
		switch {
		case unicode.Is(unicode.Mn, r), r == '\'', r == '’', r == '‘', r == '`', r == '.':
			// joins what it stands between: McDonald's, A.B.C.
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	var out []string
	for _, w := range strings.Fields(b.String()) {
		if short, ok := shortWords[w]; ok {
			w = short
		}
		if !fillers[w] {
			out = append(out, w)
		}
	}
	return out
}

var nameParts = regexp.MustCompile(`\s+[-–|/]\s+|\s*[()|:]\s*`)

func weigh(name string) []word {
	var ws []word
	for _, w := range Words(name) {
		weight := 1.0
		if commonWords[w] {
			weight = 0.25
		}
		ws = append(ws, word{w, weight})
	}
	return ws
}

func sameWord(a, b string) bool {
	if a == b {
		return true
	}
	// One letter off, in words long enough that it is a spelling difference.
	if len(a) < 6 || len(b) < 6 || a[0] != b[0] {
		return false
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) > 1 {
		return false
	}
	for _, c := range a {
		if unicode.IsDigit(c) {
			return false
		}
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if len(a) == len(b) {
		return a[i+1:] == b[i+1:]
	}
	return a[i:] == b[i+1:]
}

func total(ws []word) (t float64) {
	for _, w := range ws {
		t += w.weight
	}
	return t
}

func joined(ws []word) string {
	var b strings.Builder
	for _, w := range ws {
		b.WriteString(w.text)
	}
	return b.String()
}

// nameLikeness compares two names: 1 is the same, below 0.6 is different. area
// is for parks and the like, where "Victoria Park Zoo" is another place than "High
// Park"; elsewhere a longer name often just adds the branch: "Bella Town Centre".
func nameLikeness(a, b []word, ga, gb Group, area bool) float64 {
	if joined(a) == joined(b) {
		return 1
	}
	used := make([]bool, len(b))
	shared, distinct := 0.0, 0
	for _, x := range a {
		for j, y := range b {
			if !used[j] && sameWord(x.text, y.text) {
				used[j] = true
				shared += x.weight
				if x.weight == 1 {
					distinct++
				}
				break
			}
		}
	}
	if distinct == 0 {
		return 0 // only words like "Pizza" or "Medical Centre" in common
	}
	if pharmacy(a) != pharmacy(b) && (medical(a) || medical(b)) {
		return 0.4 // the clinic and the pharmacy next to it
	}
	if area && !slices.Equal(within(a), within(b)) {
		return 0.4 // the park and the playground in it
	}
	if !slices.Equal(finance(a), finance(b)) {
		return 0.4 // the bank and its advisers upstairs
	}
	like := 2 * shared / (total(a) + total(b))
	if len(telling(a)) > distinct && len(telling(b)) > distinct {
		// Each has a word of its own: "Pump on Mill Road" and "Crown on Mill Road".
		return min(like, 0.6)
	}
	if !area {
		if len(a) > len(b) {
			a, b, ga = b, a, gb
		}
		if startsWith(b, a) && total(b[len(a):]) <= 2 && sameTrade(b[len(a):], ga) {
			like = max(like, 0.85)
		} else if a, b := telling(a), telling(b); startsWith(b, a) && len(b)-len(a) <= 2 || startsWith(a, b) && len(a)-len(b) <= 2 {
			like = max(like, 0.7)
		}
	}
	return min(like, 0.97)
}

func finance(ws []word) (out []string) {
	for _, w := range ws {
		switch w.text {
		case "financial", "wealth", "insurance", "investments", "mortgage", "mortgages":
			out = append(out, w.text)
		}
	}
	return out
}

// within picks the words for things found inside parks, schools and the like.
func within(ws []word) (out []string) {
	for _, w := range ws {
		switch w.text {
		case "playground", "dog", "pool", "arena", "rink", "stadium", "garden", "gardens", "beach", "library", "gym", "parking":
			out = append(out, w.text)
		}
	}
	return out
}

func pharmacy(ws []word) bool {
	return slices.ContainsFunc(ws, func(w word) bool { return w.text == "pharmacy" })
}

func medical(ws []word) bool {
	return slices.ContainsFunc(ws, func(w word) bool {
		return w.text == "medical" || w.text == "clinic" || w.text == "dental" || w.text == "doctors"
	})
}

func startsWith(long, short []word) bool {
	if len(short) == 0 || len(short) > len(long) {
		return false
	}
	for i := range short {
		if !sameWord(short[i].text, long[i].text) {
			return false
		}
	}
	return true
}

// telling leaves out the words that only say what kind of place it is.
func telling(ws []word) []word {
	return slices.DeleteFunc(slices.Clone(ws), func(w word) bool { return w.weight < 1 })
}

// sameTrade tells whether the words that one name has more are no other trade
// than the shorter name's: "Walmart Pharmacy" is not the store "Walmart".
func sameTrade(more []word, g Group) bool {
	for _, w := range more {
		if t := groupOf(w.text); t != 0 && t&g == 0 {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------- pairs

// Pair is how well a feature f and a place fit.
type Pair struct {
	ID     int64 // of the other side
	Score  float64
	Name   float64
	Meters float64
	Fits   bool // good enough to be the same place, if nothing else competes
	Alike  bool // could well be the same place: don't show both
}

// Compare rates a feature against a place.
func Compare(f, p *Item) Pair {
	pair := Pair{Meters: f.Box.Meters(p.Lat, p.Lon)}
	if pair.Meters > Reach {
		return pair
	}
	if f.label != "" {
		// Nameless, so never surely the same, but one toilet or playground on a spot is enough.
		pair.Alike = pair.Meters <= 60 && slices.ContainsFunc(p.kinds, func(k string) bool { return strings.EqualFold(k, f.label) })
		return pair
	}
	area := f.Group&(Nature|Water|School|Mall|Transport|Civic) != 0 && f.Group&(Shop|Food) == 0
	for _, a := range f.names {
		for _, b := range p.names {
			pair.Name = max(pair.Name, nameLikeness(a, b, f.Group, p.Group, area))
		}
		for _, b := range p.parts {
			if f.Group&p.Group == 0 {
				break // "Kin Bakery - Town Centre" is not the mall
			}
			if n := nameLikeness(a, b, f.Group, p.Group, true); n >= 0.8 {
				pair.Name = max(pair.Name, n)
			}
		}
	}
	// "Lamp Barn Kids" is of the brand Lamp Barn, but not the Lamp Barn.
	for _, a := range f.loose {
		for _, b := range p.names {
			pair.Name = max(pair.Name, min(0.85, nameLikeness(a, b, f.Group, p.Group, area)))
		}
	}
	if pair.Name < 0.4 {
		return pair
	}
	phone := samePhones(f.phones, p.phones)
	number := 0 // 1 same house number, -1 another one in the same street
	if f.numbers != nil {
		if strings.Contains(p.address, " "+f.numbers[0]+" "+f.numbers[1]+" ") {
			number = 1
		} else if m := regexp.MustCompile(` \d+[a-z]? ` + regexp.QuoteMeta(f.numbers[1]) + ` `); m.MatchString(p.address) {
			number = -1
		}
	}
	pair.Score = pair.Name - pair.Meters*perMeter + 0.1*float64(number)
	if phone {
		pair.Score += 0.3
	}
	// A listing's further categories can stray far (a shop's own restaurant is also a
	// "Seafood market"), so they only count for the very same name.
	shares := f.Group&p.main != 0 || f.Group&p.Group != 0 && pair.Name == 1
	if !shares && (phone || number > 0) && pair.Name >= 0.8 && pair.Meters <= 30 && (f.Group|p.Group)&(Parking|Cash|Mall|Auto|Transport|Residence|Nature|Water|Food) == 0 {
		shares = true // same name and address: the two sides just see its trade differently
	}
	if f.care && len(p.kinds) > 0 && groupOf(p.kinds[0]) == Health && pharmacy(weigh(p.kinds[0])) {
		shares = false // the hospital's pharmacy is not the hospital
	}
	unknown := p.Group == 0 || f.Group == 0
	d, n := pair.Meters, pair.Name
	switch {
	case !shares && !unknown:
	case unknown:
		pair.Fits = n >= 0.95 && d <= 50
	case number < 0 && !phone && d > 40:
	case phone && n >= 0.55 && d <= 250:
		pair.Fits = true
	case n >= 0.95:
		pair.Fits = d <= 150
	case n >= 0.9 || n >= 0.8 && !area:
		pair.Fits = d <= 75
	case n >= 0.65 && !area:
		pair.Fits = d <= 30
	}
	switch {
	case pair.Fits:
		pair.Alike = true
	case !shares && !unknown:
		pair.Alike = n == 1 && d <= 20
	case area:
		pair.Alike = n >= 0.9
	default:
		pair.Alike = n >= 0.8 || n >= 0.6 && d <= 60
	}
	return pair
}

// World gives access to what lies around an item: every place within Reach of a
// feature, every feature within Reach of a place.
type World interface {
	PlacesNear(f *Item) ([]*Item, error)
	FeaturesNear(p *Item) ([]*Item, error)
}

// Matcher answers questions about one state of the world.
type Matcher struct {
	World
	places, features map[int64][]Pair // by feature, by place; best first
	items            map[int64]*Item
}

func NewMatcher(w World) *Matcher {
	return &Matcher{World: w, places: map[int64][]Pair{}, features: map[int64][]Pair{}, items: map[int64]*Item{}}
}

func byScore(a, b Pair) int {
	return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.ID, b.ID))
}

// Places lists the places that could be f, best first.
func (m *Matcher) Places(f *Item) ([]Pair, error) {
	if out, ok := m.places[f.ID]; ok {
		return out, nil
	}
	near, err := m.PlacesNear(f)
	if err != nil {
		return nil, err
	}
	out := []Pair{}
	for _, p := range near {
		if pair := Compare(f, p); pair.Alike {
			pair.ID = p.ID
			m.items[p.ID] = p
			out = append(out, pair)
		}
	}
	slices.SortFunc(out, byScore)
	m.places[f.ID] = out
	return out, nil
}

// Features lists the features that could be p, best first.
func (m *Matcher) Features(p *Item) ([]Pair, error) {
	if out, ok := m.features[p.ID]; ok {
		return out, nil
	}
	near, err := m.FeaturesNear(p)
	if err != nil {
		return nil, err
	}
	out := []Pair{}
	for _, f := range near {
		if pair := Compare(f, p); pair.Alike {
			pair.ID = f.ID
			m.items[f.ID] = f
			out = append(out, pair)
		}
	}
	slices.SortFunc(out, byScore)
	m.features[p.ID] = out
	return out, nil
}

// Match returns the place that f is, or nil. The two must be each other's best
// choice, by a margin, unless the runner-up clearly belongs to someone else.
func (m *Matcher) Match(f *Item) (*Pair, error) {
	ps, err := m.Places(f)
	if err != nil || len(ps) == 0 || !ps[0].Fits {
		return nil, err
	}
	best := ps[0]
	for _, rival := range ps[1:] {
		if rival.Score < best.Score-margin {
			break
		}
		theirs, err := m.Features(m.items[rival.ID])
		if err != nil {
			return nil, err
		}
		if len(theirs) == 0 || theirs[0].ID == f.ID || !theirs[0].Fits || theirs[0].Score < rival.Score+margin {
			return nil, nil
		}
	}
	fs, err := m.Features(m.items[best.ID])
	if err != nil || len(fs) == 0 || fs[0].ID != f.ID {
		return nil, err
	}
	for _, rival := range fs[1:] {
		if rival.Score < best.Score-margin {
			break
		}
		theirs, err := m.Places(m.items[rival.ID])
		if err != nil {
			return nil, err
		}
		if len(theirs) == 0 || theirs[0].ID == best.ID || !theirs[0].Fits || theirs[0].Score < rival.Score+margin {
			return nil, nil
		}
	}
	best.Score = math.Round(best.Score*100) / 100
	return &best, nil
}
