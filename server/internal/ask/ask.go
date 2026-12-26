// Package ask makes sense of what people type into the search field: everyday words for
// kinds of places, typing mistakes, spelling variants, and "something near somewhere".
package ask

import (
	"bytes"
	"cmp"
	_ "embed"
	"encoding/gob"
	"errors"
	"math/bits"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed concepts.txt
var conceptText string

type concept struct {
	words []string // as typed, singular
	kinds []string // category phrases
}

var concepts = func() (out []concept) {
	for _, line := range strings.Split(conceptText, "\n") {
		left, right, ok := strings.Cut(line, "|")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		kinds := list(right)
		for _, w := range list(left) {
			out = append(out, concept{singulars(Words(w)), kinds})
		}
	}
	// Longest phrases first, so "dog park" isn't taken for "park".
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].words) > len(out[j].words) })
	return out
}()

func list(s string) (out []string) {
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// Words splits text the way the search index does, in lower case.
func Words(s string) []string {
	s = strings.NewReplacer("'", "", "’", "").Replace(strings.ToLower(s))
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) })
}

func singular(w string) string {
	switch {
	case len(w) < 4 || strings.HasSuffix(w, "ss") || strings.HasSuffix(w, "us"):
		return w
	case strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "ches"), strings.HasSuffix(w, "shes"), strings.HasSuffix(w, "sses"):
		return w[:len(w)-2]
	}
	return strings.TrimSuffix(w, "s")
}

func singulars(ws []string) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = singular(w)
	}
	return out
}

// fillers say nothing about what is wanted.
var fillers = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`a an the some any i im we me my us you is are there can could want need looking look for find get getting buy go going to of on
		where whats what which best good great nice cheap cheapest affordable top popular favourite favorite closest nearest nearby near here around close by open now today
		tonight late place places spot spots somewhere something anywhere anything have with do`) {
		m[w] = true
	}
	return m
}()

func meaningful(ws []string) (out []string) {
	for _, w := range ws {
		if !fillers[w] {
			out = append(out, w)
		}
	}
	return out
}

// Kinds finds the idea in ws. rest is what the phrase leaves over, such as "vegan" in
// "somewhere vegan to eat".
func Kinds(ws []string) (kinds, rest []string) {
	for _, try := range [][]string{ws, meaningful(ws)} {
		s := singulars(try)
		for _, c := range concepts {
			for i := 0; i+len(c.words) <= len(s); i++ {
				if slices.Equal(s[i:i+len(c.words)], c.words) {
					return c.kinds, meaningful(slices.Concat(try[:i], try[i+len(c.words):]))
				}
			}
		}
	}
	return nil, nil
}

var nearRe = regexp.MustCompile(`(?i)^(.*?)\s+(near|nearby|close to|closest to|nearest to|next to|beside|around|not far from|in|at|by|on)\s+(?:the\s+)?(.+)$`)

// Near splits "burger near high park" into what and where. sure is false for little words
// that are also common in names, as in "Church in the City".
func Near(text string) (what, where string, sure bool) {
	m := nearRe.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return text, "", false
	}
	where = strings.TrimSpace(m[3])
	switch strings.ToLower(where) {
	case "me", "here", "my location", "my place", "home", "us", "by":
		return m[1], "", true
	}
	return m[1], where, len(m[2]) > 2
}

// variants are spellings of the same word.
var variants = func() map[string][]string {
	m := map[string][]string{}
	for _, g := range []string{"center centre", "theater theatre", "street st", "avenue ave", "road rd", "saint st", "boulevard blvd", "doctor dr", "color colour",
		"jewelry jewellery", "tire tyre", "gray grey", "seven 7", "eleven 11", "mount mt", "fort ft", "veggie vegetarian", "bbq barbecue barbeque", "donut doughnut"} {
		ws := strings.Fields(g)
		for _, w := range ws {
			m[w] = append(m[w], ws...)
		}
	}
	return m
}()

// Plain writes ws with one spelling for words that have several, to compare names.
func Plain(ws []string) string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = w
		if v := variants[w]; len(v) > 0 {
			out[i] = v[0]
		}
	}
	return strings.Join(out, " ")
}

// ---------------------------------------------------------------- the words our places use

// Vocabulary knows how often each word occurs in place names and categories. A country has a
// million different ones, so they are kept side by side rather than in a map.
type Vocabulary struct {
	counting map[string]int32 // until Done
	words    []string         // sorted
	counts   []int32
	byLength [][]int32 // words used more than once, by their number of letters
	letters  []uint32  // of each word, see lettersOf
	initials map[string][]int64
	common   int
}

func NewVocabulary() *Vocabulary {
	return &Vocabulary{counting: map[string]int32{}, initials: map[string][]int64{}}
}

