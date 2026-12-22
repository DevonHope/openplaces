package jobs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openplaces/internal/store"
)

func TestDueAtNight(t *testing.T) {
	at := func(s string) time.Time { x, _ := time.Parse("2006-01-02 15:04", s); return x }
	day := 24 * time.Hour
	for _, c := range []struct{ last, now, want string }{
		{"2026-05-01 05:01", "2026-05-01 12:00", "2026-05-02 05:00"},
		{"2026-05-01 14:00", "2026-05-01 15:00", "2026-05-02 05:00"}, // asked for by day: the next night again
		{"2026-05-01 21:00", "2026-05-01 22:00", "2026-05-02 05:00"},
		{"2026-05-01 05:01", "2026-05-02 05:00", "2026-05-02 05:00"},
		{"2026-05-01 05:01", "2026-05-04 09:00", "2026-05-04 09:00"}, // nights missed: now
	} {
		if got := due(at(c.last), day, at(c.now)); !got.Equal(at(c.want)) {
			t.Errorf("last %s, now %s: %s, want %s", c.last, c.now, got, c.want)
		}
	}
}

func TestAskedJobRunsAndIsRemembered(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	news := make(chan struct{}, 20)
	k, err := New(st, dir, func() { news <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}
	k.program = filepath.Join(dir, "fake")
	os.WriteFile(k.program, []byte("#!/bin/sh\necho did \"$@\"\n[ \"$1\" != osm-refresh ]\n"), 0o755)
	yes := func(context.Context) (bool, error) { return true, nil }
	k.jobs[0].Wanted, k.jobs[1].Wanted = yes, yes
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	k.Start(ctx)
	if k.Ask("rm") != ErrUnknown || k.Ask("trips") != ErrUnknown {
		t.Error("unknown jobs must be refused")
	}
	if k.Ask("transit") != nil || k.Ask("osm") != nil {
		t.Fatal("refused")
	}
	for end := time.After(10 * time.Second); ; {
		l, err := k.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if l[0].State == "ok" && l[1].State == "failed" {
			if !strings.Contains(l[0].Log, "did transit refresh -force") || l[1].Next.Sub(l[1].At) != retry {
				t.Errorf("%+v", l)
			}
			break
		}
		select {
		case <-news:
			select {
			case k.wake <- struct{}{}:
			default:
			}
		case <-end:
			t.Fatalf("never done: %+v", l)
		}
	}
}

func TestBuildersAreShownAndAsked(t *testing.T) {
	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "t.db"))
	defer st.Close()
	k, _ := New(st, dir, func() {})
	if l, err := k.List(context.Background()); err != nil || len(l) != 0 {
		t.Fatalf("nothing is set up here: %+v %v", l, err)
	}
	os.Mkdir(filepath.Join(dir, "routing"), 0o755)
	os.WriteFile(filepath.Join(dir, "routing", "build.json"), []byte(`{"state":"ok","at":1797000000}`), 0o644)
	if err := k.Ask("routing"); err != nil {
		t.Fatal(err)
	}
	if l, _ := k.List(context.Background()); len(l) != 1 || l[0].State != "waiting" {
		t.Errorf("%+v", l)
	}
}

func TestFailuresWaitLonger(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	k, err := New(st, dir, func() {})
	if err != nil {
		t.Fatal(err)
	}
	k.jobs[1].Wanted = func(context.Context) (bool, error) { return true, nil }
	at := time.Unix(1797000000, 0)
	for _, want := range []time.Duration{3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour, 24 * time.Hour} {
		if err := st.SetJobRun(context.Background(), k.jobs[1].Name, store.JobRun{Started: at, Finished: at}); err != nil {
			t.Fatal(err)
		}
		l, err := k.List(context.Background())
		if err != nil || len(l) != 1 || !l[0].Next.Equal(at.Add(want)) {
			t.Errorf("want %s: %+v %v", want, l, err)
		}
	}
}
