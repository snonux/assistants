package api

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

// The ingress moves to another address: the new one is trusted soon, and
// the old one, which may be anybody's now, no longer.
func TestProxyAddressFollowsItsName(t *testing.T) {
	old, moved := netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("192.0.2.8")
	now, asked := time.Now(), 0
	answer, failure := []netip.Addr{old}, error(nil)
	p := proxyAddrs{lookup: func(_ context.Context, _, host string) ([]netip.Addr, error) {
		asked++
		if host != "ingress.test." {
			t.Errorf("asked for %q", host)
		}
		return answer, failure
	}}
	has := func(a netip.Addr) bool { return p.has(t.Context(), "ingress.test.", a, now) }
	if !has(old) || has(moved) || asked != 1 {
		t.Fatalf("at first, after %d lookups", asked)
	}
	answer = []netip.Addr{netip.MustParseAddr("::ffff:192.0.2.8")}
	now = now.Add(proxyAddrsFor)
	if has(old) || !has(moved) || asked != 2 {
		t.Fatalf("after the move, %d lookups", asked)
	}
	failure = errors.New("no name service")
	now = now.Add(proxyAddrsFor)
	if has(moved) {
		t.Fatal("trusted without a lookup")
	}
}

func TestDeviceTLSByName(t *testing.T) {
	s := Server{DeviceProxyHost: "ingress.test."}
	s.proxy.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.0.2.7")}, nil
	}
	r := httptest.NewRequest("GET", "http://example.test/api/info", nil)
	r.RemoteAddr = "192.0.2.7:4000"
	if s.deviceTLS(r) {
		t.Error("trusted without HTTPS")
	}
	r.Header.Set("X-Forwarded-Proto", "https")
	if !s.deviceTLS(r) {
		t.Error("the ingress is not trusted")
	}
	r.RemoteAddr = "192.0.2.9:4000"
	if s.deviceTLS(r) {
		t.Error("another pod is trusted")
	}
}