// Add notes the words of a text that n places have.
func (v *Vocabulary) Add(text string, n int) {
	for _, w := range Words(text) {
		if had, ok := v.counting[w]; ok {
			v.counting[w] = had + int32(n)
		} else {
			v.counting[strings.Clone(w)] = int32(n) // w alone would keep all of text in memory
		}
	}
}

func (v *Vocabulary) count(w string) int {
	if i, ok := slices.BinarySearch(v.words, w); ok {
		return int(v.counts[i])
	}
	return 0
}

// AddInitials lets a well-known place be found by its initials.
func (v *Vocabulary) AddInitials(name string, id int64) {
	ws := slices.DeleteFunc(Words(name), func(w string) bool { return w == "of" || w == "the" || w == "and" || w == "for" })
	short := ""
	for _, w := range ws {
		short += string([]rune(w)[:1])
	}
	if len(ws) >= 3 && len(ws) <= 6 && len(v.initials[short]) < 5 {
		v.initials[short] = append(v.initials[short], id)
	}
}

// Initials are the places that ws may abbreviate.
func (v *Vocabulary) Initials(ws []string) []int64 {
	if len(ws) != 1 {
		return nil
	}
	return v.initials[ws[0]]
}

// Done must follow the last Add. places is how many there are.
func (v *Vocabulary) Done(places int) {
	v.common = commonAmong(places)
	v.words = make([]string, 0, len(v.counting))
	for w := range v.counting {
		v.words = append(v.words, w)
	}
	slices.Sort(v.words)
	v.counts = make([]int32, len(v.words))
	for i, w := range v.words {
		v.counts[i] = v.counting[w]
	}
	v.counting = nil
	v.index()
}

func (v *Vocabulary) index() {
	v.letters = make([]uint32, len(v.words))
	for i, w := range v.words {
		v.letters[i] = lettersOf([]rune(w))
		if v.counts[i] < 2 {
			continue
		}
		n := utf8.RuneCountInString(w)
		for len(v.byLength) <= n {
			v.byLength = append(v.byLength, nil)
		}
		v.byLength[n] = append(v.byLength[n], int32(i))
	}
}

// lettersOf has a bit for each letter that occurs. One slip changes at most two of them, which
// rules out most words without comparing them letter by letter.
func lettersOf(w []rune) (m uint32) {
	for _, r := range w {
		m |= 1 << (r & 31)
	}
	return m
}

// saved is a vocabulary as it is stored.
type saved struct {
	Words    string // one per line
	Counts   []int32
	Initials map[string][]int64
	Common   int
}

func (v *Vocabulary) GobEncode() ([]byte, error) {
	var b bytes.Buffer
	err := gob.NewEncoder(&b).Encode(saved{strings.Join(v.words, "\n"), v.counts, v.initials, v.common})
	return b.Bytes(), err
}

func (v *Vocabulary) GobDecode(b []byte) error {
	var s saved
	if err := gob.NewDecoder(bytes.NewReader(b)).Decode(&s); err != nil {
		return err
	}
	*v = Vocabulary{counts: s.Counts, initials: s.Initials, common: s.Common}
	if s.Words != "" {
		v.words = strings.Split(s.Words, "\n")
	}
	if len(v.words) != len(v.counts) {
		return errors.New("damaged vocabulary")
	}
	v.index()
	return nil
}

// A word used this often is not a typing mistake. A country has more of the same ones.
func commonAmong(places int) int { return max(20, places/11_000) }

// completions are the most used words that start with w, if w isn't a common word itself.
func (v *Vocabulary) completions(w string) []string {
	if len(w) < 2 || v.count(w) >= v.common {
		return nil
	}
	var hits []int
	i, _ := slices.BinarySearch(v.words, w)
	for ; i < len(v.words) && strings.HasPrefix(v.words[i], w); i++ {
		if v.words[i] != w {
			hits = append(hits, i)
		}
	}
	slices.SortStableFunc(hits, func(a, b int) int { return cmp.Compare(v.counts[b], v.counts[a]) })
	var out []string
	for _, i := range hits[:min(len(hits), 20)] {
		out = append(out, v.words[i])
	}
	return out
}

// corrections are much more common words that differ by a slip or two.
func (v *Vocabulary) corrections(w string) []string {
	r := []rune(w)
	used := v.count(w)
	if len(r) < 4 || used >= v.common || strings.ContainsFunc(w, unicode.IsDigit) {
		return nil
	}
	far := 1
	if len(r) >= 8 {
		far = 2
	}
	type hit struct {
		w    string
		d, n int
	}
	var hits []hit
	letters := lettersOf(r)
	var y []rune
	for _, same := range v.byLength[min(len(r)-far, len(v.byLength)):min(len(r)+far+1, len(v.byLength))] {
		for _, i := range same {
			x, n := v.words[i], int(v.counts[i])
			if n < 30*used || x == w || bits.OnesCount32(letters^v.letters[i]) > 2*far {
				continue
			}
			y = y[:0]
			for _, c := range x {
				y = append(y, c)
			}
			if d := distance(r, y, far); d <= far {
				hits = append(hits, hit{x, d, n})
			}
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].d != hits[j].d {
			return hits[i].d < hits[j].d
		}
		if hits[i].n != hits[j].n {
			return hits[i].n > hits[j].n
		}
		return hits[i].w < hits[j].w
	})
	var out []string
	for _, h := range hits[:min(len(hits), 3)] {
		out = append(out, h.w)
	}
	return out
}

