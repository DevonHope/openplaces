package web

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"openplaces/internal/areas"
	"openplaces/internal/store"
)

// The service API (docs/SERVICES.md): what this server knows about the world, for other
// programs on the same machine. It has a port of its own that the sign-in proxy doesn't know,
// so it can't be reached from outside. Read only, and nothing in it is about a person: no
// lists, notes or photos.

//go:embed openapi.json
var openAPI []byte

//go:embed agents.md
var agentGuide string

var plainHost = regexp.MustCompile(`^[A-Za-z0-9.-]{1,100}(:[0-9]{1,5})?$`)

func (s *Server) ServiceHandler() http.Handler {
	mux := http.NewServeMux()
	const v = "/v1"
	known := queryParams()
	get := func(path string, h handler) { mux.Handle("GET "+v+path, s.serviceAuth(only(known[path], h))) }
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET "+v+"/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(openAPI)
	})
	mux.HandleFunc("GET "+v+"/guide", func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if !plainHost.MatchString(host) {
			host = "127.0.0.1:6221"
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		io.WriteString(w, strings.ReplaceAll(agentGuide, "{{BASE}}", "http://"+host+v))
	})
	get("/stats", s.serviceStats)
	get("/places", s.serviceList)
	get("/places/search", s.apiSearch)
	get("/places/{id}", s.apiPlace)
	get("/categories", s.apiCategories)
	get("/areas", s.apiAreas)
	get("/regions", s.serviceRegions)
	get("/geocode", s.apiGeocode)
	get("/reverse", s.apiReverse)
	get("/closures", s.apiClosures)
	get("/transit", func(w http.ResponseWriter, r *http.Request, _ string) { s.apiTransit(w, r, v) })
	get("/transit/stop", s.apiTransitStop)
	get("/transit/search", s.apiTransitSearch)
	get("/transit/route", s.apiTransitRoute)
	get("/transit/trip", s.apiTransitTrip)
	get("/transit/tiles/{z}/{x}/{y}", s.apiTransitTile)
	get("/bike-lanes", func(w http.ResponseWriter, r *http.Request, _ string) { s.apiBikeLanes(w, r, v) })
	get("/bike-lanes/tiles/{z}/{x}/{y}", s.apiBikeLaneTile)
	get("/meshtastic/nodes", s.apiMeshNodes)
	get("/meshtastic/nodes/{id}", s.apiMeshNode)
	get("/sync", s.apiSync)
	mux.Handle("POST "+v+"/directions", s.serviceAuth(s.apiDirections)) // asks a question, changes nothing
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		jsonError(w, http.StatusNotFound, "no such endpoint; read "+v+"/guide")
	})
	return securityHeaders(mux)
}

// queryParams are the query parameters of every path, as openapi.json lists them.
func queryParams() map[string][]string {
	var doc struct {
		Paths map[string]struct {
			Get struct {
				Parameters []struct{ Name, In string }
			}
		}
	}
	if err := json.Unmarshal(openAPI, &doc); err != nil {
		panic(err) // built in, and read by a test
	}
	out := map[string][]string{}
	for path, p := range doc.Paths {
		for _, q := range p.Get.Parameters {
			if q.In == "query" {
				out[path] = append(out[path], q.Name)
			}
		}
	}
	return out
}

// only refuses parameters that h doesn't know: a misspelled filter would otherwise quietly
// return everything.
func only(params []string, h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, user string) {
		for name := range r.URL.Query() {
			if !slices.Contains(params, name) {
				text := "this takes no parameters"
				if len(params) > 0 {
					text = "unknown parameter; this takes " + strings.Join(params, ", ")
				}
				jsonError(w, http.StatusBadRequest, text)
				return
			}
		}
		h(w, r, user)
	}
}

func (s *Server) serviceAuth(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plain, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			plain = r.Header.Get("X-Api-Key")
		}
		k, err := s.st.CheckServiceKey(r.Context(), strings.TrimSpace(plain))
		if errors.Is(err, store.ErrNotFound) {
			jsonError(w, http.StatusUnauthorized, "send a service key as Authorization: Bearer or X-Api-Key; an admin makes them on the Admin page; see /v1/guide")
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		if wait := s.services.take(k.ID); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			jsonError(w, http.StatusTooManyRequests, "too many requests")
			return
		}
		h(w, r, "")
	})
}

func (s *Server) serviceStats(w http.ResponseWriter, r *http.Request, _ string) {
	st, err := s.st.Stats(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"name": "OpenPlaces", "places": st.Places, "attribution": s.cfg.Attribution})
}

