package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"openplaces/internal/jobs"
	"openplaces/internal/store"
	"openplaces/internal/transit"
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
	mux.Handle("POST /admin/keys/transit/{name}", admin(s.sameOrigin(s.setTransitKey)))
	mux.Handle("POST /admin/services", admin(s.sameOrigin(s.addServiceKey)))
	mux.Handle("POST /admin/services/{id}/remove", admin(s.sameOrigin(s.removeServiceKey)))
}

// answers are the fixed sentences the admin page may show; a link can only pick one of them.
var adminAnswers = map[string]string{
	"key-saved":   "The key works and is saved. Reload the map to see the Traffic layer.",
	"key-removed": "The key is removed.",
	"live-key":    "The key works and is saved. Live times and vehicles show within a minute.",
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
	wanted, err := s.transit.KeysWanted(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	type liveKey struct{ Name, Agencies, Hint string }
	var live []liveKey
	for _, k := range wanted {
		v, err := s.st.Setting(r.Context(), k.Name)
		if err != nil {
			serverError(w, err)
			return
		}
		l := liveKey{Name: k.Name, Hint: keyHint(v)}
		for i, f := range k.Feeds {
			if i > 0 {
				l.Agencies += ", "
			}
			l.Agencies += f.Name
		}
		live = append(live, l)
	}
	hint := ""
	if k := s.colours.key.Load(); k != nil {
		hint = keyHint(*k)
	}
	used, err := s.st.Used(r.Context(), trafficService)
	if err != nil {
		serverError(w, err)
		return
	}
	services, err := s.st.ServiceKeys(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	newKey, _ := r.Context().Value(newServiceKey{}).(string)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	s.render(w, "admin", map[string]any{"Services": services, "NewKey": newKey, "ServicesOn": s.cfg.ServicesOn, "User": user, "Admin": true, "Jobs": list, "Done": done, "Problem": problem,
		"LiveKeys": live, "HereHint": hint, "HereUsed": used, "HereMonthly": s.colours.monthly})
}

type newServiceKey struct{} // in a request's context: the key just made, to show it once

// addServiceKey makes a key for another program on this machine (docs/SERVICES.md).
func (s *Server) addServiceKey(w http.ResponseWriter, r *http.Request, user string) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	name := strings.Join(strings.Fields(r.PostFormValue("name")), " ")
	if name == "" || utf8.RuneCountInString(name) > 60 {
		s.showAdmin(w, r, user, "", "Not made: give the service a name of up to 60 characters.", http.StatusUnprocessableEntity)
		return
	}
	key, err := s.st.CreateServiceKey(r.Context(), name)
	if errors.Is(err, store.ErrNameTaken) {
		s.showAdmin(w, r, user, "", "Not made: there is a service with this name already.", http.StatusConflict)
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	s.showAdmin(w, r.WithContext(context.WithValue(r.Context(), newServiceKey{}, key)), user, "", "", http.StatusOK)
}

func (s *Server) removeServiceKey(w http.ResponseWriter, r *http.Request, _ string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.st.DeleteServiceKey(r.Context(), id); err != nil && !errors.Is(err, store.ErrNotFound) {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/admin?done=key-removed", http.StatusSeeOther)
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

// keyHint is enough of a key to tell which one it is.
func keyHint(k string) string {
	if k == "" {
		return ""
	}
	return "…" + k[max(0, len(k)-min(4, len(k)/3)):]
}

// setTransitKey takes a key for the live data of agencies, once one of them accepts it.
func (s *Server) setTransitKey(w http.ResponseWriter, r *http.Request, user string) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	wanted, err := s.transit.KeysWanted(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	i := slices.IndexFunc(wanted, func(k transit.KeyWanted) bool { return k.Name == r.PathValue("name") })
	if i < 0 { // nothing but the keys in use can be set here
		http.Error(w, "No agency here needs that key.", http.StatusNotFound)
		return
	}
	key, done := strings.TrimSpace(r.PostFormValue("key")), "live-key"
	if r.PostFormValue("remove") != "" {
		key, done = "", "key-removed"
	} else if key == "" || len(key) > 200 || strings.ContainsFunc(key, func(c rune) bool { return c <= ' ' || c > '~' }) {
		s.showAdmin(w, r, user, "", "Not saved: that doesn't look like a key.", http.StatusUnprocessableEntity)
		return
	} else if err := s.transit.TryKey(r.Context(), wanted[i], key); err != nil {
		s.showAdmin(w, r, user, "", "Not saved: the agency's server didn't accept it ("+err.Error()+").", http.StatusUnprocessableEntity)
		return
	}
	if err := s.st.SetSetting(r.Context(), wanted[i].Name, key, user); err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/admin?done="+done, http.StatusSeeOther)
}
