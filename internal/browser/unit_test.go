package browser

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/snonux/assistants/internal/browser/cdp"
)

// These tests need no browser and always run.

func TestForbiddenAddr(t *testing.T) {
	for addr, want := range map[string]string{
		"127.0.0.1": "loopback", "127.8.9.10": "loopback", "::1": "loopback", "::ffff:127.0.0.1": "loopback",
		"10.1.2.3": "private", "172.16.0.1": "private", "172.31.255.255": "private", "192.168.0.10": "private",
		"fd00::1": "private", "fc00:1::1": "private", "::ffff:10.0.0.1": "private",
		"169.254.169.254": "metadata", "fd00:ec2::254": "metadata", "::ffff:169.254.169.254": "metadata",
		"64:ff9b::a9fe:a9fe": "metadata", // NAT64 of 169.254.169.254
		"169.254.1.1":        "link-local", "fe80::1": "link-local", "fe80::1%eth0": "link-local",
		"0.0.0.0": "not a real", "::": "not a real", "0.1.2.3": "reserved",
		"100.64.0.1": "reserved", "100.100.100.200": "reserved", "198.18.0.1": "reserved", "240.0.0.1": "reserved",
		"255.255.255.255": "reserved", "239.1.1.1": "multicast", "224.0.0.1": "link-local", "ff02::1": "link-local",
		"2002:7f00:1::":  "loopback", // 6to4 of 127.0.0.1
		"2002:a00:1::1":  "private",  // 6to4 of 10.0.0.1
		"64:ff9b::a00:1": "private",  // NAT64 of 10.0.0.1
		"2001:0:1::1":    "reserved", // Teredo
		"8.8.8.8":        "", "1.1.1.1": "", "172.32.0.1": "", "192.167.1.1": "", "100.63.255.255": "",
		"2606:4700:4700::1111": "", "2a00:1450:4001:81b::200e": "", "64:ff9b::808:808": "",
	} {
		got := forbiddenAddr(netip.MustParseAddr(addr))
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", addr, got, want)
		}
	}
}

func TestCheckURL(t *testing.T) {
	r := newRules([]string{"127.0.0.1:8701", "LocalHost:8702"})
	for _, tc := range []struct {
		url  string
		top  bool
		want string // "" allowed, else a part of the reason
	}{
		{"https://example.org/a?b=c", true, ""},
		{"http://example.org:8080/", true, ""},
		{"wss://example.org/socket", false, ""},
		{"about:blank", true, ""},
		{"about:srcdoc", true, ""},
		{"about:config", true, "only web pages"},
		{"data:image/png;base64,AAAA", false, ""},
		{"data:text/html,<h1>x</h1>", true, "data: address"},
		{"blob:https://example.org/1234", false, ""},
		{"file:///etc/passwd", true, "files of the machine"},
		{"FILE:///etc/passwd", true, "files of the machine"},
		{"chrome://settings", true, "only web pages"},
		{"chrome-extension://abc/x.html", true, "only web pages"},
		{"view-source:https://example.org", true, "only web pages"},
		{"devtools://devtools/bundled/inspector.html", true, "only web pages"},
		{"javascript:alert(1)", true, "only web pages"},
		{"ftp://example.org/x", true, "only web pages"},
		{"example.org", true, "no scheme"},
		{"http://", true, "no host"},
		{"http://127.0.0.1/", true, "loopback"},
		{"http://127.0.0.1:9999/", true, "loopback"},
		{"http://localhost/", true, "loopback"},
		{"http://LOCALHOST:3000/", true, "loopback"},
		{"http://app.localhost/", true, "loopback"},
		{"http://localhost./", true, "loopback"},
		{"http://[::1]/", true, "loopback"},
		{"http://10.0.0.1/", false, "private"},
		{"https://192.168.1.1:8443/", true, "private"},
		{"http://169.254.169.254/latest/meta-data/", false, "metadata"},
		{"http://[fd00:ec2::254]/", false, "metadata"},
		{"http://user:pass@10.0.0.1/", true, "private"},
		// the development allow list: exactly these host:port pairs
		{"http://127.0.0.1:8701/news", true, ""},
		{"http://localhost:8702/embed", true, ""},
		{"http://127.0.0.1:8702/", true, "loopback"},
		{"http://localhost:8701/", true, "loopback"},
		{"https://127.0.0.1:8701/", true, ""},
	} {
		got := r.checkURL(tc.url, tc.top)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s (top=%v): got %q, want %q", tc.url, tc.top, got, tc.want)
		}
	}
	if newRules(nil).checkURL("http://127.0.0.1:8701/", true) == "" {
		t.Error("without the allow list loopback must be refused")
	}
}

