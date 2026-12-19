package api

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Memory is edited through the API; only MEMORY.md and memory/*.md of
// the bot may be named, and an emptied topic file is removed.
func TestMemoryReadWrite(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	base := "/api/bots/" + b.ID + "/memory"
	put := func(name, content string) int {
		return e.do("PUT", base, map[string]string{"name": name, "content": content}, nil)
	}
	if put("MEMORY.md", "- memory/boat.md: the boat\n") != 200 || put("memory/boat.md", "Kittiwake") != 200 {
		t.Fatal("writing memory failed")
	}
	var out struct{ Files []memoryFile }
	e.do("GET", base, nil, &out)
	if len(out.Files) != 2 || out.Files[0].Name != "MEMORY.md" || out.Files[1].Content != "Kittiwake" {
		t.Fatalf("memory: %+v", out.Files)
	}
	for _, bad := range []string{"../bot.json", "memory/../../x.md", "memory/a/b.md", "notes.md", "memory/.hidden.md", "/etc/passwd", ""} {
		if code := put(bad, "x"); code != http.StatusBadRequest {
			t.Errorf("name %q: %d", bad, code)
		}
	}
	if put("memory/big.md", strings.Repeat("x", memoryFileCap+1)) != http.StatusBadRequest {
		t.Error("a file over the cap was taken")
	}
	// Emptied: the topic file goes, the index stays (it may be empty).
	put("memory/boat.md", "  \n")
	put("MEMORY.md", "")
	dir := filepath.Join(e.home, "bots", b.ID)
	if _, err := os.Stat(filepath.Join(dir, "memory", "boat.md")); !os.IsNotExist(err) {
		t.Error("the emptied topic file is still there")
	}
	if _, err := os.Stat(filepath.Join(dir, "MEMORY.md")); err != nil {
		t.Error("the index was removed")
	}
	if e.do("GET", "/api/bots/11111111-2222-3333-4444-555555555555/memory", nil, nil) != 404 {
		t.Error("memory of an unknown bot")
	}
}

func TestSkillsAndPrompts(t *testing.T) {
	e := newEnv(t)
	body := map[string]string{"content": "---\ndescription: Greets\n---\nSay hello to $@"}
	if e.do("PUT", "/api/prompts/greet", body, nil) != 200 || e.do("PUT", "/api/skills/cooking", body, nil) != 200 {
		t.Fatal("saving failed")
	}
	if _, err := os.Stat(filepath.Join(e.config, "skills", "cooking", "SKILL.md")); err != nil {
		t.Error(err)
	}
	var prompts struct{ Prompts []resource }
	e.do("GET", "/api/prompts", nil, &prompts)
	if len(prompts.Prompts) != 1 || prompts.Prompts[0].Name != "greet" || !strings.Contains(prompts.Prompts[0].Content, "Say hello") {
		t.Errorf("prompts: %+v", prompts.Prompts)
	}
	// (".." never arrives: the mux cleans the path first.)
	for _, bad := range []string{"Greet", "a_b", "-x", "a.b", strings.Repeat("a", 65)} {
		if code := e.do("PUT", "/api/prompts/"+bad, body, nil); code != http.StatusBadRequest {
			t.Errorf("name %q: %d", bad, code)
		}
		if code := e.do("DELETE", "/api/skills/"+bad, nil, nil); code != http.StatusBadRequest {
			t.Errorf("delete %q: %d", bad, code)
		}
	}
	if e.do("PUT", "/api/prompts/empty", map[string]string{"content": " "}, nil) != http.StatusBadRequest {
		t.Error("an empty prompt was saved")
	}
	e.do("DELETE", "/api/skills/cooking", nil, nil)
	e.do("DELETE", "/api/prompts/greet", nil, nil)
	if _, err := os.Stat(filepath.Join(e.config, "skills", "cooking")); !os.IsNotExist(err) {
		t.Error("the skill's directory is still there")
	}
	if _, err := os.Stat(filepath.Join(e.config, "prompts", "greet.md")); !os.IsNotExist(err) {
		t.Error("the prompt is still there")
	}
}

// The file browser shows the home and nothing else, and never serves a
// file as a page.
func TestFilesStayInsideTheHome(t *testing.T) {
	e := newEnv(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("server secret"), 0o644)
	_ = os.MkdirAll(filepath.Join(e.home, "bots", "x"), 0o755)
	_ = os.WriteFile(filepath.Join(e.home, "bots", "x", "page.html"), []byte("<script>alert(1)</script>"), 0o644)
	// What a hostile bot can do: point a link out of its home.
	_ = os.Symlink(outside, filepath.Join(e.home, "bots", "x", "link.txt"))
	_ = os.Symlink(filepath.Dir(outside), filepath.Join(e.home, "bots", "x", "dir"))

	get := func(p string) (*http.Response, string) {
		req, _ := http.NewRequest("GET", e.srv.URL+"/api/files?path="+p, nil)
		req.Header.Set("X-Assistants-Token", testToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp, string(data)
	}
	resp, body := get("bots/x")
	if resp.StatusCode != 200 || !strings.Contains(body, `"page.html"`) {
		t.Errorf("listing: %d %s", resp.StatusCode, body)
	}
	resp, body = get("bots/x/page.html")
	if body != "<script>alert(1)</script>" || resp.Header.Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") ||
		!strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("a file must come as a download: %v", resp.Header)
	}
	for _, p := range []string{"bots/x/link.txt", "bots/x/dir/secret.txt", "../", "bots/../../etc/passwd", "bots/x/../../.."} {
		if resp, body := get(p); resp.StatusCode == 200 || strings.Contains(body, "server secret") {
			t.Errorf("%s: %d %q", p, resp.StatusCode, body)
		}
	}
}

// A FIFO a bot leaves in its home must not hang the handlers that read
// the home (an ordinary open of a FIFO waits for a writer forever).
func TestFifoInTheHomeDoesNotHang(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	dir := filepath.Join(e.home, "bots", b.ID)
	_ = os.MkdirAll(filepath.Join(dir, "memory"), 0o755)
	_ = os.Remove(filepath.Join(dir, "MEMORY.md"))
	if err := syscall.Mkfifo(filepath.Join(dir, "MEMORY.md"), 0o644); err != nil {
		t.Skip("no FIFOs here:", err)
	}
	_ = syscall.Mkfifo(filepath.Join(dir, "memory", "trap.md"), 0o644)
	http.DefaultClient.Timeout = 5 * time.Second
	defer func() { http.DefaultClient.Timeout = 0 }()
	var out struct{ Files []memoryFile }
	if code := e.do("GET", "/api/bots/"+b.ID+"/memory", nil, &out); code != 200 {
		t.Errorf("memory: %d", code)
	}
	if code := e.do("GET", "/api/files?path=bots/"+b.ID+"/MEMORY.md", nil, nil); code != 404 {
		t.Errorf("a FIFO as a download: %d", code)
	}
}

// An editor's save must not undo what the bot wrote meanwhile.
func TestMemorySaveNoticesTheBotsWrite(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	base := "/api/bots/" + b.ID + "/memory"
	e.do("PUT", base, map[string]string{"name": "MEMORY.md", "content": "v1\n"}, nil)
	var out struct{ Files []memoryFile }
	e.do("GET", base, nil, &out)
	loaded := out.Files[0].Version
	if loaded == "" {
		t.Fatal("no version")
	}
	// The bot appends through the runner while the editor is open.
	file := filepath.Join(e.home, "bots", b.ID, "MEMORY.md")
	_ = os.WriteFile(file, []byte("v1\nremembered meanwhile\n"), 0o644)

	var failed struct{ Code string }
	save := map[string]string{"name": "MEMORY.md", "content": "v1 edited\n", "if": loaded}
	if code := e.do("PUT", base, save, &failed); code != http.StatusConflict || failed.Code != "conflict" {
		t.Fatalf("stale save: %d %+v", code, failed)
	}
	if data, _ := os.ReadFile(file); !strings.Contains(string(data), "remembered meanwhile") {
		t.Fatal("the bot's line is gone")
	}
	// Reloaded, the save goes through and names the new version.
	e.do("GET", base, nil, &out)
	save["if"] = out.Files[0].Version
	var ok struct{ Version string }
	if code := e.do("PUT", base, save, &ok); code != 200 || ok.Version == "" || ok.Version == save["if"] {
		t.Errorf("fresh save: %d %+v", code, ok)
	}
	// "new" guards a file the editor believes does not exist yet.
	topic := map[string]string{"name": "memory/a.md", "content": "x", "if": "new"}
	if e.do("PUT", base, topic, nil) != 200 || e.do("PUT", base, topic, nil) != http.StatusConflict {
		t.Error(`"if":"new" must work once`)
	}
	if e.do("PUT", base+"?force", topic, nil) != 200 {
		t.Error("force")
	}
}

func TestCreatedAnswersAreJSON(t *testing.T) {
	e := newEnv(t)
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/bots", strings.NewReader(`{"name":"Ada"}`))
	req.Header.Set("X-Assistants-Token", testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 201 || resp.Header.Get("Content-Type") != "application/json" {
		t.Errorf("%d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}

// A setting changed in one client is there for every other one.
func TestSettingsAreKeptOnTheServer(t *testing.T) {
	e := newEnv(t)
	var set Settings
	if e.do("GET", "/api/settings", nil, &set); set.EditorKeys != "standard" {
		t.Fatalf("default: %+v", set)
	}
	if code := e.do("PUT", "/api/settings", map[string]string{"editor_keys": "helix"}, nil); code != 200 {
		t.Fatal(code)
	}
	if e.do("GET", "/api/settings", nil, &set); set.EditorKeys != "helix" {
		t.Errorf("not kept: %+v", set)
	}
	if code := e.do("PUT", "/api/settings", map[string]string{"editor_keys": "emacs"}, nil); code != 400 {
		t.Errorf("an unknown key set: %d", code)
	}
	if code := e.do("PUT", "/api/settings", map[string]string{}, nil); code != 200 {
		t.Errorf("an empty change: %d", code)
	}
	if e.do("GET", "/api/settings", nil, &set); set.EditorKeys != "helix" {
		t.Errorf("an empty change lost it: %+v", set)
	}
	// Each field is changed on its own: the side panel's state does
	// not touch the keys, and the other way round.
	if code := e.do("PUT", "/api/settings", map[string]bool{"sidebar_hidden": true}, &set); code != 200 || !set.SidebarHidden || set.EditorKeys != "helix" {
		t.Errorf("sidebar_hidden: %d %+v", code, set)
	}
	if e.do("PUT", "/api/settings", map[string]string{"editor_keys": "vi"}, &set); !set.SidebarHidden || set.EditorKeys != "vi" {
		t.Errorf("the keys changed the side panel: %+v", set)
	}
}

// TestThemeSettings: the theme is "system" or one of the named themes,
// and the two themes "system" uses must each be of their kind.
func TestThemeSettings(t *testing.T) {
	e := newEnv(t)
	var set Settings
	if e.do("GET", "/api/settings", nil, &set); set.Theme != "system" || set.ThemeLight != "light" || set.ThemeDark != "dark" {
		t.Fatalf("defaults: %+v", set)
	}
	change := map[string]string{"theme": "cyber", "theme_light": "paper", "theme_dark": "midnight"}
	if code := e.do("PUT", "/api/settings", change, &set); code != 200 || set.Theme != "cyber" || set.ThemeLight != "paper" || set.ThemeDark != "midnight" {
		t.Fatalf("named themes: %d %+v", code, set)
	}
	for _, bad := range []map[string]string{{"theme": "neon"}, {"theme_light": "midnight"}, {"theme_dark": "paper"}, {"theme_dark": "system"}} {
		if code := e.do("PUT", "/api/settings", bad, nil); code != 400 {
			t.Errorf("%v: %d", bad, code)
		}
	}
	if e.do("GET", "/api/settings", nil, &set); set.Theme != "cyber" || set.ThemeLight != "paper" {
		t.Errorf("a refused change changed something: %+v", set)
	}
}
