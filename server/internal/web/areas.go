package web

import (
	"errors"
	"log"
	"net/http"

	"openplaces/internal/areas"
)

// apiAreas finds cities, towns and regions by name.
func (s *Server) apiAreas(w http.ResponseWriter, r *http.Request, _ string) {
	if s.areas == nil {
		jsonError(w, http.StatusNotFound, "this server doesn't look up regions by name")
		return
	}
	q := r.URL.Query()
	var near *[2]float64
	if q.Get("lat") != "" || q.Get("lon") != "" {
		b, err := parseBBox(q.Get("lon") + "," + q.Get("lat") + "," + q.Get("lon") + "," + q.Get("lat"))
		if err != nil {
			jsonError(w, http.StatusBadRequest, "lat and lon must be valid coordinates")
			return
		}
		near = &[2]float64{b.MinLat, b.MinLon}
	}
	found, err := s.areas.Find(r.Context(), q.Get("q"), near)
	switch {
	case r.Context().Err() != nil:
	case errors.Is(err, areas.ErrAway):
		log.Printf("areas: %v", err)
		jsonError(w, http.StatusServiceUnavailable, areas.ErrAway.Error())
	case err != nil:
		serverError(w, err)
	default:
		writeJSON(w, map[string]any{"areas": found})
	}
}
