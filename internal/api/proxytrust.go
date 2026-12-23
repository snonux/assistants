package api

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"
)

const (
	// proxyAddrsFor is how long the addresses of the proxy are believed.
	// Every client asks /api/info again and again, and each time the
	// answer says whether a phone can be paired.
	proxyAddrsFor = 10 * time.Second
	// proxyLookup is the most a request waits for the name service.
	proxyLookup = time.Second
)

// proxyAddrs are the present addresses of the ingress named by
// Server.DeviceProxyHost. In a cluster they change with every restart of
// the ingress: a fixed one goes stale, and a range wide enough to hold
// them all would trust every other pod as well.
type proxyAddrs struct {
	mu     sync.Mutex
	addrs  []netip.Addr
	asked  time.Time
	lookup func(ctx context.Context, network, host string) ([]netip.Addr, error) // nil: the system's
}

// has reports whether addr is one of host's addresses. A failed lookup
// trusts nobody: the last known address may be another pod's by now.
func (p *proxyAddrs) has(ctx context.Context, host string, addr netip.Addr, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.asked.IsZero() || now.Sub(p.asked) >= proxyAddrsFor {
		lookup := p.lookup
		if lookup == nil {
			lookup = net.DefaultResolver.LookupNetIP
		}
		// Not ended with the request: its answer is for the others too.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), proxyLookup)
		defer cancel()
		found, err := lookup(ctx, "ip", host)
		if err != nil {
			found = nil
		}
		p.addrs, p.asked = found, now
	}
	return slices.ContainsFunc(p.addrs, func(a netip.Addr) bool { return a.Unmap() == addr })
}
