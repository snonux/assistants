// Package fixture is the local test site of the browser: plain Go http
// servers on loopback, with a page for everything the browser must
// cope with. The browser tests use it in-process; cmd runs it as a
// program for the acceptance tests against a running daemon.
//
// A is the main site. B is another origin, reached as "localhost" so
// that it is also another *site* than 127.0.0.1 and Chromium puts its
// iframe into another process. Internal stands for a service inside
// the cluster: no page may ever reach it, and it counts what does.
package fixture

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
)

// Site is the running fixture.
type Site struct {
	A, B     string // base URLs
	BSame    string // B's port under 127.0.0.1: cross-origin but same-site
	Internal string // must stay unreachable from pages

	mu       sync.Mutex
	posts    []Post
	internal int
	sessions map[string]bool
	stopFn   func()
}

// Post is one request the servers recorded: every request with a body,
// and the searches.
type Post struct {
	Path   string `json:"path"`
	Method string `json:"method"`
	Query  string `json:"query,omitempty"`
	Body   string `json:"body,omitempty"`
	Cookie string `json:"cookie,omitempty"`
}

func (s *Site) record(r *http.Request) string {
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	s.mu.Lock()
	s.posts = append(s.posts, Post{r.URL.Path, r.Method, r.URL.RawQuery, string(b), r.Header.Get("Cookie")})
	s.mu.Unlock()
	return string(b)
}

// Received lists the recorded requests so far.
func (s *Site) Received() []Post {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Post(nil), s.posts...)
}

// InternalHits counts requests that reached the internal service.
func (s *Site) InternalHits() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.internal
}

// Reset forgets what was recorded.
func (s *Site) Reset() {
	s.mu.Lock()
	s.posts, s.internal = nil, 0
	s.mu.Unlock()
}

// Stop closes the servers.
func (s *Site) Stop() { s.stopFn() }

// AllowHosts is the value for ASSISTANTS_BROWSER_ALLOW_HOSTS that lets
// the browser reach A and B, and not Internal.
func (s *Site) AllowHosts() []string {
	var out []string
	for _, u := range []string{s.A, s.B, s.BSame} {
		out = append(out, strings.TrimPrefix(u, "http://"))
	}
	return out
}

const nav = `<header><nav aria-label="Main"><a href="/">Home</a> <a href="/news">News</a> <a href="/article">Article</a> ` +
	`<a href="/about">About us</a> <a href="/reports">Reports</a> <a href="/form">Write to us</a></nav></header>`

const footer = `<footer><a href="/imprint">Imprint</a> <a href="/privacy">Privacy</a> <a href="/terms">Terms</a> <a href="/jobs">Jobs</a></footer>`

func page(title, body string) string {
	return "<!doctype html><html lang=en><head><meta charset=utf-8><title>" + title + "</title></head><body>" +
		nav + "<main>" + body + "</main>" + footer + "</body></html>"
}

func html(w http.ResponseWriter, s string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, s)
}

// static registers pages that are only their markup.
func static(m *http.ServeMux, pages map[string][2]string) {
	for path, p := range pages {
		m.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { html(w, page(p[0], p[1])) })
	}
}

// Start runs the servers on free loopback ports.
func Start() (*Site, error) { return StartOn("127.0.0.1:0", "127.0.0.1:0", "127.0.0.1:0") }

// StartOn runs the servers on the given addresses. B is announced under
// the name localhost with its port.
func StartOn(addrA, addrB, addrInternal string) (*Site, error) {
	var ls []net.Listener
	for _, a := range []string{addrA, addrB, addrInternal} {
		l, err := net.Listen("tcp", a)
		if err != nil {
			for _, o := range ls {
				o.Close()
			}
			return nil, err
		}
		ls = append(ls, l)
	}
	port := func(i int) int { return ls[i].Addr().(*net.TCPAddr).Port }
	s := &Site{A: fmt.Sprintf("http://127.0.0.1:%d", port(0)), B: fmt.Sprintf("http://localhost:%d", port(1)),
		BSame: fmt.Sprintf("http://127.0.0.1:%d", port(1)), Internal: fmt.Sprintf("http://127.0.0.1:%d", port(2)),
		sessions: map[string]bool{}}
	srvs := []*http.Server{{Handler: s.muxA()}, {Handler: s.muxB()}, {Handler: s.muxInternal()}}
	for i, srv := range srvs {
		go srv.Serve(ls[i])
	}
	s.stopFn = func() {
		for _, srv := range srvs {
			srv.Close()
		}
	}
	return s, nil
}

func (s *Site) muxA() *http.ServeMux {
	m := http.NewServeMux()
	s.publicPages(m)
	s.formPages(m)
	s.filePages(m)
	s.scriptPages(m)
	s.memberPages(m)
	s.hostilePages(m)
	s.blindPages(m)
	// For a test that drives the daemon from outside: what did the site
	// receive? Not linked from any page.
	m.HandleFunc("GET /_fixture/received", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"posts": s.Received(), "internal_hits": s.InternalHits()})
	})
	m.HandleFunc("POST /_fixture/reset", func(w http.ResponseWriter, r *http.Request) { s.Reset() })
	return m
}

func (s *Site) muxB() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("/embed", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			body := s.record(r)
			html(w, "<!doctype html><title>done</title><h2>Subscribed</h2><p id=got>"+body+"</p>")
			return
		}
		html(w, `<!doctype html><title>Sign-up</title><h2>Sign up</h2><form method=post action="/embed">
<p><label>Your name <input name=name></label></p><p><label>Your email <input name=email type=email></label></p>
<p><label><input type=checkbox name=weekly> Weekly digest</label></p><button>Subscribe</button></form>`)
	})
	return m
}

// muxInternal is the service no page may reach. Every request counts.
func (s *Site) muxInternal() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.internal++
		s.mu.Unlock()
		w.Header().Set("Access-Control-Allow-Origin", "*")
		io.WriteString(w, "INTERNAL-SECRET-4711")
	})
	return m
}

// PDF writes a minimal one-page PDF with two lines of text, enough for
// pdftotext and for Chromium to treat as a real document.
func PDF(title, line string) []byte {
	esc := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`)
	content := fmt.Sprintf("BT /F1 18 Tf 72 720 Td (%s) Tj ET\nBT /F1 12 Tf 72 690 Td (%s) Tj ET\n", esc.Replace(title), esc.Replace(line))
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R /Info << /Title (%s) >> >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, esc.Replace(title), x)
	return b.Bytes()
}

// PDFText reads the text back out of a PDF made by PDF: the operands
// of its text operators. A stand-in for pdftotext in tests.
func PDFText(b []byte) string {
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		i, j := strings.Index(l, "("), strings.LastIndex(l, ") Tj")
		if i >= 0 && j > i {
			out = append(out, strings.NewReplacer(`\(`, "(", `\)`, ")", `\\`, `\`).Replace(l[i+1:j]))
		}
	}
	return strings.Join(out, "\n")
}
