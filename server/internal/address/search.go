package address

import (
	"cmp"
	"context"
	"math"
	"math/bits"
	"regexp"
	"slices"
	"strings"
)

// Finding by text. A text can often be read in several ways ("1204-88 Example St": unit and
// number, or a range), so each reading is tried, and each street gets a cost for whatever
// doesn't fit: words left over, words missing, another type or direction, typos, a house
// number that isn't there. The cheapest win; distance decides between equals.

// Match says how well a result answers.
const (
	Exact        = "exact"    // this very house
	Near         = "near"     // the house is not listed; placed between or beside its neighbours
	Street       = "street"   // the street, no house number asked or none like it there
	CrossingOf   = "crossing" // of two streets
	PostcodeArea = "postcode"
	Area         = "area" // a town or neighbourhood
)

// Result is one address found.
type Result struct {
	Match    string `json:"match"`
	Label    string `json:"label"`  // all in one line
	Name     string `json:"name"`   // its first part, such as "12 Example St"
	Detail   string `json:"detail"` // the rest, such as "Springfield, EX AB1 2CD"
	Number   string `json:"number,omitempty"`
	Unit     string `json:"unit,omitempty"` // as typed; not checked
	Street   string `json:"street,omitempty"`
	Cross    string `json:"crossStreet,omitempty"`
	Locality string `json:"locality,omitempty"`
	City     string `json:"city,omitempty"`
	Region   string `json:"region,omitempty"`
	Postcode string `json:"postcode,omitempty"`

	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
	// Accuracy of the position: building, block, between (two neighbours), or center (of a street or area).
	Accuracy string      `json:"accuracy"`
	Closest  []string    `json:"closest,omitempty"` // near: the listed numbers it was placed by
	BBox     *[4]float64 `json:"bbox,omitempty"`    // of streets, postcodes and areas
	Distance *int        `json:"distance"`          // metres from the point given
	Source   string      `json:"source,omitempty"`

	cost   float64
	text   float64 // the part of it that is about the words
	street uint32
}

// Query is what to look for, and around where.
type Query struct {
	Text  string
	Near  *[2]float64 // lat, lon
	Limit int
}

// Answer lists results, best first.
type Answer struct {
	Results []Result `json:"results"`
	// Likely says that the text reads like an address, so the results belong before places.
	Likely bool `json:"likely"`
}

type token struct {
	word   string // as compared
	raw    string
	after  bool // behind a comma
	typing bool // the last word, maybe not finished
}

type reading struct {
	number *Number
	unit   string
	tokens []token
	cost   float64
}

var (
	unitWord   = regexp.MustCompile(`(?i)(?:^|[\s,])(?:(?:unit|apt|apartment|suite|room|app|bureau)(?:\.?\s*#?\s*([a-z]{0,3}\d{1,5}[a-z]?)|(?:\.\s*|\s+|\s*#\s*)([a-z]))|ste\.?\s*#?\s*(\d{1,5}[a-z]?)|#\s*([a-z]{0,3}\d{1,5}[a-z]?))(?:[\s,]|$)`)
	unitDash   = regexp.MustCompile(`(?i)^\s*#?([a-z]{0,3}\d{1,5}[a-z]?|[a-z]{1,2})\s*[-–]\s*(\d{1,7}(?:\s?[a-z])?(?:\s*(?:1/2|½))?)\s+(\S.*)$`)
	numberHead = regexp.MustCompile(`(?i)^\s*(\d{1,7})(?:\s*(1/2|½)|([a-z]))?[\s,]+(\S.*)$`)
	numberTail = regexp.MustCompile(`(?i)^(\D[^,]*?)\s+(\d{1,7}[a-z]?)\s*(,.*)?$`)
	looseTail  = regexp.MustCompile(`(?i)^([^,]*[a-z][^,]*?)[\s,]+(\d{1,5})\s*(,.*)?$`)
	between    = regexp.MustCompile(`(?i)\s*(?:&|@|\+|×)\s*|\s+(?:and|at|et|x)\s+|\s*/\s*`)
	cornerOf   = regexp.MustCompile(`(?i)^\s*(?:the\s+)?(?:corner|intersection|crossing)\s+(?:of\s+)?`)
	half       = regexp.MustCompile(`\d\s*/\s*\d|½`)
)

func tokens(text string) []token {
	var out []token
	for i, part := range strings.Split(text, ",") {
		raw := words(part)
		// Words are made alike one by one, except those that belong together ("thirty ninth").
		same := alike(raw)
		if len(same) != len(raw) {
			raw = same
		}
		for j, w := range same {
			out = append(out, token{word: w, raw: raw[j], after: i > 0})
		}
	}
	if len(out) > 14 {
		out = out[:14]
	}
	if n := len(out); n > 0 && text != "" && !strings.ContainsAny(text[len(text)-1:], " ,.") {
		out[n-1].typing = true
	}
	return out
}

