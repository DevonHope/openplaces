package web

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"time"

	"openplaces/internal/closures"
	"openplaces/internal/routing"
	"openplaces/internal/store"
	"openplaces/internal/trips"
)

// routerHost is the router's container on the network it shares with this server alone.
const routerHost = "openplaces-routing"

const maxStops = 10

func directionsFromEnv(c *Config) (err error) {
	if c.ClosureFeeds, err = closures.ParseFeeds(os.Getenv("ROAD_CLOSURE_FEEDS")); err != nil {
		return fmt.Errorf("ROAD_CLOSURE_FEEDS: %w", err)
	}
	return trafficFromEnv(c)
}

func (s *Server) directionRoutes(mux *http.ServeMux, prefix string, wrap func(handler) http.Handler, post func(handler) handler) {
	mux.Handle("POST "+prefix+"/directions", wrap(post(s.apiDirections)))
	mux.Handle("GET "+prefix+"/closures", wrap(s.apiClosures))
	mux.Handle("GET "+prefix+"/traffic-colors/{z}/{x}/{y}", wrap(s.apiTrafficTile))
}

// directionConfig tells clients which of these features this server has.
func (s *Server) directionConfig(ctx context.Context, prefix string, out map[string]any) {
	out["directions"], out["closures"], out["trafficColors"] = nil, nil, nil
	if modes := s.modes(ctx); len(modes) > 0 { // clients offer exactly these
		out["directions"] = map[string]any{"modes": modes, "maxStops": maxStops}
	}
	if s.closed.Enabled() {
		out["closures"] = map[string]any{"credits": s.closed.Credits()}
	}
	if s.colours.key.Load() != nil {
		out["trafficColors"] = map[string]any{"tiles": prefix + "/traffic-colors/{z}/{x}/{y}", "tileSize": 512, "minZoom": trafficMinZoom, "maxZoom": trafficMaxZoom,
			"attribution": fmt.Sprintf("Traffic © %d HERE", time.Now().UTC().Year()), "terms": "https://legal.here.com/terms/general-content-supplier-terms-and-notices"}
	}
}

// userLimit spends one request of a user, or answers 429.
func userLimit(w http.ResponseWriter, l *limiter, user string) bool {
	h := fnv.New64a()
	h.Write([]byte(user))
	wait := l.take(int64(h.Sum64()))
	if wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		jsonError(w, http.StatusTooManyRequests, "too many requests")
	}
	return wait == 0
}

type tripIn struct {
	Points []struct {
		Lat, Lon *float64
		PlaceID  int64
	}
	Mode         string
	Avoid        []string
	Hills        string
	Units        string
	Language     string
	Alternatives *int
	transitIn
}

// tripRequest checks what a client asked for and looks up the places in it.
func (s *Server) tripRequest(ctx context.Context, in tripIn) (q routing.Request, bad string, err error) {
	far := routing.Modes[in.Mode].MaxKm
	if in.Mode == "transit" {
		far = trips.MaxKm
	}
	if far == 0 {
		return q, "mode must be car, bike, walk or transit", nil
	}
	q = routing.Request{Mode: in.Mode, Hills: in.Hills, Miles: in.Units == "mi", Alternatives: 2}
	if len(in.Points) < 2 || len(in.Points) > maxStops {
		return q, fmt.Sprintf("points must list 2-%d places", maxStops), nil
	}
	if in.Units != "" && in.Units != "km" && in.Units != "mi" {
		return q, "units must be km or mi", nil
	}
	if in.Hills != "" && in.Hills != "avoid" && in.Hills != "welcome" {
		return q, "hills must be avoid or welcome", nil
	}
	for _, a := range in.Avoid {
		if routing.Avoidable[a] == "" || slices.Contains(q.Avoid, a) {
			return q, "avoid may list tolls, highways and ferries", nil
		}
		q.Avoid = append(q.Avoid, a)
	}
	if in.Alternatives != nil {
		if *in.Alternatives < 0 || *in.Alternatives > 2 {
			return q, "alternatives must be 0-2", nil
		}
		q.Alternatives = *in.Alternatives
	}
	q.Language = routing.Language(in.Language)
	km := 0.0
	for i, p := range in.Points {
		var st routing.Stop
		switch {
		case p.PlaceID > 0 && p.Lat == nil && p.Lon == nil:
			pl, err := s.st.Get(ctx, p.PlaceID)
			if errors.Is(err, store.ErrNotFound) {
				return q, "one of the places doesn't exist (any more)", nil
			}
			if err != nil {
				return q, "", err
			}
			st = routing.Stop{Name: pl.Name}
			if st.Lat, st.Lon, err = s.st.Door(ctx, pl); err != nil {
				return q, "", err
			}
		case p.PlaceID == 0 && p.Lat != nil && p.Lon != nil && math.Abs(*p.Lat) <= 90 && math.Abs(*p.Lon) <= 180:
			st = routing.Stop{Lat: *p.Lat, Lon: *p.Lon}
		default:
			return q, "each point needs either a placeId or a valid lat and lon", nil
		}
		if i > 0 {
			d := crow(q.Stops[i-1], st)
			if d < 0.002 {
				return q, "two stops in a row are the same place", nil
			}
			km += d
		}
		q.Stops = append(q.Stops, st)
	}
	if km > far {
		return q, tooFar(far), nil
	}
	return q, "", nil
}

