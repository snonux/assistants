package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPresetsAccentsAndServerMessage(t *testing.T) {
	if PresetOf(nil) != "full" || PresetOf([]string{"bash"}) != "noshell" || PresetOf([]string{"read"}) != "custom" {
		t.Error("PresetOf")
	}
	// The order of the tools does not matter.
	if PresetOf([]string{"ls", "find", "grep", "edit", "write", "read", "bash"}) != "chat" {
		t.Error("chat preset")
	}
	if p, ok := Preset("noshell"); !ok || len(p.Disabled) != 1 {
		t.Error("Preset")
	}
	if !ValidAccent("#4f6bed") || ValidAccent("red") || ValidAccent("#fff") {
		t.Error("ValidAccent")
	}
	if ServerMessage([]byte(`{"error":"too many wrong tries","code":"auth"}`)) != "too many wrong tries" || ServerMessage([]byte("<html>401</html>")) != "" {
		t.Error("ServerMessage")
	}
}

func TestSetThinkingHitsItsRoute(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.Path + " " + string(b)
		if string(b) == `{"thinking":"loud"}` {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"thinking must be off, minimal, low, medium or high","code":"bad_request"}`)
			return
		}
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "t")
	if err := c.SetThinking("b", "c", "high"); err != nil || got != `PUT /api/bots/b/chats/c/thinking {"thinking":"high"}` {
		t.Errorf("%v, %s", err, got)
	}
	if err := c.SetThinking("b", "c", "loud"); err == nil || err.(*Error).Status != 400 {
		t.Errorf("a wrong level is the server's 400: %v", err)
	}
}

func TestIndexLines(t *testing.T) {
	if l := IndexLine("family.md", ""); l != "- [family](memory/family.md): family" {
		t.Error(l)
	}
	idx := WithIndexLine("# Memory\n\n", IndexLine("family", "who is who"))
	if idx != "# Memory\n- [family](memory/family.md): who is who\n" {
		t.Errorf("%q", idx)
	}
	idx = WithIndexLine(idx, IndexLine("extended-family", "cousins"))
	if !Listed(idx, "family.md") || !Listed(idx, "extended-family.md") || Listed(idx, "amily.md") {
		t.Error("Listed matches whole names")
	}
	without := WithoutIndexLine(idx, "family.md")
	if Listed(without, "family.md") || !Listed(without, "extended-family.md") {
		t.Errorf("only the exact link target goes: %q", without)
	}
	if !ValidTopic("a-1") || ValidTopic("A") || ValidTopic("-a") || ValidTopic("a/b") {
		t.Error("ValidTopic")
	}
}

// The bot writes the index between our read and our write: the change
// is applied again to the newer text.
func TestUpdateIndexRetriesOnConflict(t *testing.T) {
	content, version, puts := "old\n", 1, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			json.NewEncoder(w).Encode(map[string]any{"files": []map[string]string{{"name": "MEMORY.md", "content": content, "version": "v" + string(rune('0'+version))}}})
			return
		}
		var body struct{ Content, If string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		puts++
		if puts == 1 { // the bot got there first
			content, version = "old\nbot's line\n", 2
			w.WriteHeader(409)
			io.WriteString(w, `{"error":"changed","code":"conflict"}`)
			return
		}
		if body.If != "v2" {
			t.Errorf("if = %q", body.If)
		}
		content = body.Content
		io.WriteString(w, `{"ok":true,"version":"v3"}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "t")
	err := c.UpdateIndex("b", func(s string) string { return WithIndexLine(s, "- mine") })
	if err != nil || content != "old\nbot's line\n- mine\n" || puts != 2 {
		t.Errorf("%v, %q, %d puts", err, content, puts)
	}
	if err := c.UpdateIndex("b", func(s string) string { return s }); err != nil || puts != 2 {
		t.Error("no change, no write")
	}
}
