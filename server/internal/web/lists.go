package web

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"openplaces/internal/collect"
	"openplaces/internal/store"
)

// Personal lists of places (docs/API.md, "Lists"). Nobody but their owner gets to see them,
// admins included, and nothing about them is logged.

func (s *Server) listRoutes(mux *http.ServeMux, prefix string, wrap func(handler) http.Handler, change func(handler) handler) {
	for route, h := range map[string]handler{
		"GET /lists":              s.apiLists,
		"POST /lists":             change(s.apiAddList),
		"PATCH /lists/{id}":       change(s.apiEditList),
		"DELETE /lists/{id}":      change(s.apiDeleteList),
		"POST /lists/{id}/items":  change(s.apiAddItem),
		"PATCH /list-items/{id}":  change(s.apiEditItem),
		"DELETE /list-items/{id}": change(s.apiDeleteItem),
	} {
		method, path, _ := strings.Cut(route, " ")
		mux.Handle(method+" "+prefix+path, wrap(h))
	}
}

// listsDone tells the owner's other pages and phones, or answers with the error.
func (s *Server) listsDone(w http.ResponseWriter, user string, err error) bool {
	switch {
	case err == nil:
		s.col.Publish(collect.Event{Name: "lists", Data: struct{}{}}, user)
	case errors.Is(err, store.ErrNotFound):
		jsonError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrListName), errors.Is(err, store.ErrTooManyLists), errors.Is(err, store.ErrListsFull),
		errors.Is(err, store.ErrListed), errors.Is(err, store.ErrFixedList):
		jsonError(w, http.StatusConflict, err.Error())
	default:
		serverError(w, err)
	}
	return err == nil
}

// tidy trims text in place and says whether it is short enough and has no control characters.
func tidy(text *string, least, most int) bool {
	if text == nil {
		return true
	}
	*text = strings.TrimSpace(*text)
	n := utf8.RuneCountInString(*text)
	return n >= least && n <= most && utf8.ValidString(*text) &&
		!strings.ContainsFunc(*text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
}

// isIcon accepts one emoji, which can be made of several characters.
func isIcon(s *string) bool {
	return tidy(s, 1, 10) && (s == nil || !strings.ContainsFunc(*s, func(r rune) bool { return r < 0x80 || unicode.IsLetter(r) || unicode.IsSpace(r) }))
}

func isDate(s *string) bool {
	if s == nil || *s == "" {
		return true
	}
	_, err := time.Parse(time.DateOnly, *s)
	return err == nil
}

func (s *Server) apiLists(w http.ResponseWriter, r *http.Request, user string) {
	lists, err := s.st.Lists(r.Context(), user)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"lists": lists})
}

type listInput struct{ Name, Icon *string }

func (in *listInput) read(w http.ResponseWriter, r *http.Request) bool {
	if !readJSON(w, r, in) {
		return false
	}
	switch {
	case !tidy(in.Name, 1, 60):
		jsonError(w, http.StatusBadRequest, "name must be 1-60 characters")
	case !isIcon(in.Icon):
		jsonError(w, http.StatusBadRequest, "icon must be one emoji")
	default:
		return true
	}
	return false
}

func (s *Server) apiAddList(w http.ResponseWriter, r *http.Request, user string) {
	var in listInput
	if !in.read(w, r) {
		return
	}
	if in.Name == nil {
		jsonError(w, http.StatusBadRequest, "name must be 1-60 characters")
		return
	}
	icon := "⭐"
	if in.Icon != nil {
		icon = *in.Icon
	}
	l, err := s.st.AddList(r.Context(), user, *in.Name, icon)
	if s.listsDone(w, user, err) {
		created(w, l)
	}
}

func (s *Server) apiEditList(w http.ResponseWriter, r *http.Request, user string) {
	id, ok := pathNumber(w, r)
	var in listInput
	if !ok || !in.read(w, r) {
		return
	}
	if s.listsDone(w, user, s.st.EditList(r.Context(), user, id, in.Name, in.Icon)) {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) apiDeleteList(w http.ResponseWriter, r *http.Request, user string) {
	if id, ok := pathNumber(w, r); ok && s.listsDone(w, user, s.st.DeleteList(r.Context(), user, id)) {
		w.WriteHeader(http.StatusNoContent)
	}
}

type itemInput struct {
	PlaceID          *int64
	Lat, Lon         *float64
	Address          *string
	Name, Note, Date *string
	ListID           *int64
}

func (in *itemInput) read(w http.ResponseWriter, r *http.Request) bool {
	if !readJSON(w, r, in) {
		return false
	}
	switch {
	case !tidy(in.Name, 0, 120):
		jsonError(w, http.StatusBadRequest, "name can have up to 120 characters")
	case !tidy(in.Note, 0, 1000):
		jsonError(w, http.StatusBadRequest, "note can have up to 1000 characters")
	case !tidy(in.Address, 0, 300):
		jsonError(w, http.StatusBadRequest, "address can have up to 300 characters")
	case !isDate(in.Date):
		jsonError(w, http.StatusBadRequest, "date must be like 2026-12-31")
	default:
		return true
	}
	return false
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (s *Server) apiAddItem(w http.ResponseWriter, r *http.Request, user string) {
	id, ok := pathNumber(w, r)
	var in itemInput
	if !ok || !in.read(w, r) {
		return
	}
	it := store.ListItem{PlaceID: in.PlaceID, Name: text(in.Name), Note: text(in.Note)}
	if text(in.Date) != "" {
		it.Date = in.Date
	}
	if in.PlaceID == nil {
		if in.Lat == nil || in.Lon == nil || *in.Lat < -90 || *in.Lat > 90 || *in.Lon < -180 || *in.Lon > 180 {
			jsonError(w, http.StatusBadRequest, "send a placeId, or lat and lon")
			return
		}
		it.Lat, it.Lon = *in.Lat, *in.Lon
		if text(in.Address) != "" {
			it.Address = in.Address
		}
		if it.Name == "" {
			if it.Name = text(in.Address); it.Name == "" {
				jsonError(w, http.StatusBadRequest, "a point needs a name or an address")
				return
			}
		}
	}
	it, err := s.st.AddItem(r.Context(), user, id, it)
	if s.listsDone(w, user, err) {
		created(w, it)
	}
}

func (s *Server) apiEditItem(w http.ResponseWriter, r *http.Request, user string) {
	id, ok := pathNumber(w, r)
	var in itemInput
	if !ok || !in.read(w, r) {
		return
	}
	it, err := s.st.EditItem(r.Context(), user, id, store.ItemChange{Name: in.Name, Note: in.Note, Date: in.Date, ListID: in.ListID})
	if s.listsDone(w, user, err) {
		writeJSON(w, it)
	}
}

func (s *Server) apiDeleteItem(w http.ResponseWriter, r *http.Request, user string) {
	if id, ok := pathNumber(w, r); ok && s.listsDone(w, user, s.st.DeleteItem(r.Context(), user, id)) {
		w.WriteHeader(http.StatusNoContent)
	}
}
