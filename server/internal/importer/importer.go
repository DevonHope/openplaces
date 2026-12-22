// Package importer reads google-maps-scraper (github.com/gosom/google-maps-scraper)
// JSON output into the store. It accepts JSON Lines (one place per line, the
// scraper's normal -json output) and lines holding a JSON array of places (what
// -fast-mode writes), so one reader handles both.
package importer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"openplaces/internal/store"
)

type rawLink struct {
	Link   string `json:"link"`
	Source string `json:"source"`
}

type rawReview struct {
	Name           string   `json:"Name"`
	ProfilePicture string   `json:"ProfilePicture"`
	Rating         float64  `json:"Rating"`
	Description    string   `json:"Description"`
	TextOriginal   string   `json:"text_original"`
	Images         []string `json:"Images"`
	When           string   `json:"When"`
	AuthorURL      string   `json:"author_url"`
	PublishedAt    string   `json:"published_at"`
	ReviewID       string   `json:"review_id"`
}

type rawPlace struct {
	InputID          string              `json:"input_id"`
	Link             string              `json:"link"`
	CID              string              `json:"cid"`
	Title            string              `json:"title"`
	Category         string              `json:"category"`
	Categories       []string            `json:"categories"`
	Address          string              `json:"address"`
	OpenHours        map[string][]string `json:"open_hours"`
	WebSite          string              `json:"web_site"`
	Website          string              `json:"website"`
	Phone            string              `json:"phone"`
	PlusCode         string              `json:"plus_code"`
	ReviewCount      int                 `json:"review_count"`
	ReviewRating     float64             `json:"review_rating"`
	ReviewsPerRating map[string]int      `json:"reviews_per_rating"`
	Latitude         float64             `json:"latitude"`
	Longitude        *float64            `json:"longitude"`
	Longtitude       float64             `json:"longtitude"` // legacy spelling the scraper still writes
	Status           string              `json:"status"`
	Description      string              `json:"description"`
	Thumbnail        string              `json:"thumbnail"`
	Timezone         string              `json:"timezone"`
	PriceRange       string              `json:"price_range"`
	DataID           string              `json:"data_id"`
	PlaceID          string              `json:"place_id"`
	Images           json.RawMessage     `json:"images"`
	Reservations     []rawLink           `json:"reservations"`
	OrderOnline      []rawLink           `json:"order_online"`
	Menu             *rawLink            `json:"menu"`
	Owner            *struct {
		Name string `json:"name"`
		Link string `json:"link"`
	} `json:"owner"`
	CompleteAddress *struct {
		Borough    string `json:"borough"`
		Street     string `json:"street"`
		City       string `json:"city"`
		PostalCode string `json:"postal_code"`
		State      string `json:"state"`
		Country    string `json:"country"`
	} `json:"complete_address"`
	About               []store.AboutGroup `json:"about"`
	UserReviews         []rawReview        `json:"user_reviews"`
	UserReviewsExtended []rawReview        `json:"user_reviews_extended"`
	Emails              []string           `json:"emails"`
}

// Result counts what one file produced.
type Result struct {
	Places  int // stored (new or updated)
	Skipped int // records without a name, a stable id or a valid position, or that are only an address
	Found   []Found
}

// Found is one stored place and the search (input_id) that found it.
type Found struct {
	ID       int64
	Input    string
	Lat, Lon float64
}

// ImportFile imports one scraper output file inside a single transaction.
func ImportFile(ctx context.Context, st *store.Store, path string) (Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return Result{}, err
	}
	defer f.Close()
	return Import(ctx, st, f, filepath.Base(path))
}

