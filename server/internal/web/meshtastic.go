package web

import (
	"errors"
	"net/http"
	"regexp"

	"openplaces/internal/meshtastic"
)

func meshError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, meshtastic.ErrUnavailable) {
		jsonError(w, http.StatusServiceUnavailable, err.Error())
	} else if r.Context().Err() == nil {
		serverError(w, err)
	}
}

func (s *Server) apiMeshNodes(w http.ResponseWriter, r *http.Request, _ string) {
	b, err := parseBBox(r.URL.Query().Get("bbox"))
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, err := intParam(r, "limit", 500, 1, 1000)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	nodes, truncated, err := s.mesh.InBox(r.Context(), b.MinLon, b.MinLat, b.MaxLon, b.MaxLat, limit)
	if err != nil {
		meshError(w, r, err)
		return
	}
	writeJSON(w, map[string]any{"nodes": nodes, "truncated": truncated})
}

var meshID = regexp.MustCompile(`^[0-9a-f]{8}$`)

func (s *Server) apiMeshNode(w http.ResponseWriter, r *http.Request, _ string) {
	id := r.PathValue("id")
	if !meshID.MatchString(id) {
		jsonError(w, http.StatusBadRequest, "id must be 8 hex digits")
		return
	}
	n, ok, err := s.mesh.Get(r.Context(), id)
	if err != nil {
		meshError(w, r, err)
		return
	}
	if !ok {
		jsonError(w, http.StatusNotFound, "no such node, or not heard lately")
		return
	}
	writeJSON(w, n)
}
