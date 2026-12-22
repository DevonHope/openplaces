package scrape

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWorkerOverSocket(t *testing.T) {
	dir := t.TempDir()
	// Stands in for the scraper: prints its input file.
	bin := filepath.Join(dir, "fake")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat \"$2\"\necho \"$@ {}\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "s", "c.sock")
	c := NewClient(sock)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := c.Run(ctx, Job{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no worker: %v", err)
	}
	go Serve(ctx, sock, bin)
	for i := 0; !c.Available(ctx); i++ {
		if i > 100 {
			t.Fatal("worker never came up")
		}
		time.Sleep(20 * time.Millisecond)
	}
	out, err := c.Run(ctx, Job{Inputs: []string{"ramen", "pizza"}, Lat: 51.5, Lon: -0.12, Zoom: 14, Pages: 1})
	if err != nil || !strings.HasPrefix(string(out), "ramen #!#0\npizza #!#1\n") || !strings.Contains(string(out), "-geo 51.500000,-0.120000") {
		t.Fatalf("%q %v", out, err)
	}
	for _, bad := range []Job{
		{Inputs: []string{"a\nb"}, Zoom: 14, Pages: 1},
		{Inputs: []string{"https://www.google.com/maps/search/x"}, Zoom: 14, Pages: 1},
		{Inputs: []string{"https://internal.example.org/"}, Detailed: true},
		{Inputs: []string{"ok"}, Zoom: 99, Pages: 1},
	} {
		if _, err := c.Run(ctx, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestPrivateJobsLeaveNoTrace(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "fake")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat \"$2\" >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, private := range []bool{true, false} {
		_, err := run(context.Background(), bin, Job{Inputs: []string{"secret wish"}, Zoom: 14, Pages: 1, Private: private})
		if err == nil || strings.Contains(err.Error(), "secret wish") == private {
			t.Errorf("private %v: %v", private, err)
		}
	}
}
