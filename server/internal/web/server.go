// Package web serves the OpenPlaces API (device tokens) and the web portal
// (signed in through a reverse-proxy sign-in such as oauth2-proxy).
package web

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"openplaces/internal/address"
	"openplaces/internal/areas"
	"openplaces/internal/closures"
	"openplaces/internal/collect"
	"openplaces/internal/jobs"
	"openplaces/internal/meshtastic"
	"openplaces/internal/mobility"
	"openplaces/internal/routing"
	"openplaces/internal/store"
	"openplaces/internal/transit"
	"openplaces/internal/trips"
)

//go:embed templates static
var assets embed.FS

type Config struct {
	DataDir       string
	PublicURL     string   // e.g. https://maps.example.org (no trailing slash)
	AuthProxies   []string // hostnames or CIDRs allowed to assert the signed-in user
	UserHeader    string
	GroupsHeader  string
	MapStyleURL   string
	Looks         []Look
	Attribution   string
	DefaultCenter *[2]float64
	DefaultZoom   float64
	SourceURL     string
	ServicesOn    bool   // the port for other programs is open
	PlaceSearch   string // a Photon server that knows cities and regions by name; empty: off
	// Notes, photos and videos.
	AdminGroups                               []string
	MediaFileMax, MediaUserMax, MediaTotalMax int64
	// Directions and traffic.
	ClosureFeeds []closures.Feed
	HereTiles    int // per month
}

// ConfigFromEnv reads settings from the environment (see .env.example).
func ConfigFromEnv() (Config, error) {
	c := Config{
		DataDir:      env("DATA_DIR", "/data"),
		PublicURL:    strings.TrimRight(os.Getenv("PUBLIC_URL"), "/"),
		UserHeader:   env("AUTH_USER_HEADER", "X-Forwarded-Preferred-Username"),
		GroupsHeader: env("AUTH_GROUPS_HEADER", "X-Forwarded-Groups"),
		MapStyleURL:  env("MAP_STYLE_URL", defaultStyle),
		Attribution:  env("MAP_ATTRIBUTION", "© OpenStreetMap contributors"),
		SourceURL:    os.Getenv("SOURCE_URL"),
		PlaceSearch:  env("PLACE_SEARCH_URL", areas.DefaultURL),
		ServicesOn:   os.Getenv("SERVICE_LISTEN") != "",
	}
	for _, p := range strings.Split(env("AUTH_PROXY", "openplaces-auth"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			c.AuthProxies = append(c.AuthProxies, p)
		}
	}
	u, err := url.Parse(c.PublicURL)
	if c.PublicURL == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return c, errors.New("PUBLIC_URL must be the site's base URL, e.g. https://maps.example.org")
	}
	if c.PlaceSearch == "off" {
		c.PlaceSearch = ""
	}
	if v := os.Getenv("DEFAULT_CENTER"); v != "" {
		lat, lon, ok := parsePair(v)
		if !ok {
			return c, errors.New("DEFAULT_CENTER must be lat,lon")
		}
		c.DefaultCenter = &[2]float64{lat, lon}
	}
	c.DefaultZoom = 12
	if v := os.Getenv("DEFAULT_ZOOM"); v != "" {
		z, err := strconv.ParseFloat(v, 64)
		if err != nil || z < 0 || z > 20 {
			return c, errors.New("DEFAULT_ZOOM must be 0-20")
		}
		c.DefaultZoom = z
	}
	return c, errors.Join(looksFromEnv(&c), contribFromEnv(&c), directionsFromEnv(&c))
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func parsePair(s string) (float64, float64, bool) {
	a, b, ok := strings.Cut(s, ",")
	if !ok {
		return 0, 0, false
	}
	x, err1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
	y, err2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
	return x, y, err1 == nil && err2 == nil && x >= -90 && x <= 90 && y >= -180 && y <= 180
}

// handler serves a request from a known user.
type handler = func(http.ResponseWriter, *http.Request, string)

type Server struct {
	cfg      Config
	st       *store.Store
	col      *collect.Collector
	mesh     *meshtastic.Source
	mob      *mobility.Service
	transit  *transit.Service
	proxies  *proxyAllowList
	limiter  *limiter
	services *limiter // for other programs, per key
	streams  streams
	pages    *pages
	contrib  *contrib
	router   *routing.Router
	planner  *trips.Planner
	closed   *closures.Service
	trips    *limiter // directions, per user
	colours  *trafficColours
	jobs     *jobs.Keeper
	addrs    *address.Service
	areas    *areas.Service // nil when switched off
}

