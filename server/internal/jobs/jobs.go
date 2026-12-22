// Package jobs keeps the server's data fresh: it runs the refresh commands at night, one at a
// time, each as a process of its own so that its memory is given back, and it shows what the
// containers that build road and trip data are doing.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"openplaces/internal/address"
	"openplaces/internal/store"
)

// Night is the hour of the day, on the server's clock, at which jobs run.
const Night = 5

const (
	retry   = 3 * time.Hour // after a failure; doubles each time, up to a day
	limit   = 3 * time.Hour // for one run
	keepLog = 6000          // bytes, from the end
)

// Job is a command of this program.
type Job struct {
	Name, Title, About string
	Every              time.Duration
	Args, Forced       []string // Forced when a person asks for it
	Wanted             func(context.Context) (bool, error)
}

// Builder is a container that works by itself in a folder it shares with this server
// (deploy/*/watch.sh). It starts when it finds build.request there.
type Builder struct{ Name, Title, About, Dir string }

type Keeper struct {
	st       *store.Store
	jobs     []Job
	builders []Builder
	program  string
	changed  func()
	now      func() time.Time

	mu      sync.Mutex
	running string
	since   time.Time
	asked   []string
	wake    chan struct{}
}

// New makes a keeper; changed is called whenever there is something new to show.
func New(st *store.Store, dataDir string, changed func()) (*Keeper, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	day := 24 * time.Hour
	return &Keeper{st: st, program: program, changed: changed, now: time.Now, wake: make(chan struct{}, 1),
		jobs: []Job{
			{"transit", "Transit timetables", "Checks every agency for a new timetable. Trip planning follows by itself.", day,
				[]string{"transit", "refresh"}, []string{"transit", "refresh", "-force"},
				func(ctx context.Context) (bool, error) { f, err := st.TransitFeeds(ctx); return len(f) > 0, err }},
			{"osm", "OpenStreetMap places and bike lanes", "Fetches the latest extract and updates what changed.", 30 * day,
				[]string{"osm-refresh"}, []string{"osm-refresh"},
				func(ctx context.Context) (bool, error) { a, err := st.OSMAreas(ctx); return len(a) > 0, err }},
			{"addresses", "Street addresses", "Asks each publisher for a newer address list.", 30 * day,
				[]string{"addresses", "refresh"}, []string{"addresses", "refresh"},
				func(context.Context) (bool, error) {
					a, err := (&address.Keeper{Dir: filepath.Join(dataDir, "addresses")}).Sources()
					return len(a) > 0, err
				}},
		},
		builders: []Builder{
			{"routing", "Roads for directions", "Checks monthly for new road data and rebuilds what changed.", filepath.Join(dataDir, "routing")},
			{"trips", "Trip planning by public transit", "Rebuilds when timetables or roads changed.", filepath.Join(dataDir, "trips")},
		}}, nil
}

// due is when a job should run next: at night, once Every has passed since the last run.
func due(last time.Time, every time.Duration, now time.Time) time.Time {
	from := last.Add(every - 20*time.Hour)
	if from.Before(now.Add(-24 * time.Hour)) {
		return now // a night was missed, or it never ran
	}
	t := time.Date(from.Year(), from.Month(), from.Day(), Night, 0, 0, 0, now.Location())
	if t.Before(from) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

func (k *Keeper) next(ctx context.Context, j Job) (time.Time, error) {
	last, err := k.st.JobRun(ctx, j.Name)
	if err != nil {
		return time.Time{}, err
	}
	if !last.OK && !last.Finished.IsZero() {
		return last.Finished.Add(min(24*time.Hour, retry<<min(max(last.Failures-1, 0), 3))), nil
	}
	return due(last.Finished, j.Every, k.now()), nil
}

// Start runs jobs until ctx ends.
func (k *Keeper) Start(ctx context.Context) {
	go func() {
		seen := k.builderState()
		// A short while after the start, so that a missed night doesn't slow it down.
		wait := 5 * time.Minute
		tick := time.NewTicker(15 * time.Second) // looks at two small local files
		defer tick.Stop()
		at := k.now().Add(wait)
		for {
			select {
			case <-ctx.Done():
				return
			case <-k.wake:
			case <-tick.C:
				if s := k.builderState(); s != seen {
					seen = s
					k.changed()
				}
			}
			if j, forced, ok := k.pick(ctx, k.now().After(at)); ok {
				k.run(ctx, j, forced)
			}
		}
	}()
}

// pick chooses what to run now: what somebody asked for, else what is due.
func (k *Keeper) pick(ctx context.Context, settled bool) (j Job, forced, ok bool) {
	k.mu.Lock()
	if len(k.asked) > 0 {
		name := k.asked[0]
		k.asked = k.asked[1:]
		k.mu.Unlock()
		i := slices.IndexFunc(k.jobs, func(j Job) bool { return j.Name == name })
		return k.jobs[i], true, true
	}
	k.mu.Unlock()
	if !settled {
		return Job{}, false, false
	}
	for _, j := range k.jobs {
		at, err := k.next(ctx, j)
		if err == nil && !at.After(k.now()) {
			var wanted bool
			if wanted, err = j.Wanted(ctx); err == nil && wanted {
				return j, false, true
			}
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("jobs: %v", err)
		}
	}
	return Job{}, false, false
}

func (k *Keeper) run(ctx context.Context, j Job, forced bool) {
	r := store.JobRun{Started: k.now()}
	k.mu.Lock()
	k.running, k.since = j.Name, r.Started
	k.mu.Unlock()
	k.changed()
	args := j.Args
	if forced {
		args = j.Forced
	}
	log.Printf("jobs: %s", strings.Join(args, " "))
	c, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(c, k.program, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 20 * time.Second
	out, err := cmd.CombinedOutput()
	r.Finished, r.OK, r.Log = k.now(), err == nil, tail(string(out))
	if err != nil {
		log.Printf("jobs: %s failed: %v", j.Name, err)
	}
	if ctx.Err() == nil { // a run cut short by a restart doesn't count
		if err := k.st.SetJobRun(ctx, j.Name, r); err != nil {
			log.Printf("jobs: %v", err)
		}
	}
	k.mu.Lock()
	k.running = ""
	k.mu.Unlock()
	k.changed()
}

func tail(s string) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "")
	if len(s) > keepLog {
		s = s[len(s)-keepLog:]
		if _, rest, ok := strings.Cut(s, "\n"); ok {
			s = rest
		}
	}
	return s
}