// fakeEgress is the proxy with a made-up name service and a dialer
// that records where connections go instead of making them.
func fakeEgress(t *testing.T, names map[string][]string, allow ...string) (*egress, *[]string) {
	t.Helper()
	e, err := newEgress(newRules(allow))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.close)
	var dialled []string
	lookups := map[string]int{}
	e.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		answers, ok := names[host]
		if !ok {
			return nil, errors.New("no such host")
		}
		// A rebinding name answers differently every time it is asked.
		a := answers[lookups[host]%len(answers)]
		lookups[host]++
		var out []netip.Addr
		for _, s := range strings.Split(a, ",") {
			out = append(out, netip.MustParseAddr(s))
		}
		return out, nil
	}
	e.dialIP = func(_ context.Context, _, addr string) (net.Conn, error) {
		dialled = append(dialled, addr)
		c, _ := net.Pipe()
		return c, nil
	}
	return e, &dialled
}

func TestEgressDialsOnlyCheckedAddresses(t *testing.T) {
	e, dialled := fakeEgress(t, map[string][]string{
		"public.example":  {"93.184.216.34"},
		"inside.example":  {"10.0.0.5"},
		"mixed.example":   {"93.184.216.34,127.0.0.1"},
		"rebind.example":  {"93.184.216.34", "127.0.0.1"},
		"meta.example":    {"169.254.169.254"},
		"mapped.example":  {"::ffff:192.168.1.1"},
		"fixture.example": {"127.0.0.1"},
	}, "fixture.example:8701")
	ctx := context.Background()
	for addr, want := range map[string]string{
		"public.example:443":   "93.184.216.34:443", // the checked address is dialled, not the name
		"93.184.216.34:80":     "93.184.216.34:80",
		"inside.example:80":    "",
		"mixed.example:80":     "", // one bad address spoils the name
		"meta.example:80":      "",
		"mapped.example:443":   "",
		"127.0.0.1:8080":       "",
		"[::1]:8080":           "",
		"10.0.0.5:5432":        "",
		"unknown.example:80":   "",
		"fixture.example:8701": "fixture.example:8701", // allowed as written
		"fixture.example:8702": "",                     // another port is not
	} {
		*dialled = nil
		c, err := e.dial(ctx, "tcp", addr)
		got := ""
		if err == nil {
			c.Close()
			got = (*dialled)[0]
		}
		if got != want {
			t.Errorf("%s: dialled %q (%v), want %q", addr, got, err, want)
		}
		var blocked *errBlocked
		if want == "" && addr != "unknown.example:80" && !errors.As(err, &blocked) {
			t.Errorf("%s: refused with %v, want a rule's refusal", addr, err)
		}
	}
	// DNS rebinding: public on the first question, loopback on the
	// second. Each connection asks once and connects to what it checked,
	// so the second connection is refused and the first never went to
	// loopback.
	*dialled = nil
	if c, err := e.dial(ctx, "tcp", "rebind.example:80"); err != nil || (*dialled)[0] != "93.184.216.34:80" {
		t.Errorf("first connection: %v %v", err, *dialled)
	} else {
		c.Close()
	}
	if _, err := e.dial(ctx, "tcp", "rebind.example:80"); err == nil {
		t.Errorf("the rebound name was dialled: %v", *dialled)
	}
	if why := e.lastBlock("rebind.example"); !strings.Contains(why, "loopback") {
		t.Errorf("lastBlock: %q", why)
	}
}

