package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"openplaces/internal/collect"
	"openplaces/internal/media"
	"openplaces/internal/store"
)

// Notes, photos and videos on places (docs/API.md, "Notes, photos and videos").
//
// Files live in DATA_DIR/media: incoming/<id>/ while an upload runs, items/<id>/ after it
// was cleaned (package media). An original is never served, and deleted once it is cleaned.

const (
	// Uploads come in pieces, each stored whole or not at all, so a lost connection costs
	// one piece. 1 MiB fits the default request limit of every common reverse proxy.
	chunkSize   = 1 << 20
	maxNote     = 2000
	uploadLife  = 24 * time.Hour
	perUserAtOn = 4 // pieces of one user being received at once
)

type contrib struct {
	dir                        string
	admins                     []string
	fileMax, userMax, totalMax int64
	trash                      sync.Mutex // one emptyTrash at a time
	mu                         sync.Mutex
	busy                       map[string]bool // uploads being written, finished or removed
	receiving                  map[string]int  // pieces being received, per user
}

func contribFromEnv(c *Config) error {
	for _, g := range strings.Split(os.Getenv("ADMIN_GROUPS"), ",") {
		if g = strings.TrimSpace(g); g != "" {
			c.AdminGroups = append(c.AdminGroups, g)
		}
	}
	for _, x := range []struct {
		name  string
		def   int64
		value *int64
	}{{"MEDIA_MAX_FILE_MB", 300, &c.MediaFileMax}, {"MEDIA_MAX_USER_MB", 5000, &c.MediaUserMax}, {"MEDIA_MAX_TOTAL_MB", 50000, &c.MediaTotalMax}} {
		n := x.def
		if v := os.Getenv(x.name); v != "" {
			var err error
			if n, err = strconv.ParseInt(v, 10, 64); err != nil || n < 0 || n > 1<<30 {
				return fmt.Errorf("%s must be a number of megabytes", x.name)
			}
		}
		*x.value = n << 20
	}
	if c.MediaFileMax > 4000<<20 {
		return errors.New("MEDIA_MAX_FILE_MB may be at most 4000")
	}
	return nil
}

func newContrib(c Config) *contrib {
	return &contrib{dir: filepath.Join(c.DataDir, "media"), admins: c.AdminGroups,
		fileMax: c.MediaFileMax, userMax: c.MediaUserMax, totalMax: c.MediaTotalMax,
		busy: map[string]bool{}, receiving: map[string]int{}}
}

func (c *contrib) incoming(id string) string { return filepath.Join(c.dir, "incoming", id) }
func (c *contrib) item(id string) string     { return filepath.Join(c.dir, "items", id) }

func (c *contrib) lock(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.busy[id] {
		return false
	}
	c.busy[id] = true
	return true
}

func (c *contrib) unlock(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.busy, id)
}

// release ends the work on an upload and removes its files if it is gone by now.
func (s *Server) release(id string) {
	s.contrib.unlock(id)
	s.emptyTrash()
}

// contribRoutes adds the endpoints under one mount; change wraps those that change something.
func (s *Server) contribRoutes(mux *http.ServeMux, prefix string, wrap func(handler) http.Handler, change func(handler) handler) {
	for route, h := range map[string]handler{
		"GET /places/{id}/contributions": s.apiContributions,
		"GET /contributions":             s.apiMyContributions,
		"GET /contributions/in-bbox":     s.apiContributedPlaces,
		"GET /uploads/{id}":              s.apiUpload,
		"GET /media/{id}":                s.apiMediaFile(media.FileName),
		"GET /media/{id}/thumb":          s.apiMediaFile(media.ThumbName),
		"POST /places/{id}/notes":        change(s.apiAddNote),
		"PATCH /notes/{id}":              change(s.apiEditNote),
		"DELETE /notes/{id}":             change(s.apiDeleteNote),
		"POST /places/{id}/uploads":      change(s.apiAddUpload),
		"PUT /uploads/{id}":              change(s.apiUploadPiece),
		"POST /uploads/{id}/finish":      change(s.apiFinishUpload),
		"DELETE /uploads/{id}":           change(s.apiDeleteUpload),
		"PUT /media/{id}/thumb":          change(s.apiPoster),
		"DELETE /media/{id}":             change(s.apiDeleteMedia),
	} {
		method, path, _ := strings.Cut(route, " ")
		mux.Handle(method+" "+prefix+path, wrap(h))
	}
}

