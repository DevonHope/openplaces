// Package routing finds routes with Valhalla, a router that runs in its own container
// (openplaces-routing), and writes road closures into the traffic file it reads.
package routing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
)

var ErrUnavailable = errors.New("directions are not available right now")

// NoRoute says in plain words why there is no route.
type NoRoute string

func (e NoRoute) Error() string { return string(e) }

const (
	timeLimit   = 25 * time.Second // shorter than the router keeps an old graph after switching (serve.sh)
	answerLimit = 48 << 20
	atOnce      = 4 // requests the router works on at the same time
)

// Router talks to the router container. Which port it answers on, and which road data it
// uses, is in active.json in dir, the folder both containers share.
type Router struct {
	dir, host string
	http      *http.Client
	slots     chan struct{}

	mu      sync.Mutex
	alive   bool
	checked time.Time
}

func New(dir, host string) *Router {
	return &Router{dir: dir, host: host, slots: make(chan struct{}, atOnce), http: &http.Client{
		Transport:     &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext, MaxIdleConnsPerHost: atOnce, IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type active struct {
	Graph string
	Port  int
}

var graphName = regexp.MustCompile(`^[0-9A-Za-z]{1,40}$`)

func (r *Router) active() (active, error) {
	var a active
	b, err := os.ReadFile(filepath.Join(r.dir, "active.json"))
	if err == nil {
		err = json.Unmarshal(b, &a)
	}
	if err != nil || !graphName.MatchString(a.Graph) || a.Port < 1 || a.Port > 65535 {
		return active{}, ErrUnavailable
	}
	return a, nil
}

// Graph names the road data in use. Road ids are only valid for one graph.
func (r *Router) Graph() string {
	a, _ := r.active()
	return a.Graph
}

// Available tells whether the router answers; the answer is remembered for a moment.
func (r *Router) Available(ctx context.Context) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.checked) < 10*time.Second {
		return r.alive
	}
	a, err := r.active()
	if err == nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		err = r.post(ctx, a, "/status", struct{}{}, nil)
	}
	r.alive, r.checked = err == nil, time.Now()
	return r.alive
}

// call waits for a free slot, so that a few long routes can't pile up.
func (r *Router) call(ctx context.Context, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeLimit)
	defer cancel()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return ErrUnavailable
	}
	a, err := r.active()
	if err != nil {
		return err
	}
	return r.post(ctx, a, path, in, out)
}

// valhallaError is what the router says when it can't answer.
type valhallaError struct {
	Code int `json:"error_code"`
}

func (e valhallaError) Error() string { return fmt.Sprintf("router error %d", e.Code) }

// post never puts what was asked into an error: it says where somebody goes.
func (r *Router) post(ctx context.Context, a active, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+net.JoinHostPort(r.host, strconv.Itoa(a.Port))+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := r.http.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, answerLimit+1))
	if err != nil || len(b) > answerLimit {
		return ErrUnavailable
	}
	if res.StatusCode != http.StatusOK {
		var e valhallaError
		if json.Unmarshal(b, &e) == nil && e.Code != 0 {
			return e
		}
		return ErrUnavailable
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}