// distance counts slips (a wrong, missing, extra or swapped letter), up to far+1.
func distance(a, b []rune, far int) int {
	prev2, prev, cur := make([]int, len(b)+1), make([]int, len(b)+1), make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		best := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
			best = min(best, cur[j])
		}
		if best > far {
			return far + 1
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(b)]
}

// ---------------------------------------------------------------- index queries

// Term is one typed word with everything that may stand for it.
type Term struct {
	Any  []string // the word, its other spellings, then completions or corrections
	Same int      // how many of Any are the word itself
}

// spellings are w and what else is the same word, each once: the index takes time for every one.
func spellings(w string) []string {
	out := []string{w}
	for _, x := range variants[w] {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// Terms prepares ws for the index. The last word may be unfinished.
func (v *Vocabulary) Terms(ws []string) []Term {
	var out []Term
	for i, w := range ws {
		if w == "and" && len(ws) > 1 { // "H and M" is written H&M
			continue
		}
		t := Term{Any: spellings(w)}
		t.Same = len(t.Any)
		if i == len(ws)-1 {
			t.Any = append(t.Any, v.completions(w)...)
		}
		if len(t.Any) == 1 {
			fixed := v.corrections(w)
			for _, f := range fixed {
				t.Any = append(t.Any, spellings(f)...)
			}
		}
		out = append(out, t)
	}
	return out
}

// Correct returns ws with likely typing mistakes put right.
func (v *Vocabulary) Correct(ws []string) []string {
	out := slices.Clone(ws)
	for i, w := range ws {
		if f := v.corrections(w); len(f) > 0 && len(v.completions(w)) == 0 {
			out[i] = f[0]
		}
	}
	return out
}

// moods describe a place without being its name.
var moods = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`quiet calm cosy cozy romantic fancy elegant upscale casual trendy hip cool cute fun lively loud busy relaxed relaxing chill intimate hidden
		unique unusual authentic traditional modern local family kid kids child children friendly pet dog outdoor outside indoor patio rooftop terrace view views scenic
		waterfront healthy fresh fast quick tasty delicious spicy sweet vegan vegetarian halal kosher organic glutenfree gluten free small large huge tiny clean safe
		expensive luxury decent amazing excellent famous hipster accessible wheelchair private group groups date study work working wifi late early breakfast brunch lunch dinner`) {
		m[w] = true
	}
	return m
}()

// Names are the words of rest that few places use and that don't describe a mood: more likely
// somebody's name than a wish. Whole wishes, as in "somewhere bright to eat", have none.
// They stand for themselves only, without corrections.
func (v *Vocabulary) Names(ws, rest []string) (out []Term) {
	if len(meaningful(ws)) < len(ws) {
		return nil
	}
	for _, w := range rest {
		if len([]rune(w)) >= 4 && v.count(w) < v.common && !moods[w] {
			out = append(out, Term{Any: []string{w}, Same: 1})
		}
	}
	return out
}

func quoted(ws []string) string {
	q := make([]string, len(ws))
	for i, w := range ws {
		q[i] = `"` + strings.ReplaceAll(w, `"`, ``) + `"`
	}
	return "(" + strings.Join(q, " OR ") + ")"
}

// All matches places that have every term.
func All(ts []Term) string { return join(ts, " AND ") }

func (v *Vocabulary) used(t Term) (n int) {
	for _, w := range t.Any {
		n += v.count(w)
	}
	return n
}

// Rare tells whether few places can have all of ts in their names and kinds.
func (v *Vocabulary) Rare(ts []Term) bool {
	return slices.ContainsFunc(ts, func(t Term) bool { return v.used(t) < 200 })
}

// Half matches places that can have at least half of ts. Places with only one word of many are
// left out here already: in a country, millions have a common one.
func (v *Vocabulary) Half(ts []Term) string {
	if len(ts) < 3 {
		return join(ts, " OR ")
	}
	ts = slices.Clone(ts)
	slices.SortStableFunc(ts, func(a, b Term) int { return cmp.Compare(v.used(b), v.used(a)) })
	// Who has half of all has two of the rarer ones, however few of the most common are left out here.
	ts = ts[(len(ts)+1)/2-2:]
	var pairs []string
	for i := range ts[1:] {
		pairs = append(pairs, "("+quoted(ts[i].Any)+" AND ("+join(ts[i+1:], " OR ")+"))")
	}
	return strings.Join(pairs, " OR ")
}

