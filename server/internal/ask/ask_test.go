package ask

import (
	"slices"
	"strings"
	"testing"
)

func vocab() *Vocabulary {
	v := NewVocabulary()
	for range 60 {
		v.Add("Starbucks Coffee shop Restaurant Library Gas station", 1)
	}
	v.Add("Kapital Resturant", 1)
	v.AddInitials("Royal Example Museum", 7)
	v.AddInitials("Art Gallery of Springfield", 8)
	v.Done(61)
	return v
}

func TestTypingMistakes(t *testing.T) {
	// As it comes back from the database.
	b, err := vocab().GobEncode()
	if err != nil {
		t.Fatal(err)
	}
	v := new(Vocabulary)
	if err := v.GobDecode(b); err != nil {
		t.Fatal(err)
	}
	for typed, want := range map[string]string{"starbuks": "starbucks", "resturant": "restaurant", "libary": "library", "strabucks": "starbucks", "coffee": "coffee", "gas": "gas", "xyzzyq": "xyzzyq"} {
		if got := v.Correct([]string{typed}); got[0] != want {
			t.Errorf("%s: %s, want %s", typed, got[0], want)
		}
	}
	if ts := v.Terms([]string{"starb"}); !slices.Contains(ts[0].Any, "starbucks") {
		t.Errorf("unfinished word: %+v", ts)
	}
}

func TestKinds(t *testing.T) {
	for text, want := range map[string]string{
		"somewhere to eat": "restaurant", "a place to stay": "hotel", "place of worship": "place of worship", "gas": "gas station",
		"dog park": "dog park", "Parks": "park", "where can I buy a bike": "bicycle store", "watch a movie": "movie theater", "malls": "shopping mall",
		"public washrooms": "public toilet", "things to do": "tourist attraction",
	} {
		if kinds, rest := Kinds(Words(text)); len(kinds) == 0 || kinds[0] != want || (len(rest) > 0 && text != "watch a movie") {
			t.Errorf("%q: %v, left over %v; want %s", text, kinds, rest, want)
		}
	}
	if kinds, rest := Kinds(Words("cheap vegan food")); len(kinds) == 0 || !slices.Equal(rest, []string{"vegan"}) {
		t.Errorf("left over: %v %v", kinds, rest)
	}
	if kinds, _ := Kinds(Words("Example Tower")); kinds != nil {
		t.Errorf("a name taken for a kind: %v", kinds)
	}
}

func TestNear(t *testing.T) {
	for text, want := range map[string]string{"burger near Old Park": "burger|Old Park|yes", "hotels near me": "hotels||yes", "Church in the City": "Church|City|no",
		"coffee close to the Town Hall": "coffee|Town Hall|yes", "pizza": "pizza||no"} {
		what, where, sure := Near(text)
		s := "no"
		if sure {
			s = "yes"
		}
		if got := strings.Join([]string{what, where, s}, "|"); got != want {
			t.Errorf("%q: %s, want %s", text, got, want)
		}
	}
}

func TestInitialsAndSpellings(t *testing.T) {
	v := vocab()
	if got := v.Initials([]string{"rem"}); !slices.Equal(got, []int64{7}) {
		t.Error(got)
	}
	if got := v.Initials([]string{"ags"}); !slices.Equal(got, []int64{8}) {
		t.Error(got)
	}
	if Plain(Words("Town Center")) != Plain(Words("Town Centre")) {
		t.Error("two spellings differ")
	}
}

func TestIndexQueriesAreSafe(t *testing.T) {
	q := All(vocab().Terms(Words(`"cafe" OR name:x* ) NEAR(`)))
	if strings.Count(q, `"`)%2 != 0 || strings.Contains(q, "*") || strings.Contains(q, ":") {
		t.Error(q)
	}
}

func TestEveryWishMeansSomething(t *testing.T) {
	for _, w := range Wishes {
		if Wish(w) == nil {
			t.Errorf("%q means nothing", w)
		}
	}
	if HasKind([]string{"bar"}, "Barber shop") || !HasKind([]string{"bar"}, "Bar & grill") {
		t.Error("a bar is not a barber")
	}
	if Wish("Italian restaurant") != nil {
		t.Error("the word italian got lost")
	}
}

func TestHalfLeavesNobodyOut(t *testing.T) {
	v := NewVocabulary()
	for i, w := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		v.Add(w, 1000>>i)
	}
	v.Done(1000)
	words := []string{"g", "a", "e", "c", "f", "b", "d"}
	for n := 1; n <= len(words); n++ {
		var ts []Term
		for _, w := range words[:n] {
			ts = append(ts, Term{Any: []string{w}, Same: 1})
		}
		q := v.Half(ts)
		for has := range 1 << n { // a place with some of the words
			text := " "
			for i, w := range words[:n] {
				if has>>i&1 == 1 {
					text += w + " "
				}
			}
			if Share(ts, text) >= 0.5 && !eval(new(q), text) {
				t.Errorf("%s leaves out%s", q, text)
			}
		}
	}
	if q := v.Half([]Term{{Any: []string{"a"}}, {Any: []string{"g"}}, {Any: []string{"c"}}}); q != `(("a") AND (("c") OR ("g"))) OR (("c") AND (("g")))` {
		t.Error(q)
	}
}

// eval tells whether text fits a query, in which brackets say what belongs together.
func eval(q *string, text string) bool {
	one := func() bool {
		s := *q
		if s[0] == '(' {
			*q = s[1:]
			v := eval(q, text)
			*q = (*q)[1:]
			return v
		}
		end := strings.IndexByte(s[1:], '"') + 2
		*q = s[end:]
		return strings.Contains(text, " "+strings.Trim(s[:end], `"`)+" ")
	}
	v := one()
	for {
		if rest, ok := strings.CutPrefix(*q, " AND "); ok {
			*q = rest
			v = one() && v
		} else if rest, ok := strings.CutPrefix(*q, " OR "); ok {
			*q = rest
			v = one() || v
		} else {
			return v
		}
	}
}

func TestFalseFriends(t *testing.T) {
	for _, c := range []struct {
		wish, category string
		want           bool
	}{
		{"Banks", "Bank", true}, {"Banks", "Food bank", false}, {"Banks", "Food bank Bank", true}, {"Hospitals", "Animal hospital", false}, {"Hospitals", "General hospital", true},
		{"Bars", "Eyebrow bar", false}, {"Bars", "Sports bar", true}, {"Fast food", "Snack bar", true}, {"Parks", "Garden center", false}, {"Parks", "Technology park", false},
		{"Parks", "Community garden", true}, {"Parks", "National park", true}, {"Beaches", "Beach clothing store", false}, {"Hotels", "Hotel supply store", false},
	} {
		if got := HasKind(Wish(c.wish), c.category); got != c.want {
			t.Errorf("%s / %s: %v", c.wish, c.category, got)
		}
	}
	if Wish("coffee shops") == nil || Wish("coffee with a view") != nil {
		t.Error("a wish with a word like shop")
	}
}
