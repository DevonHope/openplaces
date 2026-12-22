package web

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"openplaces/internal/bikelanes"
	"openplaces/internal/live"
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

// layerEvents hears news about one layer for the client a page names. Without one the
// channel is nil and never delivers.
func layerEvents[E any](views *live.Views[E], r *http.Request, user string) (<-chan E, func()) {
	c := r.URL.Query().Get("client")
	if !clientID.MatchString(c) {
		return nil, func() {}
	}
	return views.Subscribe(user, c)
}

// view is what a client says it looks at.
type view struct {
	Client    string
	BBox      []float64
	Zoom      float64
	Feeds     []string // transit only
	Estimated bool     // transit only

	box *store.BBox // nil: it stopped looking
}

func readView(w http.ResponseWriter, r *http.Request) (view, bool) {
	var in view
	if !readJSON(w, r, &in) {
		return in, false
	}
	if !clientID.MatchString(in.Client) {
		jsonError(w, http.StatusBadRequest, "client must be 8-64 letters, digits, - or _")
		return in, false
	}
	if in.BBox == nil {
		return in, true
	}
	b, err := boxOf(in.BBox)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return in, false
	}
	if !(in.Zoom >= 0 && in.Zoom <= 24) {
		jsonError(w, http.StatusBadRequest, "zoom must be 0-24")
		return in, false
	}
	in.box = b
	return in, true
}

func (s *Server) apiMobilityView(w http.ResponseWriter, r *http.Request, user string) {
	in, ok := readView(w, r)
	if !ok {
		return
	}
	if in.box == nil {
		s.mob.Views().Drop(user, in.Client)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if in.box.MaxLon-in.box.MinLon > 2 || in.box.MaxLat-in.box.MinLat > 2 {
		jsonError(w, http.StatusBadRequest, "bbox may be at most 2 x 2 degrees; zoom in")
		return
	}
	a, err := s.mob.Watch(r.Context(), user, in.Client, *in.box, in.Zoom)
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
	if id, ok := tileID(w, r, bikelanes.MaxZoom); ok {
		b, err := bikelanes.Tile(r.Context(), s.st, id)
		sendTile(w, r, b, err)
	}
}
