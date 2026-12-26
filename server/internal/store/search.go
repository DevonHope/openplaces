package store

import (
	"bytes"
	"cmp"
	"context"
	"encoding/gob"
	"log"
	"math"
	"slices"
	"strconv"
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

// vocabulary holds the words of all places. Reading them takes seconds, so they are kept in the
// database too, and read again when used after an hour.
type vocabulary struct {
	mu      sync.Mutex
	w       *words
	at      time.Time
	loading bool
}

type words struct {
	V      *ask.Vocabulary
	Cats   map[string]int // every category in use, and how many places have it
	Wishes []Category
	Upto   int64    // the last change that is in it
	kinds  sync.Map // what ofKind answered before
}

func (s *Store) words(ctx context.Context) (*words, error) {
	s.vocab.mu.Lock()
	defer s.vocab.mu.Unlock()
	if s.vocab.w == nil {
		w, at, err := s.keptWords(ctx)
		if err != nil {
			if w, err = s.readWords(ctx); err != nil {
				return nil, err
			}
			at = time.Now()
		}
		s.vocab.w, s.vocab.at = w, at
	}
	if time.Since(s.vocab.at) > time.Hour && !s.vocab.loading {
		s.vocab.loading = true
		go func(have *words) {
			w, err := have, error(nil)
			if upto, e := lastChange(context.Background(), s.db); e != nil || upto != have.Upto {
				w, err = s.readWords(context.Background())
			}
			s.vocab.mu.Lock()
			defer s.vocab.mu.Unlock()
			s.vocab.loading, s.vocab.at = false, time.Now()
			if err != nil {
				log.Printf("search words: %v", err)
				return
			}
			s.vocab.w = w
		}(s.vocab.w)
	}
	return s.vocab.w, nil
}

func (s *Store) keptWords(ctx context.Context) (*words, time.Time, error) {
	var b []byte
	var at int64
	if err := s.db.QueryRowContext(ctx, `SELECT at, data FROM search_words`).Scan(&at, &b); err != nil {
		return nil, time.Time{}, err
	}
	w := new(words)
	return w, time.Unix(at, 0), gob.NewDecoder(bytes.NewReader(b)).Decode(w)
}

// readWords collects the words anew, and keeps them.
func (s *Store) readWords(ctx context.Context) (*words, error) {
	w := &words{V: ask.NewVocabulary(), Cats: map[string]int{}}
	var err error
	if w.Upto, err = lastChange(ctx, s.db); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, max(review_count, prominence) FROM places INDEXED BY places_known ORDER BY max(review_count, prominence) DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	places := 0
	for ; rows.Next(); places++ {
		var id int64
		var name string
		var known int
		if err := rows.Scan(&id, &name, &known); err != nil {
			return nil, err
		}
		w.V.Add(name, 1)
		if known >= 200 {
			w.V.AddInitials(name, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	cats, err := s.db.QueryContext(ctx, `SELECT name, count(*) FROM place_categories GROUP BY name`)
	if err != nil {
		return nil, err
	}
	defer cats.Close()
	for cats.Next() {
		var name string
		var n int
		if err := cats.Scan(&name, &n); err != nil {
			return nil, err
		}
		w.Cats[name] = n
		w.V.Add(name, n)
	}
	if err := cats.Err(); err != nil {
		return nil, err
	}
	w.V.Done(places)
	for _, wish := range ask.Wishes {
		q, args := inCategories(w.ofKind(ask.Wish(wish)))
		c := Category{Name: wish}
		if err := s.db.QueryRowContext(ctx, `SELECT count(DISTINCT c.place_id) FROM place_categories c WHERE `+q, args...).Scan(&c.Count); err != nil {
			return nil, err
		}
		if c.Count > 0 {
			w.Wishes = append(w.Wishes, c)
		}
	}
	var b bytes.Buffer
	if err := gob.NewEncoder(&b).Encode(w); err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO search_words(one, at, data) VALUES (1, ?, ?)`, time.Now().Unix(), b.Bytes()); err != nil {
		log.Printf("keep the search words: %v", err) // they are only read again sooner
	}
	return w, nil
}

// ofKind lists the categories of these kinds.
func (w *words) ofKind(kinds []string) []string {
	key := strings.Join(kinds, "|")
	if names, ok := w.kinds.Load(key); ok {
		return names.([]string)
	}
	var names []string
	for c := range w.Cats {
		if ask.HasKind(kinds, c) {
			names = append(names, c)
		}
	}
	w.kinds.Store(key, names)
	return names
}

func (w *words) places(names []string) (n int) {
	wanted := map[string]bool{}
	for _, name := range names {
		wanted[strings.ToLower(name)] = true
	}
	for c, places := range w.Cats {
		if wanted[strings.ToLower(c)] {
			n += places
		}
	}
	return n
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
// anything else for itself. places is about how many places are in one of them.
func (s *Store) categories(ctx context.Context, name string) (names []string, places int, err error) {
	w, err := s.words(ctx)
	if err != nil {
		return nil, 0, err
	}
	names = append(slices.Clone(w.ofKind(ask.Wish(name))), name)
	return names, w.places(names), nil
}

// Categories lists everyday kinds of places that exist here, most wanted first.
func (s *Store) Categories(ctx context.Context, limit int) ([]Category, error) {
	w, err := s.words(ctx)
	if err != nil {
		return nil, err
	}
	return append([]Category{}, w.Wishes[:min(limit, len(w.Wishes))]...), nil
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
	w, err := s.words(ctx)
	if err != nil {
		return nil, err
	}
	v := w.V
	what, where, sure := ask.Near(sp.Text)
	var found []hit
	if where == "" || !sure {
		if found, err = s.find(ctx, v, sp.Text, sp.Near, sp.BBox, 3, sp.Limit); err != nil {
			return nil, err
		}
	}
	if len(ask.Words(what)) > 0 && where != "" && len(found) == 0 && sp.BBox == nil {
		around, err := s.find(ctx, v, where, sp.Near, nil, 10, 1)
		if err != nil {
			return nil, err
		}
		if len(around) > 0 {
			at := &[2]float64{around[0].Lat, around[0].Lon}
			if found, err = s.find(ctx, v, what, at, nil, 0.7, sp.Limit); err != nil {
				return nil, err
			}
		}
	}
	if len(found) == 0 && where == "" && sure {
		if found, err = s.find(ctx, v, what, sp.Near, sp.BBox, 3, sp.Limit); err != nil {
			return nil, err
		}
	}
	out := make([]Summary, 0, sp.Limit)
	for i := 0; i < len(found) && i < sp.Limit; i++ {
		out = append(out, found[i].Summary)
	}
	return out, nil
}

// find ranks what fits text; reach is how many km away counts half. Places far away are only
// looked at when there are fewer than want good ones nearer.
func (s *Store) find(ctx context.Context, v *ask.Vocabulary, text string, near *[2]float64, box *BBox, reach float64, want int) ([]hit, error) {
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
	fits := 0.8                                // the share of the words that a good hit has
	take := func(q question, terms []ask.Term, weight float64) error {
		byKind := q.byKind
		good := 0
		hits, err := s.matches(ctx, q, near, box, func(h hit) bool {
			if (!byKind || ask.HasKind(kinds, h.cats)) && (len(terms) == 0 || ask.Share(terms, h.Name+" "+h.cats) >= fits) {
				good++
			}
			return good >= want
		})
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
	if err := take(question{match: ask.All(terms), words: len(terms), rare: v.Rare(terms)}, terms, named); err != nil {
		return nil, err
	}
	if kinds == nil {
		for i, p := range s.known(ctx, v.Initials(ws)) {
			best[p.ID] = hit{Summary: p, score: 100 - float64(i)}
		}
	}
	if kinds != nil {
		more := v.Terms(rest)
		if err := take(question{match: ask.OfKind(kinds, more), words: len(more) + 1, rare: v.Rare(more), byKind: true}, more, 1.2); err != nil {
			return nil, err
		}
		if names := v.Names(ws, rest); len(names) > 0 && len(best) < 5 {
			// "Sunnyside restaurant" may be filed as an event venue. A name beats any other restaurant.
			if err := take(question{match: ask.All(names), words: len(names), rare: true}, names, 20); err != nil {
				return nil, err
			}
		}
		if len(more) > 0 && len(best) < 5 { // the kind matters more than the other words
			if err := take(question{match: ask.OfKind(kinds, nil), words: 1, byKind: true}, nil, 0.5); err != nil {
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
		fits = 0.5
		if err := take(question{match: `{name categories} : (` + v.Half(terms) + `)`, words: 1, partly: true}, terms, 0.3); err != nil {
			return nil, err
		}
		for id, h := range best {
			if !few[id] && ask.Share(terms, h.Name+" "+h.cats) < fits {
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

// question is one for the index.
type question struct {
	match  string
	words  int  // that a place must have
	rare   bool // few places can fit
	byKind bool // the best known of a kind, rather than the best fit
	partly bool // the places have only some of what was typed
}

// matches asks the index, with scores from 0 to 1. Around near it looks nearby first, so that
// common words don't fill the list with places far away, and goes further until enough, which
// gets every hit, is content. Well-known places within 100 km are always looked at. A rare match
// is looked for everywhere.
//
// Every question takes the time to count its words in all places, so there should be few.
func (s *Store) matches(ctx context.Context, what question, near *[2]float64, box *BBox, enough func(hit) bool) ([]hit, error) {
	const most = 300
	var out []hit
	seen := map[int64]bool{}
	content := false
	// look takes the best in b, and of those nearby as many again. n is how many there were, up to limit.
	look := func(b *BBox, onlyKnown bool, limit int) (n int, err error) {
		order := `bm25(places_fts, 10.0, 4.0, 2.0, 1.0, 0.0)`
		if what.byKind {
			order = `-max(n.review_count, n.prominence)`
		}
		q := `SELECT places_fts.rowid, ` + order + `, n.lat, n.lon FROM places_fts CROSS JOIN places n INDEXED BY places_narrow ON n.id = places_fts.rowid WHERE places_fts MATCH ?`
		args := []any{what.match}
		if b != nil {
			args[0], _ = b.cells(what.match)
			q += ` AND n.lat BETWEEN ? AND ? AND n.lon BETWEEN ? AND ?`
			args = append(args, b.args()...)
		}
		if onlyKnown {
			q += ` AND max(n.review_count, n.prominence) >= 200`
		}
		rows, err := s.db.QueryContext(ctx, q+` ORDER BY 2 LIMIT ?`, append(args, limit)...)
		if err != nil {
			return 0, err
		}
		defer rows.Close()
		scores := map[int64]float64{}
		var taken [3]int // within 2 km, 12 km, and anywhere
		for ; rows.Next(); n++ {
			var id int64
			var score, lat, lon float64
			if err := rows.Scan(&id, &score, &lat, &lon); err != nil {
				return n, err
			}
			ring := 2
			if near != nil {
				if km := DistanceKm(near[0], near[1], lat, lon); km < 2 {
					ring = 0
				} else if km < 12 {
					ring = 1
				}
			}
			if taken[ring] < most && !seen[id] {
				taken[ring]++
				seen[id] = true
				scores[id] = -score // bm25 is negative; more negative is better
			}
		}
		if err := rows.Err(); err != nil {
			return n, err
		}
		rows.Close()
		hits, err := s.hits(ctx, scores)
		for _, h := range hits {
			out = append(out, h)
			content = enough(h) || content
		}
		return n, err
	}
	everywhere := func(b *BBox) error {
		if !what.rare { // common words are in too many places of a country to compare them all
			if n, err := look(b, true, most); err != nil || n == most || what.partly && len(out) > 0 {
				return err
			}
		}
		_, err := look(b, false, most)
		return err
	}
	search := func() error {
		if box != nil {
			if _, few := box.cells(what.match); !few {
				return everywhere(box)
			}
			_, err := look(box, false, most)
			return err
		}
		if near == nil {
			return everywhere(nil)
		}
		if what.rare {
			if n, err := look(nil, false, most); err != nil || n < most {
				return err
			}
		}
		around := func(km float64) *BBox {
			dLat := km / 111.2
			dLon := dLat / math.Max(0.05, cosDeg(near[0]))
			return &BBox{near[1] - dLon, near[0] - dLat, near[1] + dLon, near[0] + dLat}
		}
		const all = 10 * most
		together := 0
		if what.words > 1 { // few places have them all
			n, err := look(around(100), false, all)
			if err != nil {
				return err
			}
			together = n
		}
		if what.words < 2 || together == all {
			n, err := look(around(2), false, most)
			if err == nil && (n < most || !content) {
				_, err = look(around(12), false, most)
			}
			if err != nil || what.byKind && len(out) >= most {
				return err
			}
			if _, err := look(around(100), content, 2*most); err != nil {
				return err
			}
		}
		if content {
			return nil
		}
		if _, err := look(around(500), false, most); err != nil || content {
			return err
		}
		return everywhere(nil)
	}
	if err := search(); err != nil {
		return nil, err
	}
	top := 0.0
	for _, h := range out {
		top = math.Max(top, h.score)
	}
	for i := range out {
		if what.byKind {
			out[i].score = 1
		} else if top > 0 {
			out[i].score = math.Pow(out[i].score/top, 0.35)
		}
	}
	return out, nil
}

// hits reads the places with these scores.
func (s *Store) hits(ctx context.Context, scores map[int64]float64) ([]hit, error) {
	if len(scores) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(scores))
	for id := range scores {
		ids = append(ids, strconv.FormatInt(id, 10))
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+summaryCols+`, f.categories FROM places p CROSS JOIN places_fts f ON f.rowid = p.id WHERE p.id IN (`+strings.Join(ids, ",")+`)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]hit, 0, len(ids))
	for rows.Next() {
		var h hit
		if h.Summary, err = scanSummary(rows, &h.cats); err != nil {
			return nil, err
		}
		h.score = scores[h.ID]
		out = append(out, h)
	}
	return out, rows.Err()
}

// cells limits match to the map tiles that touch b, if they are few.
func (b BBox) cells(match string) (string, bool) {
	for _, z := range cellZooms {
		x0, y1 := tileAt(b.MinLat, b.MinLon, z)
		x1, y0 := tileAt(b.MaxLat, b.MaxLon, z)
		if (x1-x0+1)*(y1-y0+1) > 16 {
			continue
		}
		var in []string
		for x := x0; x <= x1; x++ {
			for y := y0; y <= y1; y++ {
				in = append(in, `"`+cell(z, x, y)+`"`)
			}
		}
		return `(` + match + `) AND cells : (` + strings.Join(in, " OR ") + `)`, true
	}
	return match, false
}