func TestEgressOverHTTP(t *testing.T) {
	// A real site on loopback, allowed by its port; and a second one, not.
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Connection") != "" {
			t.Error("a proxy header reached the site")
		}
		io.WriteString(w, "hello from "+r.URL.Path)
	}))
	defer site.Close()
	secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the forbidden server was reached")
	}))
	defer secret.Close()
	e, err := newEgress(newRules([]string{strings.TrimPrefix(site.URL, "http://")}))
	if err != nil {
		t.Fatal(err)
	}
	defer e.close()
	proxy, _ := url.Parse("http://" + e.addr())
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	resp, err := client.Get(site.URL + "/page")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "hello from /page" {
		t.Errorf("through the proxy: %q", b)
	}
	if resp, err := client.Get(secret.URL + "/x"); err == nil {
		resp.Body.Close()
		t.Errorf("a forbidden address answered with %d", resp.StatusCode)
	}
	// CONNECT (https, WebSockets) to a forbidden address is refused.
	conn, err := net.Dial("tcp", e.addr())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "CONNECT "+strings.TrimPrefix(secret.URL, "http://")+" HTTP/1.1\r\nHost: x\r\n\r\n")
	line := make([]byte, 12)
	io.ReadFull(conn, line)
	if string(line) != "HTTP/1.1 403" {
		t.Errorf("CONNECT to loopback: %q", line)
	}
	// The proxy is not a web server.
	if resp, err := http.Get("http://" + e.addr() + "/"); err == nil {
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("a direct request: %d", resp.StatusCode)
		}
	}
}

func TestNormalizeFill(t *testing.T) {
	want := []fieldArg{{"Email", "ada@example.org"}, {"Name", "Ada"}}
	for name, tc := range map[string]struct {
		ref    any
		text   string
		fields any
		want   []fieldArg
	}{
		"the documented object":  {nil, "", map[string]any{"Name": "Ada", "Email": "ada@example.org"}, want},
		"ref and text":           {float64(7), "Ada", nil, []fieldArg{{"7", "Ada"}}},
		"a label as ref":         {"Name", "Ada", nil, []fieldArg{{"Name", "Ada"}}},
		"ref and no text clears": {"7", "", nil, []fieldArg{{"7", ""}}},
		// the three shapes qwen4 produced in the spike
		"fields as ref and text":      {nil, "", map[string]any{"ref": "7", "text": "Ada"}, []fieldArg{{"7", "Ada"}}},
		"an array of one-key objects": {nil, "", []any{map[string]any{"Name": "Ada"}, map[string]any{"Email": "ada@example.org"}}, want},
		"ref and fields together":     {float64(7), "", map[string]any{"Name": "Ada", "Email": "ada@example.org"}, want},
		// and their relatives
		"ref, text and fields":           {float64(9), "hello", map[string]any{"Name": "Ada"}, []fieldArg{{"9", "hello"}, {"Name", "Ada"}}},
		"fields as a JSON string":        {nil, "", `{"Name":"Ada","Email":"ada@example.org"}`, want},
		"an array of ref and text":       {nil, "", []any{map[string]any{"ref": float64(7), "text": "Ada"}, map[string]any{"ref": "8", "value": "x"}}, []fieldArg{{"7", "Ada"}, {"8", "x"}}},
		"booleans, numbers and null":     {nil, "", map[string]any{"Copy": true, "Age": float64(36), "Note": nil}, []fieldArg{{"Age", "36"}, {"Copy", true}, {"Note", ""}}},
		"a form with a field called ref": {nil, "", map[string]any{"ref": "A-17", "Name": "Ada", "Email": "x"}, []fieldArg{{"Email", "x"}, {"Name", "Ada"}, {"ref", "A-17"}}},
	} {
		got, errText := normalizeFill(tc.ref, tc.text, tc.fields)
		if errText != "" || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v (%s), want %v", name, got, errText, tc.want)
		}
	}
	for name, tc := range map[string]struct{ fields any }{
		"nothing":           {nil},
		"an empty object":   {map[string]any{}},
		"a broken string":   {"{Name: Ada"},
		"an array of words": {[]any{"Name", "Ada"}},
		"a nested object":   {map[string]any{"Name": map[string]any{"first": "Ada"}}},
	} {
		if got, errText := normalizeFill(nil, "", tc.fields); errText == "" || !strings.Contains(errText, `Example: {"action":"fill","fields":{"Name":"Ada"`) {
			t.Errorf("%s: got %v and %q, want an error with the example", name, got, errText)
		}
	}
}