func Import(ctx context.Context, st *store.Store, r io.Reader, source string) (Result, error) {
	tx, err := st.Begin(ctx)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	var res Result
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 256<<20) // fast-mode lines hold a whole batch
	line := 0
	for sc.Scan() {
		line++
		b := bytes.TrimSpace(sc.Bytes())
		if len(b) == 0 || string(b) == "null" { // fast mode writes null for an empty answer
			continue
		}
		var records []json.RawMessage
		if b[0] == '[' {
			if err := json.Unmarshal(b, &records); err != nil {
				return res, fmt.Errorf("%s line %d: %w", source, line, err)
			}
		} else {
			records = []json.RawMessage{append(json.RawMessage(nil), b...)}
		}
		for _, rec := range records {
			var rp rawPlace
			if err := json.Unmarshal(rec, &rp); err != nil {
				return res, fmt.Errorf("%s line %d: %w", source, line, err)
			}
			key, p, ok := Normalize(rp)
			if !ok {
				res.Skipped++
				continue
			}
			id, err := tx.Upsert(key, p, rec, source)
			if err != nil {
				return res, fmt.Errorf("%s line %d: %w", source, line, err)
			}
			res.Found = append(res.Found, Found{id, rp.InputID, p.Lat, p.Lon})
			res.Places++
		}
	}
	if err := sc.Err(); err != nil {
		return res, err
	}
	return res, tx.Commit()
}

var startsLikeAddress = regexp.MustCompile(`^\d+[\w-]*\s+\S`)

// onlyAddress spots answers that are just a street address or a unit in a building. The server
// has its own address search, and as places they are only in the way.
func (r *rawPlace) onlyAddress() bool {
	return startsLikeAddress.MatchString(strings.TrimSpace(r.Title)) && r.Category == "" && len(r.Categories) == 0 &&
		r.ReviewCount == 0 && r.Phone == "" && first(r.WebSite, r.Website) == ""
}

var weekdays = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// Normalize maps a scraper record to a store place and picks its identity key.
func Normalize(r rawPlace) (string, store.Place, bool) {
	name := strings.TrimSpace(r.Title)
	lat, lon := r.Latitude, r.Longtitude
	if r.Longitude != nil {
		lon = *r.Longitude
	}
	key := ""
	switch {
	case r.PlaceID != "":
		key = "pid:" + r.PlaceID
	case r.DataID != "":
		key = "did:" + r.DataID
	case r.CID != "":
		key = "cid:" + r.CID
	}
	if name == "" || key == "" || r.onlyAddress() || lat < -90 || lat > 90 || lon < -180 || lon > 180 || (lat == 0 && lon == 0) {
		return "", store.Place{}, false
	}
	var p store.Place
	p.Name = name
	p.Lat, p.Lon = lat, lon
	p.Category = opt(r.Category)
	p.Address = opt(r.Address)
	if r.ReviewRating > 0 {
		v := r.ReviewRating
		p.Rating = &v
	}
	p.ReviewCount = r.ReviewCount
	p.PriceRange = opt(r.PriceRange)
	p.Thumbnail = optURL(r.Thumbnail)

	d := &p.Detail
	d.Categories = dedupe(r.Categories)
	d.Phone = opt(r.Phone)
	d.Website = optURL(first(r.WebSite, r.Website))
	d.PlusCode = opt(r.PlusCode)
	d.Timezone = opt(r.Timezone)
	d.Status = opt(r.Status)
	d.Description = opt(r.Description)
	for _, day := range weekdays {
		if h, ok := r.OpenHours[day]; ok && len(h) > 0 {
			d.Hours = append(d.Hours, store.DayHours{Day: day, Hours: h})
		}
	}
	if a := r.CompleteAddress; a != nil {
		addr := store.Address{Street: a.Street, City: a.City, PostalCode: a.PostalCode, State: a.State, Country: a.Country, Borough: a.Borough}
		if addr != (store.Address{}) {
			d.CompleteAddress = &addr
		}
	}
	for _, g := range r.About {
		if len(g.Options) > 0 {
			d.About = append(d.About, g)
		}
	}
	if len(r.ReviewsPerRating) > 0 {
		d.ReviewsPerRating = r.ReviewsPerRating
	}
	d.Reviews = reviews(append(r.UserReviews, r.UserReviewsExtended...))
	d.Images = images(r.Images)
	d.Links.Source = optURL(r.Link)
	if r.Menu != nil {
		d.Links.Menu = optURL(r.Menu.Link)
	}
	d.Links.Reservations = links(r.Reservations)
	d.Links.OrderOnline = links(r.OrderOnline)
	if o := r.Owner; o != nil && strings.TrimSpace(o.Name) != "" {
		d.Owner = &store.Owner{Name: strings.TrimSpace(o.Name), URL: optURL(o.Link)}
	}
	d.Emails = dedupe(r.Emails)
	return key, p, true
}

