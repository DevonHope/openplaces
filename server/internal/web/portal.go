package web

import (
	"bytes"
	"encoding/base64"
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"rsc.io/qr"

	"openplaces/internal/store"
)

type pages struct{ t map[string]*template.Template }

func loadPages() (*pages, error) {
	p := &pages{t: map[string]*template.Template{}}
	funcs := template.FuncMap{
		"when": func(t time.Time) string { return t.Local().Format("Mon 2 Jan, 15:04") },
		"kb":   func(n int64) string { return strconv.FormatInt((n+1023)/1024, 10) },
		"date": func(s string) string { d, _, _ := strings.Cut(s, "T"); return d },
	}
	names, err := fs.Glob(assets, "templates/page_*.html")
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(assets, "templates/layout.html", n)
		if err != nil {
			return nil, err
		}
		p.t[strings.TrimSuffix(strings.TrimPrefix(n, "templates/page_"), ".html")] = t
	}
	return p, nil
}

func (s *Server) render(w http.ResponseWriter, name string, data map[string]any) {
	data["SourceURL"] = s.cfg.SourceURL
	var buf bytes.Buffer
	if err := s.pages.t[name].Execute(&buf, data); err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	buf.WriteTo(w)
}

// qrDataURL renders text as a QR code PNG data: URL, so secrets in it never
// travel in a URL or reach a log.
func qrDataURL(text string) (template.URL, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	c.Scale = 6
	return template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(c.PNG())), nil
}

func (s *Server) homeData(r *http.Request, user string) (map[string]any, error) {
	st, err := s.st.Stats(r.Context())
	if err != nil {
		return nil, err
	}
	tokens, err := s.st.ListTokens(r.Context(), user)
	if err != nil {
		return nil, err
	}
	cats, err := s.st.Categories(r.Context(), 12)
	if err != nil {
		return nil, err
	}
	data := map[string]any{"User": user, "Admin": isAdmin(r), "Stats": st, "Tokens": tokens, "Categories": cats}
	if i := s.readAPKInfo(); i != nil {
		data["App"] = i
		if q, err := qrDataURL(s.cfg.PublicURL + "/download/openplaces.apk"); err == nil {
			data["DownloadQR"] = q
		}
	}
	return data, nil
}

func (s *Server) pageHome(w http.ResponseWriter, r *http.Request, user string) {
	data, err := s.homeData(r, user)
	if err != nil {
		serverError(w, err)
		return
	}
	s.render(w, "home", data)
}

func (s *Server) pageMap(w http.ResponseWriter, r *http.Request, user string) {
	s.render(w, "map", map[string]any{"User": user, "Admin": isAdmin(r)})
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request, user string) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		name = "Phone"
	}
	if utf8.RuneCountInString(name) > 60 {
		http.Error(w, "Name is too long (60 characters at most).", http.StatusBadRequest)
		return
	}
	plain, err := s.st.CreateToken(r.Context(), user, name)
	if err != nil {
		serverError(w, err)
		return
	}
	link := "openplaces://connect?server=" + url.QueryEscape(s.cfg.PublicURL) + "&token=" + url.QueryEscape(plain)
	q, err := qrDataURL(link)
	if err != nil {
		serverError(w, err)
		return
	}
	s.render(w, "token", map[string]any{
		"User": user, "Admin": isAdmin(r), "Name": name, "Token": plain, "Server": s.cfg.PublicURL,
		// html/template refuses unknown URL schemes; this one is built here from safe parts.
		"Link": template.URL(link), "QR": q,
	})
}

func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request, user string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "Bad token id.", http.StatusBadRequest)
		return
	}
	if err := s.st.RevokeToken(r.Context(), user, id); err != nil && !errors.Is(err, store.ErrNotFound) {
		serverError(w, err)
		return
	} else if err == nil {
		s.streams.revoked(id)
	}
	http.Redirect(w, r, "/#phones", http.StatusSeeOther)
}