func TestMatchValues(t *testing.T) {
	filled := []filledValue{{label: "Name", value: "Ada Lovelace"}, {label: "Email", value: "ada@example.org"},
		{label: "Message", value: "hello\nthere \"friend\""}, {label: "Password", value: "p&ss=w0rd", masked: true},
		{label: "Age", value: "36"}, {label: "PIN", value: "7", masked: true}, {label: "CV", value: "cv.pdf", file: true}}
	labels := func(vs []filledValue) string {
		var l []string
		for _, v := range vs {
			l = append(l, v.label)
		}
		return strings.Join(l, ",")
	}
	for name, tc := range map[string]struct {
		url, body string
		multipart bool
		want      string
	}{
		"a urlencoded form":     {"https://x.example/form", "name=Ada+Lovelace&email=ada%40example.org&csrf=1", false, "Name,Email"},
		"percent-twenty":        {"https://x.example/form", "name=Ada%20Lovelace", false, "Name"},
		"line ends as CR LF":    {"https://x.example/form", "message=hello%0D%0Athere+%22friend%22", false, "Message"},
		"JSON":                  {"https://x.example/api", `{"name":"Ada Lovelace","msg":"hello\nthere \"friend\""}`, false, "Name,Message"},
		"a GET form":            {"https://x.example/search?q=Ada+Lovelace&lang=en", "", false, "Name"},
		"in the path":           {"https://x.example/users/ada@example.org/edit", "", false, "Email"},
		"a password, encoded":   {"https://x.example/login", "user=x&pass=p%26ss%3Dw0rd", false, "Password"},
		"multipart with a file": {"https://x.example/up", "", true, "CV"},
		"a file is not looked for in other bodies": {"https://x.example/up", "cv.pdf", false, ""},
		"short values are not looked for":          {"https://x.example/a?page=36&n=7", "", false, "PIN"},
		"nothing of ours":                          {"https://x.example/track", `{"event":"view"}`, false, ""},
		"a broken percent":                         {"https://x.example/a", "x=100%&name=Ada+Lovelace", false, "Name"},
	} {
		if got := labels(matchValues(filled, tc.url, tc.body, tc.multipart)); got != tc.want {
			t.Errorf("%s: matched %q, want %q", name, got, tc.want)
		}
	}
}

func TestSummary(t *testing.T) {
	u, _ := url.Parse("https://Shop.Example:8443/checkout/pay?step=2&ref=Ada")
	r := &heldReq{u: u, method: "POST", ctype: "application/x-www-form-urlencoded; charset=utf-8",
		body: "name=Ada&card=4111&csrf=abc&pass=hunter22",
		matched: []filledValue{{label: "Name", value: "Ada"}, {label: "Password", value: "hunter22", masked: true},
			{label: "", value: "4111"}, {label: "Receipt", value: "r.pdf", file: true}}}
	s := summarize(r)
	want := Summary{Origin: "https://shop.example:8443", Path: "/checkout/pay", Method: "POST",
		Fields: []SummaryField{{Label: "Name", Value: "Ada"}, {Label: "Password", Value: maskText, Masked: true}, {Label: "", Value: "4111"}},
		Files:  []string{"r.pdf"}, OtherFields: []string{"csrf", "step"}}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("summary:\n got %+v\nwant %+v", s, want)
	}
	text := confirmText([]Summary{s})
	for _, part := range []string{"The page wants to send this to https://shop.example:8443/checkout/pay (POST):",
		"- Name: Ada\n", "- Password: ••••••\n", "- (no label): 4111\n", "- File: r.pdf\n",
		"Also in the request, not typed by the browser: csrf, step\n"} {
		if !strings.Contains(text, part) {
			t.Errorf("the text lacks %q:\n%s", part, text)
		}
	}
	if strings.Contains(text, "hunter22") || strings.Contains(text, "abc") {
		t.Errorf("a masked or foreign value is in the text:\n%s", text)
	}
	// JSON bodies give their keys; a request of nothing we typed says so.
	r = &heldReq{u: u, method: "PUT", ctype: "application/json", body: `{"city":"Sofia","gift":true}`,
		matched: []filledValue{{label: "City", value: "Sofia"}}}
	if s = summarize(r); !reflect.DeepEqual(s.OtherFields, []string{"gift", "ref", "step"}) {
		t.Errorf("JSON other fields: %v", s.OtherFields)
	}
	r = &heldReq{u: u, method: "POST"}
	if text = confirmText([]Summary{summarize(r)}); !strings.Contains(text, "nothing the browser typed was recognised") {
		t.Errorf("an empty summary: %s", text)
	}
}