func New(cfg Config, st *store.Store, col *collect.Collector) (*Server, error) {
	pg, err := loadPages()
	if err != nil {
		return nil, err
	}
	router := routing.New(filepath.Join(cfg.DataDir, "routing"), routerHost)
	timetables := transit.New(st, filepath.Join(cfg.DataDir, "transit"))
	planner := trips.New(filepath.Join(cfg.DataDir, "trips"), plannerHost, timetables)
	out := &Server{router: router, planner: planner, closed: closures.New(router, cfg.ClosureFeeds), trips: newLimiter(1, 30), colours: newTrafficColours(cfg),
		cfg: cfg, st: st, col: col, mesh: meshtastic.New(meshtastic.SourceURL), mob: mobility.New(st), transit: timetables, addrs: address.New(filepath.Join(cfg.DataDir, "addresses")), proxies: newProxyAllowList(cfg.AuthProxies), limiter: newLimiter(10, 60), services: newLimiter(50, 200), pages: pg, contrib: newContrib(cfg)}
	key, err := st.Setting(context.Background(), hereSetting)
	if err != nil {
		return nil, err
	}
	out.colours.use(key)
	if cfg.PlaceSearch != "" {
		if out.areas, err = areas.New(cfg.PlaceSearch, collect.MaxSideKm); err != nil {
			return nil, fmt.Errorf("PLACE_SEARCH_URL: %w", err)
		}
	}
	out.jobs, err = jobs.New(st, cfg.DataDir, func() { col.Publish(collect.Event{Name: "jobs", Data: struct{}{}}, "") })
	return out, err
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })

	// Device API: bearer tokens only. Identity headers are ignored here, because
	// the sign-in proxy lets /api/v1/ through without a session.
	api := func(h handler) http.Handler { return s.tokenAuth(h) }
	mux.Handle("GET /api/v1/me", s.tokenAuth(s.apiMe))
	mux.Handle("GET /api/v1/app/apk", api(func(w http.ResponseWriter, r *http.Request, _ string) { s.serveAPK(w, r) }))
	// Web API: the same handlers for the signed-in portal's map page.
	web := func(h handler) http.Handler { return s.sessionAuth(h) }
	for _, mount := range []struct {
		prefix string
		web    bool
		wrap   func(handler) http.Handler
		post   func(handler) handler // extra check on requests that change something
	}{{"/api/v1", false, api, func(h handler) handler { return h }}, {"/web/api/v1", true, web, s.sameOrigin}} {
		mux.Handle("GET "+mount.prefix+"/config", mount.wrap(s.apiConfig(mount.prefix)))
		mux.Handle("GET "+mount.prefix+"/places/search", mount.wrap(s.apiSearch))
		mux.Handle("GET "+mount.prefix+"/places/in-bbox", mount.wrap(s.apiInBBox))
		mux.Handle("GET "+mount.prefix+"/places/{id}", mount.wrap(s.apiPlace))
		mux.Handle("GET "+mount.prefix+"/categories", mount.wrap(s.apiCategories))
		mux.Handle("POST "+mount.prefix+"/places/search/live", mount.wrap(mount.post(s.apiLiveSearch)))
		mux.Handle("GET "+mount.prefix+"/events", mount.wrap(s.events(mount.web)))
		mux.Handle("GET "+mount.prefix+"/sync", mount.wrap(s.apiSync))
		mux.Handle("GET "+mount.prefix+"/areas", mount.wrap(s.apiAreas))
		mux.Handle("GET "+mount.prefix+"/regions", mount.wrap(s.apiRegions))
		mux.Handle("POST "+mount.prefix+"/regions", mount.wrap(mount.post(s.apiAddRegion)))
		mux.Handle("GET "+mount.prefix+"/regions/{id}", mount.wrap(s.apiRegion))
		mux.Handle("DELETE "+mount.prefix+"/regions/{id}", mount.wrap(mount.post(s.apiDeleteRegion)))
		mux.Handle("GET "+mount.prefix+"/regions/{id}/places", mount.wrap(s.apiRegionPlaces))
		mux.Handle("GET "+mount.prefix+"/meshtastic/nodes", mount.wrap(s.apiMeshNodes))
		mux.Handle("GET "+mount.prefix+"/meshtastic/nodes/{id}", mount.wrap(s.apiMeshNode))
		s.contribRoutes(mux, mount.prefix, mount.wrap, mount.post)
		s.listRoutes(mux, mount.prefix, mount.wrap, mount.post)
		s.cyclingRoutes(mux, mount.prefix, mount.wrap, mount.post)
		s.directionRoutes(mux, mount.prefix, mount.wrap, mount.post)
		s.transitRoutes(mux, mount.prefix, mount.wrap, mount.post)
		s.addressRoutes(mux, mount.prefix, mount.wrap)
	}
	mux.Handle("POST /web/api/v1/view", web(s.sameOrigin(s.apiView)))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { jsonError(w, http.StatusNotFound, "no such endpoint") })

	// Portal.
	mux.Handle("GET /{$}", s.sessionAuth(s.pageHome))
	mux.Handle("GET /map", s.sessionAuth(s.pageMap))
	s.adminRoutes(mux)
	mux.Handle("POST /tokens", s.sessionAuth(s.sameOrigin(s.createToken)))
	mux.Handle("POST /tokens/{id}/revoke", s.sessionAuth(s.sameOrigin(s.revokeToken)))
	mux.Handle("GET /download/openplaces.apk", s.sessionAuth(func(w http.ResponseWriter, r *http.Request, _ string) { s.serveAPK(w, r) }))
	static, _ := fs.Sub(assets, "static")
	version := versionOf(static)
	mux.Handle("GET /static/", s.sessionAuth(func(w http.ResponseWriter, r *http.Request, _ string) {
		// Asked for every time, so a page never mixes scripts of two versions; mostly answered with a 304.
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("ETag", version)
		http.StripPrefix("/static/", http.FileServerFS(static)).ServeHTTP(w, r)
	}))
	return securityHeaders(mux)
}

