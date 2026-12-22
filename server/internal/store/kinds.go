package store

import (
	"regexp"
	"slices"
	"sync"
)

// kinds sort places into the groups the map colours, and say how much of a crowded map each
// may have, so that restaurants don't push out parks, malls, hotels and offices.
var kinds = []struct {
	name  string
	share float64
	re    *regexp.Regexp
}{
	{"food", 0.30, regexp.MustCompile(`(?i)restaurant|cafe|café|coffee|bakery|\bbar\b|\bpub\b|food|pizza|dessert|ice cream|\btea\b|deli\b|diner|bistro|grill|steak|sushi|takeaway`)},
	{"shop", 0.18, regexp.MustCompile(`(?i)store|shop|market|\bmall\b|supplier|dealer|boutique|florist|butcher|wholesaler|grocer|pharmac`)},
	{"health", 0.07, regexp.MustCompile(`(?i)hospital|clinic|doctor|dent|medical|physio|optom|veterinar|health|therap|chiro`)},
	{"nature", 0.13, regexp.MustCompile(`(?i)\bpark\b|garden|playground|trail|beach|nature|field|zoo|\blake\b|river|pond|creek|\bbay\b|island|woods|wetland|reservoir|recreation ground`)},
	{"culture", 0.10, regexp.MustCompile(`(?i)museum|gallery|theat|cinema|library|attraction|venue|church|mosque|temple|synagogue|worship|monument|\bart\b|landmark`)},
	{"travel", 0.12, regexp.MustCompile(`(?i)station|airport|parking|hotel|hostel|motel|\binn\b|lodging|\bbus\b|transit|charging|\bgas\b|rental`)},
	{"public", 0.07, regexp.MustCompile(`(?i)government|office|school|college|university|police|fire|city hall|court|embassy|bank|\batm\b|post`)},
	{"other", 0.03, regexp.MustCompile(``)},
}

var kindCache sync.Map // category -> index in kinds

func kindOf(category *string) int {
	c := deref(category)
	if k, ok := kindCache.Load(c); ok {
		return k.(int)
	}
	k := slices.IndexFunc(kinds, func(k struct {
		name  string
		share float64
		re    *regexp.Regexp
	}) bool {
		return k.re.MatchString(c)
	})
	if c == "" {
		k = len(kinds) - 1
	}
	kindCache.Store(c, k)
	return k
}

// mix takes the best limit places, best known first, but lets each kind have its share.
func mix(ps []Summary, limit int) []Summary {
	type placed struct {
		p  Summary
		at float64
	}
	seen := make([]float64, len(kinds))
	all := make([]placed, len(ps))
	for i, p := range ps {
		k := kindOf(p.Category)
		seen[k]++
		all[i] = placed{p, seen[k] / kinds[k].share}
	}
	slices.SortStableFunc(all, func(a, b placed) int {
		switch {
		case a.at < b.at:
			return -1
		case a.at > b.at:
			return 1
		}
		return 0
	})
	out := make([]Summary, min(limit, len(all)))
	for i := range out {
		out[i] = all[i].p
	}
	return out
}
