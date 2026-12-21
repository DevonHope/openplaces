package mobility

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"log"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"openplaces/internal/fetch"
	"openplaces/internal/store"
)

// The catalogue names a country and a city but no coordinates. GeoNames' list of
// towns (CC BY 4.0) turns those into a first guess, so that only systems near the
// area being viewed are asked where they really operate.
const (
	catalogueURL = "https://raw.githubusercontent.com/MobilityData/gbfs/master/systems.csv"
	townsURL     = "https://download.geonames.org/export/dump/cities1000.zip"
	catalogueAge = 7 * 24 * time.Hour
)

func parseCatalogue(b []byte) ([]store.MobilitySystem, error) {
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(b, []byte("\ufeff"))))
	r.FieldsPerRecord = -1
	head, err := r.Read()
	if err != nil {
		return nil, err
	}
	col := map[string]int{}
	for i, h := range head {
		col[strings.TrimSpace(h)] = i
	}
	for _, need := range []string{"Country Code", "Name", "Location", "System ID", "URL", "Auto-Discovery URL"} {
		if _, ok := col[need]; !ok {
			return nil, errors.New("the catalogue has no column " + need)
		}
	}
	var out []store.MobilitySystem
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		get := func(name string) string {
			if i, ok := col[name]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		if a := get("Authentication Type"); a != "" && a != "0" {
			continue // needs a key
		}
		feed, ok := fetch.URL(get("Auto-Discovery URL"))
		if !ok || get("System ID") == "" {
			continue
		}
		out = append(out, store.MobilitySystem{SystemID: get("System ID"), Country: get("Country Code"), Location: get("Location"),
			Name: get("Name"), URL: get("URL"), Feed: feed})
	}
	if len(out) == 0 {
		return nil, errors.New("the catalogue is empty")
	}
	return out, nil
}

// plain makes names comparable: lower case, words separated by single spaces.
func plain(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

// townNames lists what in a location could be a town: "Portland, OR", "Paris (West)", "Aa & Bb".
func townNames(loc string) []string {
	before, _, _ := strings.Cut(loc, "(")
	out := []string{plain(loc), plain(before)}
	for _, p := range strings.FieldsFunc(strings.NewReplacer(" - ", ",", " and ", ",").Replace(loc), func(r rune) bool { return strings.ContainsRune(",/&;()", r) }) {
		if p = plain(p); len([]rune(p)) > 2 { // two letters are a state or country code
			out = append(out, p)
		}
	}
	return out
}

type townKey struct{ country, name string }

// place guesses the tiles of systems from the GeoNames list. Every town of that name in the
// country counts, except where the location also names the state ("Portland, OR").
func place(towns io.Reader, systems []store.MobilitySystem) (map[int64][]store.XY, map[string]map[store.XY]bool, error) {
	wanted := map[townKey][]store.MobilitySystem{}
	states := map[int64]string{}
	guesses := map[int64][]store.XY{}
	for _, s := range systems {
		guesses[s.ID] = nil
		if _, st, ok := strings.Cut(s.Location, ","); ok {
			if st = strings.TrimSpace(st); len(st) == 2 {
				states[s.ID] = strings.ToUpper(st)
			}
		}
		seen := map[string]bool{}
		for _, n := range townNames(s.Location) {
			if n != "" && !seen[n] {
				seen[n] = true
				wanted[townKey{s.Country, n}] = append(wanted[townKey{s.Country, n}], s)
			}
		}
	}
	type hit struct {
		tile    store.XY
		inState bool
	}
	hits := map[int64][]hit{}
	countries := map[string]map[store.XY]bool{}
	sc := bufio.NewScanner(towns)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 11 {
			continue
		}
		lat, err1 := strconv.ParseFloat(f[4], 64)
		lon, err2 := strconv.ParseFloat(f[5], 64)
		if err1 != nil || err2 != nil || !validPoint(lat, lon) {
			continue
		}
		country := f[8]
		if countries[country] == nil {
			countries[country] = map[store.XY]bool{}
		}
		countries[country][tileOf(lat, lon, store.MobilityCountryZoom)] = true
		found := map[int64]bool{}
		for _, n := range append([]string{f[1], f[2]}, strings.Split(f[3], ",")...) {
			for _, s := range wanted[townKey{country, plain(n)}] {
				if !found[s.ID] {
					found[s.ID] = true
					hits[s.ID] = append(hits[s.ID], hit{tileOf(lat, lon, store.MobilityZoom), states[s.ID] != "" && states[s.ID] == f[10]})
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	for id, hs := range hits {
		exact := false
		for _, h := range hs {
			exact = exact || h.inState
		}
		for _, h := range hs {
			if exact && !h.inState {
				continue
			}
			for dx := -1; dx <= 1; dx++ { // the town and what surrounds it, 20 to 40 km each way
				for dy := -1; dy <= 1; dy++ {
					guesses[id] = append(guesses[id], store.XY{X: h.tile.X + dx, Y: h.tile.Y + dy})
				}
			}
		}
	}
	return guesses, countries, nil
}

// updateCatalogue refreshes the list of systems when it is a week old. It runs only
// when somebody looks at the layer.
func (s *Service) updateCatalogue(ctx context.Context) error {
	age, err := s.st.MobilityCatalogueAge(ctx)
	if err != nil {
		return err
	}
	if age > catalogueAge {
		b, err := s.fetch.Get(ctx, s.catalogueURL, 8<<20)
		if err != nil {
			return err
		}
		all, err := parseCatalogue(b)
		if err != nil {
			return err
		}
		if err := s.st.SetMobilityCatalogue(ctx, all); err != nil {
			return err
		}
		log.Printf("shared mobility: the catalogue lists %d open systems", len(all))
	}
	todo, err := s.st.UnplacedMobility(ctx)
	if err != nil || len(todo) == 0 {
		return err
	}
	b, err := s.fetch.Get(ctx, s.townsURL, 64<<20)
	if err != nil {
		return err
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return err
	}
	if len(z.File) != 1 {
		return errors.New("unexpected contents in the list of towns")
	}
	f, err := z.File[0].Open()
	if err != nil {
		return err
	}
	defer f.Close()
	guesses, countries, err := place(io.LimitReader(f, 256<<20), todo)
	if err != nil {
		return err
	}
	return s.st.PlaceMobility(ctx, guesses, countries)
}

func validPoint(lat, lon float64) bool {
	return lat >= -85 && lat <= 85 && lon >= -180 && lon <= 180 && (math.Abs(lat) > 0.01 || math.Abs(lon) > 0.01)
}

// project gives a point's position in the world map, 0 to 1 each way.
func project(lat, lon float64) (x, y float64) {
	s := math.Sin(lat * math.Pi / 180)
	return (lon + 180) / 360, 0.5 - math.Log((1+s)/(1-s))/(4*math.Pi)
}

func unproject(x, y float64) (lat, lon float64) {
	return math.Atan(math.Sinh(math.Pi*(1-2*y))) * 180 / math.Pi, x*360 - 180
}

func tileOf(lat, lon float64, z int) store.XY {
	x, y := project(min(max(lat, -85), 85), lon)
	n := 1 << z
	return store.XY{X: min(max(int(x*float64(n)), 0), n-1), Y: min(max(int(y*float64(n)), 0), n-1)}
}
