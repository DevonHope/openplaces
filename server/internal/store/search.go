package store

import (
	"cmp"
	"context"
	"log"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"openplaces/internal/ask"
)

type SearchParams struct {
	Text  string
	Near  *[2]float64 // lat, lon
	BBox  *BBox
	Limit int
}

// vocabulary holds the words of all places; it is read again when used after an hour.
type vocabulary struct {
	mu      sync.Mutex
	v       *ask.Vocabulary
	cats    []string // every category in use
	wishes  []Category
	at      time.Time
	loading bool
}

func (s *Store) words(ctx context.Context) (*ask.Vocabulary, error) {
	s.vocab.mu.Lock()
	defer s.vocab.mu.Unlock()
	if s.vocab.v == nil {
		w, err := s.readWords(ctx)
		if err != nil {
			return nil, err
		}
		s.vocab.v, s.vocab.cats, s.vocab.wishes, s.vocab.at = w.v, w.cats, w.wishes, time.Now()
	} else if time.Since(s.vocab.at) > time.Hour && !s.vocab.loading {
		s.vocab.loading = true
		go func() {
			w, err := s.readWords(context.Background())
			s.vocab.mu.Lock()
			defer s.vocab.mu.Unlock()
			s.vocab.loading, s.vocab.at = false, time.Now()
			if err != nil {
				log.Printf("search words: %v", err)
				return
			}
			s.vocab.v, s.vocab.cats, s.vocab.wishes = w.v, w.cats, w.wishes
		}()
	}
	return s.vocab.v, nil
}

