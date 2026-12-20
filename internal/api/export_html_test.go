package api

import (
	"strings"
	"testing"
	"time"
)

func TestExportHTML(t *testing.T) {
	e := newEnv(t)
	e.models()
	b := e.bot("Ada")
	up, err := e.server.Uploads.Save("boat.png", tinyPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	question, _, err := e.server.Uploads.Attach("<script>inline text</script> ![photo](https://example.org/x)", []string{up.ID}, true)
	if err != nil {
		t.Fatal(err)
	}
	e.chatFile(b.ID, chatA, `Boats <example>`, question, time.Now())
	path := "/api/bots/" + b.ID + "/chats/" + chatA + "/export?format=html"
	resp, body := e.get(path, true)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/html; charset=utf-8" ||
		resp.Header.Get("Content-Disposition") != `attachment; filename="boats-example.html"` {
		t.Fatalf("export: %d %v", resp.StatusCode, resp.Header)
	}
	for _, want := range []string{"<!doctype html>", "<title>Boats &lt;example&gt;</title>", "gemma4 31B", "&lt;script&gt;inline text&lt;/script&gt;", "[photo: boat.png]"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, absent := range []string{"<script", "<img", "SECRET", up.ID} {
		if strings.Contains(body, absent) {
			t.Errorf("unexpected %q", absent)
		}
	}
	_, withTools := e.get(path+"&tools=1", true)
	if !strings.Contains(withTools, "SECRET-OUTPUT") || strings.Contains(withTools, "SECRET-THOUGHT") {
		t.Error("wanted tool output without thinking")
	}
	if resp, _ := e.get(path, false); resp.StatusCode != 401 {
		t.Errorf("without the password: %d", resp.StatusCode)
	}
}
