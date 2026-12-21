package fetch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestOnlyPublicAddresses(t *testing.T) {
	for a, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true, "127.0.0.1": false, "169.254.169.254": false, "0.0.0.0": false,
		"::1": false, "fe80::1": false, "fd00::1": false, "64:ff9b::7f00:1": false, "224.0.0.1": false, "255.255.255.255": false,
	} {
		if got := publicAddr(netip.MustParseAddr(a)); got != want {
			t.Errorf("%s: public = %v", a, got)
		}
	}
	for _, p := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10"} {
		if a := netip.MustParsePrefix(p).Addr().Next(); publicAddr(a) {
			t.Errorf("%s is not public", a)
		}
	}
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	f := NewFor(publicAddr)
	if _, err := f.Get(context.Background(), srv.URL, 100); err == nil || !strings.Contains(err.Error(), "non-public") {
		t.Errorf("connected to this machine: %v", err)
	}
}

func TestURLs(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.org/gbfs.json": "https://example.org/gbfs.json", "http://example.org/a?b=c": "https://example.org/a?b=c",
		"http://example.org:81/": "", "ftp://example.org/": "", "file:///etc/passwd": "", "https://u:p@example.org/": "", "": "",
	} {
		if got, ok := URL(in); got != want || ok != (want != "") {
			t.Errorf("URL(%q) = %q", in, got)
		}
	}
}
