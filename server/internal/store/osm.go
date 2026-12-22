package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"openplaces/internal/osm"
)

// OpenStreetMap data has its own tables, so its licence (ODbL) and origin stay
// clear. Every feature has a place id of its own that never changes:
//
//   - A feature that is the same as a listed place is linked to it. The place's row
//     stays as scraped; OSM's facts are added when it is read.
//   - A feature that is probably the same, but not surely, is held back.
//   - Any other feature gets a row in places with source 'osm', derived from here,
//     so search, map, categories and downloads treat it like every place.
const osmSchema = `
CREATE TABLE IF NOT EXISTS osm_areas (
	name TEXT PRIMARY KEY,
	extract TEXT NOT NULL,       -- file or URL of the .osm.pbf
	area TEXT NOT NULL,          -- osm.Area as JSON
	modified TEXT NOT NULL,      -- Last-Modified of the extract
	data_at TEXT NOT NULL,       -- state of the OSM data
	imported_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS osm_features (
	id INTEGER PRIMARY KEY,      -- osm.IDOf(type, osm_id)
	osm_type TEXT NOT NULL, osm_id INTEGER NOT NULL,
	area TEXT NOT NULL, run INTEGER NOT NULL,
	name TEXT NOT NULL, category TEXT NOT NULL, kind INTEGER NOT NULL, weight INTEGER NOT NULL,
	lat REAL NOT NULL, lon REAL NOT NULL,
	min_lon REAL NOT NULL, min_lat REAL NOT NULL, max_lon REAL NOT NULL, max_lat REAL NOT NULL,
	size REAL NOT NULL,
	tags TEXT NOT NULL, edited_at TEXT NOT NULL,
	place_id INTEGER,            -- the listed place this is
	near_id INTEGER,             -- the listed place this may be, not sure enough
	distance REAL                -- metres between the two
);
CREATE INDEX IF NOT EXISTS osm_features_place ON osm_features(place_id) WHERE place_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS osm_features_near ON osm_features(near_id) WHERE near_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS osm_features_area ON osm_features(area, run);
CREATE VIRTUAL TABLE IF NOT EXISTS osm_boxes USING rtree(id, min_lat, max_lat, min_lon, max_lon);
`

