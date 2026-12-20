package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/auth"
	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/devices"
	"git.buetow.org/assistants/internal/sessions"
)

func TestDeviceAccess(t *testing.T) {
	e := newEnv(t)
	e.server.DirectKey = "fixture"
	store := devices.Open(e.config)
	request := func(method, path, token, device, body string, tls bool) *httptest.ResponseRecorder {
		base := "http://example.test"
		if tls {
			base = "https://example.test"
		}
		r := httptest.NewRequest(method, base+"/api/devices/"+path, strings.NewReader(body))
		r.Header.Set(auth.TokenHeader, token)
		r.Header.Set("X-Assistants-Device", device)
		w := httptest.NewRecorder()
		e.server.Handler().ServeHTTP(w, r)
		return w
	}
	code, err := store.Code()
	if err != nil {
		t.Fatal(err)
	}
	body := "{\"code\":\"" + code + "\"}"
	if w := request("POST", "pair", testToken, "", body, false); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := request("POST", "pair", testToken, "", body, true)
	var paired struct{ Credential string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &paired) != nil || paired.Credential == "" {
		t.Fatal(w.Code)
	}
	if w := request("POST", "pair", testToken, "", body, true); w.Code != 403 {
		t.Fatal("code reused")
	}
	get := func(token string) *httptest.ResponseRecorder {
		return request("GET", "openrouter-key", testToken, token, "", true)
	}
	if get("").Code != 403 || get("other").Code != 403 {
		t.Fatal("unpaired access")
	}
	if w := get(paired.Credential); w.Code != 200 || !strings.Contains(w.Body.String(), "fixture") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("provisioning failed")
	}
	if w := request(http.MethodDelete, "current", testToken, paired.Credential, "", true); w.Code != 200 || get(paired.Credential).Code != 403 {
		t.Fatal("revocation failed")
	}
}

func TestImportDirect(t *testing.T) {
	e := newEnv(t)
	bot := e.bot("Direct")
	route := "/api/bots/" + bot.ID + "/chats/import"
	x := exchange{ID: bots.NewID(), Prompt: "hello", Answer: "answer", Model: "provider/model", Sent: time.Now(), Finished: time.Now()}
	send := func(status int) receipt {
		t.Helper()
		var result receipt
		if code := e.do("POST", route, x, &result); code != status {
			t.Fatalf("import status %d want %d", code, status)
		}
		return result
	}
	a := send(200)
	if a.Chat == "" || a.Revision != x.ID || send(200) != a {
		t.Fatal("lost response duplicated chat")
	}
	check := func(id string, count int) *sessions.Session {
		t.Helper()
		sess, err := e.server.Sessions.Read(bot.ID, id)
		if err != nil || sess.Messages != count {
			t.Fatalf("history: %v, want %d messages, got %+v", err, count, sess)
		}
		return sess
	}
	check(a.Chat, 2)
	x.Chat, x.Base, x.ID = a.Chat, a.Revision, bots.NewID()
	b := send(200)
	check(a.Chat, 4)
	x.ID = bots.NewID()
	send(409)
	x.Resolution, x.Expected = "branch", b.Revision
	branch := send(200)
	if check(branch.Chat, 4).ForkedFrom != a.Chat {
		t.Fatal("missing parent")
	}
	x.ID, x.Resolution = bots.NewID(), "merge"
	send(200)
	check(a.Chat, 6)
	x.ID = bots.NewID()
	send(409)
	select {
	case <-e.spawns:
		t.Fatal("import started pi")
	default:
	}
}

func TestDeviceTLS(t *testing.T) {
	s := Server{}
	r := httptest.NewRequest("GET", "http://example.test/api/devices/openrouter-key", nil)
	r.RemoteAddr = "192.0.2.7:443"
	r.Header.Set("X-Forwarded-Proto", "https")
	if s.deviceTLS(r) {
		t.Fatal("untrusted proxy")
	}
	s.DeviceProxyCIDR = "192.0.2.7/32"
	if !s.deviceTLS(r) {
		t.Fatal("missing TLS indication")
	}
	r.RemoteAddr = "192.0.2.8:443"
	if s.deviceTLS(r) {
		t.Fatal("wrong network")
	}
}

func TestImportAttachmentAndPendingReceipt(t *testing.T) {
	e := newEnv(t)
	bot := e.bot("Files")
	code, up, _ := e.uploadTo("", "note.txt", []byte("phone note"))
	if code != 201 {
		t.Fatal(code)
	}
	x := exchange{ID: bots.NewID(), Attachments: []string{up.ID}, Answer: "thanks", Model: "provider/model", Sent: time.Now(), Finished: time.Now()}
	ack, err := e.server.importOnce(bot.ID, x)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate process loss immediately after the runner committed.
	p := filepath.Join(e.config, "state", "imports", bot.ID, x.ID)
	if err := os.Rename(p, p+".pending"); err != nil {
		t.Fatal(err)
	}
	if again, err := e.server.importOnce(bot.ID, x); err != nil || again != ack {
		t.Fatalf("receipt recovery %v %+v", err, again)
	}
	sess, err := e.server.Sessions.Read(bot.ID, ack.Chat)
	if err != nil || len(sess.Entries) != 2 {
		t.Fatalf("missing history: %v", err)
	}
	files := sessions.Attachments(sess.Entries[0].Message)
	if len(files) != 1 || files[0].ID != up.ID {
		t.Fatalf("attachments: %+v", files)
	}
	c, err := e.server.Chats.Open(bot.ID, ack.Chat)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Prompt(t.Context(), "hold", nil, false); err != nil {
		t.Fatal(err)
	}
	x.ID, x.Chat, x.Base = bots.NewID(), ack.Chat, ack.Revision
	var response map[string]string
	if status := e.do("POST", "/api/bots/"+bot.ID+"/chats/import", x, &response); status != 409 || response["code"] != "busy" {
		t.Fatalf("busy: %d %+v", status, response)
	}
}
