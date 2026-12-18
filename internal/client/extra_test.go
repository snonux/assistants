package client

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExtraMethodsHitTheDocumentedRoutes(t *testing.T) {
	type call struct{ method, path, body, token string }
	var got []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, call{r.Method, r.URL.RequestURI(), string(b), r.Header.Get("X-Assistants-Token")})
		switch r.URL.Path {
		case "/api/bots":
			io.WriteString(w, `{"bots":[{"id":"b","name":"Ada","chats":3,"running":1,"last_chat":"c9"}]}`)
		case "/api/bots/b/commands":
			io.WriteString(w, `{"commands":[{"name":"memory","description":"d","argument_hint":"[topic]","source":"prompt"}]}`)
		case "/api/settings":
			if r.Method == "PUT" {
				io.WriteString(w, `{"editor_keys":"vi","sidebar_hidden":true}`)
			} else {
				io.WriteString(w, `{"editor_keys":"helix","sidebar_hidden":true}`)
			}
		case "/healthz":
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(401)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")

	list, err := c.BotList()
	if err != nil || len(list) != 1 || list[0].Chats != 3 || list[0].Running != 1 || list[0].LastChat != "c9" || list[0].Name != "Ada" {
		t.Errorf("BotList = %+v, %v", list, err)
	}
	cmds, err := c.Commands("b")
	if err != nil || len(cmds) != 1 || cmds[0].Hint != "[topic]" {
		t.Errorf("Commands = %+v, %v", cmds, err)
	}
	if err := c.SetModel("b", "c", "p/m"); err != nil {
		t.Error(err)
	}
	if set, err := c.Settings(); err != nil || set.EditorKeys != "helix" {
		t.Errorf("Settings = %+v, %v", set, err)
	}
	// Only the field the terminal client owns goes out: the server
	// keeps what is not sent.
	set, err := c.PutSettings(Settings{EditorKeys: "vi"})
	if last := got[len(got)-1]; err != nil || set.EditorKeys != "vi" || last.method != "PUT" || last.path != "/api/settings" || last.body != `{"editor_keys":"vi"}` {
		t.Errorf("PutSettings = %+v, %v, sent %+v", set, err, last)
	}
	if err := c.RenameChat("b", "c", "New name"); err != nil {
		t.Error(err)
	}
	if err := c.PutMemory("b", "memory/x.md", "text"); err != nil {
		t.Error(err)
	}
	status, hdr, _, err := c.Probe("/healthz")
	if err != nil || status != 401 || hdr.Get("WWW-Authenticate") == "" {
		t.Errorf("Probe = %d %v %v", status, hdr, err)
	}
	want := []call{
		{"PUT", "/api/bots/b/chats/c/model", `{"model":"p/m"}`, "tok"},
		{"GET", "/api/settings", ``, "tok"},
		{"PUT", "/api/settings", `{"editor_keys":"vi"}`, "tok"},
		{"PATCH", "/api/bots/b/chats/c", `{"name":"New name"}`, "tok"},
		{"PUT", "/api/bots/b/memory", `{"name":"memory/x.md","content":"text"}`, "tok"},
	}
	for i, w := range want {
		g := got[2+i]
		var a, b any
		_ = json.Unmarshal([]byte(g.body), &a)
		_ = json.Unmarshal([]byte(w.body), &b)
		if g.method != w.method || g.path != w.path || g.token != w.token || !jsonEqual(a, b) {
			t.Errorf("call %d = %+v, want %+v", i, g, w)
		}
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestUploadBytes(t *testing.T) {
	var name, content string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, h, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		data, _ := io.ReadAll(f)
		name, content = h.Filename, string(data)
		io.WriteString(w, `{"id":"u1","name":"stdin.txt","kind":"text","size":5}`)
	}))
	defer srv.Close()
	up, err := New(srv.URL, "t").UploadBytes("stdin.txt", []byte("hello"))
	if err != nil || up.ID != "u1" || up.Kind != "text" || name != "stdin.txt" || content != "hello" {
		t.Errorf("%+v %v %q %q", up, err, name, content)
	}
}

func TestPutMemoryIfSendsTheVersionAndReportsAConflict(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(data))
		if strings.Contains(string(data), `"if":"old"`) {
			w.WriteHeader(409)
			io.WriteString(w, `{"error":"the file changed","code":"conflict"}`)
			return
		}
		io.WriteString(w, `{"ok":true,"version":"v2"}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")
	v, err := c.PutMemoryIf("b", "MEMORY.md", "x", "v1")
	if err != nil || v != "v2" {
		t.Fatalf("v=%q err=%v", v, err)
	}
	if bodies[0] != `{"name":"MEMORY.md","content":"x","if":"v1"}` {
		t.Errorf("body = %s", bodies[0])
	}
	_, err = c.PutMemoryIf("b", "MEMORY.md", "x", "old")
	var e *Error
	if !IsConflict(err) || !errors.As(err, &e) || e.Code != "conflict" {
		t.Errorf("err = %v", err)
	}
	if IsConflict(errors.New("other")) {
		t.Error("only a 409 is a conflict")
	}
}
