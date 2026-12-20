package llmproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"git.buetow.org/assistants/internal/vault"
	"golang.org/x/net/html"
)

// The web tools are provider-independent: the bots search and read
// through the server, not through a model provider's account, so an
// Ollama cap cannot switch the web off. No provider key is used, and
// fetched text is wrapped as untrusted by the extension.
const (
	defaultWebSearchURL = "https://www.bing.com/search?format=rss"
	maxWebBody          = 2 << 20 // bytes of one page or search answer
	maxWebText          = 48000   // characters returned to the model
	maxSearchResults    = 10
	maxActiveWebCalls   = 8
)

type webResult struct {
	Title   string `json:"title,omitempty"`
	URL     string `json:"url,omitempty"`
	Content string `json:"content,omitempty"`
}

type webPage struct {
	Title   string `json:"title,omitempty"`
	Content string `json:"content,omitempty"`
}

type webHandler struct {
	searchURL string
	allow     map[string]bool // exact host:port, for tests
	lookup    func(ctx context.Context, host string) ([]netip.Addr, error)
	dialIP    func(ctx context.Context, network, addr string) (net.Conn, error)
	client    *http.Client
	active    chan struct{}
}

func newWebHandler() *webHandler {
	d := &net.Dialer{Timeout: 15 * time.Second}
	h := &webHandler{
		searchURL: defaultWebSearchURL,
		allow:     map[string]bool{},
		active:    make(chan struct{}, maxActiveWebCalls),
		lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		dialIP: d.DialContext,
	}
	h.client = &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil, // a proxy from the environment would resolve names itself
			DialContext:           h.dial,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          16,
			IdleConnTimeout:       60 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
		},
		CheckRedirect: h.checkRedirect,
		Timeout:       40 * time.Second,
	}
	return h
}

func (h *webHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeWebError(w, http.StatusMethodNotAllowed, "web tools take POST")
		return
	}
	switch r.URL.Path {
	case "/web/search":
		h.serveSearch(w, r)
	case "/web/fetch":
		h.serveFetch(w, r, nil)
	default:
		writeWebError(w, http.StatusNotFound, "unknown web tool")
	}
}

func (h *webHandler) serveSearch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query      string `json:"query"`
		MaxResults int    `json:"max_results"`
	}
	if !readWebJSON(w, r, &req) {
		return
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		writeWebError(w, http.StatusBadRequest, "a search needs a query")
		return
	}
	if len([]rune(query)) > 400 {
		query = string([]rune(query)[:400])
	}
	max := req.MaxResults
	if max <= 0 {
		max = 5
	}
	max = min(max, maxSearchResults)
	if !h.admit(w, r) {
		return
	}
	defer func() { <-h.active }()
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	results, err := h.search(ctx, query, max)
	if err != nil {
		writeWebError(w, http.StatusBadGateway, "search failed: "+webError(err))
		return
	}
	writeWebJSON(w, map[string]any{"results": results})
}

// ServeSavedFetch is called by the tool gateway after verifying the
// caller's ticket. The resolver returns credentials only for that bot.
func (p *Proxy) ServeSavedFetch(w http.ResponseWriter, r *http.Request, resolve func(name, origin string) (string, string, error)) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeWebError(w, http.StatusMethodNotAllowed, "web tools take POST")
		return
	}
	p.web.serveFetch(w, r, resolve)
}

type webLogin struct {
	origin, username, password string
}

var errSavedRedirect = errors.New("a saved login cannot follow a redirect to another origin")

func (h *webHandler) serveFetch(w http.ResponseWriter, r *http.Request, resolve func(name, origin string) (string, string, error)) {
	var req struct {
		URL   string `json:"url"`
		Login string `json:"login"`
	}
	if !readWebJSON(w, r, &req) {
		return
	}
	raw := strings.TrimSpace(req.URL)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		writeWebError(w, http.StatusBadRequest, "a fetch needs an http or https address")
		return
	}
	if why := h.checkURL(u); why != "" {
		writeWebError(w, http.StatusBadRequest, "this address cannot be fetched: "+why)
		return
	}
	if !h.admit(w, r) {
		return
	}
	defer func() { <-h.active }()
	login, err := resolveWebLogin(u, strings.TrimSpace(req.Login), resolve)
	if err != nil {
		writeWebError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	page, err := h.fetch(ctx, u, login)
	if err != nil {
		writeWebError(w, http.StatusBadGateway, "fetch failed: "+webError(err))
		return
	}
	writeWebJSON(w, page)
}