// crow is the distance in km as the crow flies.
func crow(a, b routing.Stop) float64 {
	const rad = math.Pi / 180
	h := math.Pow(math.Sin((b.Lat-a.Lat)*rad/2), 2) + math.Cos(a.Lat*rad)*math.Cos(b.Lat*rad)*math.Pow(math.Sin((b.Lon-a.Lon)*rad/2), 2)
	return 2 * 6371 * math.Asin(math.Min(1, math.Sqrt(h)))
}

type routeOut struct {
	routing.Route
	// Traffic says what the duration takes into account. "none": roads as they are when empty.
	Traffic string `json:"traffic"`
	// Closures this route was led around, and those it still runs through.
	Avoided []closures.Closure `json:"avoidedClosures"`
	Crossed []closures.Closure `json:"crossedClosures"`
}

func (s *Server) apiDirections(w http.ResponseWriter, r *http.Request, user string) {
	var in tripIn
	if !readJSON(w, r, &in) || !userLimit(w, s.trips, user) {
		return
	}
	q, bad, err := s.tripRequest(r.Context(), in)
	if err != nil {
		serverError(w, err)
		return
	}
	if bad != "" {
		jsonError(w, http.StatusBadRequest, bad)
		return
	}
	if in.Mode == "transit" {
		s.planTransit(w, r, in, q.Stops)
		return
	}
	if !s.router.Available(r.Context()) {
		jsonError(w, http.StatusServiceUnavailable, routing.ErrUnavailable.Error())
		return
	}
	s.closed.Need(r.Context())
	routes, err := s.router.Directions(r.Context(), q)
	var none routing.NoRoute
	switch {
	case r.Context().Err() != nil:
		return
	case errors.As(err, &none):
		jsonError(w, http.StatusUnprocessableEntity, none.Error())
		return
	case err != nil:
		log.Printf("directions: %v", err)
		jsonError(w, http.StatusServiceUnavailable, routing.ErrUnavailable.Error())
		return
	}
	out := make([]routeOut, len(routes))
	for i := range routes {
		out[i] = routeOut{routes[i], "none", []closures.Closure{}, s.closed.On(&routes[i])}
	}
	if q.Mode == "car" && s.closed.Around(&routes[0]) {
		// Closures on the way one would take otherwise, but not on this one, are the reason for it.
		q.PastClosures, q.Alternatives = true, 0
		if usual, err := s.router.Directions(r.Context(), q); err == nil {
			for _, c := range s.closed.On(&usual[0]) {
				if !slices.ContainsFunc(out[0].Crossed, func(x closures.Closure) bool { return x.ID == c.ID }) {
					out[0].Avoided = append(out[0].Avoided, c)
				}
			}
		}
	}
	credits := []string{"© OpenStreetMap contributors"}
	if s.closed.Enabled() {
		credits = append(credits, s.closed.Credits()...)
	}
	writeJSON(w, map[string]any{"mode": q.Mode, "language": q.Language, "points": q.Stops, "routes": out, "credits": credits})
}

func (s *Server) apiClosures(w http.ResponseWriter, r *http.Request, _ string) {
	b, err := parseBBox(r.URL.Query().Get("bbox"))
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, err := intParam(r, "limit", 1000, 1, 2000)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.closed.Enabled() {
		jsonError(w, http.StatusServiceUnavailable, "this server follows no road authority")
		return
	}
	s.closed.Need(r.Context())
	list, truncated, updated := s.closed.InBox([4]float64{b.MinLon, b.MinLat, b.MaxLon, b.MaxLat}, limit)
	out := map[string]any{"closures": list, "truncated": truncated, "credits": s.closed.Credits(), "updatedAt": nil}
	if !updated.IsZero() {
		out["updatedAt"] = updated.UTC().Truncate(time.Second)
	}
	writeJSON(w, out)
}
