package address

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	fileName   = "addresses.db"
	closeAfter = time.Minute // a replaced file stays open this long, for searches that use it
)

// Service answers from the address file, and moves to a new one when the owner's commands
// made it. What people look up is neither logged nor kept.
type Service struct {
	path string

	mu      sync.Mutex
	ix      *index
	stamp   stamp
	loading chan struct{} // closed when done
	failed  stamp         // a file that could not be opened, so that it is reported once
}

type stamp struct {
	at   time.Time
	size int64
}

// New makes the service for the files in dir.
func New(dir string) *Service { return &Service{path: filepath.Join(dir, fileName)} }

// Start opens the file ahead of the first search.
func (s *Service) Start(ctx context.Context) { go s.current(ctx) }

// current is the newest index. While a new file is being opened, the old one still answers.
// nil means this server has no addresses.
func (s *Service) current(ctx context.Context) *index {
	info, err := os.Stat(s.path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("addresses: %v", err)
		}
		return nil
	}
	now := stamp{info.ModTime(), info.Size()}
	s.mu.Lock()
	if s.ix != nil && now == s.stamp || now == s.failed {
		defer s.mu.Unlock()
		return s.ix
	}
	if s.loading == nil {
		s.loading = make(chan struct{})
		go s.load(now)
	}
	old, wait := s.ix, s.loading
	s.mu.Unlock()
	if old != nil {
		return old
	}
	select {
	case <-wait:
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.ix
	case <-ctx.Done():
		return nil
	}
}

func (s *Service) load(at stamp) {
	ix, err := open(context.Background(), s.path)
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.loading)
	s.loading = nil
	if err != nil {
		log.Printf("addresses: %v", err)
		s.failed = at
		return
	}
	if old := s.ix; old != nil {
		time.AfterFunc(closeAfter, old.close)
	}
	s.ix, s.stamp = ix, at
}

// Available tells whether this server knows any addresses.
func (s *Service) Available(ctx context.Context) bool { return s.current(ctx) != nil }

// Credits lists the sources, and how many addresses there are.
func (s *Service) Credits(ctx context.Context) ([]Credit, int) {
	ix := s.current(ctx)
	if ix == nil {
		return []Credit{}, 0
	}
	return ix.sources, ix.built.Houses
}

// ErrNone says that nothing was imported.
var ErrNone = errors.New("this server has no addresses")

// Search looks for a text.
func (s *Service) Search(ctx context.Context, q Query) (Answer, error) {
	ix := s.current(ctx)
	if ix == nil {
		return Answer{}, ErrNone
	}
	return ix.Search(ctx, q)
}

// Reverse finds the address at a point; nil when there is none near.
func (s *Service) Reverse(ctx context.Context, lat, lon float64) (*Result, error) {
	ix := s.current(ctx)
	if ix == nil {
		return nil, ErrNone
	}
	return ix.Reverse(ctx, lat, lon)
}