type adminKey struct{}

// withAdmin notes whether the signed-in user is in an admin group. Only sessionAuth calls
// it, after checking that the request comes from the sign-in proxy: on /api/v1/ the proxy
// passes on whatever a client sends, so device tokens never carry admin rights.
func (s *Server) withAdmin(r *http.Request) *http.Request {
	for _, g := range strings.Split(strings.Join(r.Header.Values(s.cfg.GroupsHeader), ","), ",") {
		g = strings.TrimSpace(g)
		for _, a := range s.contrib.admins {
			if g == a {
				return r.WithContext(context.WithValue(r.Context(), adminKey{}, true))
			}
		}
	}
	return r
}

func isAdmin(r *http.Request) bool { a, _ := r.Context().Value(adminKey{}).(bool); return a }

// tell pushes that a place's contributions changed: private ones only to their owner.
func (s *Server) tell(place *int64, user string, private bool) {
	if place == nil {
		return
	}
	if !private {
		user = ""
	}
	s.col.Publish(collect.Event{Name: "contributions", Data: map[string]int64{"placeId": *place}}, user)
}

// contribError answers with the status that fits err.
func contribError(w http.ResponseWriter, err error) {
	var refused media.Refused
	switch {
	case errors.Is(err, store.ErrNotFound):
		jsonError(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrTooManyHere), errors.Is(err, store.ErrOpenUploads):
		jsonError(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrUserQuota), errors.Is(err, store.ErrServerQuota):
		jsonError(w, http.StatusInsufficientStorage, err.Error())
	case errors.As(err, &refused):
		jsonError(w, http.StatusUnsupportedMediaType, refused.Error())
	default:
		serverError(w, err)
	}
}

func created(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(v)
}

func pathNumber(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		jsonError(w, http.StatusBadRequest, "id must be a positive integer")
		return 0, false
	}
	return id, true
}

// ---------------------------------------------------------------- reading

type contributionsAnswer struct {
	store.Contributions
	Admin bool `json:"admin"` // may delete everything
}

func (s *Server) apiContributions(w http.ResponseWriter, r *http.Request, user string) {
	id, ok := pathNumber(w, r)
	if !ok {
		return
	}
	c, err := s.st.PlaceContributions(r.Context(), user, id)
	if err != nil {
		contribError(w, err)
		return
	}
	writeJSON(w, contributionsAnswer{c, isAdmin(r)})
}

func (s *Server) apiMyContributions(w http.ResponseWriter, r *http.Request, user string) {
	c, err := s.st.UserContributions(r.Context(), user)
	if err != nil {
		contribError(w, err)
		return
	}
	writeJSON(w, contributionsAnswer{c, isAdmin(r)})
}

func (s *Server) apiContributedPlaces(w http.ResponseWriter, r *http.Request, user string) {
	b, err := parseBBox(r.URL.Query().Get("bbox"))
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if b.MaxLon-b.MinLon > 2 || b.MaxLat-b.MinLat > 2 {
		jsonError(w, http.StatusBadRequest, "bbox may be at most 2 x 2 degrees; zoom in")
		return
	}
	places, err := s.st.ContributedPlaces(r.Context(), user, *b, 1000)
	if err != nil {
		contribError(w, err)
		return
	}
	writeJSON(w, map[string]any{"places": places})
}

func (s *Server) apiMediaFile(name string) handler {
	return func(w http.ResponseWriter, r *http.Request, user string) {
		m, err := s.st.GetMedia(r.Context(), user, r.PathValue("id"))
		if err == nil && name == media.ThumbName && !m.HasThumb {
			err = store.ErrNotFound
		}
		if err != nil {
			contribError(w, err)
			return
		}
		f, err := os.Open(filepath.Join(s.contrib.item(m.ID), name))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				err = store.ErrNotFound
			}
			contribError(w, err)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			serverError(w, err)
			return
		}
		longResponse(w, time.Hour) // a long video on a slow link
		h := w.Header()
		h.Set("Content-Type", m.Type)
		if name == media.ThumbName {
			h.Set("Content-Type", "image/jpeg")
		}
		h.Set("Content-Security-Policy", "sandbox")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		// Kept by the client but checked every time, so a deleted item, or one made private, is gone at once.
		h.Set("Cache-Control", "private, no-cache")
		h.Set("ETag", fmt.Sprintf(`"%x"`, st.ModTime().UnixNano()))
		http.ServeContent(w, r, "", time.Time{}, f)
	}
}

