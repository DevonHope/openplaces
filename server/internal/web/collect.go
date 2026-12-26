package web

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"openplaces/internal/collect"
	"openplaces/internal/store"
)

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(v); err != nil {
		jsonError(w, http.StatusBadRequest, "the body must be valid JSON")
		return false
	}
	return true
}

func boxOf(f []float64) (*store.BBox, error) {
	parts := make([]string, len(f))
	for i, x := range f {
		parts[i] = strconv.FormatFloat(x, 'f', -1, 64)
	}
	return parseBBox(strings.Join(parts, ","))
}

func (s *Server) apiLiveSearch(w http.ResponseWriter, r *http.Request, _ string) {
	var in struct {
		Q   string
		Lat *float64
		Lon *float64
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Q = strings.TrimSpace(in.Q)
	if in.Q == "" || utf8.RuneCountInString(in.Q) > 200 {
		jsonError(w, http.StatusBadRequest, "q must be 1-200 characters")
		return
	}
	if in.Lat == nil || in.Lon == nil || *in.Lat < -90 || *in.Lat > 90 || *in.Lon < -180 || *in.Lon > 180 {
		jsonError(w, http.StatusBadRequest, "lat and lon must be valid coordinates")
		return
	}
	places, err := s.col.Live(r.Context(), in.Q, *in.Lat, *in.Lon)
	if err != nil {
		if r.Context().Err() == nil {
			log.Printf("live search: %v", err)
			jsonError(w, http.StatusServiceUnavailable, "live search is not available right now")
		}
		return
	}
	writeJSON(w, map[string]any{"places": places})
}

func (s *Server) apiView(w http.ResponseWriter, r *http.Request, user string) {
	var in struct{ BBox []float64 }
	if !readJSON(w, r, &in) {
		return
	}
	b, err := boxOf(in.BBox)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.col.Available(r.Context()) {
		jsonError(w, http.StatusServiceUnavailable, "collecting is not available right now")
		return
	}
	v, err := s.col.SetView(r.Context(), user, *b)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, v)
}

func (s *Server) apiRegions(w http.ResponseWriter, r *http.Request, user string) {
	rs, err := s.st.Regions(r.Context(), user)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"regions": rs})
}

func (s *Server) apiAddRegion(w http.ResponseWriter, r *http.Request, user string) {
	var in struct {
		Name    string
		BBox    []float64
		Details bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 60 {
		jsonError(w, http.StatusBadRequest, "name must be 1-60 characters")
		return
	}
	b, err := boxOf(in.BBox)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.col.Available(r.Context()) {
		jsonError(w, http.StatusServiceUnavailable, "collecting is not available right now")
		return
	}
	reg, err := s.col.AddRegion(r.Context(), user, in.Name, *b, in.Details)
	switch {
	case errors.Is(err, collect.ErrTooLarge):
		jsonError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, collect.ErrTooMany):
		jsonError(w, http.StatusConflict, err.Error())
	case err != nil:
		serverError(w, err)
	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(reg)
	}
}

// region loads the user's region from the path, or answers with an error.
func (s *Server) region(w http.ResponseWriter, r *http.Request, user string) (store.Region, bool) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	reg, err := s.st.Region(r.Context(), user, id)
	if errors.Is(err, store.ErrNotFound) {
		jsonError(w, http.StatusNotFound, "no such region")
	} else if err != nil {
		serverError(w, err)
	}
	return reg, err == nil
}

func (s *Server) apiRegion(w http.ResponseWriter, r *http.Request, user string) {
	if reg, ok := s.region(w, r, user); ok {
		writeJSON(w, reg)
	}
}