// versionOf makes an ETag for all files of a built-in folder together.
func versionOf(files fs.FS) string {
	h := sha256.New()
	fs.WalkDir(files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(files, path)
		fmt.Fprintf(h, "%s %d ", path, len(b))
		h.Write(b)
		return err
	})
	return fmt.Sprintf(`"%x"`, h.Sum(nil)[:12])
}

func securityHeaders(next http.Handler) http.Handler {
	csp := strings.Join([]string{
		"default-src 'self'", "script-src 'self'", "style-src 'self'",
		"img-src 'self' data: blob: https:", "connect-src 'self' https:", "worker-src 'self' blob:",
		"child-src blob:", "font-src 'self'", "object-src 'none'", "base-uri 'none'",
		"form-action 'self'", "frame-ancestors 'none'",
	}, "; ")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		// same-origin, not no-referrer: under no-referrer browsers send "Origin: null" on
		// form posts, which the cross-site check must refuse. Other hosts still get no referrer.
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", "geolocation=(self), camera=(), microphone=()")
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------- auth

// sessionAuth trusts the signed-in user header only on requests that come from
// one of the configured sign-in proxies; anything else is refused.
func (s *Server) sessionAuth(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.proxies.allowed(r.RemoteAddr) {
			http.Error(w, "OpenPlaces must be reached through its sign-in proxy.", http.StatusForbidden)
			return
		}
		user := strings.TrimSpace(r.Header.Get(s.cfg.UserHeader))
		if user == "" || len(user) > 200 {
			http.Error(w, "Not signed in.", http.StatusUnauthorized)
			return
		}
		h(w, s.withAdmin(r), user)
	})
}

func (s *Server) tokenAuth(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plain, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			jsonError(w, http.StatusUnauthorized, "missing device token")
			return
		}
		t, err := s.st.CheckToken(r.Context(), strings.TrimSpace(plain))
		if errors.Is(err, store.ErrNotFound) {
			jsonError(w, http.StatusUnauthorized, "unknown or revoked device token")
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		if wait := s.limiter.take(t.ID); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			jsonError(w, http.StatusTooManyRequests, "too many requests")
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), tokenKey{}, t))
		h(w, r, t.User)
	})
}

type tokenKey struct{}

// sameOrigin blocks cross-site form posts (CSRF): the browser's Origin header
// must be this site's public origin.
func (s *Server) sameOrigin(h handler) handler {
	want, _ := url.Parse(s.cfg.PublicURL)
	wantOrigin := want.Scheme + "://" + want.Host
	return func(w http.ResponseWriter, r *http.Request, user string) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			if ref, err := url.Parse(r.Header.Get("Referer")); err == nil && ref.Host != "" {
				origin = ref.Scheme + "://" + ref.Host
			}
		}
		if origin != wantOrigin {
			http.Error(w, "Cross-site request refused.", http.StatusForbidden)
			return
		}
		h(w, r, user)
	}
}