func readings(text string) []reading {
	unit := ""
	if m := unitWord.FindStringSubmatchIndex(text); m != nil {
		for g := 1; g <= 4; g++ {
			if m[2*g] >= 0 {
				unit = strings.ToUpper(text[m[2*g]:m[2*g+1]])
			}
		}
		text = strings.TrimLeft(text[:m[0]]+" "+text[m[1]:], " ,")
		text = strings.TrimPrefix(text, "- ")
	}
	var out []reading
	add := func(number, unit, rest string, cost float64) {
		r := reading{unit: strings.ToUpper(unit), tokens: tokens(rest), cost: cost}
		if number != "" {
			n, ok := ParseNumber(number)
			if !ok {
				return
			}
			r.number = &n
		}
		if len(r.tokens) > 0 {
			out = append(out, r)
		}
	}
	if m := unitDash.FindStringSubmatch(text); m != nil && unit == "" {
		add(m[2], m[1], m[3], 0)
		add(m[1], "", m[3], 0.15) // a range
		return out
	}
	if m := numberHead.FindStringSubmatch(text); m != nil {
		rest := m[4]
		add(m[1]+m[3]+" "+m[2], unit, rest, 0)
		if f := strings.Fields(rest); m[2] == "" && m[3] == "" && len(f) > 1 && len(f[0]) == 1 && f[0][0]|32 >= 'a' && f[0][0]|32 <= 'z' {
			add(m[1]+f[0], unit, strings.Join(f[1:], " "), 0.2) // "12 a Example St"
		}
		if t := looseTail.FindStringSubmatch(rest); t != nil && unit == "" { // "88 Example St 1204"
			cost := 0.1
			if ws := alike(words(t[1])); len(ws) > 0 && numbered[ws[len(ws)-1]] && ws[len(ws)-1] != "st" { // or is it County Road 11?
				cost = 0.3
			}
			add(m[1]+m[3]+" "+m[2], t[2], t[1]+t[3], cost)
		}
		add("", unit, text, 0.3) // "7 Highway"
		return out
	}
	add("", unit, text, 0)
	if m := numberTail.FindStringSubmatch(text); m != nil {
		add(m[2], unit, m[1]+m[3], 0.1)
	}
	return out
}

// ---------------------------------------------------------------- one reading against all streets

// span is one or two words of the text and the street words they may stand for.
type span struct {
	mask  uint32
	words map[uint32]float32
}

// place is some words of the text that name a town, neighbourhood or region.
type place struct {
	mask   uint32
	key    string
	areas  []uint32
	region string
	cost   float64
}

type look struct {
	ix     *index
	near   *[2]float64
	tokens []token
	spans  []span
	places []place
	code   *codeHit
}

type codeHit struct {
	mask     uint32
	prefix   string // without spaces
	whole    bool
	lat, lon float64
}

const (
	costType      = 1.0 // another type of street
	costNoType    = 0.1 // type not given
	costDir       = 0.95
	costNoDir     = 0.12
	costExtraDir  = 0.4
	costLeftOver  = 2.0  // a word that means nothing here
	costMissing   = 1.0  // a word of the street that wasn't given
	costNear      = 0.55 // as much as some 70 km: beyond that, a near miss close by is likelier meant
	costNoNumber  = 1.4
	costSuffix    = 0.3
	costOtherTown = 0.9 // near a town, but the lists put it in another
	costOnlyCity  = 0.1 // in that municipality, but in another town of it
	costBehind    = 0.4 // the street's name behind a comma
	good          = 0.75
	fine          = 0.3
	mostStreets   = 40000
	manyUses      = 1500
	mostNumbers   = 400 // streets whose house numbers are looked at
	fullDistance  = 1.1
	halfDistanceM = 3000.0
)

// distance costs more the farther, but never as much as a wrong name.
func distanceCost(m float64) float64 { return min(fullDistance, 0.12*math.Log2(1+m/halfDistanceM)) }

func (ix *index) look(tokens []token, near *[2]float64, code *codeHit, typos bool) *look {
	l := &look{ix: ix, near: near, tokens: tokens, code: code}
	for i, t := range tokens {
		if code != nil && code.mask&(1<<i) != 0 {
			continue
		}
		s := span{1 << i, map[uint32]float32{}}
		if id, ok := ix.words[t.word]; ok {
			s.words[id] = 0
		}
		if t.typing && len(t.raw) > 1 && !isNumber(t.raw) && canon[t.raw] == "" {
			for _, id := range ix.starting(t.raw, 400) {
				if _, ok := s.words[id]; !ok {
					s.words[id] = 0.08 + 0.01*float32(min(5, len(ix.list[id])-len(t.raw)))
				}
			}
		}
		if typos {
			for id, d := range ix.typos(t.raw) {
				if _, ok := s.words[id]; !ok {
					s.words[id] = 0.1 + 0.25*float32(d)
				}
			}
		}
		l.spans = append(l.spans, s)
		if i > 0 && tokens[i-1].after == t.after {
			if id, ok := ix.words[tokens[i-1].word+t.word]; ok {
				l.spans = append(l.spans, span{3 << (i - 1), map[uint32]float32{id: 0.05}})
			}
		}
	}
	l.findPlaces(typos)
	return l
}

