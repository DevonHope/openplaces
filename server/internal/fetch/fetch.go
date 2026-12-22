// Package fetch downloads from hosts named by strangers: catalogues, and the feeds those list.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"syscall"
	"time"
)

const userAgent = "OpenPlaces/0.x (self-hosted map)"

// Fetcher speaks https only and never connects to an address inside this network.
type Fetcher struct{ Client *http.Client }

// New makes a Fetcher that connects to public addresses only.
func New() *Fetcher { return NewFor(publicAddr) }

// NewFor lets tests talk to this machine.
func NewFor(allowed func(netip.Addr) bool) *Fetcher {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		// Runs after the name was resolved, for the very address being connected to.
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		if !allowed(ap.Addr().Unmap()) {
			return fmt.Errorf("refusing to connect to non-public address %s", ap.Addr())
		}
		return nil
	}}
	return &Fetcher{&http.Client{
		Transport: &http.Transport{
			Proxy: nil, DialContext: d.DialContext, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second,
			ResponseHeaderTimeout: 25 * time.Second, MaxIdleConns: 20, IdleConnTimeout: 90 * time.Second,
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if r.URL.Scheme != "https" {
				return errors.New("redirect away from https")
			}
			if len(via) > 3 {
				return errors.New("too many redirects")
			}
			r.Header.Del("Referer") // the address before can hold a key
			return nil
		},
	}}
}

var notPublic = func() (out []netip.Prefix) {
	for _, p := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4",
		"64:ff9b::/96", "64:ff9b:1::/48", "2002::/16", "2001::/32", "fec0::/10", "::/96"} { // the IPv6 ones can wrap an IPv4 address
		out = append(out, netip.MustParsePrefix(p))
	}
	return
}()

func publicAddr(a netip.Addr) bool {
	if !a.IsGlobalUnicast() || a.IsPrivate() { // also excludes loopback, link-local and multicast
		return false
	}
	for _, p := range notPublic {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// URL checks an address from a catalogue or a feed. The few that still say
// http are asked over https.
func URL(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	if u.Scheme == "http" && u.Port() != "" {
		return "", false
	}
	u.Scheme = "https"
	return u.String(), true
}

// StatusError is an answer other than 200.
type StatusError struct {
	Status int
	Wait   time.Duration // from Retry-After
}

func (e *StatusError) Error() string { return "answered " + strconv.Itoa(e.Status) }

// Request asks for address. The caller closes the body, which may be endless: read it
// through a limit. Header holds conditions such as If-Modified-Since; with one, 304 is no error.
func (f *Fetcher) Request(ctx context.Context, address string, header map[string]string) (*http.Response, error) {
	u, ok := URL(address)
	if !ok {
		return nil, errors.New("not an https address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	for k, v := range header {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	res, err := f.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusOK || res.StatusCode == http.StatusNotModified && len(header) > 0 {
		return res, nil
	}
	res.Body.Close()
	e := &StatusError{Status: res.StatusCode}
	if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
		e.Wait = time.Duration(min(s, 86400)) * time.Second
	}
	return nil, e
}

// Get downloads something of at most limit bytes in at most 45 seconds.
func (f *Fetcher) Get(ctx context.Context, address string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res, err := f.Request(ctx, address, nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return ReadAll(res.Body, limit)
}

// ReadAll reads at most limit bytes. It counts unpacked ones, so a gzip bomb stops here too.
func ReadAll(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = fmt.Errorf("larger than %d MB", limit>>20)
	}
	return b, err
}