func opt(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

func first(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		k := strings.ToLower(s)
		if s != "" && !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	return out
}

// CleanURL keeps only absolute http(s) URLs (so nothing like javascript: can
// reach a page) and unwraps Google's /url?q= redirect links.
func CleanURL(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "/url?") {
		if u, err := url.Parse(s); err == nil {
			s = u.Query().Get("q")
		}
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

func optURL(s string) *string { return opt(CleanURL(s)) }

func links(in []rawLink) []store.LinkItem {
	var out []store.LinkItem
	seen := map[string]bool{}
	for _, l := range in {
		u := CleanURL(l.Link)
		if u != "" && !seen[u] {
			seen[u] = true
			out = append(out, store.LinkItem{Source: strings.TrimSpace(l.Source), URL: u})
		}
	}
	return out
}

func reviews(in []rawReview) []store.Review {
	var out []store.Review
	seen := map[string]bool{}
	for _, r := range in {
		text := first(r.TextOriginal, r.Description)
		id := r.ReviewID
		if id == "" {
			id = r.Name + "\x00" + text
		}
		if seen[id] || (strings.TrimSpace(r.Name) == "" && strings.TrimSpace(text) == "") {
			continue
		}
		seen[id] = true
		var imgs []string
		for _, i := range r.Images {
			if u := CleanURL(i); u != "" {
				imgs = append(imgs, u)
			}
		}
		out = append(out, store.Review{
			Author: strings.TrimSpace(r.Name), AuthorPhoto: optURL(r.ProfilePicture), AuthorURL: optURL(r.AuthorURL),
			Rating: r.Rating, When: opt(r.When), PublishedAt: opt(r.PublishedAt), Text: strings.TrimSpace(text), Images: imgs,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return deref(out[i].PublishedAt) > deref(out[j].PublishedAt) })
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// images accepts the scraper's [{"title","image"}] list or a plain list of URLs.
func images(raw json.RawMessage) []store.Image {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var out []store.Image
	var objs []struct {
		Title string `json:"title"`
		Image string `json:"image"`
		URL   string `json:"url"`
	}
	if json.Unmarshal(raw, &objs) == nil {
		for _, o := range objs {
			if u := CleanURL(first(o.Image, o.URL)); u != "" {
				out = append(out, store.Image{Title: strings.TrimSpace(o.Title), URL: u})
			}
		}
		return out
	}
	var urls []string
	if json.Unmarshal(raw, &urls) == nil {
		for _, s := range urls {
			if u := CleanURL(s); u != "" {
				out = append(out, store.Image{URL: u})
			}
		}
	}
	return out
}

// ImportDir imports every *.json / *.jsonl file in dir that changed since it
// was last imported, oldest first, and reports per file.
func ImportDir(ctx context.Context, st *store.Store, dir string, log func(string)) error {
	var files []string
	for _, pat := range []string{"*.json", "*.jsonl"} {
		m, _ := filepath.Glob(filepath.Join(dir, pat))
		files = append(files, m...)
	}
	type fi struct {
		path        string
		size, mtime int64
	}
	var list []fi
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		list = append(list, fi{f, info.Size(), info.ModTime().Unix()})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].mtime < list[j].mtime })
	for _, f := range list {
		if st.ImportedBefore(f.path, f.size, f.mtime) {
			continue
		}
		res, err := ImportFile(ctx, st, f.path)
		if err != nil {
			return err
		}
		if err := st.RecordImport(f.path, f.size, f.mtime, res.Places); err != nil {
			return err
		}
		log(fmt.Sprintf("%s: %d places (%d skipped)", filepath.Base(f.path), res.Places, res.Skipped))
	}
	return nil
}
