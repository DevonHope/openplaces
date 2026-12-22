package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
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
	key     atomic.Pointer[string] // nil without one
	monthly int
	address string
	http    *http.Client
	users   *limiter
	logged  atomic.Int64 // when a refusal was last logged
}

var hereKey = regexp.MustCompile(`^[A-Za-z0-9_-]{20,100}$`)

func trafficFromEnv(c *Config) error {
	n, err := strconv.Atoi(env("HERE_TILES_PER_MONTH", "29000"))
	if err != nil || n < 0 {
		return errors.New("HERE_TILES_PER_MONTH must be a number")
	}
	c.HereTiles = n
	return nil
}

func newTrafficColours(c Config) *trafficColours {
	return &trafficColours{monthly: c.HereTiles, address: "https://traffic.maps.hereapi.com", users: newLimiter(5, 150),
		http: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// use takes a new key, or none when it is "".
func (t *trafficColours) use(key string) {
	if key == "" {
		t.key.Store(nil)
	} else {
		t.key.Store(&key)
	}
}

// try asks HERE for one picture, to see whether key works.
func (t *trafficColours) try(ctx context.Context, key string) error {
	if !hereKey.MatchString(key) {
		return errors.New("that doesn't look like a HERE API key: they have about 43 letters, digits, - and _")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/v3/flow/mc/10/301/384/png8?size=512&style=explore.day&apiKey=%s", t.address, key), nil)
	if err != nil {
		return errors.New("bad request")
	}
	res, err := t.http.Do(req)
	if err != nil {
		return errors.New("HERE can't be reached right now, so the key was not saved") // err holds the key
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("HERE refuses this key. A new one can take a few minutes to work")
	}
	return fmt.Errorf("HERE answered %d, so the key was not saved", res.StatusCode)
}

var maxAge = regexp.MustCompile(`(?:^|[\s,])max-age=(\d{1,6})(?:$|[\s,])`)
var noStore = regexp.MustCompile(`no-store|no-cache`)

func (s *Server) apiTrafficTile(w http.ResponseWriter, r *http.Request, user string) {
	t := s.colours
	key := t.key.Load()
	if key == nil {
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
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, fmt.Sprintf("%s/v3/flow/mc/%d/%d/%d/png8?size=512&style=explore.day&apiKey=%s", t.address, z, x, y, *key), nil)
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