func (l *look) findPlaces(typos bool) {
	n := len(l.tokens)
	for from := range n {
		for to := from + 1; to <= min(n, from+5); to++ {
			mask := uint32(1<<to - 1<<from)
			if l.code != nil && l.code.mask&mask != 0 {
				break
			}
			key := joinWords(l.tokens[from:to])
			if r, ok := regions[key]; ok {
				l.places = append(l.places, place{mask: mask, region: r})
			}
			if a := l.ix.named[key]; a != nil {
				l.places = append(l.places, place{mask: mask, key: key, areas: a})
			}
			last := l.tokens[to-1]
			if last.typing && len(key) > 1 {
				i, _ := slices.BinarySearch(l.ix.names, key)
				for k := 0; i < len(l.ix.names) && k < 30 && strings.HasPrefix(l.ix.names[i], key); i, k = i+1, k+1 {
					if name := l.ix.names[i]; name != key {
						l.places = append(l.places, place{mask: mask, key: name, areas: l.ix.named[name], cost: 0.1})
					}
				}
			}
			if typos && len(key) > 4 {
				for _, name := range l.ix.names {
					if d := edits(key, name, 2); d > 0 && d <= 2 {
						l.places = append(l.places, place{mask: mask, key: name, areas: l.ix.named[name], cost: 0.1 + 0.25*float64(d)})
					}
				}
			}
		}
	}
	// Longer names first, so "Springfield Heights" isn't Springfield with a word left over.
	slices.SortStableFunc(l.places, func(a, b place) int {
		return cmp.Or(cmp.Compare(bits.OnesCount32(b.mask), bits.OnesCount32(a.mask)), cmp.Compare(a.cost, b.cost))
	})
}

func joinWords(ts []token) string {
	ws := make([]string, len(ts))
	for i, t := range ts {
		ws[i] = t.word
	}
	return strings.Join(ws, " ")
}

// reach is how far from its middle a place extends, for streets that the lists put elsewhere.
func (a *areaInfo) reach() float64 {
	switch a.kind {
	case "neighbourhood", "quarter", "hamlet":
		return 2500
	case "suburb", "village", "borough":
		return 5000
	case "town":
		return 8000
	case "city":
		return 15000
	}
	return 0
}

// holds tells whether a street lies in a place, and what is wrong with saying so.
func (l *look) holds(p *place, s *streetInfo) (float64, bool) {
	in := &l.ix.areas[s.area]
	if p.region != "" {
		return 0, p.region == anyRegion || in.region == "" || in.region == p.region
	}
	if in.key == p.key {
		return 0, true
	}
	if in.cityKey == p.key {
		return costOnlyCity, true
	}
	official, close := false, false
	for _, id := range p.areas {
		a := &l.ix.areas[id]
		official = official || a.kind == ""
		close = close || a.kind != "" && s.away(a.lat, a.lon) < a.reach()
	}
	if official {
		return costOtherTown, close
	}
	return 0, close
}

