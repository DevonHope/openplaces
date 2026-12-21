// Package live knows which maps are open and where they look, so that a source without push
// is asked once for everybody and only while somebody looks, and tells those maps when
// something in their view changed.
package live

import (
	"errors"
	"strings"
	"sync"
	"time"

	"openplaces/internal/store"
)

const (
	grace      = 45 * time.Second // a view outlives its event stream this long, so a reconnect goes unnoticed
	pushEvery  = 10 * time.Second
	maxViews   = 500
	maxPerUser = 20
)

var ErrBusy = errors.New("too many open maps")

// View is what one client looks at. It is not changed once made.
type View struct {
	key   string
	Box   store.BBox
	Also  []string // things it follows wherever they are, such as the one whose details are open
	until time.Time
}

// Views are the open maps of one layer. E is its news; several pieces are merged while a client waits.
type Views[E any] struct {
	merge func(old, new E) E
	mu    sync.Mutex
	open  map[string]*View // by user and client id
	subs  map[*sub[E]]bool
}

type sub[E any] struct {
	key     string
	ch      chan E
	pending *E
	due     time.Time // when a timer sends what is pending; zero: none runs
	last    time.Time
}

func New[E any](merge func(old, new E) E) *Views[E] {
	return &Views[E]{merge: merge, open: map[string]*View{}, subs: map[*sub[E]]bool{}}
}

func key(user, client string) string { return user + "\x00" + client }

// Subscribe delivers news about the view that the same user's client set.
func (s *Views[E]) Subscribe(user, client string) (<-chan E, func()) {
	n := &sub[E]{key: key(user, client), ch: make(chan E, 1)}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.subs[n] = true
	return n.ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs, n)
		if v := s.open[n.key]; v != nil {
			w := *v
			w.until = time.Now().Add(grace)
			s.open[n.key] = &w
		}
	}
}

// Set says what a client looks at now.
func (s *Views[E]) Set(user, client string, box store.BBox, also []string) (*View, error) {
	v := &View{key: key(user, client), Box: box, Also: also, until: time.Now().Add(grace)}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropLapsed()
	mine := 0
	for k := range s.open {
		if strings.HasPrefix(k, key(user, "")) {
			mine++
		}
	}
	if s.open[v.key] == nil && (len(s.open) >= maxViews || mine >= maxPerUser) {
		return nil, ErrBusy
	}
	s.open[v.key] = v
	return v, nil
}

// Drop ends a client's interest.
func (s *Views[E]) Drop(user, client string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.open, key(user, client))
}

func (s *Views[E]) dropLapsed() { // needs s.mu
	now := time.Now()
	connected := map[string]bool{}
	for n := range s.subs {
		connected[n.key] = true
	}
	for k, v := range s.open {
		if !connected[k] && now.After(v.until) {
			delete(s.open, k)
		}
	}
}

// Open lists the views somebody has now.
func (s *Views[E]) Open() []*View {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropLapsed()
	out := make([]*View, 0, len(s.open))
	for _, v := range s.open {
		out = append(out, v)
	}
	return out
}

// Notify sends news to a view's client, at most every few seconds unless somebody waits for it.
func (s *Views[E]) Notify(v *View, e E, soon bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for n := range s.subs {
		if n.key != v.key {
			continue
		}
		if n.pending != nil {
			e = s.merge(*n.pending, e)
		}
		n.pending = &e
		at := time.Now().Add(time.Second)
		if next := n.last.Add(pushEvery); !soon && next.After(at) {
			at = next
		}
		if !n.due.IsZero() && !at.Before(n.due) {
			continue
		}
		n.due = at
		time.AfterFunc(time.Until(at), func() { s.send(n) })
	}
}

func (s *Views[E]) send(n *sub[E]) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n.due = time.Time{}
	if n.pending == nil { // an earlier timer sent it
		return
	}
	select {
	case n.ch <- *n.pending:
		n.pending, n.last = nil, time.Now()
	default: // the page is behind; what is pending goes with the next one
	}
}
