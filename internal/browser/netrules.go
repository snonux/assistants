package browser

import (
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// The address rules. A web page is hostile and the browser sits inside
// a cluster: it must not become a way to reach the loopback of its own
// pod, the cluster's private networks, link-local services or a cloud's
// metadata address. The rules are applied in three places:
//
//   - here, on the URL, before a navigation or a request leaves
//     (Fetch.requestPaused): schemes, address literals, "localhost";
//   - in the egress proxy (proxy.go), on the address a connection is
//     really made to, after name resolution: this is what holds against
//     redirects, sub-resources, workers, WebSockets and DNS rebinding;
//   - by the pod's NetworkPolicy, which is the hard wall should
//     Chromium ever send something around the proxy.

var blockedNets = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",         // "this network"; 0.0.0.0 reaches loopback on Linux
		"100.64.0.0/10",     // carrier-grade NAT, used for cluster and metadata addresses
		"192.0.0.0/24",      // IETF protocol assignments
		"198.18.0.0/15",     // benchmarking
		"240.0.0.0/4",       // reserved, and the broadcast address
		"2001::/32",         // Teredo: tunnels to an embedded IPv4 address
		"2001:db8::/32",     // documentation
		"64:ff9b:1::/48",    // local-use NAT64
		"fec0::/10",         // site-local, deprecated but routable inside a site
		"169.254.0.0/16",    // link-local, with the cloud metadata address 169.254.169.254
		"fd00:ec2::254/128", // the metadata address over IPv6 (also unique-local)
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

var (
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
	sixTo = netip.MustParsePrefix("2002::/16")
)

// embedded returns the IPv4 address an IPv6 address carries: mapped
// (::ffff:a.b.c.d), NAT64 (64:ff9b::a.b.c.d) or 6to4 (2002:ab:cd::).
// Such an address reaches the IPv4 one, so the rules look at that.
func embedded(ip netip.Addr) netip.Addr {
	if ip.Is4In6() {
		return ip.Unmap()
	}
	b := ip.As16()
	switch {
	case nat64.Contains(ip):
		return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
	case sixTo.Contains(ip):
		return netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]})
	}
	return ip
}

// forbiddenAddr says why an address may not be reached, or "".
func forbiddenAddr(ip netip.Addr) string {
	ip = embedded(ip.WithZone(""))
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
	for _, n := range blockedNets {
		if n.Contains(ip) {
			return "it is a reserved or internal address"
		}
	}
	return ""
}

// rules is the address policy with its development exceptions.
type rules struct {
	allow map[string]bool // host:port, lower case
}

func newRules(allowHosts []string) *rules {
	r := &rules{allow: map[string]bool{}}
	for _, h := range allowHosts {
		r.allow[strings.ToLower(h)] = true
	}
	return r
}

// hostPort is a URL's host with its port, the default one filled in.
func hostPort(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443"}[u.Scheme]
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// allowed says that a host:port is on the development allow list.
func (r *rules) allowed(hostport string) bool { return r.allow[strings.ToLower(hostport)] }

// checkHost judges a host as it is written: an address literal by the
// address rules, and the names that mean loopback without any lookup.
// Every other name is judged by the proxy when it is resolved.
func (r *rules) checkHost(u *url.URL) string {
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" {
		return "it has no host name"
	}
	if r.allowed(hostPort(u)) {
		return ""
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "it is a loopback address (this machine)"
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return forbiddenAddr(ip)
	}
	return ""
}

// checkURL judges a URL before it is loaded. top is true for a page
// (the main frame or an iframe's document), false for what a page
// loads into itself. It returns "" or the reason for refusing.
func (r *rules) checkURL(raw string, top bool) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "it is not a valid address"
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "ws", "wss":
		return r.checkHost(u)
	case "about":
		if u.Opaque == "blank" || u.Opaque == "srcdoc" {
			return ""
		}
		return "only web pages (http and https) can be opened"
	case "data", "blob":
		// Inline images and scripts are ordinary; a page made of a data:
		// URL has no origin a person could recognise and is a known way
		// to dress up a fake one.
		if top {
			return "a data: address cannot be opened as a page"
		}
		return ""
	case "file":
		return "files of the machine cannot be opened"
	case "":
		return "it has no scheme; an address starts with https://"
	}
	// chrome:, view-source:, devtools:, javascript:, ftp: and the rest.
	return "only web pages (http and https) can be opened"
}