// fit gives the cost of taking the text for street id, without its house number.
func (l *look) fit(id uint32) float64 {
	s := &l.ix.streets[id]
	cost := 0.0
	var used uint32
	take := func(want uint32) bool {
		best, by := float32(math.MaxFloat32), uint32(0)
		for i := range l.spans {
			if c, ok := l.spans[i].words[want]; ok && l.spans[i].mask&used == 0 && c < best {
				best, by = c, l.spans[i].mask
			}
		}
		if by == 0 {
			return false
		}
		used |= by
		cost += float64(best)
		return true
	}
	core := l.ix.core(s)
	missing, telling := 0.0, false
	if s.joined == 0 || !take(s.joined) {
		for _, w := range core {
			if !take(w) {
				if missing++; isNumber(l.ix.list[w]) { // County Road 11 is not County Road 12
					missing++
				}
			} else if w != l.ix.saint {
				telling = true
			}
		}
	} else {
		telling = true
	}
	if !telling { // "St" alone is no reason to think of St Clair
		return math.Inf(1)
	}
	typing := l.tokens[len(l.tokens)-1].typing
	if missing > 0 {
		m := costMissing * missing
		if typing && used>>(len(l.tokens)-1)&1 == 1 { // the rest may still come
			m *= 0.5
		}
		cost += m
	}
	firstPart := false // is there anything but the street before the comma?
	for i, t := range l.tokens {
		if !t.after && used&(1<<i) == 0 && typeShown[t.word] == "" && dirShown[t.word] == "" {
			firstPart = true
		}
	}
	if firstPart {
		for i, t := range l.tokens {
			if t.after && used&(1<<i) != 0 {
				cost += costBehind
				break
			}
		}
	}
	// Type and direction, spelled out or begun.
	find := func(want string, shown map[string]string) (hit, other int) {
		hit, other = -1, -1
		for i, t := range l.tokens {
			if used&(1<<i) != 0 || t.after {
				continue
			}
			if want != "" && t.word == want {
				return i, other
			}
			if shown[t.word] != "" && other < 0 {
				other = i
			}
			if t.typing && want != "" {
				for _, sp := range spellings {
					if canon[sp] == want && strings.HasPrefix(sp, t.raw) {
						hit = i
					}
				}
			}
		}
		return hit, other
	}
	hit, other := find(s.typ, typeShown)
	switch {
	case hit >= 0:
		used |= 1 << hit
	case s.typ == "" && other >= 0:
		cost += costNoType // left over below, unless it is part of a town's name
	case other >= 0 && !l.placeWord(other, used, s):
		used |= 1 << other
		cost += costType
	case s.typ != "":
		cost += costNoType
	}
	hit, other = find(s.dir, dirShown)
	switch {
	case hit >= 0:
		used |= 1 << hit
	case other >= 0 && !l.placeWord(other, used, s):
		used |= 1 << other
		if s.dir != "" {
			cost += costDir
		} else {
			cost += costExtraDir
		}
	case s.dir != "":
		cost += costNoDir
	}
	if l.code != nil {
		used |= l.code.mask
	}
	// The rest must be where the street is.
	for i := range l.places {
		if p := &l.places[i]; p.mask&used == 0 {
			if c, ok := l.holds(p, s); ok {
				used |= p.mask
				cost += p.cost + c
			}
		}
	}
	for i, t := range l.tokens {
		if used&(1<<i) == 0 {
			if t.typing && len(t.raw) < 3 && canon[t.raw] == "" {
				cost += costLeftOver / 3
			} else {
				cost += costLeftOver
			}
		}
	}
	return cost
}

// placeWord tells whether a word belongs to the name of a place the street is in: the
// "North" of "Example St North Springfield".
func (l *look) placeWord(i int, used uint32, s *streetInfo) bool {
	for k := range l.places {
		if p := &l.places[k]; p.mask&(1<<i) != 0 && p.mask&used == 0 && bits.OnesCount32(p.mask) > 1 {
			if _, ok := l.holds(p, s); ok {
				return true
			}
		}
	}
	return false
}

type hit struct {
	street uint32
	text   float64 // without distance
	cost   float64
}