func resolveWebLogin(u *url.URL, name string, resolve func(name, origin string) (string, string, error)) (*webLogin, error) {
	if name == "" && resolve == nil {
		return nil, nil
	}
	if name == "" || resolve == nil {
		return nil, fmt.Errorf("a saved fetch needs a login and a chat ticket")
	}
	origin, err := vault.Origin(u.String())
	if err != nil || u.Scheme != "https" {
		return nil, fmt.Errorf("a saved login can be used only with HTTPS")
	}
	username, password, err := resolve(name, origin)
	if err != nil || username == "" || strings.Contains(username, ":") || password == "" {
		return nil, fmt.Errorf("no matching HTTP Basic login is available for this bot and origin")
	}
	return &webLogin{origin: origin, username: username, password: password}, nil
}

// Search and fetch share capacity for upstream connections and response
// parsing. Refusing excess calls keeps waiting requests out of memory.
func (h *webHandler) admit(w http.ResponseWriter, r *http.Request) bool {
	if r.Context().Err() != nil {
		return false
	}
	select {
	case h.active <- struct{}{}:
		return true
	default:
		writeWebError(w, http.StatusServiceUnavailable, "web tools are busy. Try again shortly.")
		return false
	}
}

func readWebJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	body := http.MaxBytesReader(w, r.Body, 16<<10)
	dec := json.NewDecoder(body)
	if err := dec.Decode(into); err != nil {
		writeWebError(w, http.StatusBadRequest, "bad request")
		return false
	}
	return true
}

func writeWebJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeWebError(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": text})
}

func webError(err error) string {
	s := strings.ReplaceAll(err.Error(), "\n", " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

func (h *webHandler) search(ctx context.Context, query string, max int) ([]webResult, error) {
	u, err := url.Parse(h.searchURL)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	webHeaders(req)
	resp, err := h.client.Do(req)
	if err != nil {
		closeWebResponse(resp)
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the search service answered HTTP %d", resp.StatusCode)
	}
	body, err := readWebBody(resp.Body)
	if err != nil {
		return nil, err
	}
	return parseSearchAnswer(body, max)
}

func (h *webHandler) fetch(ctx context.Context, u *url.URL, login *webLogin) (webPage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return webPage{}, err
	}
	webHeaders(req)
	client := h.client
	if login != nil {
		client = h.savedClient(login.origin)
		req.SetBasicAuth(login.username, login.password)
	}
	resp, err := client.Do(req)
	if err != nil {
		closeWebResponse(resp)
		if login != nil {
			if errors.Is(err, errSavedRedirect) {
				return webPage{}, errSavedRedirect
			}
			return webPage{}, fmt.Errorf("the authenticated address could not be fetched")
		}
		return webPage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return webPage{}, fmt.Errorf("the page answered HTTP %d", resp.StatusCode)
	}
	if !webTextType(resp.Header.Get("Content-Type")) {
		return webPage{}, fmt.Errorf("the address is not a text page")
	}
	body, err := readWebBody(resp.Body)
	if err != nil {
		if login != nil {
			return webPage{}, fmt.Errorf("the authenticated page could not be read")
		}
		return webPage{}, err
	}
	page, err := pageText(body)
	if err != nil {
		return webPage{}, err
	}
	if login != nil {
		login.redact(&page, req.Header.Get("Authorization"))
	}
	page.Title = clipRunes(page.Title, 500)
	page.Content = clipRunes(page.Content, maxWebText)
	return page, nil
}

func (login *webLogin) redact(page *webPage, authorization string) {
	token := strings.TrimPrefix(authorization, "Basic ")
	pairs := []string{authorization, "[redacted]", token, "[redacted]", login.password, "[redacted]"}
	if normalized := cleanWebText(login.password); normalized != "" && normalized != login.password {
		pairs = append(pairs, normalized, "[redacted]")
	}
	redact := strings.NewReplacer(pairs...)
	page.Title = redact.Replace(page.Title)
	page.Content = redact.Replace(page.Content)
}

func (h *webHandler) savedClient(origin string) *http.Client {
	client := *h.client
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		next, err := vault.Origin(req.URL.String())
		if err != nil || next != origin {
			return errSavedRedirect
		}
		return h.checkRedirect(req, via)
	}
	return &client
}

func closeWebResponse(resp *http.Response) {
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
}

func webHeaders(req *http.Request) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.1")
	req.Header.Set("Accept-Language", "en;q=0.8")
}

func readWebBody(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxWebBody+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxWebBody {
		return nil, fmt.Errorf("the answer is larger than %d bytes", maxWebBody)
	}
	return data, nil
}

func webTextType(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	return ct == "" || strings.HasPrefix(ct, "text/") || ct == "application/xhtml+xml"
}

// pageText turns HTML into the title and readable text. Scripts,
// styles and embedded objects never reach the model.
func pageText(body []byte) (webPage, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return webPage{}, err
	}
	var page webPage
	var b strings.Builder
	walkPage(doc, &page, &b)
	page.Content = cleanWebText(b.String())
	return page, nil
}