// ---------------------------------------------------------------- notes

func noteText(w http.ResponseWriter, text string) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > maxNote {
		jsonError(w, http.StatusBadRequest, "text must be 1-2000 characters")
		return "", false
	}
	return text, true
}

func (s *Server) apiAddNote(w http.ResponseWriter, r *http.Request, user string) {
	id, ok := pathNumber(w, r)
	if !ok {
		return
	}
	var in struct {
		Text       string
		Visibility store.Visibility
	}
	if !readJSON(w, r, &in) {
		return
	}
	text, ok := noteText(w, in.Text)
	if !ok {
		return
	}
	n, err := s.st.AddNote(r.Context(), user, id, text, in.Visibility)
	if err != nil {
		contribError(w, err)
		return
	}
	s.tell(n.PlaceID, user, bool(n.Visibility))
	created(w, n)
}

func (s *Server) apiEditNote(w http.ResponseWriter, r *http.Request, user string) {
	id, ok := pathNumber(w, r)
	if !ok {
		return
	}
	var in struct {
		Text       *string
		Visibility *store.Visibility
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Text != nil {
		text, ok := noteText(w, *in.Text)
		if !ok {
			return
		}
		in.Text = &text
	}
	n, was, err := s.st.EditNote(r.Context(), user, id, in.Text, in.Visibility)
	if err != nil {
		contribError(w, err)
		return
	}
	s.tell(n.PlaceID, user, bool(n.Visibility && was))
	writeJSON(w, n)
}

func (s *Server) apiDeleteNote(w http.ResponseWriter, r *http.Request, user string) {
	id, ok := pathNumber(w, r)
	if !ok {
		return
	}
	s.deleted(w)(s.st.DeleteNote(r.Context(), user, id, isAdmin(r)))
}

func (s *Server) apiDeleteMedia(w http.ResponseWriter, r *http.Request, user string) {
	s.deleted(w)(s.st.DeleteMedia(r.Context(), user, r.PathValue("id"), isAdmin(r)))
}

func (s *Server) deleted(w http.ResponseWriter) func(store.Gone, error) {
	return func(g store.Gone, err error) {
		if err != nil {
			contribError(w, err)
			return
		}
		s.emptyTrash()
		s.tell(g.PlaceID, g.User, g.Private)
		w.WriteHeader(http.StatusNoContent)
	}
}

// ---------------------------------------------------------------- uploads

type uploadAnswer struct {
	store.Upload
	Offset    int64  `json:"offset"` // bytes stored so far
	ChunkSize int64  `json:"chunkSize"`
	Error     string `json:"error,omitempty"`
}

// uploadState tells how much of an upload is stored: the size of the file is the truth.
func (s *Server) uploadState(u store.Upload) (uploadAnswer, error) {
	a := uploadAnswer{Upload: u, ChunkSize: chunkSize}
	st, err := os.Stat(filepath.Join(s.contrib.incoming(u.ID), "original"))
	if err == nil {
		a.Offset = st.Size()
	} else if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return a, err
}

func (s *Server) apiAddUpload(w http.ResponseWriter, r *http.Request, user string) {
	id, ok := pathNumber(w, r)
	if !ok {
		return
	}
	var in struct {
		Size       int64
		NoteID     *int64
		Visibility store.Visibility
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Size <= 0 {
		jsonError(w, http.StatusBadRequest, "size must be the file's size in bytes")
		return
	}
	if in.Size > s.contrib.fileMax {
		jsonError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the file is too large (%d MB at most)", s.contrib.fileMax>>20))
		return
	}
	u, err := s.st.AddUpload(r.Context(), user, store.Upload{PlaceID: &id, NoteID: in.NoteID, Visibility: in.Visibility, Size: in.Size},
		s.contrib.userMax, s.contrib.totalMax)
	if err != nil {
		contribError(w, err)
		return
	}
	created(w, uploadAnswer{Upload: u, ChunkSize: chunkSize})
}

// upload loads the user's upload from the path, or answers with an error.
func (s *Server) upload(w http.ResponseWriter, r *http.Request, user string) (store.Upload, bool) {
	u, err := s.st.GetUpload(r.Context(), user, r.PathValue("id"))
	if err != nil {
		contribError(w, err)
	}
	return u, err == nil
}

func (s *Server) apiUpload(w http.ResponseWriter, r *http.Request, user string) {
	u, ok := s.upload(w, r, user)
	if !ok {
		return
	}
	a, err := s.uploadState(u)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, a)
}

func (s *Server) busyUpload(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "3")
	jsonError(w, http.StatusServiceUnavailable, "still working on this upload; try again in a moment")
}

