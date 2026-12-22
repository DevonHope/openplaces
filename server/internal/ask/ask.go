// Package ask makes sense of what people type into the search field: everyday words for
// kinds of places, typing mistakes, spelling variants, and "something near somewhere".
package ask

import (
	_ "embed"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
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

// Vocabulary knows how often each word occurs in place names and categories.
type Vocabulary struct {
	count    map[string]int
	sorted   []string
	initials map[string][]int64
}

func NewVocabulary() *Vocabulary {
	return &Vocabulary{count: map[string]int{}, initials: map[string][]int64{}}
}

func (v *Vocabulary) Add(text string) {
	for _, w := range Words(text) {
		v.count[w]++
	}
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

// Done must follow the last Add.
func (v *Vocabulary) Done() {
	v.sorted = make([]string, 0, len(v.count))
	for w := range v.count {
		v.sorted = append(v.sorted, w)
	}
	slices.Sort(v.sorted)
}

const common = 20 // a word used this often is not a typing mistake

// completions are the most used words that start with w, if w isn't a common word itself.
func (v *Vocabulary) completions(w string) []string {
	if v.count[w] >= common || len(w) < 2 {
		return nil
	}
	var out []string
	i, _ := slices.BinarySearch(v.sorted, w)
	for ; i < len(v.sorted) && strings.HasPrefix(v.sorted[i], w); i++ {
		if v.sorted[i] != w {
			out = append(out, v.sorted[i])
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return v.count[out[a]] > v.count[out[b]] })
	return out[:min(len(out), 20)]
}

// corrections are much more common words that differ by a slip or two.
func (v *Vocabulary) corrections(w string) []string {
	r := []rune(w)
	if len(r) < 4 || v.count[w] >= common || strings.ContainsFunc(w, unicode.IsDigit) {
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
	for x, n := range v.count {
		if n < max(2, 30*v.count[w]) || x == w {
			continue
		}
		y := []rune(x)
		if len(y) < len(r)-far || len(y) > len(r)+far {
			continue
		}
		if d := distance(r, y, far); d <= far {
			hits = append(hits, hit{x, d, n})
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

// Terms prepares ws for the index. The last word may be unfinished.
func (v *Vocabulary) Terms(ws []string) []Term {
	var out []Term
	for i, w := range ws {
		if w == "and" && len(ws) > 1 { // "H and M" is written H&M
			continue
		}
		t := Term{Any: append([]string{w}, variants[w]...)}
		t.Same = len(t.Any)
		if i == len(ws)-1 {
			t.Any = append(t.Any, v.completions(w)...)
		}
		if len(t.Any) == 1 {
			fixed := v.corrections(w)
			for _, f := range fixed {
				t.Any = append(t.Any, f)
				t.Any = append(t.Any, variants[f]...)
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
		if len([]rune(w)) >= 4 && v.count[w] < common && !moods[w] {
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

// All matches places that have every term; Some those with at least one.
func All(ts []Term) string  { return join(ts, " AND ") }
func Some(ts []Term) string { return join(ts, " OR ") }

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

// HasKind says whether categories really name one of kinds, in whole words. The index can't
// tell "parking" from "park".
func HasKind(kinds []string, categories string) bool {
	c := " " + strings.Join(Words(categories), " ") + " "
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
	if kinds, rest := Kinds(Words(text)); len(rest) == 0 {
		return kinds
	}
	return nil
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
