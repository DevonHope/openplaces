package web

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"openplaces/internal/gtfs"
	"openplaces/internal/live"
	"openplaces/internal/mvt"
	"openplaces/internal/store"
	"openplaces/internal/transit"
)

func (s *Server) transitRoutes(mux *http.ServeMux, prefix string, wrap func(handler) http.Handler, post func(handler) handler) {
	mux.Handle("GET "+prefix+"/transit", wrap(func(w http.ResponseWriter, r *http.Request, _ string) { s.apiTransit(w, r, prefix) }))
	mux.Handle("GET "+prefix+"/transit/tiles/{z}/{x}/{y}", wrap(s.apiTransitTile))
	mux.Handle("POST "+prefix+"/transit/view", wrap(post(s.apiTransitView)))
	mux.Handle("GET "+prefix+"/transit/stop", wrap(s.apiTransitStop))
	mux.Handle("GET "+prefix+"/transit/search", wrap(s.apiTransitSearch))
	mux.Handle("GET "+prefix+"/transit/route", wrap(s.apiTransitRoute))
	mux.Handle("GET "+prefix+"/transit/trip", wrap(s.apiTransitTrip))
}

func (s *Server) apiTransit(w http.ResponseWriter, r *http.Request, prefix string) {
	feeds, version, err := s.transit.Sources(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	// The version makes a new map a new address, so tiles can be cached for long.
	writeJSON(w, map[string]any{"feeds": feeds, "tiles": fmt.Sprintf("%s/transit/tiles/{z}/{x}/{y}?v=%d", prefix, version), "minZoom": gtfs.MapMinZoom, "maxZoom": gtfs.MapMaxZoom})
}

// tileID reads a tile's place from the path, or answers with an error.
func tileID(w http.ResponseWriter, r *http.Request, maxZoom int) (mvt.ID, bool) {
	z, err1 := strconv.Atoi(r.PathValue("z"))
	x, err2 := strconv.Atoi(r.PathValue("x"))
	y, err3 := strconv.Atoi(r.PathValue("y"))
	if err1 != nil || err2 != nil || err3 != nil || z < 0 || z > maxZoom || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		jsonError(w, http.StatusBadRequest, "no such tile")
		return mvt.ID{}, false
	}
	return mvt.ID{Z: z, X: x, Y: y}, true
}

func sendTile(w http.ResponseWriter, r *http.Request, b []byte, err error) {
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
	out, done := compressed(w, r)
	defer done()
	out.Write(b)
}

// compressed writes with gzip when the client can read it. done ends it.
func compressed(w http.ResponseWriter, r *http.Request) (out io.Writer, done func()) {
	w.Header().Set("Vary", "Accept-Encoding")
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		return w, func() {}
	}
	w.Header().Set("Content-Encoding", "gzip")
	gz := gzip.NewWriter(w)
	return gz, func() { gz.Close() }
}

func sendLarge(w http.ResponseWriter, r *http.Request, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	out, done := compressed(w, r)
	defer done()
	json.NewEncoder(out).Encode(v)
}

func (s *Server) apiTransitTile(w http.ResponseWriter, r *http.Request, _ string) {
	if id, ok := tileID(w, r, gtfs.MapMaxZoom); ok {
		b, err := s.transit.Tile(r.Context(), id)
		sendTile(w, r, b, err)
	}
}

func (s *Server) apiTransitView(w http.ResponseWriter, r *http.Request, user string) {
	in, ok := readView(w, r)
	if !ok {
		return
	}
	if in.box == nil {
		s.transit.Views().Drop(user, in.Client)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	for _, id := range in.Feeds {
		if !transit.ValidID.MatchString(id) || len(in.Feeds) > 10 {
			jsonError(w, http.StatusBadRequest, "feeds must be at most 10 feed ids")
			return
		}
	}
	a, err := s.transit.Watch(r.Context(), user, in.Client, *in.box, in.Zoom, in.Feeds, in.Estimated)
	if errors.Is(err, live.ErrBusy) {
		jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	sendLarge(w, r, a)
}

// transitID reads a feed and one more id from the query, or answers with an error.
func transitID(w http.ResponseWriter, r *http.Request, name string) (feed, id string, ok bool) {
	q := r.URL.Query()
	feed, id = q.Get("feed"), q.Get(name)
	if !transit.ValidID.MatchString(feed) || id == "" || len(id) > 300 {
		jsonError(w, http.StatusBadRequest, "feed and "+name+" are required")
		return "", "", false
	}
	return feed, id, true
}

func sendTransit(w http.ResponseWriter, r *http.Request, v any, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		jsonError(w, http.StatusNotFound, "the timetable doesn't have it any more")
	case err != nil:
		if r.Context().Err() == nil {
			serverError(w, err)
		}
	default:
		sendLarge(w, r, v)
	}
}

func (s *Server) apiTransitStop(w http.ResponseWriter, r *http.Request, _ string) {
	feed, id, ok := transitID(w, r, "stop")
	if !ok {
		return
	}
	limit, err := intParam(r, "limit", 20, 1, 100)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	v, err := s.transit.Stop(r.Context(), feed, id, limit, time.Now())
	sendTransit(w, r, v, err)
}

func (s *Server) apiTransitSearch(w http.ResponseWriter, r *http.Request, _ string) {
	q := r.URL.Query()
	text := strings.TrimSpace(q.Get("q"))
	if text == "" || utf8.RuneCountInString(text) > 200 {
		jsonError(w, http.StatusBadRequest, "q must be 1-200 characters")
		return
	}
	limit, err := intParam(r, "limit", 8, 1, 50)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	var near *[2]float64
	if q.Get("lat") != "" || q.Get("lon") != "" {
		lat, lon, ok := parsePair(q.Get("lat") + "," + q.Get("lon"))
		if !ok {
			jsonError(w, http.StatusBadRequest, "lat and lon must be valid coordinates")
			return
		}
		near = &[2]float64{lat, lon}
	}
	found, err := s.transit.SearchRoutes(r.Context(), text, near, limit)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, found)
}

func (s *Server) apiTransitRoute(w http.ResponseWriter, r *http.Request, _ string) {
	if feed, id, ok := transitID(w, r, "route"); ok {
		v, err := s.transit.Route(r.Context(), feed, id, time.Now())
		sendTransit(w, r, v, err)
	}
}

func (s *Server) apiTransitTrip(w http.ResponseWriter, r *http.Request, _ string) {
	if feed, id, ok := transitID(w, r, "trip"); ok {
		q := r.URL.Query()
		v, err := s.transit.Trip(r.Context(), feed, id, q.Get("date"), q.Get("start"), time.Now())
		sendTransit(w, r, v, err)
	}
}
