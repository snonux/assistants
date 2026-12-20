package llmproxy

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// The web tools fetch from the server container, which sits in a
// cluster: a bot that asks for a page must not be able to make the
// server call its own loopback, a private service or a cloud metadata
// address. The rules are the browser daemon's (internal/browser), kept
// here rather than imported: that package's rules also describe what a
// page may load, while these describe one direct fetch.
var webBlockedNets = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15",
		"240.0.0.0/4", "2001::/32", "2001:db8::/32", "64:ff9b:1::/48",
		"fec0::/10", "169.254.0.0/16", "fd00:ec2::254/128",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

var (
	webNAT64 = netip.MustParsePrefix("64:ff9b::/96")
	web6to4  = netip.MustParsePrefix("2002::/16")
)

// embeddedWebAddr returns the IPv4 address an IPv6 address carries:
// mapped, NAT64 or 6to4. Such an address reaches the IPv4 one.
func embeddedWebAddr(ip netip.Addr) netip.Addr {
	if ip.Is4In6() {
		return ip.Unmap()
	}
	b := ip.As16()
	switch {
	case webNAT64.Contains(ip):
		return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
	case web6to4.Contains(ip):
		return netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]})
	}
	return ip
}

func forbiddenWebAddr(ip netip.Addr) string {
	ip = embeddedWebAddr(ip.WithZone(""))
	switch {
	case !ip.IsValid() || ip.IsUnspecified():
		return "it is not a real address"
	case ip.IsLoopback():
		return "it is a loopback address (this machine)"
	case ip == netip.MustParseAddr("169.254.169.254") || ip == netip.MustParseAddr("fd00:ec2::254"):
		return "it is the cloud metadata address"
	case ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast():
		return "it is a link-local address"
	case ip.IsPrivate():
		return "it is a private network address"
	case ip.IsMulticast():
		return "it is a multicast address"
	}
	for _, n := range webBlockedNets {
		if n.Contains(ip) {
			return "it is a reserved or internal address"
		}
	}
	return ""
}

// webHostPort is a URL's host with its default port filled in, as the
// allow list and the kernel write it.
func webHostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[strings.ToLower(u.Scheme)]
	}
	return strings.ToLower(net.JoinHostPort(u.Hostname(), port))
}

func (h *webHandler) allowed(hostport string) bool {
	return h.allow[strings.ToLower(hostport)]
}

// checkURL judges what can be judged before a name is resolved. The
// dialer judges the addresses it really leads to.
func (h *webHandler) checkURL(u *url.URL) string {
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return "only web pages (http and https) can be fetched"
	}
	if u.User != nil {
		return "an address with a user name or password is not fetched"
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return "it has no host name"
	}
	if h.allowed(webHostPort(u)) {
		return ""
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "it is a loopback address (this machine)"
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return forbiddenWebAddr(ip)
	}
	return ""
}

type webBlockedError struct{ host, why string }

func (e *webBlockedError) Error() string { return e.host + " is not allowed: " + e.why }

// dial resolves a name, checks every address it leads to, and connects
// to a checked address. A name that answers "public" once and
// "127.0.0.1" later gains nothing: the address is never resolved by
// the HTTP transport.
func (h *webHandler) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if h.allowed(addr) {
		return h.dialIP(ctx, network, addr)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else if ips, err = h.lookup(ctx, host); err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("%s has no address", host)
	}
	for _, ip := range ips {
		if why := forbiddenWebAddr(ip); why != "" {
			return nil, &webBlockedError{host: host, why: why}
		}
	}
	var last error
	for _, ip := range ips {
		conn, err := h.dialIP(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}

func (h *webHandler) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return fmt.Errorf("too many redirects")
	}
	if why := h.checkURL(req.URL); why != "" {
		return &webBlockedError{host: req.URL.Host, why: why}
	}
	return nil
}