func (s *Store) migrateOSM() error {
	if _, err := s.db.Exec(osmSchema); err != nil {
		return err
	}
	// Derived from osm_features: the linked feature, and how prominent it makes the
	// place, on the scale of review counts.
	for _, col := range []string{"osm_id INTEGER", "prominence INTEGER NOT NULL DEFAULT 0"} {
		name, _, _ := strings.Cut(col, " ")
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('places') WHERE name=?`, name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := s.db.Exec(`ALTER TABLE places ADD COLUMN ` + col); err != nil {
				return err
			}
		}
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('osm_areas') WHERE name='lanes_run'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 { // 0: this area's bike lanes were never imported
		if _, err := s.db.Exec(`ALTER TABLE osm_areas ADD COLUMN lanes_run INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(osmLaneSchema); err != nil {
		return err
	}
	// Best-known first, so a zoomed-out map doesn't sort every place. Replaces places_reviews.
	_, err := s.db.Exec(`DROP INDEX IF EXISTS places_reviews;
		CREATE INDEX IF NOT EXISTS places_rank ON places(max(review_count, prominence) DESC, id)`)
	return err
}

// OSMInfo is what the API tells about a place's OpenStreetMap side.
type OSMInfo struct {
	ID           string    `json:"id"` // e.g. way/123
	URL          string    `json:"url"`
	Name         string    `json:"name"`
	OtherNames   []string  `json:"otherNames"`
	UpdatedAt    string    `json:"updatedAt"`
	CheckedAt    *string   `json:"checkedAt"`
	Distance     *int      `json:"distance"`
	OpeningHours *string   `json:"openingHours"`
	Area         *int      `json:"area"`
	Filled       []string  `json:"filled"`
	Differs      []OSMDiff `json:"differs"`
}

// OSMDiff is a field where OSM says something else than the listing.
type OSMDiff struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

type osmFeature struct {
	osm.Feature
	placeID, nearID sql.NullInt64
	distance        sql.NullFloat64
}

const osmCols = `f.osm_type, f.osm_id, f.name, f.category, f.kind, f.weight, f.lat, f.lon, f.min_lon, f.min_lat, f.max_lon, f.max_lat,
	f.size, f.tags, f.edited_at, f.place_id, f.near_id, f.distance`

type osmRow struct {
	kind, name, category, tags, edited             sql.NullString
	id, group, weight, place, near                 sql.NullInt64
	lat, lon, minLon, minLat, maxLon, maxLat, size sql.NullFloat64
	distance                                       sql.NullFloat64
}

func (r *osmRow) dest() []any {
	return []any{&r.kind, &r.id, &r.name, &r.category, &r.group, &r.weight, &r.lat, &r.lon, &r.minLon, &r.minLat, &r.maxLon, &r.maxLat,
		&r.size, &r.tags, &r.edited, &r.place, &r.near, &r.distance}
}

// feature is nil when the row had none (LEFT JOIN).
func (r *osmRow) feature() (*osmFeature, error) {
	if !r.id.Valid || len(r.kind.String) != 1 {
		return nil, nil
	}
	f := &osmFeature{placeID: r.place, nearID: r.near, distance: r.distance}
	f.Type, f.OSMID, f.Name = r.kind.String[0], r.id.Int64, r.name.String
	f.Kind = osm.Kind{Category: r.category.String, Group: osm.Group(r.group.Int64), Weight: int(r.weight.Int64)}
	f.Lat, f.Lon, f.Size = r.lat.Float64, r.lon.Float64, r.size.Float64
	f.Box = osm.Box{MinLon: r.minLon.Float64, MinLat: r.minLat.Float64, MaxLon: r.maxLon.Float64, MaxLat: r.maxLat.Float64}
	f.Edited, _ = time.Parse(time.RFC3339, r.edited.String)
	return f, json.Unmarshal([]byte(r.tags.String), &f.Tags)
}

// ---------------------------------------------------------------- reading

func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func osmAddress(tags map[string]string) *string {
	town := strings.TrimSpace(tags["addr:city"] + " " + tags["addr:postcode"])
	var parts []string
	for _, p := range []string{osm.Street(tags), town} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return opt(strings.Join(parts, ", "))
}

// osmPlace is a feature as a place of its own.
func osmPlace(f *osmFeature) Place {
	id := f.ID()
	p := Place{UpdatedAt: f.Edited.Format(time.RFC3339)}
	p.Summary = Summary{ID: id, Name: f.Name, Category: opt(f.Kind.Category), Lat: f.Lat, Lon: f.Lon, Address: osmAddress(f.Tags), Prominence: f.Kind.Weight, Sources: []string{"osm"}}
	p.Categories = osm.Categories(f.Tags, f.Kind.Category)
	if t := f.Tags; t["addr:street"] != "" || t["addr:city"] != "" {
		p.CompleteAddress = &Address{Street: osm.Street(t), City: t["addr:city"], PostalCode: t["addr:postcode"], State: first(t["addr:province"], t["addr:state"]), Country: t["addr:country"]}
	}
	p.addOSM(f)
	p.OSM.Filled, p.OSM.Differs = []string{}, []OSMDiff{}
	return p
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// addOSM fills what the place lacks from f and notes where the two disagree.
func (p *Place) addOSM(f *osmFeature) {
	t := f.Tags
	i := &OSMInfo{ID: f.String(), URL: "https://www.openstreetmap.org/" + f.String(), Name: f.Name, OtherNames: []string{}, UpdatedAt: f.Edited.Format(time.RFC3339),
		OpeningHours: opt(t["opening_hours"]), Filled: []string{}, Differs: []OSMDiff{}}
	for _, n := range osm.AltNames(t) {
		if n != f.Name {
			i.OtherNames = append(i.OtherNames, n)
		}
	}
	if c := first(t["check_date"], t["survey:date"]); len(c) == 10 {
		if _, err := time.Parse(time.DateOnly, c); err == nil {
			i.CheckedAt = &c
		}
	}
	if f.distance.Valid {
		d := int(f.distance.Float64)
		i.Distance = &d
	}
	if f.Size > 0 && f.Kind.Category != "River" && f.Kind.Category != "Creek" && f.Kind.Category != "Canal" {
		a := int(f.Size)
		i.Area = &a
	}
	text := func(field string, have **string, value string, same func(string) bool) {
		if value == "" {
			return
		}
		if *have == nil {
			*have = &value
			i.Filled = append(i.Filled, field)
		} else if !same(**have) {
			i.Differs = append(i.Differs, OSMDiff{field, value})
		}
	}
	if p.Name != f.Name && !osm.SameName(p.Name, f.Name) {
		i.Differs = append(i.Differs, OSMDiff{"name", f.Name})
	}
	text("address", &p.Address, deref(osmAddress(t)), func(have string) bool { return osm.SameStreet(t, have) })
	text("phone", &p.Phone, osm.Phone(t), func(have string) bool { return osm.SamePhone(first(t["phone"], t["contact:phone"]), have) })
	website := osm.Website(t)
	text("website", &p.Website, website, func(have string) bool { return osm.SameSite(have, website) })
	text("description", &p.Description, first(t["description:en"], t["description"]), func(string) bool { return true })
	if e := osm.Email(t); e != "" && len(p.Emails) == 0 {
		p.Emails = []string{e}
		i.Filled = append(i.Filled, "emails")
	}
	if week, ok := osm.ParseHours(t["opening_hours"]); ok {
		p.addHours(week, t["opening_hours"], i)
	}
	about := slices.Clone(p.About)
	for _, g := range osm.Describe(t) {
		if slices.ContainsFunc(p.About, func(a AboutGroup) bool { return a.ID == g.ID }) {
			continue
		}
		a := AboutGroup{ID: g.ID, Name: g.Name}
		for _, o := range g.Options {
			a.Options = append(a.Options, AboutOption{o.Name, o.Yes})
		}
		about = append(about, a)
		i.Filled = append(i.Filled, "about."+g.ID)
	}
	p.About = about
	p.OSM = i
}

var weekdays = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

func (p *Place) addHours(week osm.Week, raw string, i *OSMInfo) {
	if len(p.Hours) == 0 {
		for d, spans := range week {
			if spans != nil {
				p.Hours = append(p.Hours, DayHours{weekdays[d], osm.Text(spans)})
			}
		}
		i.Filled = append(i.Filled, "hours")
		return
	}
	for _, h := range p.Hours {
		d := slices.Index(weekdays, h.Day)
		if d < 0 || week[d] == nil {
			continue
		}
		if have, ok := osm.ParseText(h.Hours); ok && !slices.Equal(have, week[d]) {
			i.Differs = append(i.Differs, OSMDiff{"hours", raw})
			return
		}
	}
}

// placeQuery reads whole places with their OSM side; placeOf turns a row into one.
const placeQuery = `SELECT ` + summaryCols + `, p.detail, p.updated_at, ` + osmCols + ` FROM places p LEFT JOIN osm_features f ON f.id = p.osm_id `

func placeOf(rows interface{ Scan(...any) error }) (Place, error) {
	var detail, updated string
	var row osmRow
	sum, err := scanSummary(rows, append([]any{&detail, &updated}, row.dest()...)...)
	if err != nil {
		return Place{}, err
	}
	f, err := row.feature()
	if err != nil {
		return Place{}, err
	}
	if osm.IsOSM(sum.ID) && f != nil {
		return osmPlace(f), nil
	}
	p := Place{Summary: sum, UpdatedAt: updated}
	if err := json.Unmarshal([]byte(detail), &p.Detail); err != nil {
		return Place{}, err
	}
	if f != nil {
		p.addOSM(f)
	}
	return p, nil
}

// getOSM answers for the id of a feature that is not a place of its own (any
// more): with the listed place it turned out to be, or as it was.
func (s *Store) getOSM(ctx context.Context, id int64) (Place, error) {
	var row osmRow
	err := s.db.QueryRowContext(ctx, `SELECT `+osmCols+` FROM osm_features f WHERE f.id=?`, id).Scan(row.dest()...)
	if errors.Is(err, sql.ErrNoRows) {
		return Place{}, ErrNotFound
	}
	if err != nil {
		return Place{}, err
	}
	f, err := row.feature()
	if err != nil {
		return Place{}, err
	}
	if f.placeID.Valid {
		return s.Get(ctx, f.placeID.Int64)
	}
	return osmPlace(f), nil
}

// ---------------------------------------------------------------- matching

// osmWorld looks up what is around a place or feature, inside a transaction.
type osmWorld struct {
	tx       *sql.Tx
	places   map[int64]*osm.Item
	features map[int64]*osm.Item
}

const metersPerDegree = 111195

func around(lat, minLon, minLat, maxLon, maxLat float64) BBox {
	dLat := osm.Reach / float64(metersPerDegree) * 1.02
	dLon := dLat / max(0.05, cosDeg(lat))
	return BBox{minLon - dLon, minLat - dLat, maxLon + dLon, maxLat + dLat}
}

const itemPlaceCols = `p.id, p.lat, p.lon, p.name, coalesce(p.category,''), coalesce(p.address,''), coalesce(json_extract(p.detail,'$.phone'),''),
	coalesce((SELECT group_concat(name, '|') FROM place_categories c WHERE c.place_id = p.id), '')`

func (w *osmWorld) readPlaces(query string, args ...any) ([]*osm.Item, error) {
	rows, err := w.tx.Query(`SELECT `+itemPlaceCols+` FROM places p `+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*osm.Item
	for rows.Next() {
		var id int64
		var lat, lon float64
		var name, category, address, phone, cats string
		if err := rows.Scan(&id, &lat, &lon, &name, &category, &address, &phone, &cats); err != nil {
			return nil, err
		}
		it := w.places[id]
		if it == nil {
			it = osm.PlaceItem(id, lat, lon, name, append([]string{category}, strings.Split(cats, "|")...), phone, address)
			w.places[id] = it
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (w *osmWorld) PlacesNear(f *osm.Item) ([]*osm.Item, error) {
	b := around(f.Lat, f.Box.MinLon, f.Box.MinLat, f.Box.MaxLon, f.Box.MaxLat)
	return w.readPlaces(`WHERE p.lat BETWEEN ? AND ? AND p.lon BETWEEN ? AND ? AND p.id < ?`, b.MinLat, b.MaxLat, b.MinLon, b.MaxLon, osm.FirstID)
}

func (w *osmWorld) readFeatures(query string, args ...any) ([]*osm.Item, error) {
	rows, err := w.tx.Query(`SELECT f.id, f.lat, f.lon, f.min_lon, f.min_lat, f.max_lon, f.max_lat, f.kind, f.name, f.tags FROM osm_features f `+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*osm.Item
	for rows.Next() {
		var id, kind int64
		var lat, lon float64
		var b osm.Box
		var name string
		var tags []byte
		if err := rows.Scan(&id, &lat, &lon, &b.MinLon, &b.MinLat, &b.MaxLon, &b.MaxLat, &kind, &name, &tags); err != nil {
			return nil, err
		}
		it := w.features[id]
		if it == nil {
			var t map[string]string
			if err := json.Unmarshal(tags, &t); err != nil {
				return nil, err
			}
			it = osm.FeatureItem(id, lat, lon, b, osm.Group(kind), name, t)
			w.features[id] = it
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (w *osmWorld) FeaturesNear(p *osm.Item) ([]*osm.Item, error) {
	b := around(p.Lat, p.Lon, p.Lat, p.Lon, p.Lat)
	return w.readFeatures(`JOIN osm_boxes b ON b.id = f.id WHERE b.max_lat >= ? AND b.min_lat <= ? AND b.max_lon >= ? AND b.min_lon <= ?`, b.MinLat, b.MaxLat, b.MinLon, b.MaxLon)
}

type settler struct {
	*osmWorld
	*osm.Matcher
}

func newSettler(tx *sql.Tx) *settler {
	w := &osmWorld{tx: tx, places: map[int64]*osm.Item{}, features: map[int64]*osm.Item{}}
	return &settler{w, osm.NewMatcher(w)}
}

func (w *osmWorld) feature(id int64) (*osm.Item, error) {
	if it := w.features[id]; it != nil {
		return it, nil
	}
	got, err := w.readFeatures(`WHERE f.id=?`, id)
	if err != nil || len(got) == 0 {
		return nil, err
	}
	return got[0], nil
}

func (w *osmWorld) place(id int64) (*osm.Item, error) {
	if it := w.places[id]; it != nil {
		return it, nil
	}
	got, err := w.readPlaces(`WHERE p.id=?`, id)
	if err != nil || len(got) == 0 {
		return nil, err
	}
	return got[0], nil
}

// aroundPlaces lists the features whose answer can change when these places are
// new or changed: the ones like them, linked to them, or competing with those.
func (s *settler) aroundPlaces(places []int64) ([]int64, error) {
	seen := map[int64]bool{}
	for _, id := range places {
		linked, err := ids(s.tx, `SELECT id FROM osm_features WHERE place_id=?1 UNION SELECT id FROM osm_features WHERE near_id=?1`, id)
		if err != nil {
			return nil, err
		}
		for _, f := range linked {
			seen[f] = true
		}
		p, err := s.place(id)
		if err != nil || p == nil {
			return nil, err
		}
		pairs, err := s.Features(p)
		if err != nil {
			return nil, err
		}
		for _, pair := range pairs {
			seen[pair.ID] = true
			f, err := s.feature(pair.ID)
			if err != nil {
				return nil, err
			}
			others, err := s.Places(f)
			if err != nil {
				return nil, err
			}
			for _, o := range others {
				op, err := s.place(o.ID)
				if err != nil {
					return nil, err
				}
				rivals, err := s.Features(op)
				if err != nil {
					return nil, err
				}
				for _, r := range rivals {
					seen[r.ID] = true
				}
			}
		}
	}
	out := make([]int64, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	slices.Sort(out)
	return out, nil
}

func ids(tx *sql.Tx, q string, args ...any) ([]int64, error) {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// settle decides for each feature whether it is a listed place, maybe one, or a
// place of its own, and brings the tables in line. The answer depends only on what
// is stored, not on which side came first.
func (s *settler) settle(features []int64) error {
	queue := slices.Clone(features)
	done := map[int64]bool{}
	changed := map[int64]bool{} // places that gained or lost a link
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if done[id] {
			continue
		}
		done[id] = true
		f, err := s.feature(id)
		if err != nil {
			return err
		}
		if f == nil {
			continue
		}
		var before sql.NullInt64
		var weight int
		if err := s.tx.QueryRow(`SELECT place_id, weight FROM osm_features WHERE id=?`, id).Scan(&before, &weight); err != nil {
			return err
		}
		m, err := s.Match(f)
		if err != nil {
			return err
		}
		if m == nil {
			if before.Valid {
				if err := s.unlink(id, before.Int64); err != nil {
					return err
				}
				changed[before.Int64] = true
			}
			continue
		}
		if before.Valid && before.Int64 != m.ID {
			if err := s.unlink(id, before.Int64); err != nil {
				return err
			}
			changed[before.Int64] = true
		}
		if !before.Valid || before.Int64 != m.ID {
			changed[m.ID] = true
			others, err := ids(s.tx, `SELECT id FROM osm_features WHERE place_id=? AND id<>?`, m.ID, id)
			if err != nil {
				return err
			}
			for _, o := range others {
				if err := s.unlink(o, m.ID); err != nil {
					return err
				}
				queue = append(queue, o)
			}
		}
		if _, err := s.tx.Exec(`UPDATE osm_features SET place_id=?, distance=? WHERE id=?`, m.ID, m.Meters, id); err != nil {
			return err
		}
		if _, err := s.tx.Exec(`UPDATE places SET osm_id=?, prominence=? WHERE id=?`, id, weight, m.ID); err != nil {
			return err
		}
	}
	// A place that gained or lost its link decides whether others like it are held back.
	for id := range changed {
		p, err := s.place(id)
		if err != nil {
			return err
		}
		if p == nil {
			continue
		}
		like, err := s.Features(p)
		if err != nil {
			return err
		}
		for _, f := range like {
			done[f.ID] = true
		}
	}
	for id := range done {
		if err := s.show(id); err != nil {
			return err
		}
	}
	return nil
}

func (s *settler) unlink(feature, place int64) error {
	if _, err := s.tx.Exec(`UPDATE osm_features SET place_id=NULL, distance=NULL WHERE id=?`, feature); err != nil {
		return err
	}
	_, err := s.tx.Exec(`UPDATE places SET osm_id=NULL, prominence=0 WHERE id=? AND osm_id=?`, place, feature)
	return err
}

// show gives a feature that is nothing else its own place, and takes it from one that is.
func (s *settler) show(id int64) error {
	var row osmRow
	err := s.tx.QueryRow(`SELECT `+osmCols+` FROM osm_features f WHERE f.id=?`, id).Scan(row.dest()...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	f, err := row.feature()
	if err != nil {
		return err
	}
	var near sql.NullInt64
	if !f.placeID.Valid {
		it, err := s.feature(id)
		if err != nil {
			return err
		}
		pairs, err := s.Places(it)
		if err != nil {
			return err
		}
		for _, p := range pairs {
			var taken bool
			if err := s.tx.QueryRow(`SELECT osm_id IS NOT NULL FROM places WHERE id=?`, p.ID).Scan(&taken); err != nil {
				return err
			}
			// A place already matched with another feature leaves this one a place of its
			// own, such as the next branch down the road, unless it is on the same spot.
			if !taken || p.Name >= 0.95 && p.Meters <= 30 {
				near = sql.NullInt64{Int64: p.ID, Valid: true}
				break
			}
		}
	}
	if near != f.nearID {
		if _, err := s.tx.Exec(`UPDATE osm_features SET near_id=? WHERE id=?`, near, id); err != nil {
			return err
		}
	}
	var shown bool
	if err := s.tx.QueryRow(`SELECT count(*) > 0 FROM places WHERE id=?`, id).Scan(&shown); err != nil {
		return err
	}
	own := !f.placeID.Valid && !near.Valid
	if !own {
		// What people added to it goes to the place that takes over. An edited feature has lost
		// its place before it gets here, which emptied place_id: those are found by the key.
		next, key := f.placeID.Int64, "osm:"+f.String()
		if !f.placeID.Valid {
			next = near.Int64
		}
		for _, table := range []string{"place_notes", "place_media", "media_uploads"} {
			if _, err := s.tx.Exec(`UPDATE `+table+` SET (place_id, place_key, place_name) =
				(SELECT id, place_key, name FROM places WHERE id=?) WHERE place_id=? OR place_id IS NULL AND place_key=?`, next, id, key); err != nil {
				return err
			}
		}
		// Where both were on a list, this one stays as a point, with its note.
		if _, err := s.tx.Exec(`UPDATE OR IGNORE list_items SET (place_id, place_key, place_name) =
			(SELECT id, place_key, name FROM places WHERE id=?) WHERE place_id=? OR place_id IS NULL AND place_key=?`, next, id, key); err != nil {
			return err
		}
		if shown {
			return dropPlace(s.tx, id)
		}
		return nil
	}
	if !shown {
		p := osmPlace(f)
		if _, err := s.tx.Exec(`INSERT INTO places (id, place_key, name, category, address, lat, lon, detail, raw, source, updated_at, osm_id, prominence)
			VALUES (?,?,?,?,?,?,?,'{}','{}','osm',?,?,?)`, id, "osm:"+f.String(), p.Name, p.Category, p.Address, p.Lat, p.Lon, p.UpdatedAt, id, f.Kind.Weight); err != nil {
			return err
		}
		names := append([]string{p.Name}, p.OSM.OtherNames...)
		return indexPlace(s.tx, id, strings.Join(names, " "), p.Categories, deref(p.Address), deref(p.Description))
	}
	return nil
}

func dropPlace(tx *sql.Tx, id int64) error {
	if _, err := tx.Exec(`DELETE FROM places_fts WHERE rowid=?`, id); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM places WHERE id=?`, id) // categories go with it
	return err
}

// ---------------------------------------------------------------- importing

// OSMArea is one area kept in step with OpenStreetMap.
type OSMArea struct {
	Name     string
	Extract  string
	Area     osm.Area
	Modified string
	DataAt   string
	LanesAt  time.Time // when the bike lanes were imported; zero if never
}

func (s *Store) OSMAreas(ctx context.Context) ([]OSMArea, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, extract, area, modified, data_at, lanes_run FROM osm_areas ORDER BY extract, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OSMArea
	for rows.Next() {
		var a OSMArea
		var area string
		var lanes int64
		if err := rows.Scan(&a.Name, &a.Extract, &area, &a.Modified, &a.DataAt, &lanes); err != nil {
			return nil, err
		}
		if lanes > 0 {
			a.LanesAt = time.Unix(0, lanes).UTC()
		}
		if err := json.Unmarshal([]byte(area), &a.Area); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// OSMResult counts an area's features after an import.
type OSMResult struct{ Total, Matched, Held, Own, Removed int }

const (
	osmBatch = 250                    // features per transaction, so nobody else waits long
	osmPause = 100 * time.Millisecond // between them, to let the server write
)

// osmStep is one short transaction of a long import.
func (s *Store) osmStep(ctx context.Context, f func(tx *sql.Tx) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.inTx(ctx, f); err != nil {
		return err
	}
	time.Sleep(osmPause)
	return nil
}

// ReplaceOSM makes features the content of area. It works in small steps next to
// a running server; if it is interrupted, running it again completes it.
func (s *Store) ReplaceOSM(ctx context.Context, a OSMArea, features []osm.Feature, progress func(done, total int)) (OSMResult, error) {
	var res OSMResult
	var had int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM osm_features WHERE area=?`, a.Name).Scan(&had); err != nil {
		return res, err
	}
	if len(features) == 0 || len(features) < had/2 {
		return res, fmt.Errorf("the extract has only %d places where there were %d; it looks incomplete, so nothing was changed", len(features), had)
	}
	run := time.Now().UnixNano()
	// Neighbours next to each other, so a step needs only one part of the map.
	slices.SortFunc(features, func(x, y osm.Feature) int {
		return cmp.Or(cmp.Compare(int(x.Lat*50), int(y.Lat*50)), cmp.Compare(int(x.Lon*50), int(y.Lon*50)), cmp.Compare(x.ID(), y.ID()))
	})
	for part := range slices.Chunk(features, osmBatch) {
		if err := s.osmStep(ctx, func(tx *sql.Tx) error {
			for i := range part {
				if err := putFeature(tx, a.Name, run, &part[i]); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return res, err
		}
	}
	for { // what the extract no longer has
		var gone []int64
		if err := s.osmStep(ctx, func(tx *sql.Tx) (err error) {
			if gone, err = ids(tx, `SELECT id FROM osm_features WHERE area=? AND run<>? LIMIT ?`, a.Name, run, osmBatch); err != nil {
				return err
			}
			for _, id := range gone {
				if _, err := tx.Exec(`UPDATE places SET osm_id=NULL, prominence=0 WHERE osm_id=? AND id<>?`, id, id); err != nil {
					return err
				}
				if err := dropPlace(tx, id); err != nil {
					return err
				}
				for _, table := range []string{"osm_boxes", "osm_features"} {
					if _, err := tx.Exec(`DELETE FROM `+table+` WHERE id=?`, id); err != nil {
						return err
					}
				}
			}
			return nil
		}); err != nil {
			return res, err
		}
		res.Removed += len(gone)
		if len(gone) == 0 {
			break
		}
	}
	// All features are in: decide what each one is.
	done := 0
	for part := range slices.Chunk(features, osmBatch) {
		if err := s.osmStep(ctx, func(tx *sql.Tx) error {
			list := make([]int64, len(part))
			for i := range part {
				list[i] = part[i].ID()
			}
			return newSettler(tx).settle(list)
		}); err != nil {
			return res, err
		}
		done += len(part)
		progress(done, len(features))
	}
	area, err := json.Marshal(a.Area)
	if err != nil {
		return res, err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO osm_areas(name, extract, area, modified, data_at, imported_at) VALUES (?,?,?,?,?,?)
		ON CONFLICT(name) DO UPDATE SET extract=excluded.extract, area=excluded.area, modified=excluded.modified, data_at=excluded.data_at, imported_at=excluded.imported_at`,
		a.Name, a.Extract, string(area), a.Modified, a.DataAt, now()); err != nil {
		return res, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT count(*), count(place_id), count(near_id) FROM osm_features WHERE area=?`, a.Name).Scan(&res.Total, &res.Matched, &res.Held)
	res.Own = res.Total - res.Matched - res.Held
	return res, err
}

func putFeature(tx *sql.Tx, area string, run int64, f *osm.Feature) error {
	id := f.ID()
	tags, err := json.Marshal(f.Tags)
	if err != nil {
		return err
	}
	edited := f.Edited.Format(time.RFC3339)
	var same bool
	err = tx.QueryRow(`SELECT tags=? AND edited_at=? AND name=? AND category=? AND kind=? AND weight=? AND lat=? AND lon=? FROM osm_features WHERE id=?`,
		string(tags), edited, f.Name, f.Kind.Category, int64(f.Kind.Group), f.Kind.Weight, f.Lat, f.Lon, id).Scan(&same)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if same {
		_, err = tx.Exec(`UPDATE osm_features SET area=?, run=? WHERE id=?`, area, run, id)
		return err
	}
	if err == nil { // changed: its own place is made anew when it is settled
		if err := dropPlace(tx, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO osm_features(id, osm_type, osm_id, area, run, name, category, kind, weight, lat, lon, min_lon, min_lat, max_lon, max_lat, size, tags, edited_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET area=excluded.area, run=excluded.run, name=excluded.name, category=excluded.category, kind=excluded.kind, weight=excluded.weight,
			lat=excluded.lat, lon=excluded.lon, min_lon=excluded.min_lon, min_lat=excluded.min_lat, max_lon=excluded.max_lon, max_lat=excluded.max_lat,
			size=excluded.size, tags=excluded.tags, edited_at=excluded.edited_at`,
		id, string(f.Type), f.OSMID, area, run, f.Name, f.Kind.Category, int64(f.Kind.Group), f.Kind.Weight, f.Lat, f.Lon,
		f.Box.MinLon, f.Box.MinLat, f.Box.MaxLon, f.Box.MaxLat, f.Size, string(tags), edited); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT OR REPLACE INTO osm_boxes(id, min_lat, max_lat, min_lon, max_lon) VALUES (?,?,?,?,?)`, id, f.Box.MinLat, f.Box.MaxLat, f.Box.MinLon, f.Box.MaxLon)
	return err
}
