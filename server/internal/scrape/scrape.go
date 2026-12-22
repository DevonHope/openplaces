// Package scrape runs google-maps-scraper on demand. The worker lives in its own
// container (which may sit on a VPN's network) and is reached over a Unix socket
// on a shared volume, so the web server needs neither Docker nor that network.
package scrape

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// ErrUnavailable means there is no collector to talk to.
var ErrUnavailable = errors.New("no collector is running")

// Job is one scraper run. Each place in the answer carries input_id = the index
// of the line in Inputs that found it.
type Job struct {
	Inputs   []string `json:"inputs"` // search texts, or listing links when Detailed
	Detailed bool     `json:"detailed"`
	Lat      float64  `json:"lat"`
	Lon      float64  `json:"lon"`
	Zoom     int      `json:"zoom"`
	Pages    int      `json:"pages"` // ~20 results each
	Hurry    bool     `json:"hurry"` // someone is waiting: a few requests at once
	// Browse searches in a browser. A search that fits a single listing leads straight to it, and
	// the quick way then finds nothing.
	Browse bool `json:"browse"`
	// Private marks what somebody typed. The scraper's messages can repeat it, so they are dropped.
	Private bool `json:"private"`
}

// CleanQuery makes user text safe as one line of scraper input: no line breaks,
// no "#!#" id marker, and no links (the scraper would open those). "" = refuse.
func CleanQuery(s string) string {
	s = strings.ReplaceAll(s, "#!#", " ")
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '/' || unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
}

func (j Job) validate() error {
	if len(j.Inputs) == 0 || len(j.Inputs) > 50 {
		return errors.New("need 1-50 inputs")
	}
	for _, in := range j.Inputs {
		if j.Detailed {
			if !strings.HasPrefix(in, "https://www.google.com/maps/") || strings.ContainsAny(in, " \r\n") {
				return errors.New("not a listing link")
			}
		} else if in == "" || in != CleanQuery(in) {
			return errors.New("bad search text")
		}
	}
	if j.Lat < -90 || j.Lat > 90 || j.Lon < -180 || j.Lon > 180 || (!j.Detailed && (j.Zoom < 1 || j.Zoom > 21 || j.Pages < 1 || j.Pages > 10)) {
		return errors.New("position, zoom or pages out of range")
	}
	return nil
}

// ---------------------------------------------------------------- client

type Client struct{ http *http.Client }

func NewClient(socket string) *Client {
	return &Client{&http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			c, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
			if err != nil {
				return nil, ErrUnavailable
			}
			return c, nil
		},
	}}}
}

func (c *Client) Available(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://collector/healthz", nil)
	r, err := c.http.Do(req)
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == http.StatusOK
}

// Run returns the scraper's JSON output (see package importer).
func (c *Client) Run(ctx context.Context, j Job) ([]byte, error) {
	body, _ := json.Marshal(j)
	req, err := http.NewRequestWithContext(ctx, "POST", "http://collector/run", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	out, err := io.ReadAll(io.LimitReader(r.Body, 256<<20))
	if err != nil {
		return nil, err
	}
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("collector: %s", strings.TrimSpace(string(out[:min(len(out), 300)])))
	}
	return out, nil
}

// ---------------------------------------------------------------- worker

// Serve answers jobs on the socket until ctx ends.
func Serve(ctx context.Context, socket, scraper string) error {
	if err := os.MkdirAll(filepath.Dir(socket), 0o770); err != nil {
		return err
	}
	os.Remove(socket) // left over from an unclean stop
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	slots := make(chan struct{}, 3)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	mux.HandleFunc("POST /run", func(w http.ResponseWriter, r *http.Request) {
		var j Job
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&j); err != nil {
			http.Error(w, "bad job", http.StatusBadRequest)
			return
		}
		if err := j.validate(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-r.Context().Done():
			return
		}
		out, err := run(r.Context(), scraper, j)
		if r.Context().Err() != nil {
			return
		}
		// Without a network the scraper ends normally with an empty answer.
		offline := (err != nil || !bytes.Contains(out, []byte("{"))) && !online()
		if err == nil && offline {
			err = errors.New("no internet connection")
		}
		if err != nil {
			log.Printf("scraper failed: %v", err)
			http.Error(w, err.Error(), http.StatusBadGateway)
			if offline {
				// On a VPN container's network, a restart of that container leaves
				// this one stranded. Exit so the restart policy joins it again.
				log.Print("no internet from here; exiting so Docker restarts this container")
				time.AfterFunc(time.Second, func() { os.Exit(1) })
			}
			return
		}
		w.Write(out)
	})
	hs := &http.Server{Handler: mux}
	go func() { <-ctx.Done(); hs.Close() }()
	log.Printf("collector listening on %s", socket)
	if err := hs.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func online() bool {
	c, err := net.DialTimeout("tcp", "www.google.com:443", 10*time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func run(ctx context.Context, scraper string, j Job) ([]byte, error) {
	limit := 3 * time.Minute
	if j.Detailed {
		limit = 6 * time.Minute
	} else if j.Browse {
		limit = 25 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	dir, err := os.MkdirTemp("", "job")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	var in strings.Builder
	for i, s := range j.Inputs {
		fmt.Fprintf(&in, "%s #!#%d\n", s, i)
	}
	file := filepath.Join(dir, "in.txt")
	if err := os.WriteFile(file, []byte(in.String()), 0o600); err != nil {
		return nil, err
	}
	args := []string{"-input", file, "-json", "-lang", "en", "-exit-on-inactivity", "30s"}
	at := strconv.FormatFloat(j.Lat, 'f', 6, 64) + "," + strconv.FormatFloat(j.Lon, 'f', 6, 64)
	switch {
	case j.Detailed:
		args = append(args, "-depth", "1", "-c", "2")
	case j.Browse:
		args = append(args, "-depth", "1", "-c", "2", "-zoom", strconv.Itoa(j.Zoom), "-geo", at)
	default:
		parallel := "1"
		if j.Hurry {
			parallel = "3"
		}
		args = append(args, "-fast-mode", "-c", parallel, "-depth", strconv.Itoa(j.Pages), "-zoom", strconv.Itoa(j.Zoom), "-radius", "50000",
			"-geo", at)
	}
	cmd := exec.CommandContext(ctx, scraper, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+dir, "DISABLE_TELEMETRY=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // so browsers die with it
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if j.Private {
			return nil, err
		}
		tail := errOut.String()
		return nil, fmt.Errorf("%w: %s", err, tail[max(0, len(tail)-200):])
	}
	return out.Bytes(), nil
}
