package web

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"openplaces/internal/bikelanes"
	"openplaces/internal/mobility"
	"openplaces/internal/store"
)

// clientID names one open page or app, so that news about its view goes to it alone.
var clientID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// cyclingRoutes registers the shared mobility and bike lane endpoints of one mount.
func (s *Server) cyclingRoutes(mux *http.ServeMux, prefix string, wrap func(handler) http.Handler, post func(handler) handler) {
	mux.Handle("POST "+prefix+"/shared-mobility/view", wrap(post(s.apiMobilityView)))
	mux.Handle("GET "+prefix+"/shared-mobility/details", wrap(s.apiMobilityDetails))
	mux.Handle("GET "+prefix+"/bike-lanes", wrap(func(w http.ResponseWriter, r *http.Request, _ string) { s.apiBikeLanes(w, r, prefix) }))
	mux.Handle("GET "+prefix+"/bike-lanes/tiles/{z}/{x}/{y}", wrap(s.apiBikeLaneTile))
}

// mobilityEvents is nil, and so never delivers, for a page that names no client.
func (s *Server) mobilityEvents(r *http.Request, user string) (<-chan mobility.Event, func()) {
	c := r.URL.Query().Get("client")
	if !clientID.MatchString(c) {
		return nil, func() {}
	}
	return s.mob.Subscribe(user, c)
}

func (s *Server) apiMobilityView(w http.ResponseWriter, r *http.Request, user string) {
	var in struct {
		Client string
		BBox   []float64
		Zoom   float64
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !clientID.MatchString(in.Client) {
		jsonError(w, http.StatusBadRequest, "client must be 8-64 letters, digits, - or _")
		return
	}
	if in.BBox == nil {
		s.mob.Unwatch(user, in.Client)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	b, err := boxOf(in.BBox)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if b.MaxLon-b.MinLon > 2 || b.MaxLat-b.MinLat > 2 {
		jsonError(w, http.StatusBadRequest, "bbox may be at most 2 x 2 degrees; zoom in")
		return
	}
	if !(in.Zoom >= 0 && in.Zoom <= 24) {
		jsonError(w, http.StatusBadRequest, "zoom must be 0-24")
		return
	}
	a, err := s.mob.Watch(r.Context(), user, in.Client, *b, in.Zoom)
	if errors.Is(err, mobility.ErrBusy) {
		jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	var out io.Writer = w
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		out = gz
	}
	json.NewEncoder(out).Encode(a)
}

func (s *Server) apiMobilityDetails(w http.ResponseWriter, r *http.Request, _ string) {
	q := r.URL.Query()
	if q.Get("system") == "" || (q.Get("station") == "") == (q.Get("vehicle") == "") {
		jsonError(w, http.StatusBadRequest, "system and either station or vehicle are required")
		return
	}
	d, err := s.mob.Details(q.Get("system"), q.Get("station"), q.Get("vehicle"))
	if errors.Is(err, store.ErrNotFound) {
		jsonError(w, http.StatusNotFound, "it is not there any more")
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, d)
}

func (s *Server) apiBikeLanes(w http.ResponseWriter, r *http.Request, prefix string) {
	areas, err := s.st.OSMAreas(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	type area struct {
		BBox       [4]float64 `json:"bbox"`
		ImportedAt time.Time  `json:"importedAt"`
	}
	out := struct {
		Areas       []area `json:"areas"`
		Tiles       string `json:"tiles"`
		MinZoom     int    `json:"minZoom"`
		MaxZoom     int    `json:"maxZoom"`
		Attribution string `json:"attribution"`
	}{[]area{}, "", bikelanes.MinZoom, bikelanes.MaxZoom, "© OpenStreetMap contributors"}
	var version int64
	for _, a := range areas {
		if a.LanesAt.IsZero() {
			continue
		}
		b := a.Area.Box
		out.Areas = append(out.Areas, area{[4]float64{b.MinLon, b.MinLat, b.MaxLon, b.MaxLat}, a.LanesAt.Truncate(time.Second)})
		version = max(version, a.LanesAt.UnixNano())
	}
	// The version makes a new import a new address, so tiles can be cached for long.
	out.Tiles = fmt.Sprintf("%s/bike-lanes/tiles/{z}/{x}/{y}?v=%d", prefix, version)
	writeJSON(w, out)
}

func (s *Server) apiBikeLaneTile(w http.ResponseWriter, r *http.Request, _ string) {
	z, err1 := strconv.Atoi(r.PathValue("z"))
	x, err2 := strconv.Atoi(r.PathValue("x"))
	y, err3 := strconv.Atoi(r.PathValue("y"))
	if err1 != nil || err2 != nil || err3 != nil || z < 0 || z > bikelanes.MaxZoom || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		jsonError(w, http.StatusBadRequest, "no such tile")
		return
	}
	b, err := bikelanes.Tile(r.Context(), s.st, z, x, y)
	if err != nil {
		if r.Context().Err() == nil {
			serverError(w, err)
		}
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=604800")
	if len(b) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
	w.Write(b)
}
