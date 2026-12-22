package trips

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"openplaces/internal/transit"
)

const hold = 25 * time.Second // shorter than the planner's http_timeout

// Relay hands the live data this server follows to the planner, which can't reach the
// agencies. A request for it is answered when there is something new, so that the planner knows at once
// and asks for nothing in between.
type Relay struct {
	src *transit.Service

	mu       sync.Mutex
	planners map[string]*heard // by instance, a running planner
	moved    chan struct{}     // closed when a planner is done with something
}

type heard struct {
	given map[string]int64 // the round of the last answer, by tag
	knows int64            // the round it works with
	at    time.Time
}

func NewRelay(src *transit.Service) *Relay {
	return &Relay{src: src, planners: map[string]*heard{}, moved: make(chan struct{})}
}

var instanceName = regexp.MustCompile(`^[0-9A-Za-z-]{1,60}$`)

func (r *Relay) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live/{instance}/{tag}", r.live)
	return mux
}

func (r *Relay) live(w http.ResponseWriter, q *http.Request) {
	name, tag := q.PathValue("instance"), q.PathValue("tag")
	id := idOf(tag)
	if !instanceName.MatchString(name) || !transit.ValidID.MatchString(id) {
		http.NotFound(w, q)
		return
	}
	known, seen := r.back(name, tag)
	timeout := time.NewTimer(hold)
	defer timeout.Stop()
	raw, round, turned := r.src.Updates(id)
	for seen && round == known {
		select {
		case <-turned:
			raw, round, turned = r.src.Updates(id)
			continue
		case <-timeout.C:
		case <-q.Context().Done():
			return
		}
		break
	}
	if len(raw) == 0 {
		raw = nothing
	}
	r.mu.Lock()
	if h := r.planners[name]; h != nil {
		h.given[tag] = round
	}
	r.mu.Unlock()
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.Write(raw)
}

// nothing is a GTFS-Realtime message that says nothing: a header with version 2.0.
var nothing = []byte("\x0a\x05\x0a\x032.0")

// back notes that a planner asks again, which it does once it has taken in what it got before.
func (r *Relay) back(name, tag string) (known int64, seen bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	h := r.planners[name]
	if h == nil {
		for n, x := range r.planners { // planners that ended
			if now.Sub(x.at) > 5*time.Minute {
				delete(r.planners, n)
			}
		}
		h = &heard{given: map[string]int64{}, knows: -1}
		r.planners[name] = h
	}
	h.at = now
	if known, seen = h.given[tag]; seen && known > h.knows {
		h.knows = known
		close(r.moved)
		r.moved = make(chan struct{})
	}
	return known, seen
}

// Knows waits until a planner works with the live data of a round, or for as long as ctx allows.
func (r *Relay) Knows(ctx context.Context, instance string, round int64) bool {
	for {
		r.mu.Lock()
		h, moved := r.planners[instance], r.moved
		ok := h != nil && h.knows >= round
		r.mu.Unlock()
		if ok {
			return true
		}
		select {
		case <-moved:
		case <-ctx.Done():
			return false
		}
	}
}

// split takes a name like "tag_id" apart.
func split(s string) (feed, id string) {
	tag, id, _ := strings.Cut(s, "_")
	return idOf(tag), id
}
