package web

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"sync/atomic"
	"time"
)

const (
	trafficMinZoom = 8
	trafficMaxZoom = 17
	trafficService = "here-traffic-tiles"
)

// trafficColours passes on HERE's traffic pictures with the owner's key, which never leaves
// the server. HERE's terms (14 November 2026) allow browsers to keep an answer as long as its
// headers say, but one request may not serve several people, so nothing is kept here.
type trafficColours struct {
	key     string
	monthly int
	address string
	http    *http.Client
	users   *limiter
	logged  atomic.Int64 // when a refusal was last logged
}

var hereKey = regexp.MustCompile(`^[A-Za-z0-9_-]{20,100}$`)

func trafficFromEnv(c *Config) error {
	c.HereKey = os.Getenv("HERE_API_KEY")
	if c.HereKey != "" && !hereKey.MatchString(c.HereKey) {
		return errors.New("HERE_API_KEY doesn't look like a HERE API key")
	}
	n, err := strconv.Atoi(env("HERE_TILES_PER_MONTH", "29000"))
	if err != nil || n < 0 {
		return errors.New("HERE_TILES_PER_MONTH must be a number")
	}
	c.HereTiles = n
	return nil
}

func newTrafficColours(c Config) *trafficColours {
	if c.HereKey == "" {
		return nil
	}
	return &trafficColours{key: c.HereKey, monthly: c.HereTiles, address: "https://traffic.maps.hereapi.com", users: newLimiter(5, 150),
		http: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

var maxAge = regexp.MustCompile(`(?:^|[\s,])max-age=(\d{1,6})(?:$|[\s,])`)
var noStore = regexp.MustCompile(`no-store|no-cache`)

func (s *Server) apiTrafficTile(w http.ResponseWriter, r *http.Request, user string) {
	t := s.colours
	if t == nil {
		jsonError(w, http.StatusNotFound, "this server has no traffic colours")
		return
	}
	z, err1 := strconv.Atoi(r.PathValue("z"))
	x, err2 := strconv.Atoi(r.PathValue("x"))
	y, err3 := strconv.Atoi(r.PathValue("y"))
	if err1 != nil || err2 != nil || err3 != nil || z < trafficMinZoom || z > trafficMaxZoom || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		jsonError(w, http.StatusBadRequest, "no such tile")
		return
	}
	if !userLimit(w, t.users, user) {
		return
	}
	ok, err := s.st.Use(r.Context(), trafficService, t.monthly)
	if err != nil {
		serverError(w, err)
		return
	}
	if !ok {
		w.Header().Set("Cache-Control", "no-store")
		jsonError(w, http.StatusServiceUnavailable, "this month's traffic pictures are used up")
		return
	}
	fail := func(why string) {
		if now := time.Now().Unix(); now-t.logged.Load() > 600 {
			t.logged.Store(now)
			log.Printf("traffic colours: %s", why) // never the error itself: it holds the address with the key
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonError(w, http.StatusBadGateway, "traffic can't be loaded right now")
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, fmt.Sprintf("%s/v3/flow/mc/%d/%d/%d/png8?size=512&style=explore.day&apiKey=%s", t.address, z, x, y, t.key), nil)
	if err != nil {
		fail("bad request")
		return
	}
	req.Header.Set("Accept", "image/png")
	res, err := t.http.Do(req)
	if err != nil {
		if r.Context().Err() == nil {
			fail("HERE can't be reached")
		}
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fail(fmt.Sprintf("HERE answered %d", res.StatusCode))
		return
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil || http.DetectContentType(b) != "image/png" {
		fail("HERE sent no picture")
		return
	}
	age := 120 // when HERE says nothing; its data changes every few minutes
	cc := res.Header.Get("Cache-Control")
	if m := maxAge.FindStringSubmatch(cc); m != nil {
		age, _ = strconv.Atoi(m[1])
	}
	if noStore.MatchString(cc) {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", fmt.Sprintf("private, max-age=%d", age))
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(b)
}