func (s *Server) serviceRegions(w http.ResponseWriter, r *http.Request, _ string) {
	rs, err := s.st.AllRegions(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"regions": rs})
}

const maxRadiusKm = 50

// serviceList lists all places that fit, a page at a time, or the nearest to a point.
func (s *Server) serviceList(w http.ResponseWriter, r *http.Request, _ string) {
	q := r.URL.Query()
	bad := func(text string) { jsonError(w, http.StatusBadRequest, text) }
	f := store.Filter{Category: strings.TrimSpace(q.Get("category"))}
	var err error
	if f.Limit, err = intParam(r, "limit", 100, 1, 1000); err != nil {
		bad(err.Error())
		return
	}
	if len(f.Category) > 100 {
		bad("category is too long")
		return
	}
	if v := q.Get("after"); v != "" {
		if f.After, err = strconv.ParseInt(v, 10, 64); err != nil || f.After < 0 {
			bad("after must be what the page before said")
			return
		}
	}
	if v := q.Get("min_rating"); v != "" {
		if f.MinRating, err = strconv.ParseFloat(v, 64); err != nil || !(f.MinRating >= 0 && f.MinRating <= 5) {
			bad("min_rating must be 0-5")
			return
		}
	}
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			bad("since must be a time such as 2026-12-31T00:00:00Z")
			return
		}
		f.Since = t.UTC().Format(time.RFC3339)
	}
	where := 0
	for _, k := range []string{"in", "bbox", "near"} {
		if q.Get(k) != "" {
			where++
		}
	}
	if where > 1 {
		bad("use only one of in, bbox and near")
		return
	}
	out := map[string]any{}
	switch {
	case q.Get("in") != "":
		if s.areas == nil {
			jsonError(w, http.StatusNotFound, "this server doesn't look up areas by name; use bbox")
			return
		}
		found, err := s.areas.Find(r.Context(), q.Get("in"), s.cfg.DefaultCenter)
		if errors.Is(err, areas.ErrAway) {
			jsonError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		if len(found) == 0 {
			jsonError(w, http.StatusNotFound, "no city, town or region with this name")
			return
		}
		b := found[0].BBox
		f.Box, out["area"] = &store.BBox{MinLon: b[0], MinLat: b[1], MaxLon: b[2], MaxLat: b[3]}, found[0]
	case q.Get("bbox") != "":
		if f.Box, err = parseBBox(q.Get("bbox")); err != nil {
			bad(err.Error())
			return
		}
	case q.Get("near") != "":
		lat, lon, ok := parsePair(q.Get("near"))
		if !ok {
			bad("near must be lat,lon")
			return
		}
		km := 1.0
		if v := q.Get("radius_km"); v != "" {
			if km, err = strconv.ParseFloat(v, 64); err != nil || !(km > 0 && km <= maxRadiusKm) {
				bad("radius_km must be up to " + strconv.Itoa(maxRadiusKm))
				return
			}
		}
		if f.After > 0 {
			bad("near has no pages: ask for a smaller radius or a higher limit")
			return
		}
		dLat := km / 111.2
		dLon := dLat / math.Max(0.05, math.Cos(lat*math.Pi/180))
		f.Near, f.Box = &[2]float64{lat, lon}, &store.BBox{MinLon: lon - dLon, MinLat: lat - dLat, MaxLon: lon + dLon, MaxLat: lat + dLat}
		found, err := s.st.List(r.Context(), f)
		if err != nil {
			serverError(w, err)
			return
		}
		type near struct {
			store.Place
			DistanceKm float64 `json:"distanceKm"`
		}
		list := []near{}
		for _, p := range found {
			if d := store.DistanceKm(lat, lon, p.Lat, p.Lon); d <= km {
				list = append(list, near{p, math.Round(d*1000) / 1000})
			}
		}
		writeJSON(w, map[string]any{"places": list})
		return
	}
	found, err := s.st.List(r.Context(), f)
	if err != nil {
		serverError(w, err)
		return
	}
	if len(found) == 0 && f.Category != "" && f.After == 0 {
		if n, err := s.st.OfCategory(r.Context(), f.Category); err == nil && n == 0 {
			jsonError(w, http.StatusNotFound, "no place here is of this kind; /v1/categories lists the common ones")
			return
		}
	}
	out["places"], out["after"] = found, nil
	if found == nil {
		out["places"] = []store.Place{}
	}
	if len(found) == f.Limit {
		out["after"] = found[len(found)-1].ID
	}
	writeJSON(w, out)
}