func join(ts []Term, op string) string {
	var q []string
	for _, t := range ts {
		q = append(q, quoted(t.Any))
	}
	return strings.Join(q, op)
}

// KindFit says how directly a place's main category answers a wish for kinds: 1.5 for the
// first of them, less for the later ones, 1 when it is only something the place has as well.
func KindFit(kinds []string, category string) float64 {
	c := strings.ToLower(category)
	for i, k := range kinds {
		if c == k {
			return max(1.2, 1.5-0.03*float64(i))
		}
	}
	if HasKind(kinds, category) {
		return 1.2
	}
	return 0.8
}

// falseFriends are categories that contain the name of a kind and are something else.
var falseFriends = regexp.MustCompile(` (?:(?:food|blood|sperm|eye|seed) bank|(?:eyebrow|snack|salad|juice|poke|oxygen|dart|hookah|espresso|salsa|dance) bar|bar stool supplier|bar restaurant furniture store|` +
	`animal hospital|hospital (?:department|equipment and supplies)|garden (?:center|centre|furniture shop|building supplier|machinery supplier)|beer garden|` +
	`(?:technology|business|industrial|office|mobile home|rv|water|amusement|theme|trailer) park|amusement park ride|park (?:& |and )?ride|` +
	`beach (?:clothing store|cleaning service|volleyball court|volleyball club)|pond (?:contractor|fish supplier|supply store)|` +
	`swimming pool (?:contractor|repair service|supply store|store)|playground equipment supplier|hotel (?:supply store|management school)|` +
	`aquarium shop|bakery equipment|hairdresser supply store|coin operated laundry equipment supplier|electric vehicle charging station contractor|` +
	`university (?:hospital|library)|faculty of pharmacy|veterinary pharmacy|toy library|(?:law book|shop supermarket furniture|hong kong cafe) store) `)

// HasKind says whether categories really name one of kinds, in whole words. The index can't
// tell "parking" from "park".
func HasKind(kinds []string, categories string) bool {
	c := falseFriends.ReplaceAllStringFunc(" "+strings.Join(Words(categories), " ")+" ", func(phrase string) string {
		if slices.ContainsFunc(kinds, func(k string) bool { return strings.Join(Words(k), " ") == strings.TrimSpace(phrase) }) {
			return phrase // that is just what is wanted
		}
		return " / "
	})
	return slices.ContainsFunc(kinds, func(k string) bool { return strings.Contains(c, " "+strings.Join(Words(k), " ")+" ") })
}

// Wishes are the everyday kinds of places offered as buttons, most wanted first.
var Wishes = []string{"Restaurants", "Coffee", "Groceries", "Hotels", "Shopping malls", "Parks", "Things to do", "Gas stations", "Pharmacies", "Bars",
	"Fast food", "Bakeries", "Desserts", "Clothing", "Banks", "ATMs", "Parking", "Hospitals", "Clinics", "Dentists", "Gyms", "Museums", "Libraries",
	"Movie theatres", "Public washrooms", "Playgrounds", "Community centres", "Swimming pools", "Beaches", "Lakes", "Schools", "Universities", "Places of worship",
	"Government", "Post offices", "Police stations", "EV charging", "Car repair", "Hardware stores", "Electronics", "Bookstores", "Pet stores", "Hair salons",
	"Laundromats", "Convenience stores", "Liquor stores"}

// Wish resolves a kind of place as in Wishes or typed; nil if text says anything more.
func Wish(text string) []string {
	kinds, rest := Kinds(Words(text))
	for _, w := range singulars(rest) {
		if w != "shop" && w != "store" && w != "place" {
			return nil
		}
	}
	return kinds
}

// OfKind matches places of any of the kinds that also have every term of rest.
func OfKind(kinds []string, rest []Term) string {
	q := "categories : " + quoted(kinds)
	if len(rest) > 0 {
		q = "(" + q + ") AND " + All(rest)
	}
	return q
}

// Share says how much of what was typed really stands in text: 1 for a word as typed or in
// another number, less for corrected ones, 0 for words the index only took for the same.
func Share(ts []Term, text string) float64 {
	have := map[string]bool{}
	for _, w := range Words(text) {
		have[singular(w)] = true
	}
	sum := 0.0
	for _, t := range ts {
		for i, w := range t.Any {
			if have[singular(w)] {
				if i < t.Same {
					sum++
				} else {
					sum += 0.85
				}
				break
			}
		}
	}
	return sum / float64(max(1, len(ts)))
}