func (s *Server) apiDeleteRegion(w http.ResponseWriter, r *http.Request, user string) {
	reg, ok := s.region(w, r, user)
	if !ok {
		return
	}
	if err := s.st.DeleteRegion(r.Context(), user, reg.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		serverError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// longResponse lifts the server's time limits for a stream.
func longResponse(w http.ResponseWriter, limit time.Duration) *http.ResponseController {
	rc := http.NewResponseController(w)
	var until time.Time
	if limit > 0 {
		until = time.Now().Add(limit)
	}
	rc.SetReadDeadline(until)
	rc.SetWriteDeadline(until)
	return rc
}

// zipped is where to write a long answer: compressed if the client can read that. done ends it.
func zipped(w http.ResponseWriter, r *http.Request) (out io.Writer, done func()) {
	w.Header().Set("Vary", "Accept-Encoding")
	if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		return w, func() {}
	}
	w.Header().Set("Content-Encoding", "gzip")
	z := gzip.NewWriter(w)
	return z, func() { z.Close() }
}

func (s *Server) apiRegionPlaces(w http.ResponseWriter, r *http.Request, user string) {
	reg, ok := s.region(w, r, user)
	if !ok {
		return
	}
	longResponse(w, time.Hour)
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	out, done := zipped(w, r)
	defer done()
	enc := json.NewEncoder(out)
	if err := s.st.EachInBBox(r.Context(), reg.Box(), func(p store.Place) error { return enc.Encode(p) }); err != nil {
		log.Printf("region places: %v", err)
		panic(http.ErrAbortHandler) // cut the connection so the phone sees an incomplete download
	}
}

// maxStreams is for one person's phones and open pages together.
const maxStreams = 20

// streams knows the open event streams, the oldest first.
type streams struct {
	mu  sync.Mutex
	all []*stream
}

type stream struct {
	user  string
	token int64 // 0 for web pages
	end   context.CancelFunc
}

// open notes a stream, whose context ends when it has to close. A person with too many
// loses the oldest.
func (s *streams) open(ctx context.Context, user string, token int64) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	x := &stream{user, token, cancel}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all = append(s.all, x)
	n := 0
	for _, o := range slices.Backward(s.all) {
		if o.user != user {
			continue
		}
		if n++; n > maxStreams {
			o.end()
		}
	}
	return ctx, func() {
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.all = slices.DeleteFunc(s.all, func(o *stream) bool { return o == x })
	}
}

// revoked closes the streams of a phone that may no longer listen.
func (s *streams) revoked(token int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.all {
		if o.token == token {
			o.end()
		}
	}
}

// events streams what the collector finds and news of live layers and closed roads (Server-Sent Events).
func (s *Server) events(web bool) handler {
	return func(w http.ResponseWriter, r *http.Request, user string) {
		token, _ := r.Context().Value(tokenKey{}).(store.Token)
		ctx, closed := s.streams.open(r.Context(), user, token.ID)
		defer closed()
		r = r.WithContext(ctx)
		rc := longResponse(w, 0)
		ch, cancel := s.col.Subscribe(user, web)
		defer cancel()
		mob, cancelMob := layerEvents(s.mob.Views(), r, user)
		defer cancelMob()
		roads, cancelRoads := s.closed.Subscribe()
		defer cancelRoads()
		moving, cancelMoving := layerEvents(s.transit.Views(), r, user)
		defer cancelMoving()
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no") // nginx: pass events on at once
		io.WriteString(w, ": hello\n\n")
		keepalive := time.NewTicker(25 * time.Second)
		defer keepalive.Stop()
		for {
			if rc.Flush() != nil {
				return
			}
			var err error
			send := func(name string, data any) {
				var b []byte
				if b, err = json.Marshal(data); err == nil {
					_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
				}
			}
			select {
			case e := <-ch:
				send(e.Name, e.Data)
			case e := <-mob:
				send("shared-mobility", e)
			case e := <-roads:
				send("closures", e)
			case e := <-moving:
				send("transit", e)
			case <-keepalive.C:
				_, err = io.WriteString(w, ": keepalive\n\n")
			case <-r.Context().Done():
				return
			}
			if err != nil {
				return
			}
		}
	}
}
