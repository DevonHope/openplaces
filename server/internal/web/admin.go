package web

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"openplaces/internal/jobs"
)

// The admin page: only for members of ADMIN_GROUPS, and only on the web, where the sign-in
// proxy vouches for the groups.

const hereSetting = "here_api_key"

func (s *Server) adminRoutes(mux *http.ServeMux) {
	admin := func(h handler) http.Handler {
		return s.sessionAuth(func(w http.ResponseWriter, r *http.Request, user string) {
			if !isAdmin(r) {
				http.Error(w, "This page is for this server's admins.", http.StatusForbidden)
				return
			}
			h(w, r, user)
		})
	}
	mux.Handle("GET /admin", admin(s.pageAdmin))
	mux.Handle("POST /admin/jobs/{name}", admin(s.sameOrigin(s.askJob)))
	mux.Handle("POST /admin/keys/here", admin(s.sameOrigin(s.setHereKey)))
}

// answers are the fixed sentences the admin page may show; a link can only pick one of them.
var adminAnswers = map[string]string{
	"key-saved":   "The key works and is saved. Reload the map to see the Traffic layer.",
	"key-removed": "The key is removed.",
}

func (s *Server) pageAdmin(w http.ResponseWriter, r *http.Request, user string) {
	s.showAdmin(w, r, user, adminAnswers[r.URL.Query().Get("done")], "", http.StatusOK)
}

func (s *Server) showAdmin(w http.ResponseWriter, r *http.Request, user, done, problem string, status int) {
	list, err := s.jobs.List(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	hint := ""
	if k := s.colours.key.Load(); k != nil {
		hint = (*k)[len(*k)-4:]
	}
	used, err := s.st.Used(r.Context(), trafficService)
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	s.render(w, "admin", map[string]any{"User": user, "Admin": true, "Jobs": list, "Done": done, "Problem": problem,
		"HereHint": hint, "HereUsed": used, "HereMonthly": s.colours.monthly})
}

func (s *Server) askJob(w http.ResponseWriter, r *http.Request, _ string) {
	if err := s.jobs.Ask(r.PathValue("name")); errors.Is(err, jobs.ErrUnknown) {
		http.Error(w, "No such job here.", http.StatusNotFound)
		return
	} else if err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (s *Server) setHereKey(w http.ResponseWriter, r *http.Request, user string) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	key := strings.TrimSpace(r.PostFormValue("key"))
	if r.PostFormValue("remove") != "" {
		key = ""
	} else if err := s.colours.try(r.Context(), key); err != nil {
		s.showAdmin(w, r, user, "", "Not saved: "+err.Error()+".", http.StatusUnprocessableEntity)
		return
	}
	if err := s.st.SetSetting(r.Context(), hereSetting, key, user); err != nil {
		serverError(w, err)
		return
	}
	s.colours.use(key)
	done := "key-saved"
	if key == "" {
		done = "key-removed"
	}
	http.Redirect(w, r, "/admin?done="+url.QueryEscape(done), http.StatusSeeOther)
}