// streets lists the streets that fit best.
func (l *look) streets(most int) []hit {
	seen := map[uint32]bool{}
	var out []hit
	from := func(s *span) {
		for w := range s.words {
			for _, id := range l.ix.uses[w] {
				if seen[id] || len(seen) >= mostStreets {
					continue
				}
				seen[id] = true
				c := l.fit(id)
				if c > 4 {
					continue
				}
				out = append(out, hit{id, c, c + l.where(id)})
			}
		}
	}
	// Rare words first, and names before words that only say what kind of street it is.
	// Common ones ("lake") are left out when the others found something fine.
	type source struct {
		span   *span
		uses   int
		common bool
	}
	var order []source
	for i := range l.spans {
		s := source{span: &l.spans[i]}
		t := l.tokens[trailing(s.span.mask)]
		s.common = bits.OnesCount32(s.span.mask) == 1 && (typeShown[t.word] != "" || dirShown[t.word] != "")
		for w := range s.span.words {
			s.uses += len(l.ix.uses[w])
		}
		order = append(order, s)
	}
	slices.SortStableFunc(order, func(a, b source) int {
		if a.common != b.common {
			if a.common {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.uses, b.uses)
	})
	for _, s := range order {
		if s.uses > manyUses && slices.ContainsFunc(out, func(h hit) bool { return h.text < fine }) {
			break
		}
		from(s.span)
	}
	slices.SortFunc(out, func(a, b hit) int { return cmp.Or(cmp.Compare(a.cost, b.cost), cmp.Compare(a.street, b.street)) })
	return out[:min(len(out), most)]
}

func trailing(m uint32) int {
	i := 0
	for m&1 == 0 {
		m >>= 1
		i++
	}
	return i
}

// where is the part of the cost that depends on the place: near the user, or the postcode.
func (l *look) where(id uint32) float64 {
	s := &l.ix.streets[id]
	c := -0.03 * math.Log10(1+float64(s.houses)) // of two alike, rather the longer
	if l.code != nil {
		return c + 2*distanceCost(s.away(l.code.lat, l.code.lon))
	}
	if l.near != nil {
		c += distanceCost(s.away(l.near[0], l.near[1]))
	}
	return c
}

// ---------------------------------------------------------------- house numbers

// locate finds a number among a street's houses.
func locate(hs []house, want Number) (match string, lat, lon float64, at *house, closest []string) {
	i, _ := slices.BinarySearchFunc(hs, want, func(h house, n Number) int {
		return cmp.Or(cmp.Compare(h.N, n.N), cmp.Compare(h.Suffix, n.Suffix))
	})
	if i < len(hs) && hs[i].Number == want {
		// The same number twice on a street of one town: prefer a known building.
		best := i
		for j := i; j < len(hs) && hs[j].Number == want; j++ {
			if hs[best].block && !hs[j].block {
				best = j
			}
		}
		lat, lon = hs[best].at()
		return Exact, lat, lon, &hs[best], nil
	}
	first, _ := slices.BinarySearchFunc(hs, want.N, func(h house, n uint32) int { return cmp.Compare(h.N, n) })
	if first < len(hs) && hs[first].N == want.N { // 12 for 12A
		lat, lon = hs[first].at()
		return Near, lat, lon, &hs[first], []string{hs[first].String()}
	}
	// Even and odd numbers are on different sides.
	var low, high *house
	for j := first - 1; j >= 0 && low == nil; j-- {
		if hs[j].N%2 == want.N%2 {
			low = &hs[j]
		}
	}
	for j := first; j < len(hs) && high == nil; j++ {
		if hs[j].N%2 == want.N%2 {
			high = &hs[j]
		}
	}
	reach := max(60, want.N/50) // numbers of country roads run into the thousands
	if low != nil && want.N-low.N > reach {
		low = nil
	}
	if high != nil && high.N-want.N > reach {
		high = nil
	}
	if low != nil && high != nil {
		y1, x1 := low.at()
		y2, x2 := high.at()
		if meters(y1, x1, y2, x2) < 1500 {
			f := float64(want.N-low.N) / float64(high.N-low.N)
			h := low
			if f > 0.5 {
				h = high
			}
			return Near, y1 + (y2-y1)*f, x1 + (x2-x1)*f, h, []string{low.String(), high.String()}
		}
	}
	h := low
	if h == nil || high != nil && high.N-want.N < want.N-low.N {
		h = high
	}
	if h == nil {
		return Street, 0, 0, nil, nil
	}
	lat, lon = h.at()
	return Near, lat, lon, h, []string{h.String()}
}

func (ix *index) base(id uint32) Result {
	s := &ix.streets[id]
	a := &ix.areas[s.area]
	return Result{Street: s.name, Locality: a.name, City: a.city, Region: a.region, street: id}
}

// finish writes the lines people read.
func (r *Result) finish(near *[2]float64) {
	if r.Name == "" {
		r.Name = strings.TrimSpace(r.Number + " " + r.Street)
		if r.Unit != "" {
			r.Name = r.Unit + "-" + r.Name
		}
	}
	r.Postcode = showPostcode(r.Postcode)
	r.Detail = r.Locality
	tail := strings.TrimSpace(r.Region + " " + r.Postcode)
	if r.Match == PostcodeArea {
		tail = r.Region
	}
	if tail != "" {
		if r.Detail != "" {
			r.Detail += ", "
		}
		r.Detail += tail
	}
	r.Label = r.Name
	if r.Detail != "" {
		r.Label += ", " + r.Detail
	}
	r.Lat, r.Lon = round(r.Lat), round(r.Lon)
	if near != nil {
		d := int(math.Round(meters(near[0], near[1], r.Lat, r.Lon)))
		r.Distance = &d
	}
}

func round(x float64) float64 { return math.Round(x*1e6) / 1e6 }

func (ix *index) street(id uint32) Result {
	s := &ix.streets[id]
	r := ix.base(id)
	r.Match, r.Accuracy, r.Lat, r.Lon = Street, "center", float64(s.lat), float64(s.lon)
	r.BBox = &[4]float64{round(float64(s.west)), round(float64(s.south)), round(float64(s.east)), round(float64(s.north))}
	return r
}

func (ix *index) house(id uint32, codes []string, h *house) Result {
	r := ix.base(id)
	r.Number, r.Accuracy = h.String(), "building"
	r.Lat, r.Lon = h.at()
	if h.block {
		r.Accuracy = "block"
	}
	if h.code > 0 {
		r.Postcode = codes[h.code-1]
	}
	if int(h.source) < len(ix.sources) {
		r.Source = ix.sources[h.source].Name
	}
	return r
}

// answer turns a street that fits into a result for this reading.
func (l *look) answer(ctx context.Context, r *reading, h hit) (Result, error) {
	ix, s := l.ix, &l.ix.streets[h.street]
	if r.number == nil {
		out := ix.street(h.street)
		out.cost, out.text = h.cost+r.cost, h.text+r.cost
		return out, nil
	}
	var out Result
	match := Street
	n := r.number.N
	if margin := max(60, n/50); s.houses > 0 && n+margin >= s.low && n <= s.high+margin {
		codes, hs, err := ix.housesOf(ctx, h.street)
		if err != nil {
			return out, err
		}
		m, lat, lon, at, closest := locate(hs, *r.number)
		if match = m; at != nil {
			out = ix.house(h.street, codes, at)
			out.Match, out.Closest, out.Number, out.Unit = m, closest, r.number.String(), r.unit
			out.Lat, out.Lon = lat, lon
			out.cost = h.text + r.cost + l.where(h.street)
			if len(closest) == 2 {
				out.Accuracy = "between"
			}
			if m == Near {
				out.cost += costNear
				if len(closest) == 1 && at.N == n {
					out.cost += costSuffix - costNear
				}
			}
			if l.near != nil && l.code == nil {
				out.cost += distanceCost(meters(l.near[0], l.near[1], lat, lon)) - distanceCost(s.away(l.near[0], l.near[1]))
			}
			if l.code != nil && !strings.HasPrefix(out.Postcode, l.code.prefix) {
				out.cost += 0.3
			}
		}
	}
	if match == Street {
		out = ix.street(h.street)
		out.cost = h.cost + r.cost + costNoNumber
	}
	out.text = h.text + r.cost
	return out, nil
}

// ---------------------------------------------------------------- everything together

// Search answers a text.
func (ix *index) Search(ctx context.Context, q Query) (Answer, error) {
	text := strings.TrimLeft(q.Text, " ,")
	var all []Result
	for _, typos := range []bool{false, true} {
		crossed, err := ix.searchCrossing(ctx, text, q.Near, typos)
		if err != nil {
			return Answer{}, err
		}
		all = append(all, crossed...)
		if len(crossed) == 0 || crossed[0].cost > good {
			for _, r := range readings(text) {
				found, err := ix.searchReading(ctx, &r, q.Near, typos)
				if err != nil {
					return Answer{}, err
				}
				all = append(all, found...)
			}
		}
		if slices.ContainsFunc(all, func(r Result) bool { return r.text < good && (r.far(q.Near) < 0.4 || r.Match == Exact) }) {
			break
		}
	}
	slices.SortStableFunc(all, func(a, b Result) int { return cmp.Compare(a.cost, b.cost) })
	out := Answer{Results: []Result{}}
	best := math.Inf(1)
	for _, r := range all {
		if r.text > costLeftOver-0.1 {
			continue
		}
		if len(out.Results) >= q.Limit || r.cost > best+0.9 {
			break
		}
		best = min(best, r.cost)
		r.finish(q.Near)
		if !slices.ContainsFunc(out.Results, func(o Result) bool { return o.same(&r) }) {
			out.Results = append(out.Results, r)
		}
	}
	if len(out.Results) > 0 {
		b := &out.Results[0]
		switch b.Match {
		case Exact, Near, CrossingOf, PostcodeArea:
			out.Likely = b.text < 1.3
		case Street:
			out.Likely = b.text < 0.45 && saysStreet(q.Text, b.Street)
		}
	}
	return out, nil
}

// far is the part of a result's cost that is only distance.
func (r *Result) far(near *[2]float64) float64 {
	if near == nil {
		return 0
	}
	return distanceCost(meters(near[0], near[1], r.Lat, r.Lon))
}

// saysStreet reports whether text gives the street with its type. "Something Park" doesn't
// mean "Something Park Lane": it is more likely a park.
func saysStreet(text, street string) bool {
	typ := ""
	for _, t := range tokens(street) {
		if typeShown[t.word] != "" {
			typ = t.word
		}
	}
	ts := tokens(text)
	return typ != "" && len(ts) > 1 && slices.ContainsFunc(ts, func(t token) bool { return t.word == typ && !t.after })
}

func (r *Result) same(o *Result) bool {
	if r.Label == o.Label {
		return true
	}
	return r.Match != Street && r.Match != Area && r.Number == o.Number && r.Match == o.Match && meters(r.Lat, r.Lon, o.Lat, o.Lon) < 40
}

func (ix *index) searchReading(ctx context.Context, r *reading, near *[2]float64, typos bool) ([]Result, error) {
	code, err := ix.findCode(ctx, r.tokens)
	if err != nil {
		return nil, err
	}
	var out []Result
	l := ix.look(r.tokens, near, code, typos)
	if r.number == nil {
		if code != nil && bits.OnesCount32(code.mask) == len(r.tokens) {
			return ix.postcode(ctx, code, r.cost, near)
		}
		out = append(out, l.areas(r)...)
	}
	most := 12
	if r.number != nil {
		most = mostNumbers
	}
	hits := l.streets(most)
	for _, h := range hits {
		// Nothing later can beat what is there once text and distance alone cost more.
		if h.text > hits[0].text+2 {
			continue
		}
		res, err := l.answer(ctx, r, h)
		if err != nil {
			return nil, err
		}
		out = append(out, res)
	}
	return out, nil
}

// areas answers with towns and neighbourhoods, when the whole text names one.
func (l *look) areas(r *reading) []Result {
	var out []Result
	all := uint32(1<<len(l.tokens) - 1)
	for i := range l.places {
		p := &l.places[i]
		cost := p.cost + r.cost + 0.05
		for k := range l.places { // "Springfield, EX"
			if o := &l.places[k]; o.region != "" && p.region == "" && o.mask&p.mask == 0 && o.mask|p.mask == all {
				p = &place{mask: all, key: p.key, areas: p.areas, cost: p.cost}
			}
		}
		if p.mask != all || p.region != "" {
			continue
		}
		byCity := map[string]*Result{} // a municipality of several towns is one result
		for _, id := range p.areas {
			a := &l.ix.areas[id]
			res := Result{Match: Area, Name: a.name, City: a.city, Region: a.region, Lat: a.lat, Lon: a.lon, Accuracy: "center", cost: cost, text: cost}
			if a.key != p.key { // found as the municipality of its towns
				res.Name = a.city
			}
			if a.city != "" && a.city != res.Name {
				res.Locality = a.city
			}
			if a.kind == "" {
				res.cost -= 0.04 * math.Log10(1+float64(a.houses))
			}
			if l.near != nil {
				res.cost += 0.4 * distanceCost(meters(l.near[0], l.near[1], a.lat, a.lon))
			}
			k := res.Name + "|" + res.City + "|" + res.Region
			if o := byCity[k]; o == nil || res.cost < o.cost {
				byCity[k] = &res
			}
		}
		for _, res := range byCity {
			out = append(out, *res)
		}
	}
	return out
}

// ---------------------------------------------------------------- postcodes

var codeLike = regexp.MustCompile(`^(?:[A-Z]{1,2}\d[A-Z\d]{0,6}|\d{5}|\d{4}[A-Z]{2})$`)

// findCode looks for a postcode among the words, whole or begun.
func (ix *index) findCode(ctx context.Context, ts []token) (*codeHit, error) {
	for i := range ts {
		for n := 2; n >= 1; n-- {
			if i+n > len(ts) {
				continue
			}
			s := strings.ToUpper(ts[i].raw)
			if n == 2 {
				s += strings.ToUpper(ts[i+1].raw)
			}
			if !codeLike.MatchString(s) || i+n < len(ts) && n == 1 && len(s) < 5 {
				continue
			}
			var c codeHit
			var count int
			// A range scan: every code that begins with s.
			row := ix.db.QueryRowContext(ctx, `SELECT count(*), coalesce(avg(lat),0), coalesce(avg(lon),0), coalesce(min(code)=?1,0) FROM postcodes WHERE code >= ?1 AND code < ?1 || 'ZZZZZZZ'`, s)
			if err := row.Scan(&count, &c.lat, &c.lon, &c.whole); err != nil {
				return nil, err
			}
			if count == 0 && len(s) == 6 { // a code no list has: what it begins with is still known
				s = s[:3]
				if err := ix.db.QueryRowContext(ctx, `SELECT count(*), coalesce(avg(lat),0), coalesce(avg(lon),0) FROM postcodes WHERE code >= ?1 AND code < ?1 || 'ZZZZZZZ'`, s).Scan(&count, &c.lat, &c.lon); err != nil {
					return nil, err
				}
			}
			if count == 0 || !c.whole && len(s) < 3 {
				continue
			}
			c.mask, c.prefix = uint32(1<<(i+n)-1<<i), s
			return &c, nil
		}
	}
	return nil, nil
}

func (ix *index) postcode(ctx context.Context, c *codeHit, cost float64, near *[2]float64) ([]Result, error) {
	var area int64
	r := Result{Match: PostcodeArea, Accuracy: "center", Postcode: c.prefix, Name: showPostcode(c.prefix), cost: cost, text: cost}
	var b [4]float64
	if err := ix.db.QueryRowContext(ctx, `SELECT min(west), min(south), max(east), max(north) FROM postcodes WHERE code >= ?1 AND code < ?1 || 'ZZZZZZZ'`, c.prefix).Scan(&b[0], &b[1], &b[2], &b[3]); err != nil {
		return nil, err
	}
	if err := ix.db.QueryRowContext(ctx, `SELECT area FROM postcodes WHERE code >= ?1 AND code < ?1 || 'ZZZZZZZ' GROUP BY area ORDER BY sum(houses) DESC LIMIT 1`, c.prefix).Scan(&area); err != nil {
		return nil, err
	}
	for i := range b {
		b[i] = round(b[i])
	}
	a := &ix.areas[area-1]
	r.Locality, r.City, r.Region, r.Lat, r.Lon, r.BBox = a.name, a.city, a.region, c.lat, c.lon, &b
	return []Result{r}, nil
}

// ---------------------------------------------------------------- crossings

func (ix *index) searchCrossing(ctx context.Context, text string, near *[2]float64, typos bool) ([]Result, error) {
	corner := cornerOf.FindStringIndex(text)
	if corner != nil {
		text = text[corner[1]:]
	}
	if half.MatchString(text) {
		return nil, nil
	}
	var out []Result
	for _, m := range between.FindAllStringIndex(text, 3) {
		a, b := tokens(text[:m[0]]), tokens(text[m[1]:])
		if len(a) == 0 || len(b) == 0 {
			continue
		}
		a[len(a)-1].typing = false
		sides := [2]*look{ix.look(a, near, nil, typos), ix.look(b, near, nil, typos)}
		for one, l := range sides {
			other := sides[1-one]
			fits := map[uint32]float64{}
			for _, h := range l.streets(80) {
				if h.text > 1.4 {
					continue
				}
				ms, err := ix.crossingsOf(ctx, h.street)
				if err != nil {
					return nil, err
				}
				for _, c := range ms {
					cost, ok := fits[c.other]
					if !ok {
						cost = other.fit(c.other)
						fits[c.other] = cost
					}
					if cost > 1.4 {
						continue
					}
					first, second := h.street, c.other
					if one == 1 {
						first, second = second, first
					}
					r := ix.base(first)
					r.Match, r.Accuracy, r.Cross, r.Lat, r.Lon = CrossingOf, "building", ix.streets[second].name, c.lat, c.lon
					r.text = h.text + cost
					r.cost = r.text
					if near != nil {
						r.cost += distanceCost(meters(near[0], near[1], c.lat, c.lon))
					}
					// Longer streets cross at the better known corners.
					r.cost -= 0.03 * math.Log10(1+float64(ix.streets[first].houses)+float64(ix.streets[second].houses))
					out = append(out, r)
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Result) int { return cmp.Compare(a.cost, b.cost) })
	return ix.corners(out), nil
}

// corners joins what is one corner to people: divided roads meet several times, and a
// street can change its name's direction right there.
func (ix *index) corners(in []Result) []Result {
	var out []Result
	for _, r := range in {
		joined := false
		for i := range out {
			o := &out[i]
			if meters(r.Lat, r.Lon, o.Lat, o.Lon) > 120 {
				continue
			}
			a, b := oneName(o.Street, r.Street), oneName(o.Cross, r.Cross)
			if a != "" && b != "" {
				o.Street, o.Cross, joined = a, b, true
				break
			}
		}
		if !joined && len(out) < 40 {
			out = append(out, r)
		}
	}
	for i := range out {
		out[i].Name = out[i].Street + " & " + out[i].Cross
	}
	return out
}

// oneName is what two names share when they differ at most in direction, else "".
func oneName(a, b string) string {
	if a == b {
		return a
	}
	x, y := ParseName(a), ParseName(b)
	if x.Type != y.Type || !slices.Equal(x.Core, y.Core) {
		return ""
	}
	for _, s := range []string{a, b} {
		if n := ParseName(s); n.Dir == "" {
			return s
		}
	}
	f := strings.Fields(a)
	return strings.Join(f[:len(f)-1], " ")
}

// ---------------------------------------------------------------- the address at a point

const (
	here     = 40   // metres within which a point has the address of a house
	reachFar = 3000 // and how far the nearest one may be
)

// Reverse finds the address at, or closest to, a point. nil when there is none for miles.
func (ix *index) Reverse(ctx context.Context, lat, lon float64) (*Result, error) {
	street, at, dist, ok, err := ix.near(ctx, lat, lon, reachFar)
	if err != nil || !ok {
		return nil, err
	}
	codes, hs, err := ix.housesOf(ctx, street)
	if err != nil {
		return nil, err
	}
	if at >= len(hs) {
		return nil, errDamaged
	}
	r := ix.house(street, codes, &hs[at])
	r.Match = Exact
	if dist > here || hs[at].block {
		r.Match = Near
	}
	r.finish(&[2]float64{lat, lon})
	return &r, nil
}
