package browser

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/snonux/assistants/internal/browser/fixture"
)

// call does one request against the daemon's API as the server would.
func call(t *testing.T, srv *httptest.Server, token, method, path string, body any, out any) *http.Response {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if out != nil {
		defer resp.Body.Close()
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return resp
}

// TestAPIEndToEnd walks the whole contract of docs/browserd.md over
// HTTP: verbs, a held form and its confirmation, an upload, a download,
// status, closing the chat.
func TestAPIEndToEnd(t *testing.T) {
	_, site := shared(t)
	p, logs := startPool(t, site, nil)
	srv := httptest.NewServer(p.Handler())
	defer srv.Close()
	token := p.cfg.Token
	chat := "/v1/bots/api-bot/chats/api-" + randomHex(4)
	var res Result
	call(t, srv, token, "POST", chat+"/act", map[string]any{"action": "open", "url": site.A + "/form"}, &res)
	if res.State != "ok" || res.Title != "Write to us - Rila Gazette" || res.URL != site.A+"/form" {
		t.Fatalf("open: %+v", res)
	}
	call(t, srv, token, "POST", chat+"/act", map[string]any{"action": "fill",
		"fields": map[string]any{"Name": "Ada", "Email": "ada@example.org", "Message": "over http"}}, &res)
	wantText(t, res, `textbox "Name" = Ada`)
	call(t, srv, token, "POST", chat+"/act", map[string]any{"action": "click", "ref": "Send message", "policy": map[string]any{"mode": "ask"}}, &res)
	if res.State != "needs_confirmation" || res.Confirmation == nil || len(res.Confirmation.Requests) != 1 || res.Confirmation.ExpiresIn != 120 {
		t.Fatalf("click: %+v", res)
	}
	call(t, srv, token, "POST", chat+"/confirm", map[string]any{"token": res.Confirmation.Token, "answer": "yes"}, &res)
	wantText(t, res, "The user confirmed. It was sent.", "Thank you, Ada")

	handle := apiFiles(t, srv, token, chat, site)

	var st PoolStatus
	call(t, srv, token, "GET", "/v1/status", nil, &st)
	if st.Contexts != 1 || st.Browsers != 1 || st.ChromiumVersion == "" || len(st.Bots) != 1 || st.Bots[0].Bot != "api-bot" ||
		!st.Bots[0].Running || st.Bots[0].Contexts != 1 || st.Bots[0].RSSBytes == 0 || st.Bots[0].LastUsed.IsZero() {
		t.Errorf("status: %+v", st)
	}
	var closed struct{ Closed bool }
	call(t, srv, token, "DELETE", chat, nil, &closed)
	if !closed.Closed {
		t.Error("DELETE did not close the chat")
	}
	if resp := call(t, srv, token, "GET", chat+"/downloads/"+handle, nil, nil); resp.StatusCode != 404 {
		t.Errorf("a download of a closed chat: %d", resp.StatusCode)
	}
	// The bot's browser goes with the bot.
	var stopped struct{ Stopped bool }
	call(t, srv, token, "DELETE", "/v1/bots/api-bot", nil, &stopped)
	call(t, srv, token, "GET", "/v1/status", nil, &st)
	if !stopped.Stopped || st.Browsers != 0 || len(st.Bots) != 0 {
		t.Errorf("after DELETE of the bot: stopped=%v status=%+v", stopped.Stopped, st)
	}
	// The log names verbs and outcomes; never what was typed or opened.
	said := logs.String()
	if !strings.Contains(said, `bot=api-bot`) || !strings.Contains(said, `action="fill" state=ok`) || strings.Contains(said, "ada@example.org") || strings.Contains(said, "over http") ||
		strings.Contains(said, "/files/hostile") || strings.Contains(said, token) {
		t.Errorf("the log:\n%s", said)
	}
}

// apiFiles is the files part of the API test: an upload, then a
// download with its two names. It returns the download's handle.
func apiFiles(t *testing.T, srv *httptest.Server, token, chat string, site *fixture.Site) string {
	t.Helper()
	var res Result
	var up Upload
	resp := call(t, srv, token, "PUT", chat+"/uploads?name="+url.QueryEscape("my notes.txt"), []byte("abc"), &up)
	if resp.StatusCode != 200 || up.Name != "my notes.txt" || up.Size != 3 || !strings.HasPrefix(up.Handle, "u-") {
		t.Errorf("upload: %d %+v", resp.StatusCode, up)
	}
	call(t, srv, token, "POST", chat+"/act", map[string]any{"action": "open", "url": site.A + "/files/hostile"}, &res)
	if len(res.Downloads) != 1 {
		t.Fatalf("download: %+v", res)
	}
	resp = call(t, srv, token, "GET", chat+"/downloads/"+res.Downloads[0].Handle, nil, nil)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	name, _ := url.PathUnescape(resp.Header.Get("X-Download-Name"))
	raw, _ := url.PathUnescape(resp.Header.Get("X-Download-Raw-Name-Untrusted"))
	if resp.StatusCode != 200 || !strings.Contains(string(body), "echo pwned") || resp.Header.Get("Content-Type") != "application/octet-stream" ||
		name != res.Downloads[0].Name || strings.ContainsAny(name, `/\`) || raw != res.Downloads[0].RawName {
		t.Errorf("GET download: %d name=%q raw=%q type=%q", resp.StatusCode, name, raw, resp.Header.Get("Content-Type"))
	}
	return res.Downloads[0].Handle
}