func (s *Store) readWords(ctx context.Context) (*vocabulary, error) {
	v := ask.NewVocabulary()
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM places UNION ALL SELECT name FROM place_categories`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		v.Add(t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	known, err := s.db.QueryContext(ctx, `SELECT id, name FROM places WHERE max(review_count, prominence) >= 200 ORDER BY max(review_count, prominence) DESC`)
	if err != nil {
		return nil, err
	}
	defer known.Close()
	for known.Next() {
		var id int64
		var name string
		if err := known.Scan(&id, &name); err != nil {
			return nil, err
		}
		v.AddInitials(name, id)
	}
	if err := known.Err(); err != nil {
		return nil, err
	}
	v.Done()
	out := &vocabulary{v: v}
	names, err := s.db.QueryContext(ctx, `SELECT DISTINCT name FROM place_categories`)
	if err != nil {
		return nil, err
	}
	defer names.Close()
	for names.Next() {
		var n string
		if err := names.Scan(&n); err != nil {
			return nil, err
		}
		out.cats = append(out.cats, n)
	}
	if err := names.Err(); err != nil {
		return nil, err
	}
	for _, w := range ask.Wishes {
		q, args := inCategories(ofKind(out.cats, ask.Wish(w)))
		c := Category{Name: w}
		if err := s.db.QueryRowContext(ctx, `SELECT count(DISTINCT c.place_id) FROM place_categories c WHERE `+q, args...).Scan(&c.Count); err != nil {
			return nil, err
		}
		if c.Count > 0 {
			out.wishes = append(out.wishes, c)
		}
	}
	return out, nil
}

func ofKind(cats, kinds []string) (out []string) {
	for _, c := range cats {
		if ask.HasKind(kinds, c) {
			out = append(out, c)
		}
	}
	return out
}

func inCategories(names []string) (string, []any) {
	if len(names) == 0 {
		return "0", nil
	}
	args := make([]any, len(names))
	for i, n := range names {
		args[i] = n
	}
	return `c.name IN (?` + strings.Repeat(",?", len(names)-1) + `)`, args
}

// categories resolves a filter: an everyday kind stands for all categories of that kind,
// anything else for itself.
func (s *Store) categories(ctx context.Context, name string) ([]string, error) {
	if _, err := s.words(ctx); err != nil {
		return nil, err
	}
	kinds := ask.Wish(name)
	if kinds == nil {
		return []string{name}, nil
	}
	s.vocab.mu.Lock()
	defer s.vocab.mu.Unlock()
	return append(ofKind(s.vocab.cats, kinds), name), nil
}

// Categories lists everyday kinds of places that exist here, most wanted first.
func (s *Store) Categories(ctx context.Context, limit int) ([]Category, error) {
	if _, err := s.words(ctx); err != nil {
		return nil, err
	}
	s.vocab.mu.Lock()
	defer s.vocab.mu.Unlock()
	return append([]Category{}, s.vocab.wishes[:min(limit, len(s.vocab.wishes))]...), nil
}

// known returns the places with these ids that still exist.
func (s *Store) known(ctx context.Context, ids []int64) []Summary {
	if len(ids) == 0 {
		return nil
	}
	ps, err := s.Summaries(ctx, ids)
	if err != nil {
		log.Printf("search: %v", err)
	}
	return ps
}

type hit struct {
	Summary
	cats  string
	score float64
}

// Search finds places by name, kind or description, also from vague or misspelt words. It
// ranks by how well the words fit, how well known a place is, and how near.
func (s *Store) Search(ctx context.Context, sp SearchParams) ([]Summary, error) {
	v, err := s.words(ctx)
	if err != nil {
		return nil, err
	}
	what, where, sure := ask.Near(sp.Text)
	var found []hit
	if where == "" || !sure {
		if found, err = s.find(ctx, v, sp.Text, sp.Near, sp.BBox, 3); err != nil {
			return nil, err
		}
	}
	if len(ask.Words(what)) > 0 && where != "" && len(found) == 0 && sp.BBox == nil {
		around, err := s.find(ctx, v, where, sp.Near, nil, 10)
		if err != nil {
			return nil, err
		}
		if len(around) > 0 {
			at := &[2]float64{around[0].Lat, around[0].Lon}
			if found, err = s.find(ctx, v, what, at, nil, 0.7); err != nil {
				return nil, err
			}
		}
	}
	if len(found) == 0 && where == "" && sure {
		if found, err = s.find(ctx, v, what, sp.Near, sp.BBox, 3); err != nil {
			return nil, err
		}
	}
	out := make([]Summary, 0, sp.Limit)
	for i := 0; i < len(found) && i < sp.Limit; i++ {
		out = append(out, found[i].Summary)
	}
	return out, nil
}

// find ranks everything that fits text; reach is how many km away counts half.
func (s *Store) find(ctx context.Context, v *ask.Vocabulary, text string, near *[2]float64, box *BBox, reach float64) ([]hit, error) {
	ws := ask.Words(text)
	if len(ws) == 0 {
		return nil, nil
	}
	ws = ws[:min(len(ws), 12)]
	best := map[int64]hit{}
	kinds, rest := ask.Kinds(ws)
	if kinds == nil {
		kinds, rest = ask.Kinds(v.Correct(ws))
	}
	justKind := kinds != nil && len(rest) == 0 // "park": any park, rather than what is called Park
	take := func(match string, terms []ask.Term, weight float64, byKind bool) error {
		hits, err := s.matches(ctx, match, near, box, byKind)
		if err != nil {
			return err
		}
		for _, h := range hits {
			if byKind && !ask.HasKind(kinds, h.cats) {
				continue
			}
			share := 1.0
			if len(terms) > 0 {
				share = ask.Share(terms, h.Name+" "+h.cats)
				if d := ask.Share(terms, deref(h.Address)); d > share {
					share = 0.6*d + 0.4*share
				}
			}
			// A word that only looks the same to the index ("parking" for "park") counts little.
			h.score *= weight * (0.03 + 0.97*share*share)
			if byKind {
				h.score *= ask.KindFit(kinds, deref(h.Category))
			}
			if name := ask.Plain(ask.Words(h.Name)); !byKind {
				switch typed := ask.Plain(ws); {
				case justKind: // only something called just that, like a shop named Subway
					if name != typed {
						h.score *= 0.4
					}
				case name == typed:
					h.score *= 2
				case strings.HasPrefix(name, typed+" "):
					h.score *= 1.6
				case strings.Contains(" "+name+" ", " "+typed+" "):
					h.score *= 1.3
				}
			}
			h.score *= 1 + 0.5*math.Log10(1+float64(h.Prominence))
			if near != nil {
				// A lake or large park is wide, and wanted from further away than a shop.
				r := reach + float64(max(0, h.Prominence-h.ReviewCount))/1000
				h.score /= 1 + DistanceKm(near[0], near[1], h.Lat, h.Lon)/r
			}
			if h.score > best[h.ID].score {
				best[h.ID] = h
			}
		}
		return nil
	}

	terms := v.Terms(ws)
	named := 1.0
	if justKind {
		named = 0.6
	}
	if err := take(ask.All(terms), terms, named, false); err != nil {
		return nil, err
	}
	if kinds == nil {
		for i, p := range s.known(ctx, v.Initials(ws)) {
			best[p.ID] = hit{Summary: p, score: 100 - float64(i)}
		}
	}
	if kinds != nil {
		more := v.Terms(rest)
		if err := take(ask.OfKind(kinds, more), more, 1.2, true); err != nil {
			return nil, err
		}
		if names := v.Names(ws, rest); len(names) > 0 && len(best) < 5 {
			// "Sunnyside restaurant" may be filed as an event venue. A name beats any other restaurant.
			if err := take(ask.All(names), names, 20, false); err != nil {
				return nil, err
			}
		}
		if len(more) > 0 && len(best) < 5 { // the kind matters more than the other words
			if err := take(ask.OfKind(kinds, nil), nil, 0.5, true); err != nil {
				return nil, err
			}
		}
	}
	if len(best) < 3 && len(terms) > 1 {
		// Nothing has all the words: take what has most of them.
		few := map[int64]bool{}
		for id := range best {
			few[id] = true
		}
		if err := take(ask.Some(terms), terms, 0.3, false); err != nil {
			return nil, err
		}
		for id, h := range best {
			if !few[id] && ask.Share(terms, h.Name+" "+h.cats) < 0.5 {
				delete(best, id)
			}
		}
	}
	out := make([]hit, 0, len(best))
	for _, h := range best {
		out = append(out, h)
	}
	slices.SortFunc(out, func(a, b hit) int { return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.ID, b.ID)) })
	return out, nil
}

// matches asks the index, with scores from 0 to 1. Around near it looks nearby first, so that
// common words don't fill the list with places far away.
func (s *Store) matches(ctx context.Context, match string, near *[2]float64, box *BBox, byKind bool) ([]hit, error) {
	const enough = 300
	boxes := []*BBox{box}
	if near != nil && box == nil {
		boxes = nil
		for _, km := range []float64{2, 12} {
			dLat := km / 111.2
			dLon := dLat / math.Max(0.05, cosDeg(near[0]))
			boxes = append(boxes, &BBox{near[1] - dLon, near[0] - dLat, near[1] + dLon, near[0] + dLat})
		}
		boxes = append(boxes, nil)
	}
	order := `bm25(places_fts, 10.0, 4.0, 2.0, 1.0)`
	if byKind {
		order = `-max(p.review_count, p.prominence)`
	}
	seen := map[int64]bool{}
	var out []hit
	for _, b := range boxes {
		q := `SELECT ` + summaryCols + `, bm25(places_fts, 10.0, 4.0, 2.0, 1.0), places_fts.categories
			FROM places_fts JOIN places p ON p.id = places_fts.rowid WHERE places_fts MATCH ?`
		args := []any{match}
		if b != nil {
			q += ` AND p.lat BETWEEN ? AND ? AND p.lon BETWEEN ? AND ?`
			args = append(args, b.MinLat, b.MaxLat, b.MinLon, b.MaxLon)
		}
		rows, err := s.db.QueryContext(ctx, q+` ORDER BY `+order+` LIMIT ?`, append(args, enough)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var h hit
			var rank float64
			if h.Summary, err = scanSummary(rows, &rank, &h.cats); err != nil {
				rows.Close()
				return nil, err
			}
			if !seen[h.ID] {
				seen[h.ID] = true
				h.score = -rank // bm25 is negative; more negative is better
				out = append(out, h)
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		rows.Close()
		if byKind && len(out) >= enough {
			break
		}
	}
	top := 0.0
	for _, h := range out {
		top = math.Max(top, h.score)
	}
	for i := range out {
		if byKind {
			out[i].score = 1
		} else if top > 0 {
			out[i].score = math.Pow(out[i].score/top, 0.35)
		}
	}
	return out, nil
}