func (s *Server) apiUploadPiece(w http.ResponseWriter, r *http.Request, user string) {
	c := s.contrib
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		jsonError(w, http.StatusBadRequest, "offset must be the number of bytes stored so far")
		return
	}
	u, ok := s.upload(w, r, user)
	if !ok {
		return
	}
	c.mu.Lock()
	ok = c.receiving[user] < perUserAtOn
	if ok {
		c.receiving[user]++
	}
	c.mu.Unlock()
	if !ok {
		w.Header().Set("Retry-After", "3")
		jsonError(w, http.StatusTooManyRequests, "too many uploads at once")
		return
	}
	longResponse(w, 10*time.Minute) // 1 MiB at 15 kbit/s
	piece, err := io.ReadAll(http.MaxBytesReader(w, r.Body, chunkSize))
	c.mu.Lock()
	if c.receiving[user]--; c.receiving[user] == 0 {
		delete(c.receiving, user)
	}
	c.mu.Unlock()
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		jsonError(w, http.StatusRequestEntityTooLarge, "send at most chunkSize bytes at a time")
		return
	}
	if err != nil {
		jsonError(w, http.StatusBadRequest, "the piece did not arrive whole")
		return
	}

	if !c.lock(u.ID) {
		s.busyUpload(w)
		return
	}
	defer s.release(u.ID)
	// Again, now that nobody else can finish or remove it.
	if u, ok = s.upload(w, r, user); !ok {
		return
	}
	a, err := s.uploadState(u)
	if err != nil {
		serverError(w, err)
		return
	}
	if offset != a.Offset || offset+int64(len(piece)) > u.Size {
		a.Error = "offset must be the number of bytes stored so far, and the file no longer than its size"
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(a)
		return
	}
	if err := appendPiece(filepath.Join(c.incoming(u.ID), "original"), offset, piece); err != nil {
		serverError(w, err)
		return
	}
	if err := s.st.TouchUpload(r.Context(), u.ID); err != nil {
		log.Printf("upload: %v", err)
	}
	a.Offset += int64(len(piece))
	writeJSON(w, a)
}

// appendPiece adds all of piece to the file or leaves it as it was.
func appendPiece(path string, offset int64, piece []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(piece, offset)
	if err != nil {
		f.Truncate(offset)
	}
	return errors.Join(err, f.Close())
}

func (s *Server) apiFinishUpload(w http.ResponseWriter, r *http.Request, user string) {
	c := s.contrib
	id := r.PathValue("id")
	if !c.lock(id) {
		s.busyUpload(w)
		return
	}
	defer s.release(id)
	// Goes on when the client gives up waiting; asking again then finds the result.
	ctx := context.WithoutCancel(r.Context())
	u, err := s.st.GetUpload(ctx, user, id)
	if errors.Is(err, store.ErrNotFound) {
		if m, merr := s.st.GetMedia(ctx, user, id); merr == nil && m.Mine {
			writeJSON(w, m) // finished before, but the answer got lost
			return
		}
	}
	if err != nil {
		contribError(w, err)
		return
	}
	a, err := s.uploadState(u)
	if err != nil {
		serverError(w, err)
		return
	}
	if a.Offset != u.Size {
		a.Error = "the file is not complete yet"
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(a)
		return
	}
	longResponse(w, 10*time.Minute)
	m, err := s.finish(ctx, user, u)
	var refused media.Refused
	if errors.As(err, &refused) { // the same file will never work
		if derr := s.st.DeleteUpload(ctx, user, id); derr != nil {
			log.Printf("upload: %v", derr)
		}
	}
	if err != nil {
		contribError(w, err)
		return
	}
	s.tell(m.PlaceID, user, bool(m.Visibility))
	created(w, m)
}