func TestPolicyAsks(t *testing.T) {
	for _, tc := range []struct {
		p    Policy
		host string
		asks bool
	}{
		{Policy{}, "example.org", true},
		{Policy{Mode: "ask"}, "example.org", true},
		{Policy{Mode: "never"}, "example.org", false},
		{Policy{Mode: "allow-domains", Domains: []string{"example.org"}}, "example.org", false},
		{Policy{Mode: "allow-domains", Domains: []string{" Example.ORG "}}, "www.example.org", false},
		{Policy{Mode: "allow-domains", Domains: []string{".example.org"}}, "a.b.example.org", false},
		{Policy{Mode: "allow-domains", Domains: []string{"example.org"}}, "notexample.org", true},
		{Policy{Mode: "allow-domains", Domains: []string{"example.org"}}, "example.org.evil.test", true},
		{Policy{Mode: "allow-domains", Domains: []string{""}}, "example.org", true},
		{Policy{Mode: "allow-domains"}, "example.org", true},
		{Policy{Mode: "something else"}, "example.org", true},
	} {
		if got := tc.p.asks(tc.host); got != tc.asks {
			t.Errorf("%+v for %s: asks=%v", tc.p, tc.host, got)
		}
	}
}

func TestSafeName(t *testing.T) {
	for raw, want := range map[string]string{
		"report.pdf":                         "report.pdf",
		"../../../etc/cron.d/.evil job.sh":   "evil job.sh",
		`..\..\windows\system32\evil.dll`:    "evil.dll",
		"/etc/passwd":                        "passwd",
		".bashrc":                            "bashrc",
		"..":                                 "download",
		"":                                   "download",
		"a\x00b\nc\td.txt":                   "ab c d.txt",
		`we<ird>:"na|me?*.txt`:               "weirdname.txt",
		"  spaced   out .txt ":               "spaced out .txt",
		"Jahresbericht für 2026 – final.pdf": "Jahresbericht für 2026 – final.pdf",
		"\u202Egpj.exe":                      "gpj.exe", // a right-to-left override
		strings.Repeat("x", 300) + ".pdf":    strings.Repeat("x", 116) + ".pdf",
	} {
		if got := SafeName(raw); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestNormOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://Example.org":      "https://example.org",
		"https://example.org/":     "https://example.org",
		"https://example.org:443":  "https://example.org",
		"http://example.org:80/x":  "http://example.org",
		"https://example.org:8443": "https://example.org:8443",
		"http://127.0.0.1:8701":    "http://127.0.0.1:8701",
		"example.org":              "",
		"":                         "",
	} {
		if got := normOrigin(in); got != want {
			t.Errorf("normOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHonestUA(t *testing.T) {
	own := "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/159.0.0.0 Safari/537.36"
	if got := honestUA(own); strings.Contains(got, "Headless") || !strings.Contains(got, " Chrome/159.0.0.0 Safari/537.36") {
		t.Errorf("honestUA: %s", got)
	}
	// headless_shell sends the full version; a desktop Chromium does not.
	full := strings.Replace(own, "159.0.0.0", "159.0.8154.107", 1)
	if got := honestUA(full); !strings.Contains(got, " Chrome/159.0.0.0 Safari/537.36") {
		t.Errorf("honestUA of the full version: %s", got)
	}
	md := uaMetadata("HeadlessChrome/159.0.8154.107")
	if b := md["brands"].([]cdp.M); b[0]["brand"] != "Chromium" || b[0]["version"] != "159" || md["platform"] != "Linux" {
		t.Errorf("client hints: %v", md)
	}
	if acceptLang("de-DE") != "de-DE,de,en" || acceptLang("en-US") != "en-US,en" {
		t.Errorf("acceptLang: %s %s", acceptLang("de-DE"), acceptLang("en-US"))
	}
}

func TestConfigFromEnv(t *testing.T) {
	t.Setenv("ASSISTANTS_BROWSER_BIN", "/bin/true")
	t.Setenv("ASSISTANTS_BROWSER_TOKEN", "short")
	if _, err := FromEnv(); err == nil || strings.Contains(err.Error(), "short") {
		t.Errorf("a short token: %v", err)
	}
	t.Setenv("ASSISTANTS_BROWSER_TOKEN", strings.Repeat("k", 32))
	t.Setenv("ASSISTANTS_BROWSER_ALLOW_HOSTS", " 127.0.0.1:8701 , LOCALHOST:8702,")
	t.Setenv("ASSISTANTS_BROWSER_IDLE_MINUTES", "0.5")
	t.Setenv("ASSISTANTS_BROWSER_MAX_CONTEXTS", "7")
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8090" || c.MaxContexts != 7 || c.IdleTTL.Seconds() != 30 || c.HoldTimeout.Seconds() != 120 ||
		c.ActionTimeout.Seconds() != 30 || c.MaxDownload != 50<<20 || c.MaxDownloads != 20 || c.NavPerMinute != 30 ||
		!reflect.DeepEqual(c.AllowHosts, []string{"127.0.0.1:8701", "localhost:8702"}) {
		t.Errorf("config: %+v", c)
	}
	// The limits the bots' browsers share: the defaults, then the
	// variables.
	if c.MaxBrowsers != 4 || c.MaxPages != 8 || c.EvictIdle != time.Minute || c.ShedPercent != 85 || c.Recycle != 5*time.Minute {
		t.Errorf("default limits: %+v", c)
	}
	t.Setenv("ASSISTANTS_BROWSER_MAX_BROWSERS", "2")
	t.Setenv("ASSISTANTS_BROWSER_MAX_PAGES", "5")
	t.Setenv("ASSISTANTS_BROWSER_EVICT_IDLE_SECONDS", "90")
	t.Setenv("ASSISTANTS_BROWSER_MEMORY_SHED_PERCENT", "70")
	if c, _ = FromEnv(); c.MaxBrowsers != 2 || c.MaxPages != 5 || c.EvictIdle != 90*time.Second || c.ShedPercent != 70 {
		t.Errorf("limits from the environment: %+v", c)
	}
	t.Setenv("ASSISTANTS_BROWSER_ALLOW_HOSTS", "")
	if c, _ = FromEnv(); len(c.AllowHosts) != 0 {
		t.Errorf("an empty allow list: %v", c.AllowHosts)
	}
}

// apiServer is the daemon's API without a browser: enough for the
// token and the routes.
func apiServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	token := strings.Repeat("s3", 20)
	p, err := NewPool(Config{Bin: "/nonexistent/chromium", Token: token, Scratch: t.TempDir()}, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(p.Handler())
	t.Cleanup(func() { srv.Close(); p.Close() })
	return srv, token
}

func do(t *testing.T, method, url, token, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestTokenAuth(t *testing.T) {
	srv, token := apiServer(t)
	if code, body := do(t, "GET", srv.URL+"/healthz", "", ""); code != 200 || !strings.Contains(body, `"ok":true`) {
		t.Errorf("healthz without a token: %d %s", code, body)
	}
	routes := []struct{ method, path string }{
		{"GET", "/v1/status"}, {"POST", "/v1/bots/b1/chats/c1/act"}, {"POST", "/v1/bots/b1/chats/c1/confirm"},
		{"GET", "/v1/bots/b1/chats/c1/downloads/d-1"}, {"PUT", "/v1/bots/b1/chats/c1/uploads?name=a.txt"},
		{"DELETE", "/v1/bots/b1/chats/c1"}, {"DELETE", "/v1/bots/b1"},
	}
	for _, r := range routes {
		for name, auth := range map[string]string{"no token": "", "a wrong token": "Bearer " + strings.Repeat("x", 40),
			"a prefix of the token": "Bearer " + token[:39], "the token and more": "Bearer " + token + "x",
			"no Bearer": token, "basic": "Basic " + token, "lower-case scheme": "bearer " + token} {
			code, body := do(t, r.method, srv.URL+r.path, auth, `{"action":"outline"}`)
			if code != http.StatusUnauthorized || strings.Contains(body, token) || body != "{\"error\":\"unauthorized\"}\n" {
				t.Errorf("%s %s with %s: %d %s", r.method, r.path, name, code, body)
			}
		}
	}
	code, body := do(t, "GET", srv.URL+"/v1/status", "Bearer "+token, "")
	if code != 200 || !strings.Contains(body, `"contexts":0`) || !strings.Contains(body, `"max_contexts_per_browser":3`) ||
		!strings.Contains(body, `"browsers":0`) || !strings.Contains(body, `"max_browsers":4`) || !strings.Contains(body, `"max_pages":8`) || !strings.Contains(body, `"bots":[]`) {
		t.Errorf("status: %d %s", code, body)
	}
	if !tokenOK(token, token) || tokenOK("", "") || tokenOK(token, "") || tokenOK("", token) {
		t.Error("tokenOK")
	}
}

func TestAPIRefusesBrokenCalls(t *testing.T) {
	srv, token := apiServer(t)
	auth := "Bearer " + token
	for _, tc := range []struct {
		method, path, body string
		code               int
		want               string
	}{
		{"POST", "/v1/bots/b1/chats/c1/act", "not json", 400, "JSON object"},
		{"POST", "/v1/bots/b1/chats/bad%20id/act", `{"action":"outline"}`, 400, "chat ids"},
		{"POST", "/v1/bots/bad%20id/chats/c1/act", `{"action":"outline"}`, 400, "bot and chat ids"},
		{"DELETE", "/v1/bots/b1", "", 200, `"stopped":false`},
		{"POST", "/v1/bots/b1/chats/c1/confirm", `{"token":"x","answer":"maybe"}`, 400, `yes\" or \"no`},
		{"POST", "/v1/bots/b1/chats/c1/confirm", `{"answer":"yes"}`, 400, "token"},
		{"PUT", "/v1/bots/b1/chats/c1/uploads", "data", 400, "name is missing"},
		{"GET", "/v1/bots/b1/chats/c1/downloads/d-nope", "", 404, "no such download"},
		{"GET", "/v1/bots/b1/chats/c1/act", "", 405, ""},
		{"GET", "/v1/nothing", "", 404, ""},
		// A verb for a chat without a page is the model's mistake, not
		// the API's: 200 with an error text that names the fix.
		{"POST", "/v1/bots/b1/chats/c1/act", `{"action":"read"}`, 200, `Use action \"open\" with a url first`},
		{"POST", "/v1/bots/b1/chats/c1/confirm", `{"token":"x","answer":"no"}`, 200, "no such confirmation waiting"},
		{"DELETE", "/v1/bots/b1/chats/c1", "", 200, `"closed":false`},
	} {
		code, body := do(t, tc.method, srv.URL+tc.path, auth, tc.body)
		if code != tc.code || !strings.Contains(body, tc.want) {
			t.Errorf("%s %s: %d %s, want %d with %q", tc.method, tc.path, code, body, tc.code, tc.want)
		}
	}
	// A browser that cannot start is an error text, not a crash, and
	// the binary's path is nobody's business.
	code, body := do(t, "POST", srv.URL+"/v1/bots/b1/chats/c1/act", auth, `{"action":"open","url":"https://example.org"}`)
	if code != 200 || !strings.Contains(body, "the browser could not be started") || strings.Contains(body, "nonexistent") {
		t.Errorf("open without a browser: %d %s", code, body)
	}
}

// openFDs counts the descriptors this process has open (Linux's own list).
func openFDs(t *testing.T) int {
	t.Helper()
	names, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skip("needs /proc/self/fd:", err)
	}
	return len(names)
}

// A browser that cannot be started leaves nothing behind: neither of the
// two pipes it would have talked through, nor its profile directory. A
// daemon that keeps failing to start browsers (no binary, a full disk,
// a refused sandbox) must not run out of descriptors.
func TestFailedStartLeavesNothingBehind(t *testing.T) {
	scratch := t.TempDir()
	cfg := Config{Bin: filepath.Join(scratch, "no-such-browser")}
	before := openFDs(t)
	const tries = 20
	for n := 0; n < tries; n++ {
		profile := filepath.Join(scratch, "profile-"+randomHex(6))
		if _, _, _, err := start(cfg, profile, "", ""); err == nil {
			t.Fatal("a browser that does not exist was started")
		}
		if _, err := os.Stat(profile); !os.IsNotExist(err) {
			t.Fatalf("the profile directory of a failed start is still there: %v", err)
		}
	}
	// The directory listing itself is one descriptor, open while it is read.
	if leaked := openFDs(t) - before; leaked > 2 {
		t.Errorf("%d failed starts leaked %d descriptors", tries, leaked)
	}
}

// The log of a call says the verb, the outcome and, for a failure, a
// reason of the daemon's own. It never says what was asked for: the
// address a call named is not in it.
func TestTheLogNamesOutcomesNotArguments(t *testing.T) {
	buf := &safeBuffer{}
	token := strings.Repeat("s3", 20)
	p, err := NewPool(Config{Bin: "/nonexistent/chromium", Token: token, Scratch: t.TempDir()}, log.New(buf, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(p.Handler())
	t.Cleanup(func() { srv.Close(); p.Close() })
	auth := "Bearer " + token
	chat := srv.URL + "/v1/bots/b1/chats/c1"
	do(t, "POST", chat+"/act", auth, `{"action":"open","url":"https://secret.example/page?token=hush"}`)
	do(t, "POST", chat+"/act", auth, `{"action":"read"}`)
	do(t, "POST", chat+"/act", auth, `{"action":"click","ref":"12"}`)
	do(t, "POST", chat+"/confirm", auth, `{"token":"nope","answer":"yes"}`)
	lines := buf.String()
	for _, want := range []string{
		`act bot=b1 chat=c1 action="open" state=error reason=browser-start`,
		`act bot=b1 chat=c1 action="read" state=error reason=no-page`,
		`act bot=b1 chat=c1 action="click" state=error reason=no-page`,
		`confirm bot=b1 chat=c1 answer=yes state=error`,
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("the log lacks %q:\n%s", want, lines)
		}
	}
	for _, secret := range []string{"secret.example", "hush", `"token"`} {
		if strings.Contains(lines, secret) {
			t.Errorf("the log carries an argument of a call (%q):\n%s", secret, lines)
		}
	}
	// A chat that never got a page has no session to end.
	if strings.Contains(lines, "browser session") {
		t.Errorf("a session was logged that never started:\n%s", lines)
	}
}

// actExtras is what the log adds to a call: counts, and the reason of a
// failure.
func TestActExtras(t *testing.T) {
	for _, tc := range []struct {
		res  Result
		want string
	}{
		{Result{State: "ok"}, ""},
		{Result{State: "error", Reason: "busy"}, " reason=busy"},
		{Result{State: "ok", Downloads: []*Download{{}, {}}}, " downloads=2"},
		{Result{State: "needs_confirmation", Confirmation: &Confirmation{Requests: []Summary{{}}}}, " held=1"},
		{Result{State: "ok", Screenshot: &Screenshot{}}, " screenshot"},
	} {
		if got := actExtras(tc.res); got != tc.want {
			t.Errorf("actExtras(%+v) = %q, want %q", tc.res, got, tc.want)
		}
	}
	// A failure without a reason of its own is not silent about why in
	// its text: that is the text the server shows; the log says only
	// that it failed.
	if actExtras(Result{State: "error", Text: "Error: http://x"}) != "" {
		t.Error("the text of a failure reached the log")
	}
}