type proxyAllowList struct {
	nets   []*net.IPNet
	hosts  []string
	lookup func(ctx context.Context, host string) ([]string, error)
	mu     sync.Mutex
	ips    map[string]bool
	at     time.Time
}

func newProxyAllowList(entries []string) *proxyAllowList {
	p := &proxyAllowList{lookup: net.DefaultResolver.LookupHost}
	for _, e := range entries {
		if _, n, err := net.ParseCIDR(e); err == nil {
			p.nets = append(p.nets, n)
		} else if ip := net.ParseIP(e); ip != nil {
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			p.nets = append(p.nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		} else {
			p.hosts = append(p.hosts, e)
		}
	}
	return p
}

func (p *proxyAllowList) allowed(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, n := range p.nets {
		if n.Contains(ip) {
			return true
		}
	}
	if len(p.hosts) == 0 {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// Container IPs change when the proxy restarts, and another container can get the old one: look
	// again after a minute, and on a miss after 5 s.
	if age := time.Since(p.at); age > time.Minute || age > 5*time.Second && !p.ips[ip.String()] {
		p.ips = map[string]bool{}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for _, h := range p.hosts {
			addrs, _ := p.lookup(ctx, h)
			for _, a := range addrs {
				if x := net.ParseIP(a); x != nil {
					p.ips[x.String()] = true
				}
			}
		}
		p.at = time.Now()
	}
	return p.ips[ip.String()]
}

// limiter is a per-token token bucket.
type limiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	buckets map[int64]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newLimiter(perSecond, burst float64) *limiter {
	return &limiter{rate: perSecond, burst: burst, buckets: map[int64]*bucket{}}
}

// take spends one request; it returns how long to wait if the bucket is empty.
func (l *limiter) take(id int64) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b := l.buckets[id]
	if b == nil {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[id] = b
	}
	b.tokens = math.Min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens < 1 {
		return time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
	}
	b.tokens--
	return 0
}

// ---------------------------------------------------------------- API handlers

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func jsonError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func serverError(w http.ResponseWriter, err error) {
	log.Printf("error: %v", err)
	jsonError(w, http.StatusInternalServerError, "server error")
}

func (s *Server) apiMe(w http.ResponseWriter, r *http.Request, user string) {
	t, _ := r.Context().Value(tokenKey{}).(store.Token)
	writeJSON(w, map[string]string{"user": user, "tokenName": t.Name})
}

type apkInfo struct {
	VersionName string `json:"versionName"`
	VersionCode int    `json:"versionCode"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	CertSHA256  string `json:"certSha256,omitempty"`
	BuiltAt     string `json:"builtAt,omitempty"`
}

func (s *Server) apkPaths() (apk, info string) {
	d := filepath.Join(s.cfg.DataDir, "downloads")
	return filepath.Join(d, "openplaces.apk"), filepath.Join(d, "info.json")
}

func (s *Server) readAPKInfo() *apkInfo {
	apk, infoPath := s.apkPaths()
	if _, err := os.Stat(apk); err != nil {
		return nil
	}
	b, err := os.ReadFile(infoPath)
	if err != nil {
		return nil
	}
	var i apkInfo
	if json.Unmarshal(b, &i) != nil || i.VersionCode == 0 {
		return nil
	}
	return &i
}

func (s *Server) apiConfig(prefix string) handler {
	return func(w http.ResponseWriter, r *http.Request, _ string) {
		st, err := s.st.Stats(r.Context())
		if err != nil {
			serverError(w, err)
			return
		}
		center := s.cfg.DefaultCenter
		if center == nil {
			center = s.st.Centroid(r.Context())
		}
		type latLon struct {
			Lat float64 `json:"lat"`
			Lon float64 `json:"lon"`
		}
		type app struct {
			apkInfo
			DownloadPath string `json:"downloadPath"`
		}
		out := map[string]any{
			"name": "OpenPlaces", "mapStyleUrl": s.cfg.MapStyleURL, "looks": s.cfg.Looks, "defaultZoom": s.cfg.DefaultZoom,
			"placeCount": st.Places, "attribution": s.cfg.Attribution, "defaultCenter": latLon{center[0], center[1]}, "app": nil,
		}
		s.directionConfig(r.Context(), prefix, out)
		s.addressConfig(r.Context(), out)
		out["sync"] = map[string]int{"places": st.Places}
		if s.areas != nil {
			out["areas"] = map[string]string{"credit": areas.Credit}
		}
		if i := s.readAPKInfo(); i != nil {
			out["app"] = app{*i, "/api/v1/app/apk"}
		}
		writeJSON(w, out)
	}
}

func (s *Server) serveAPK(w http.ResponseWriter, r *http.Request) {
	apk, _ := s.apkPaths()
	f, err := os.Open(apk)
	if err != nil {
		jsonError(w, http.StatusNotFound, "no app published yet")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		serverError(w, err)
		return
	}
	name := "OpenPlaces.apk"
	if i := s.readAPKInfo(); i != nil {
		name = "OpenPlaces-" + i.VersionName + ".apk"
	}
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func intParam(r *http.Request, name string, def, min, max int) (int, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("%s must be %d-%d", name, min, max)
	}
	return n, nil
}

func parseBBox(v string) (*store.BBox, error) {
	parts := strings.Split(v, ",")
	if len(parts) != 4 {
		return nil, errors.New("bbox must be minLon,minLat,maxLon,maxLat")
	}
	var f [4]float64
	for i, p := range parts {
		x, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, errors.New("bbox must be minLon,minLat,maxLon,maxLat")
		}
		f[i] = x
	}
	b := store.BBox{MinLon: f[0], MinLat: f[1], MaxLon: f[2], MaxLat: f[3]}
	if b.MinLon > b.MaxLon || b.MinLat > b.MaxLat || b.MinLat < -90 || b.MaxLat > 90 || b.MinLon < -180 || b.MaxLon > 180 {
		return nil, errors.New("bbox is out of range or inverted")
	}
	return &b, nil
}

func (s *Server) apiSearch(w http.ResponseWriter, r *http.Request, _ string) {
	q := r.URL.Query()
	text := strings.TrimSpace(q.Get("q"))
	if text == "" || len([]rune(text)) > 200 {
		jsonError(w, http.StatusBadRequest, "q must be 1-200 characters")
		return
	}
	limit, err := intParam(r, "limit", 20, 1, 100)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	sp := store.SearchParams{Text: text, Limit: limit}
	if q.Get("lat") != "" || q.Get("lon") != "" {
		lat, lon, ok := parsePair(q.Get("lat") + "," + q.Get("lon"))
		if !ok {
			jsonError(w, http.StatusBadRequest, "lat and lon must be valid coordinates")
			return
		}
		sp.Near = &[2]float64{lat, lon}
	}
	if v := q.Get("bbox"); v != "" {
		if sp.BBox, err = parseBBox(v); err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	places, err := s.st.Search(r.Context(), sp)
	if err != nil {
		serverError(w, err)
		return
	}
	if sp.Near != nil && sp.BBox == nil {
		before, err := s.col.Remembered(r.Context(), text, sp.Near[0], sp.Near[1])
		if err != nil {
			serverError(w, err)
			return
		}
		seen := map[int64]bool{}
		for _, p := range before {
			seen[p.ID] = true
		}
		places = append(before, slices.DeleteFunc(places, func(p store.Summary) bool { return seen[p.ID] })...)
		places = places[:min(len(places), limit)]
	}
	writeJSON(w, map[string]any{"places": places})
}

func (s *Server) apiInBBox(w http.ResponseWriter, r *http.Request, _ string) {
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
	cat := strings.TrimSpace(r.URL.Query().Get("category"))
	if len(cat) > 100 {
		jsonError(w, http.StatusBadRequest, "category is too long")
		return
	}
	places, truncated, err := s.st.InBBox(r.Context(), *b, cat, limit)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"places": places, "truncated": truncated})
}

func (s *Server) apiPlace(w http.ResponseWriter, r *http.Request, _ string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		jsonError(w, http.StatusBadRequest, "id must be a positive integer")
		return
	}
	p, err := s.st.Get(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		jsonError(w, http.StatusNotFound, "no such place")
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, p)
}

func (s *Server) apiCategories(w http.ResponseWriter, r *http.Request, _ string) {
	limit, err := intParam(r, "limit", 30, 1, 100)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	cats, err := s.st.Categories(r.Context(), limit)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, map[string]any{"categories": cats})
}
