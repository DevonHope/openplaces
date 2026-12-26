package web

import (
	"bufio"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"openplaces/internal/store"
)

// apiSync sends the places that changed after a client's last visit, one JSON object a line,
// and at the end where to go on. Without that last line an answer broke off.
func (s *Server) apiSync(w http.ResponseWriter, r *http.Request, _ string) {
	limit, err := intParam(r, "limit", 10000, 1, 20000)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	from, err := s.st.SyncStart(r.Context(), r.URL.Query().Get("after"))
	if errors.Is(err, store.ErrOtherDatabase) {
		jsonError(w, http.StatusGone, err.Error())
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	longResponse(w, 10*time.Minute)
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	z, done := zipped(w, r)
	defer done()
	out := bufio.NewWriterSize(z, 64<<10)
	last, more, err := s.st.Changes(r.Context(), from, limit, func(line []byte) error {
		out.Write(line)
		return out.WriteByte('\n')
	})
	if err == nil {
		var after string
		if after, err = s.st.SyncAfter(r.Context(), last); err == nil {
			err = json.NewEncoder(out).Encode(map[string]any{"after": after, "more": more})
		}
	}
	if err == nil {
		err = out.Flush()
	}
	if err != nil {
		if r.Context().Err() == nil {
			log.Printf("sync: %v", err)
		}
		panic(http.ErrAbortHandler) // cut the connection, so that the phone sees an answer that broke off
	}
}