// finish cleans the file, puts it in place, and only then makes it known. A crash on the
// way leaves the upload, which can be finished again or runs out with all its files.
func (s *Server) finish(ctx context.Context, user string, u store.Upload) (store.Media, error) {
	in, clean, item := s.contrib.incoming(u.ID), filepath.Join(s.contrib.incoming(u.ID), "clean"), s.contrib.item(u.ID)
	if err := os.RemoveAll(clean); err != nil {
		return store.Media{}, err
	}
	res, err := media.Process(ctx, filepath.Join(in, "original"), clean)
	if err != nil {
		return store.Media{}, err
	}
	if err := errors.Join(os.MkdirAll(filepath.Dir(item), 0o700), os.RemoveAll(item)); err != nil {
		return store.Media{}, err
	}
	if err := os.Rename(clean, item); err != nil {
		return store.Media{}, err
	}
	m := store.Media{Type: res.Type, HasThumb: res.HasThumb, Bytes: res.Bytes}
	if res.Width > 0 {
		m.Width, m.Height = &res.Width, &res.Height
	}
	return s.st.FinishUpload(ctx, user, u.ID, m)
}

func (s *Server) apiDeleteUpload(w http.ResponseWriter, r *http.Request, user string) {
	id := r.PathValue("id")
	if !s.contrib.lock(id) {
		s.busyUpload(w)
		return
	}
	defer s.release(id)
	if err := s.st.DeleteUpload(r.Context(), user, id); err != nil {
		contribError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiPoster stores the preview picture of a video, which the client makes: this server has
// no video decoder.
func (s *Server) apiPoster(w http.ResponseWriter, r *http.Request, user string) {
	m, err := s.st.GetMedia(r.Context(), user, r.PathValue("id"))
	if err == nil && !m.Mine {
		err = store.ErrNotFound
	}
	if err != nil {
		contribError(w, err)
		return
	}
	if !strings.HasPrefix(m.Type, "video/") {
		jsonError(w, http.StatusBadRequest, "photos have a preview picture already")
		return
	}
	longResponse(w, 10*time.Minute)
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, chunkSize))
	if err != nil {
		jsonError(w, http.StatusRequestEntityTooLarge, "the preview picture must arrive whole and be at most 1 MiB")
		return
	}
	err = media.Poster(r.Context(), b, s.contrib.item(m.ID))
	if errors.Is(err, os.ErrNotExist) { // deleted meanwhile
		err = store.ErrNotFound
	}
	if err == nil {
		m, err = s.st.SetThumb(r.Context(), user, m.ID)
	}
	if err != nil {
		contribError(w, err)
		return
	}
	s.tell(m.PlaceID, user, bool(m.Visibility))
	writeJSON(w, m)
}

// ---------------------------------------------------------------- removing files

// Start ties background work to ctx: following live data while somebody looks, and
// removing files left by a crash and by uploads nobody finished, now and every hour.
func (s *Server) Start(ctx context.Context) {
	s.mob.Start(ctx)
	s.closed.Start(ctx)
	s.transit.Start(ctx)
	s.jobs.Start(ctx)
	s.addrs.Start(ctx)
	go func() {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			s.dropStaleUploads(ctx, time.Now().Add(-uploadLife))
			s.emptyTrash()
			select {
			case <-tick.C:
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (s *Server) dropStaleUploads(ctx context.Context, since time.Time) {
	ids, users, err := s.st.StaleUploads(ctx, since)
	if err != nil {
		log.Printf("uploads: %v", err)
	}
	for i, id := range ids {
		if s.contrib.lock(id) {
			if err := s.st.DeleteUpload(ctx, users[i], id); err != nil && !errors.Is(err, store.ErrNotFound) {
				log.Printf("uploads: %v", err)
			}
			s.contrib.unlock(id)
		}
	}
}

// emptyTrash removes the files of everything that was deleted. What fails stays listed for
// the next time.
func (s *Server) emptyTrash() {
	s.contrib.trash.Lock()
	defer s.contrib.trash.Unlock()
	ctx := context.Background()
	ids, err := s.st.Trash(ctx)
	if err != nil {
		log.Printf("media: %v", err)
	}
	for id, keep := range ids {
		if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
			log.Printf("media: odd id in trash")
			continue
		}
		if !s.contrib.lock(id) {
			continue // its files are being written; release comes back for them
		}
		err := os.RemoveAll(s.contrib.incoming(id))
		if err == nil && !keep {
			err = os.RemoveAll(s.contrib.item(id))
		}
		if err == nil {
			err = s.st.Untrash(ctx, id, keep)
		}
		s.contrib.unlock(id)
		if err != nil {
			log.Printf("media: %v", err)
		}
	}
}
