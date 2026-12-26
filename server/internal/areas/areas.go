// Package areas finds cities, towns and regions by name, to add one as a region. It asks a
// Photon server, which searches OpenStreetMap and is made for asking while somebody types.
package areas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"openplaces/internal/fetch"
	"openplaces/internal/store"
)

const (
	DefaultURL = "https://photon.komoot.io/api/"
	Credit     = "© OpenStreetMap contributors"

	most   = 8
	keep   = 24 * time.Hour
	keepN  = 5000
	ourTry = 8 * time.Second
	gap    = 250 * time.Millisecond // between two questions to the service, for everybody together
)

var ErrAway = errors.New("place names can't be looked up right now")

type Area struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Kind     string     `json:"kind"`
	In       string     `json:"in"`
	Lat      float64    `json:"lat"`
	Lon      float64    `json:"lon"`
	BBox     [4]float64 `json:"bbox"`
	Km       [2]float64 `json:"km"`
	TooLarge bool       `json:"tooLarge"`
}

type answer struct {
	areas []Area
	at    time.Time
}

type Service struct {
	get func(ctx context.Context, address string) ([]byte, error)
	url string
	max float64 // km a region may be wide

	turn chan struct{} // held for gap by who asks
	mu   sync.Mutex
	old  map[string]answer
}

// New asks the Photon server at address; regions may be up to maxKm wide.
func New(address string, maxKm float64) (*Service, error) {
	u, ok := fetch.URL(address)
	if !ok {
		return nil, fmt.Errorf("%q is not an https address", address)
	}
	f := fetch.New()
	return newWith(u, maxKm, func(ctx context.Context, address string) ([]byte, error) {
		res, err := f.Request(ctx, address, nil)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("answered %d", res.StatusCode)
		}
		return fetch.ReadAll(res.Body, 2<<20)
	}), nil
}

func newWith(address string, maxKm float64, get func(context.Context, string) ([]byte, error)) *Service {
	return &Service{get: get, url: address, max: maxKm, turn: make(chan struct{}, 1), old: map[string]answer{}}
}

// Find returns areas whose name begins like text, best first; near ([lat, lon]) prefers what is close.
func (s *Service) Find(ctx context.Context, text string, near *[2]float64) ([]Area, error) {
	text = strings.Join(strings.Fields(text), " ")
	if n := utf8.RuneCountInString(text); n < 2 || n > 100 {
		return []Area{}, nil
	}
	q := url.Values{"q": {text}, "limit": {"20"}, "lang": {"en"}, "layer": {"city", "county", "state", "district"}}
	if near != nil {
		// Roughly is enough, and says less about where somebody is looking.
		q.Set("lat", strconv.FormatFloat(math.Round(near[0]), 'f', 0, 64))
		q.Set("lon", strconv.FormatFloat(math.Round(near[1]), 'f', 0, 64))
		q.Set("zoom", "8")
	}
	address := s.url + "?" + q.Encode()
	key := strings.ToLower(address)
	s.mu.Lock()
	a, ok := s.old[key]
	s.mu.Unlock()
	if ok && time.Since(a.at) < keep {
		return a.areas, nil
	}
	select {
	case s.turn <- struct{}{}:
		time.AfterFunc(gap, func() { <-s.turn })
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ask, cancel := context.WithTimeout(ctx, ourTry)
	defer cancel()
	b, err := s.get(ask, address)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %v", ErrAway, err)
	}
	found, err := s.read(b)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAway, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.old) >= keepN {
		clear(s.old)
	}
	s.old[key] = answer{found, time.Now()}
	return found, nil
}

// kinds of OpenStreetMap places, and how many km across one is taken to be when its outline isn't known.
var kinds = map[string]struct {
	kind string
	km   float64
}{
	"city": {"city", 12}, "town": {"town", 6}, "village": {"village", 3}, "hamlet": {"village", 2},
	"borough": {"suburb", 6}, "suburb": {"suburb", 3}, "quarter": {"suburb", 2}, "neighbourhood": {"suburb", 2},
	"municipality": {"region", 0}, "county": {"region", 0}, "district": {"region", 0}, "region": {"region", 0},
	"administrative": {"region", 0}, "island": {"region", 0},
	"state": {"province", 0}, "province": {"province", 0},
}

func (s *Service) read(b []byte) ([]Area, error) {
	var in struct {
		Features []struct {
			Geometry   struct{ Coordinates [2]float64 }
			Properties struct {
				OSMType                      string `json:"osm_type"`
				OSMID                        int64  `json:"osm_id"`
				Value                        string `json:"osm_value"`
				Name, County, State, Country string
				Extent                       []float64 // west, north, east, south
			}
		}
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, err
	}
	out := []Area{}
	seen, outlined := map[string]int{}, map[string]bool{}
	for _, f := range in.Features {
		p := f.Properties
		k, ok := kinds[p.Value]
		lon, lat := f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]
		if !ok || p.Name == "" || math.Abs(lat) > 85 || math.Abs(lon) > 180 {
			continue
		}
		name := plain(p.Name)
		a := Area{ID: p.OSMType + strconv.FormatInt(p.OSMID, 10), Name: name, Kind: k.kind, Lat: lat, Lon: lon}
		var in []string
		for _, v := range []string{p.County, p.State, p.Country} {
			if v != "" && plain(v) != name && (len(in) == 0 || in[len(in)-1] != v) {
				in = append(in, v)
			}
		}
		a.In = strings.Join(in, ", ")
		drawn := false // its outline is known
		switch e := p.Extent; {
		case len(e) == 4 && e[0] < e[2] && e[3] < e[1]:
			a.BBox, drawn = [4]float64{e[0], e[3], e[2], e[1]}, true
		case k.km > 0:
			dLat := k.km / 2 / 111.2
			dLon := dLat / math.Cos(lat*math.Pi/180)
			a.BBox = [4]float64{lon - dLon, lat - dLat, lon + dLon, lat + dLat}
		default:
			continue // a region is nothing without its outline
		}
		// A town and the municipality around it often share a name, and may be there as a point and
		// as an area: once is enough, with the town's kind and the best outline there is.
		same := strings.ToLower(name) + "|" + p.State + "|" + p.Country
		if i, ok := seen[same]; ok && store.DistanceKm(out[i].Lat, out[i].Lon, lat, lon) < 60 {
			o := &out[i]
			if w, _ := size(a.BBox); drawn && !outlined[same] && w <= s.max {
				o.BBox, outlined[same] = a.BBox, true
			}
			if o.Kind == "region" && a.Kind != "region" {
				o.Kind, o.In = a.Kind, a.In
				if drawn {
					o.BBox = a.BBox
				}
			}
			continue
		}
		seen[same], outlined[same] = len(out), drawn
		out = append(out, a)
	}
	for i := range out {
		a := &out[i]
		w, h := size(a.BBox)
		a.Km, a.TooLarge = [2]float64{math.Round(w*10) / 10, math.Round(h*10) / 10}, max(w, h) > s.max
		for k, v := range a.BBox {
			a.BBox[k] = math.Round(v*1e5) / 1e5
		}
	}
	return out[:min(len(out), most)], nil
}

// plain is a name without what is only there to tell two areas apart: "Springfield (city)".
func plain(name string) string {
	if i := strings.Index(name, " ("); i > 0 && strings.HasSuffix(name, ")") {
		return name[:i]
	}
	return name
}

func size(b [4]float64) (w, h float64) {
	return (b[2] - b[0]) * 111.2 * math.Cos((b[1]+b[3])/2*math.Pi/180), (b[3] - b[1]) * 111.2
}
