package browser

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// egress is a forward proxy inside the daemon that Chromium is started
// with (--proxy-server). Every connection the browser makes goes
// through it: pages, redirects, iframes, sub-resources, workers,
// WebSockets, downloads. It resolves the name itself and connects to
// the address it checked, so the address rules apply to where a
// connection really goes, and a name that answers "public" once and
// "127.0.0.1" the next time (DNS rebinding) gains nothing: the browser
// never resolves a name on its own.
//
// It is not an open proxy: it listens on loopback, and loopback is
// exactly what it refuses to connect to, so a page cannot use it either.
type egress struct {
	rules  *rules
	ln     net.Listener
	srv    *http.Server
	tr     *http.Transport
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	dialIP func(ctx context.Context, network, addr string) (net.Conn, error)

	mu      sync.Mutex
	blocked map[string]blockNote // host -> the last refusal, for the verb's error text
}

type blockNote struct {
	why string
	at  time.Time
}

func newEgress(r *rules) (*egress, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	d := &net.Dialer{Timeout: 15 * time.Second}
	e := &egress{rules: r, ln: ln, blocked: map[string]blockNote{}, dialIP: d.DialContext,
		lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}}
	e.tr = &http.Transport{Proxy: nil, DialContext: e.dial, DisableCompression: true,
		MaxIdleConns: 32, IdleConnTimeout: 60 * time.Second, ResponseHeaderTimeout: 2 * time.Minute}
	e.srv = &http.Server{Handler: http.HandlerFunc(e.serve), ReadHeaderTimeout: 30 * time.Second}
	go e.srv.Serve(ln)
	return e, nil
}

func (e *egress) addr() string { return e.ln.Addr().String() }

func (e *egress) close() {
	e.srv.Close()
	e.tr.CloseIdleConnections()
}

// errBlocked marks a refusal by the address rules.
type errBlocked struct{ host, why string }

func (b *errBlocked) Error() string { return fmt.Sprintf("%s is not allowed: %s", b.host, b.why) }

func (e *egress) refuse(host, why string) error {
	e.mu.Lock()
	for h, n := range e.blocked { // small, and only refusals grow it
		if time.Since(n.at) > 5*time.Minute {
			delete(e.blocked, h)
		}
	}
	e.blocked[strings.ToLower(host)] = blockNote{why, time.Now()}
	e.mu.Unlock()
	return &errBlocked{host, why}
}

// lastBlock is the reason a host was refused in the last minute, or "".
func (e *egress) lastBlock(host string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if n, ok := e.blocked[strings.ToLower(host)]; ok && time.Since(n.at) < time.Minute {
		return n.why
	}
	return ""
}

// dial connects to host:port after checking where it leads. A name is
// refused if ANY of its addresses is forbidden: a name that mixes a
// public and an internal address is how rebinding is done. The
// connection then goes to the checked address, not to the name.
func (e *egress) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if e.rules.allowed(addr) {
		return e.dialIP(ctx, network, addr)
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else if ips, err = e.lookup(ctx, host); err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("%s has no address", host)
	}
	for _, ip := range ips {
		if why := forbiddenAddr(ip); why != "" {
			return nil, e.refuse(host, why)
		}
	}
	var last error
	for _, ip := range ips {
		c, err := e.dialIP(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}

func (e *egress) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		e.tunnel(w, r)
		return
	}
	if !r.URL.IsAbs() || r.URL.Scheme != "http" {
		http.Error(w, "this is a proxy", http.StatusBadRequest)
		return
	}
	e.forward(w, r)
}

// drop ends a refused request without an answer. The browser then
// shows its own error page, the same as for any unreachable address,
// which the verbs turn into an error text; an answer written here
// would look like a page of the site.
func drop(w http.ResponseWriter) {
	if hj, ok := w.(http.Hijacker); ok {
		if c, _, err := hj.Hijack(); err == nil {
			c.Close()
			return
		}
	}
	w.WriteHeader(http.StatusForbidden)
}

// hopHeaders are meant for the proxy, not for the site.
var hopHeaders = []string{"Proxy-Connection", "Proxy-Authorization", "Proxy-Authenticate", "Connection",
	"Keep-Alive", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

// forward passes a plain http request on and streams the answer back.
func (e *egress) forward(w http.ResponseWriter, r *http.Request) {
	out := r.Clone(r.Context())
	out.RequestURI = ""
	for _, h := range hopHeaders {
		out.Header.Del(h)
	}
	resp, err := e.tr.RoundTrip(out)
	if err != nil {
		drop(w)
		return
	}
	defer resp.Body.Close()
	for _, h := range hopHeaders {
		resp.Header.Del(h)
	}
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	fl, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if fl != nil {
				fl.Flush() // pages stream (event sources, long downloads)
			}
		}
		if err != nil {
			return
		}
	}
}

// tunnel serves CONNECT: https and WebSockets. The proxy sees only the
// host and port, which is all the rules need.
func (e *egress) tunnel(w http.ResponseWriter, r *http.Request) {
	up, err := e.dial(r.Context(), "tcp", r.Host)
	if err != nil {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		up.Close()
		http.Error(w, "no tunnel", http.StatusInternalServerError)
		return
	}
	down, _, err := hj.Hijack()
	if err != nil {
		up.Close()
		return
	}
	io.WriteString(down, "HTTP/1.1 200 Connection established\r\n\r\n")
	go func() {
		io.Copy(up, down)
		up.Close()
	}()
	io.Copy(down, up)
	down.Close()
}
