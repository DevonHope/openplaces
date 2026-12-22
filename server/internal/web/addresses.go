package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"openplaces/internal/address"
)

func (s *Server) addressRoutes(mux *http.ServeMux, prefix string, wrap func(handler) http.Handler) {
	mux.Handle("GET "+prefix+"/geocode", wrap(s.apiGeocode))
	mux.Handle("GET "+prefix+"/reverse", wrap(s.apiReverse))
}

// addressConfig tells clients whether this server knows addresses, and whom to credit.
func (s *Server) addressConfig(ctx context.Context, out map[string]any) {
	out["addresses"] = nil
	if credits, n := s.addrs.Credits(ctx); n > 0 {
		out["addresses"] = map[string]any{"count": n, "credits": credits}
	}
}

func addressError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case r.Context().Err() != nil: // typed on; nobody waits for this answer
	case errors.Is(err, address.ErrNone):
		jsonError(w, http.StatusServiceUnavailable, err.Error())
	default:
		serverError(w, err) // names the trouble, not the text looked for
	}
}

func (s *Server) apiGeocode(w http.ResponseWriter, r *http.Request, _ string) {
	q := r.URL.Query()
	text := strings.TrimLeft(q.Get("q"), " ") // a space at the end says that the last word is complete
	if strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > 200 || !utf8.ValidString(text) {
		jsonError(w, http.StatusBadRequest, "q must be 1-200 characters")
		return
	}
	limit, err := intParam(r, "limit", 5, 1, 20)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	ask := address.Query{Text: text, Limit: limit}
	if q.Get("lat") != "" || q.Get("lon") != "" {
		lat, lon, ok := parsePair(q.Get("lat") + "," + q.Get("lon"))
		if !ok {
			jsonError(w, http.StatusBadRequest, "lat and lon must be valid coordinates")
			return
		}
		ask.Near = &[2]float64{lat, lon}
	}
	a, err := s.addrs.Search(r.Context(), ask)
	if err != nil {
		addressError(w, r, err)
		return
	}
	writeJSON(w, a)
}

func (s *Server) apiReverse(w http.ResponseWriter, r *http.Request, _ string) {
	lat, lon, ok := parsePair(r.URL.Query().Get("lat") + "," + r.URL.Query().Get("lon"))
	if !ok {
		jsonError(w, http.StatusBadRequest, "lat and lon must be valid coordinates")
		return
	}
	a, err := s.addrs.Reverse(r.Context(), lat, lon)
	if err != nil {
		addressError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"result": a})
}
