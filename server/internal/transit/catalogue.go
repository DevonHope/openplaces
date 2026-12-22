// Package transit keeps the timetables the server's owner chose, and follows their live data
// while somebody looks.
package transit

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"openplaces/internal/fetch"
	"openplaces/internal/store"
)

// The Mobility Database lists the world's public transit feeds (its catalogue is CC0).
const catalogueURL = "https://files.mobilitydatabase.org/feeds_v2.csv"

// Listed is a timetable in the catalogue.
type Listed struct {
	ID, Name, Country, URL, Mirror, Licence, Status string
	Key                                             bool // needs one
	Box                                             store.BBox
	HasBox                                          bool
	Realtime                                        []string
	RealtimeKeys                                    bool // has live data, but only with a key
}

// Catalogue downloads the list.
func Catalogue(ctx context.Context, f *fetch.Fetcher) ([]Listed, error) {
	b, err := f.Get(ctx, catalogueURL, 32<<20)
	if err != nil {
		return nil, err
	}
	return parseCatalogue(b)
}

func parseCatalogue(b []byte) ([]Listed, error) {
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
	for _, need := range []string{"id", "data_type", "static_reference", "urls.direct_download", "status"} {
		if _, ok := col[need]; !ok {
			return nil, errors.New("the catalogue has no column " + need)
		}
	}
	at := map[string]int{}
	var out []Listed
	type live struct {
		of, url string
		key     bool
	}
	var lives []live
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
		key := get("urls.authentication_type")
		needsKey := key != "" && key != "0"
		status := get("status")
		switch get("data_type") {
		case "gtfs":
			if status == "deprecated" || get("redirect.id") != "" {
				continue
			}
			l := Listed{ID: get("id"), Name: get("provider"), Country: get("location.country_code"), URL: get("urls.direct_download"), Mirror: get("urls.latest"),
				Licence: get("urls.license"), Status: status, Key: needsKey, HasBox: true}
			if n := get("name"); n != "" {
				l.Name += " (" + n + ")"
			}
			num := func(k string) float64 {
				v, err := strconv.ParseFloat(get("location.bounding_box."+k), 64)
				l.HasBox = l.HasBox && err == nil
				return v
			}
			l.Box = store.BBox{MinLon: num("minimum_longitude"), MinLat: num("minimum_latitude"), MaxLon: num("maximum_longitude"), MaxLat: num("maximum_latitude")}
			at[l.ID] = len(out)
			out = append(out, l)
		case "gtfs_rt":
			if status == "deprecated" || status == "inactive" {
				continue
			}
			for _, of := range strings.Split(get("static_reference"), "|") {
				lives = append(lives, live{of, get("urls.direct_download"), needsKey})
			}
		}
	}
	for _, l := range lives {
		i, ok := at[l.of]
		if !ok {
			continue
		}
		if l.key {
			out[i].RealtimeKeys = true
		} else if u, ok := fetch.URL(l.url); ok && !strings.ContainsAny(u, "{#") && !slices.Contains(out[i].Realtime, u) {
			out[i].Realtime = append(out[i].Realtime, u)
		}
	}
	return out, nil
}

// Suggestion is a feed that serves an area.
type Suggestion struct {
	Listed
	Share float64 // of the feed's own area that lies in the server's
}

// Suggest picks the feeds that overlap an area, the most local first. Only their outer
// bounds are known, so one that merely passes by can be among them.
func Suggest(all []Listed, area store.BBox) []Suggestion {
	var out []Suggestion
	for _, l := range all {
		b := l.Box
		// Bounds that include 0,0 or leave the globe come from a mistake in the feed.
		if !l.HasBox || l.Status == "inactive" || b.MinLat < -90 || b.MaxLat > 90 || b.MinLon < -180 || b.MaxLon > 180 || (b.MinLat == 0 || b.MaxLat == 0) && (b.MinLon == 0 || b.MaxLon == 0) {
			continue
		}
		w, h := min(b.MaxLon, area.MaxLon)-max(b.MinLon, area.MinLon), min(b.MaxLat, area.MaxLat)-max(b.MinLat, area.MinLat)
		if w <= 0 || h <= 0 {
			continue
		}
		out = append(out, Suggestion{l, w * h / max((b.MaxLon-b.MinLon)*(b.MaxLat-b.MinLat), 1e-9)})
	}
	slices.SortStableFunc(out, func(a, b Suggestion) int { return cmp.Compare(b.Share, a.Share) })
	return out
}