// ErrUnknown means there is no such job here.
var ErrUnknown = errors.New("no such job")

// Ask starts a job as soon as the running one is done.
func (k *Keeper) Ask(name string) error {
	for _, b := range k.builders {
		if b.Name == name {
			if _, ok := b.state(); !ok {
				return ErrUnknown
			}
			return os.WriteFile(filepath.Join(b.Dir, "build.request"), nil, 0o644)
		}
	}
	if !slices.ContainsFunc(k.jobs, func(j Job) bool { return j.Name == name }) {
		return ErrUnknown
	}
	k.mu.Lock()
	if k.running != name && !slices.Contains(k.asked, name) {
		k.asked = append(k.asked, name)
	}
	k.mu.Unlock()
	select {
	case k.wake <- struct{}{}:
	default:
	}
	return nil
}

// Status is a job or builder as the admin page shows it.
type Status struct {
	Name, Title, About string
	State              string // running, waiting, ok, failed or never
	At, Next           time.Time
	Log                string
}

type builderFile struct {
	State string `json:"state"`
	At    int64  `json:"at"`
}

// state is false when the builder's container isn't part of this server.
func (b Builder) state() (builderFile, bool) {
	var f builderFile
	raw, err := os.ReadFile(filepath.Join(b.Dir, "build.json"))
	return f, err == nil && json.Unmarshal(raw, &f) == nil
}

func (k *Keeper) builderState() (s string) {
	for _, b := range k.builders {
		f, _ := b.state()
		s += f.State + time.Unix(f.At, 0).String()
	}
	return s
}

func (k *Keeper) List(ctx context.Context) ([]Status, error) {
	var out []Status
	for _, j := range k.jobs {
		wanted, err := j.Wanted(ctx)
		if err != nil {
			return nil, err
		}
		if !wanted {
			continue
		}
		r, err := k.st.JobRun(ctx, j.Name)
		if err != nil {
			return nil, err
		}
		s := Status{Name: j.Name, Title: j.Title, About: j.About, State: "never", At: r.Finished, Log: r.Log}
		if s.Next, err = k.next(ctx, j); err != nil {
			return nil, err
		}
		if !r.Finished.IsZero() {
			s.State = map[bool]string{true: "ok", false: "failed"}[r.OK]
		}
		k.mu.Lock()
		if k.running == j.Name {
			s.State, s.At = "running", k.since
		} else if slices.Contains(k.asked, j.Name) {
			s.State = "waiting"
		}
		k.mu.Unlock()
		out = append(out, s)
	}
	for _, b := range k.builders {
		if f, ok := b.state(); ok {
			raw, _ := os.ReadFile(filepath.Join(b.Dir, "build.log"))
			s := Status{Name: b.Name, Title: b.Title, About: b.About, State: f.State, At: time.Unix(f.At, 0), Log: tail(string(raw))}
			if _, err := os.Stat(filepath.Join(b.Dir, "build.request")); err == nil && s.State != "running" {
				s.State = "waiting"
			}
			out = append(out, s)
		}
	}
	return out, nil
}
