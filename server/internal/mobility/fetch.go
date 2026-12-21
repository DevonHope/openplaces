package mobility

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

// fetcher downloads from hosts named by strangers (the catalogue and the feeds it
// lists), so it speaks https only and never connects to an address inside this network.
type fetcher struct{ client *http.Client }

func newFetcher(allowed func(netip.Addr) bool) *fetcher {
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
	return &fetcher{&http.Client{
		Timeout: 45 * time.Second,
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

// httpsURL checks an address from the catalogue or a feed. The few that still say
// http are asked over https.
func httpsURL(s string) (string, bool) {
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

type statusError struct {
	status int
	wait   time.Duration // from Retry-After
}

func (e *statusError) Error() string { return "answered " + strconv.Itoa(e.status) }

func (f *fetcher) get(ctx context.Context, address string, limit int64) ([]byte, error) {
	u, ok := httpsURL(address)
	if !ok {
		return nil, errors.New("not an https address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	res, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		e := &statusError{status: res.StatusCode}
		if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
			e.wait = time.Duration(min(s, 86400)) * time.Second
		}
		return nil, e
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1)) // counts unpacked bytes, so a gzip bomb stops here too
	if err == nil && int64(len(b)) > limit {
		err = fmt.Errorf("larger than %d MB", limit>>20)
	}
	return b, err
}