func walkPage(n *html.Node, page *webPage, b *strings.Builder) {
	if n.Type == html.TextNode {
		b.WriteString(n.Data)
		return
	}
	if n.Type != html.ElementNode {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walkPage(c, page, b)
		}
		return
	}
	tag := strings.ToLower(n.Data)
	if tag == "title" && page.Title == "" {
		page.Title = cleanWebText(nodeText(n))
		return
	}
	switch tag {
	case "head":
		if page.Title == "" {
			page.Title = cleanWebText(childTitle(n))
		}
		return
	case "script", "style", "noscript", "template", "svg":
		return
	}
	block := webBlock[tag]
	if block {
		b.WriteString("\n")
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walkPage(c, page, b)
	}
	if block {
		b.WriteString("\n")
	}
}

var webBlock = func() map[string]bool {
	m := map[string]bool{}
	for _, tag := range []string{"address", "article", "aside", "blockquote", "br", "dd", "div", "dl", "dt", "fieldset", "figcaption", "figure", "footer", "form", "h1", "h2", "h3", "h4", "h5", "h6", "header", "hr", "li", "main", "nav", "ol", "p", "pre", "section", "table", "td", "th", "tr", "ul"} {
		m[tag] = true
	}
	return m
}()

func childTitle(n *html.Node) string {
	if n.Type == html.ElementNode && n.Data == "title" {
		return nodeText(n)
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if text := childTitle(c); text != "" {
			return text
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(nodeText(c))
	}
	return b.String()
}

// cleanWebText collapses runs of whitespace and drops empty lines. A
// page of menus can still be long; the extension caps what it shows.
func cleanWebText(s string) string {
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// parseSearchAnswer reads the two shapes a search service answers
// with: RSS (the default Bing route) and DuckDuckGo's HTML results
// (kept for compatibility and for tests).
func parseSearchAnswer(body []byte, max int) ([]webResult, error) {
	trimmed := bytes.TrimSpace(body)
	if bytes.Contains(trimmed[:min(len(trimmed), 512)], []byte("<rss")) || bytes.Contains(trimmed[:min(len(trimmed), 512)], []byte("<channel>")) {
		return parseSearchRSS(trimmed, max)
	}
	return parseSearchResults(trimmed, max)
}

type rssFeed struct {
	Channel struct {
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
		} `xml:"item"`
	} `xml:"channel"`
}

func parseSearchRSS(body []byte, max int) ([]webResult, error) {
	var feed rssFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, err
	}
	var results []webResult
	for _, item := range feed.Channel.Items {
		if len(results) >= max {
			break
		}
		title := cleanWebText(item.Title)
		target := resultURL(item.Link)
		if title == "" || target == "" {
			continue
		}
		results = append(results, webResult{Title: title, URL: target, Content: clipRunes(cleanWebText(item.Description), 1500)})
	}
	return results, nil
}

func parseSearchResults(body []byte, max int) ([]webResult, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	var results []webResult
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if len(results) >= max {
			return
		}
		if n.Type == html.ElementNode && hasClass(n, "result") {
			if r, ok := searchResult(n); ok {
				results = append(results, r)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return results, nil
}

func searchResult(n *html.Node) (webResult, bool) {
	var link, snippet *html.Node
	var find func(*html.Node)
	find = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if n.Data == "a" && hasClass(n, "result__a") && link == nil {
				link = n
			}
			if hasClass(n, "result__snippet") && snippet == nil {
				snippet = n
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	find(n)
	if link == nil {
		return webResult{}, false
	}
	href := ""
	for _, a := range link.Attr {
		if a.Key == "href" {
			href = a.Val
		}
	}
	target := resultURL(href)
	title := cleanWebText(nodeText(link))
	if target == "" || title == "" {
		return webResult{}, false
	}
	content := ""
	if snippet != nil {
		content = cleanWebText(nodeText(snippet))
	}
	return webResult{Title: title, URL: target, Content: clipRunes(content, 1500)}, true
}

func hasClass(n *html.Node, class string) bool {
	for _, a := range n.Attr {
		if a.Key != "class" {
			continue
		}
		for _, c := range strings.Fields(a.Val) {
			if c == class {
				return true
			}
		}
	}
	return false
}

// resultURL unwraps DuckDuckGo's redirect links.
func resultURL(href string) string {
	href = strings.TrimSpace(href)
	if strings.HasPrefix(href, "//") {
		href = "https:" + href
	}
	if strings.HasPrefix(href, "/") {
		href = "https://duckduckgo.com" + href
	}
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if strings.HasSuffix(strings.ToLower(u.Hostname()), "duckduckgo.com") {
		if target := u.Query().Get("uddg"); target != "" {
			return webResultURL(target)
		}
	}
	return webResultURL(href)
}

// webResultURL keeps a search result only if it is an ordinary web
// address; a search service's links must not carry a file: or
// javascript: address to the model and the clients.
func webResultURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	if scheme := strings.ToLower(u.Scheme); scheme != "http" && scheme != "https" {
		return ""
	}
	return u.String()
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}
