package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"git.buetow.org/assistants/internal/client"
)

// adminServer is the part of the server the commands that change
// something talk to. It keeps memory files, skills and prompts, and
// records every request.
type adminServer struct {
	mu      sync.Mutex
	calls   []string // "METHOD path body"
	memory  map[string]string
	skills  map[string]string
	prompts map[string]string
	bots    string // the answer of GET /api/bots, when a test wants its own
	api     int    // the level /api/info reports; 0: a server that names none
}

func (a *adminServer) called(prefix string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.calls {
		if strings.HasPrefix(c, prefix) {
			return c
		}
	}
	return ""
}

func newAdminServer(t *testing.T) *adminServer {
	a := &adminServer{memory: map[string]string{}, skills: map[string]string{}, prompts: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.calls = append(a.calls, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		a.serve(w, r, body)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("ASSISTANTS_URL", srv.URL)
	t.Setenv("ASSISTANTS_PASSWORD", "pw")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	return a
}

func (a *adminServer) serve(w http.ResponseWriter, r *http.Request, body []byte) {
	kind := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/"), "/")[0]
	switch {
	case r.URL.Path == "/api/models":
		io.WriteString(w, `{"models":[
			{"id":"ollama-cloud/g","name":"Gemma","provider":"ollama","vision":true,"available":true,
			 "host":{"id":"ollama","label":"Ollama API","short":"Ollama","kind":"cloud"},"hosted":"Ollama API","hosted_short":"Ollama"},
			{"id":"openrouter/q","name":"Q","provider":"openrouter","available":false,"reason":"The server has no API key for openrouter."},
			{"id":"mac/x","name":"X","provider":"mac","available":true,"hosted":"Local Mac","hosted_short":"Mac"}]}`)
	case r.URL.Path == "/api/info":
		fmt.Fprintf(w, `{"version":"t","api":%d}`, a.api)
	case r.URL.Path == "/api/bots" && r.Method == "GET" && a.bots != "":
		io.WriteString(w, a.bots)
	case r.URL.Path == "/api/bots" && r.Method == "GET":
		io.WriteString(w, `{"bots":[{"id":"b1","name":"Ada","persona":"old persona","model":"p/m"}]}`)
	case r.URL.Path == "/api/bots" && r.Method == "POST":
		io.WriteString(w, `{"id":"b9","name":"Lin"}`)
	case r.URL.Path == "/api/bots/b1/duplicate":
		io.WriteString(w, `{"id":"b2","name":"Ada copy"}`)
	case r.URL.Path == "/api/bots/b1/memory" && r.Method == "GET":
		files := []map[string]string{}
		for _, name := range []string{"MEMORY.md", "memory/family.md", "memory/extended-family.md", "memory/tea.md"} {
			if c, ok := a.memory[name]; ok {
				files = append(files, map[string]string{"name": name, "content": c, "version": "v" + c})
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"files": files})
	case r.URL.Path == "/api/bots/b1/memory" && r.Method == "PUT":
		var p struct{ Name, Content, If string }
		_ = json.Unmarshal(body, &p)
		if _, exists := a.memory[p.Name]; exists && p.If == "new" {
			w.WriteHeader(409)
			io.WriteString(w, `{"error":"exists","code":"conflict"}`)
			return
		}
		if a.memory[p.Name] = p.Content; p.Content == "" {
			delete(a.memory, p.Name)
		}
		io.WriteString(w, `{"ok":true,"version":"v2"}`)
	case (kind == "skills" || kind == "prompts") && r.Method == "GET":
		store, list := a.skills, []map[string]string{}
		if kind == "prompts" {
			store = a.prompts
		}
		for name, content := range store {
			list = append(list, map[string]string{"name": name, "content": content})
		}
		json.NewEncoder(w).Encode(map[string]any{kind: list})
	case r.URL.Path == "/api/files" && r.URL.Query().Get("path") == "bots/b1":
		io.WriteString(w, `{"path":"bots/b1","entries":[{"name":"notes.md","size":2048},{"name":"memory","dir":true}]}`)
	case r.URL.Path == "/api/files":
		w.Header().Set("Content-Disposition", `attachment; filename="notes.md"`)
		io.WriteString(w, "a note"+evil)
	default:
		io.WriteString(w, `{"id":"b1","name":"Ada"}`)
	}
}

// editorThatWrites makes $EDITOR a script that replaces the file's
// content, like a user typing and saving.
func editorThatWrites(t *testing.T, text string) {
	t.Helper()
	script := filepath.Join(t.TempDir(), "ed.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s' '"+text+"' > \"$1\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", script)
}

func cli(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errb bytes.Buffer
	code = Main(args, strings.NewReader(stdin), &out, &errb)
	return out.String(), errb.String(), code
}

func TestLogoutForgetsThePasswordAndKeepsTheRest(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ASSISTANTS_PASSWORD", "")
	t.Setenv("ASSISTANTS_TOKEN", "")
	if err := writeConfigFile(Config{URL: "https://a.example", Token: "secret", BasicUser: "paul", BasicPass: "pp", EditorKeys: "vi"}); err != nil {
		t.Fatal(err)
	}
	out, _, code := cli(t, "", "logout")
	cfg, _ := readConfigFile()
	if code != 0 || cfg.Token != "" || cfg.BasicPass != "" || cfg.URL != "https://a.example" || cfg.BasicUser != "paul" || cfg.EditorKeys != "vi" {
		t.Errorf("code %d, config %+v", code, cfg)
	}
	if !strings.Contains(out, "Signed out") {
		t.Error(out)
	}
	if _, err := connect(); err == nil {
		t.Error("after logout there is no connection without a new login")
	}
	if out, _, _ = cli(t, "", "logout"); !strings.Contains(out, "no stored password") {
		t.Error(out)
	}
	// What the file cannot forget is said.
	_ = writeConfigFile(Config{URL: "https://a.example", TokenCmd: "pass show x"})
	t.Setenv("ASSISTANTS_PASSWORD", "from-env")
	if out, _, _ = cli(t, "", "logout"); !strings.Contains(out, "password_cmd is still set") || !strings.Contains(out, "ASSISTANTS_PASSWORD is set") {
		t.Error(out)
	}
}

func TestSavePasswordLeavesAPasswordCommandAlone(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_ = writeConfigFile(Config{URL: "u", Token: "old"})
	if wrote, err := savePassword("new"); !wrote || err != nil {
		t.Fatal(wrote, err)
	}
	if cfg, _ := readConfigFile(); cfg.Token != "new" || cfg.URL != "u" {
		t.Errorf("%+v", cfg)
	}
	_ = writeConfigFile(Config{URL: "u", TokenCmd: "pass show x"})
	if wrote, _ := savePassword("new"); wrote {
		t.Error("a password_cmd must not be shadowed by a plain password")
	}
	if cfg, _ := readConfigFile(); cfg.Token != "" {
		t.Errorf("%+v", cfg)
	}
}

func TestBotsCreateEditDuplicateDeleteAvatar(t *testing.T) {
	a := newAdminServer(t)
	editorThatWrites(t, "You teach cooking.")
	out, errb, code := cli(t, "", "bots", "create", "Lin", "--model", "x/y", "--thinking", "high", "--web=false",
		"--skills", "cook, bake", "--tools", "noshell", "--accent", "#0E9F8E", "--persona")
	if code != 0 || !strings.Contains(out, "b9  Lin is ready.") {
		t.Fatalf("create: %d %s %s", code, out, errb)
	}
	// One request with everything: nothing is left to a second one that
	// could fail and leave a bot with half its settings.
	var sent map[string]any
	_ = json.Unmarshal([]byte(strings.TrimPrefix(a.called("POST /api/bots {"), "POST /api/bots ")), &sent)
	for k, want := range map[string]string{"name": `"Lin"`, "accent": `"#0e9f8e"`, "disabled_tools": `["bash"]`, "model": `"x/y"`,
		"persona": `"You teach cooking."`, "skills": `["cook","bake"]`, "thinking": `"high"`, "web": `false`, "browser": `true`} {
		if got, _ := json.Marshal(sent[k]); string(got) != want {
			t.Errorf("created with %s = %s, want %s", k, got, want)
		}
	}
	if a.called("PATCH") != "" {
		t.Errorf("create needs no PATCH: %s", a.called("PATCH"))
	}

	// edit without flags: the persona in $EDITOR, and only it is sent
	if out, _, code = cli(t, "", "bots", "edit", "ada"); code != 0 || !strings.Contains(out, "Saved.") {
		t.Errorf("edit: %d %s", code, out)
	}
	if got := a.called("PATCH /api/bots/b1 "); got != `PATCH /api/bots/b1 {"persona":"You teach cooking."}` {
		t.Errorf("edit sent %s", got)
	}
	a.calls = nil
	if out, _, _ = cli(t, "new persona", "bots", "edit", "Ada", "--name", "Ada L", "--skills", "", "--persona-file", "-"); a.called("PATCH") != `PATCH /api/bots/b1 {"name":"Ada L","persona":"new persona","skills":[]}` {
		t.Errorf("edit sent %s (%s)", a.called("PATCH"), out)
	}
	for _, bad := range [][]string{{"bots", "edit", "Ada", "--thinking", "loud"}, {"bots", "edit", "Ada", "--tools", "x"},
		{"bots", "edit", "Ada", "--accent", "red"}, {"bots", "create"}, {"bots", "avatar", "Ada"}, {"bots", "edit", "Ada", "--name", " "}} {
		if _, _, code := cli(t, "", bad...); code != exitUsage {
			t.Errorf("%v: exit %d, want usage", bad, code)
		}
	}

	if out, _, _ = cli(t, "", "bots", "duplicate", "Ada"); !strings.Contains(out, "b2  Ada copy") {
		t.Error(out)
	}
	a.calls = nil
	if out, _, _ = cli(t, "n\n", "bots", "delete", "Ada"); !strings.Contains(out, "not deleted") || a.called("DELETE") != "" {
		t.Errorf("a no must not delete: %s", out)
	}
	if out, _, _ = cli(t, "y\n", "bots", "delete", "Ada"); !strings.Contains(out, "Deleted Ada.") || a.called("DELETE /api/bots/b1") == "" {
		t.Errorf("delete: %s", out)
	}
	a.calls = nil
	if _, _, code = cli(t, "", "bots", "delete", "Ada", "--yes"); code != 0 || a.called("DELETE /api/bots/b1") == "" {
		t.Error("--yes deletes without asking")
	}
	pic := filepath.Join(t.TempDir(), "a.png")
	_ = os.WriteFile(pic, []byte("PNGDATA"), 0o600)
	if out, _, _ = cli(t, "", "bots", "avatar", "Ada", pic); !strings.Contains(out, "new picture") || a.called("PUT /api/bots/b1/avatar PNGDATA") == "" {
		t.Errorf("avatar: %s", out)
	}
}

func TestSkillsAndPromptsListShowEditRm(t *testing.T) {
	a := newAdminServer(t)
	a.skills["cook"] = "---\nname: cook\ndescription: \"How to cook\"\n---\n# Cook" + evil
	a.prompts["remember"] = "Save this: $ARGUMENTS"
	out, _, _ := cli(t, "", "skills", "list")
	if !strings.Contains(out, "cook") || !strings.Contains(out, "How to cook") {
		t.Error(out)
	}
	out, _, _ = cli(t, "", "skills", "show", "cook")
	noEscapes(t, "skills show", out)
	if !strings.Contains(out, "# Cook") {
		t.Error(out)
	}
	if out, _, _ = cli(t, "", "prompts", "list"); !strings.Contains(out, "remember") || !strings.Contains(out, "Save this") {
		t.Error(out)
	}
	editorThatWrites(t, "new text")
	if out, _, _ = cli(t, "", "prompts", "edit", "remember"); !strings.Contains(out, "saved remember") || a.called(`PUT /api/prompts/remember {"content":"new text"}`) == "" {
		t.Errorf("edit: %s %v", out, a.calls)
	}
	a.prompts["same"] = "new text"
	if out, _, _ = cli(t, "", "prompts", "edit", "same"); !strings.Contains(out, "no changes") || a.called("PUT /api/prompts/same") != "" {
		t.Error("an unchanged file is not written")
	}
	if out, _, _ = cli(t, "", "skills", "rm", "cook"); !strings.Contains(out, "deleted cook") || a.called("DELETE /api/skills/cook") == "" {
		t.Error(out)
	}
	if _, errb, code := cli(t, "", "skills", "rm", "nope"); code != exitError || !strings.Contains(errb, "no skill named nope") {
		t.Errorf("%d %s", code, errb)
	}
	for _, bad := range [][]string{{"skills"}, {"skills", "show"}, {"prompts", "list", "x"}, {"skills", "edit", "Bad Name"}, {"skills", "frob", "x"}} {
		if _, _, code := cli(t, "", bad...); code != exitUsage {
			t.Errorf("%v: exit %d", bad, code)
		}
	}
}

func TestFilesListsADirectoryAndDownloadsAFile(t *testing.T) {
	newAdminServer(t)
	out, _, code := cli(t, "", "files", "/bots/b1/")
	if code != 0 || !strings.Contains(out, "memory/") || !strings.Contains(out, "2 KB") || strings.Index(out, "memory/") > strings.Index(out, "notes.md") {
		t.Errorf("listing (directories first): %d\n%s", code, out)
	}
	// A pipe gets the bytes as they are; a file too.
	if out, _, _ = cli(t, "", "files", "bots/b1/notes.md"); out != "a note"+evil {
		t.Errorf("%q", out)
	}
	dst := filepath.Join(t.TempDir(), "n.md")
	if out, _, code = cli(t, "", "files", "bots/b1/notes.md", "-o", dst); code != 0 || out != "" {
		t.Errorf("%d %q", code, out)
	}
	if data, _ := os.ReadFile(dst); string(data) != "a note"+evil {
		t.Errorf("%q", data)
	}
	if _, _, code = cli(t, "", "files", "bots/b1", "-o", dst); code != exitUsage {
		t.Error("-o with a directory is a usage error")
	}
}

func TestMemoryNewAndRmKeepTheIndexInStep(t *testing.T) {
	a := newAdminServer(t)
	a.memory["MEMORY.md"] = "# Memory\n- [extended-family](memory/extended-family.md): cousins\n"
	a.memory["memory/extended-family.md"] = "x"
	out, errb, code := cli(t, "", "memory", "Ada", "--new", "Family.md", "--about", "who is who")
	if code != 0 || !strings.Contains(out, "created memory/family.md") {
		t.Fatalf("%d %s %s", code, out, errb)
	}
	if a.memory["memory/family.md"] != "# family\n\n" || !strings.HasSuffix(a.memory["MEMORY.md"], "- [family](memory/family.md): who is who\n") {
		t.Errorf("memory = %q", a.memory)
	}
	if !strings.Contains(a.called("PUT /api/bots/b1/memory"), `"if":"new"`) {
		t.Error("a new file carries its precondition")
	}
	if _, errb, code = cli(t, "", "memory", "Ada", "--new", "family"); code == 0 || !strings.Contains(errb, "there is a file family.md already") {
		t.Errorf("%d %s", code, errb)
	}
	if out, _, code = cli(t, "", "memory", "Ada", "--rm", "family"); code != 0 || !strings.Contains(out, "deleted memory/family.md") {
		t.Errorf("%d %s", code, out)
	}
	if _, ok := a.memory["memory/family.md"]; ok || a.memory["MEMORY.md"] != "# Memory\n- [extended-family](memory/extended-family.md): cousins\n" {
		t.Errorf("only family's line goes: %q", a.memory)
	}
	if _, errb, code = cli(t, "", "memory", "Ada", "--rm", "family"); code == 0 || !strings.Contains(errb, "no memory file") {
		t.Errorf("%d %s", code, errb)
	}
	for _, bad := range [][]string{{"memory", "Ada", "--new", "a b"}, {"memory", "Ada", "--new", "a", "--rm", "b"}, {"memory", "Ada", "x", "--rm", "b"}} {
		if _, _, code := cli(t, "", bad...); code != exitUsage {
			t.Errorf("%v: exit %d", bad, code)
		}
	}
}

func TestMemoryListWarnsAboutTheIndex(t *testing.T) {
	a := newAdminServer(t)
	a.memory["MEMORY.md"] = strings.Repeat("x", 17*1024) + "\n- [extended-family](memory/extended-family.md)\n"
	a.memory["memory/extended-family.md"] = "x"
	a.memory["memory/family.md"] = "y"
	out, errb, _ := cli(t, "", "memory", "Ada")
	for _, want := range []string{"of 16 KB. Too long: the end is cut off", "family.md is not in the index: Ada will not find this file"} {
		if !strings.Contains(errb, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errb)
		}
	}
	if strings.Contains(errb, "extended-family.md is not in the index") || strings.Contains(out, "not in the index") {
		t.Error("a listed file gets no warning, and stdout stays the files")
	}
}

func TestLoginShowsTheServersWordsForARefusedPassword(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			io.WriteString(w, "ok")
		case "/api/login": // the route that knows why
			w.WriteHeader(401)
			io.WriteString(w, `{"error":"too many wrong passwords: wait 5 s","code":"auth"}`)
		default:
			w.WriteHeader(401)
			io.WriteString(w, `{"error":"authentication required","code":"auth"}`)
		}
	}))
	defer srv.Close()
	out, err := doLogin(t, srv.URL+"\n\nwrong\n")
	if err == nil || !strings.Contains(out, "2/3 too many wrong passwords: wait 5 s") {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestSignInAgainChecksSavesAndSwitchesThePassword(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Token string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path == "/api/login" && body.Token != "new-pw" {
			w.WriteHeader(401)
			io.WriteString(w, `{"error":"wrong password, or too many wrong tries: wait a minute","code":"auth"}`)
			return
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()
	_ = writeConfigFile(Config{URL: srv.URL, Token: "old-pw"})
	c := client.New(srv.URL, "old-pw")
	if _, err := signInAgain(c, "guess"); err == nil || !strings.Contains(err.Error(), "wrong password, or too many wrong tries") || c.Token != "old-pw" {
		t.Errorf("a wrong password: %v, token %q", err, c.Token)
	}
	note, err := signInAgain(c, "new-pw")
	if err != nil || note != "" || c.Token != "new-pw" {
		t.Errorf("%q, %v, token %q", note, err, c.Token)
	}
	if cfg, _ := readConfigFile(); cfg.Token != "new-pw" {
		t.Errorf("saved %+v", cfg)
	}
}

func TestDraftsSurviveInTheStateFile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	saveDraft("c1", "half a thought")
	saveDraft("new:b1", "hello")
	updateState(func(s *lastState) { s.TUI.Bot = "b1" }) // other state stays beside the drafts
	if st := loadState(); st.Drafts["c1"] != "half a thought" || st.Drafts["new:b1"] != "hello" || st.TUI.Bot != "b1" {
		t.Errorf("%+v", st)
	}
	saveDraft("c1", "")
	if _, ok := loadState().Drafts["c1"]; ok {
		t.Error("an empty draft is forgotten")
	}
	for i := 0; i < maxDrafts+5; i++ {
		saveDraft("k"+strings.Repeat("x", i), "t")
	}
	if n := len(loadState().Drafts); n > maxDrafts {
		t.Errorf("%d drafts kept", n)
	}
}

// The role is a flag of create and edit, a column of the list, and
// nothing that is sent to a server that would drop it.
func TestBotsRole(t *testing.T) {
	a := newAdminServer(t)
	_, errb, code := cli(t, "", "bots", "create", "Dr. Lagos", "--role", "Nutritionist")
	if code == 0 || !strings.Contains(errb, "--role") || a.called("POST /api/bots") != "" {
		t.Errorf("an older server: %d %q %s", code, errb, a.called("POST /api/bots"))
	}
	a.api = 5
	if _, errb, code = cli(t, "", "bots", "create", "Dr. Lagos", "--role", " Nutritionist "); code != 0 {
		t.Fatalf("create: %s", errb)
	}
	if got := a.called("POST /api/bots {"); !strings.Contains(got, `"role":"Nutritionist"`) || !strings.Contains(got, `"name":"Dr. Lagos"`) {
		t.Errorf("created with %s", got)
	}
	if _, _, code = cli(t, "", "bots", "edit", "Ada", "--role", ""); code != 0 || a.called("PATCH") != `PATCH /api/bots/b1 {"role":""}` {
		t.Errorf("clearing the role sent %s", a.called("PATCH"))
	}
	a.bots = `{"bots":[{"id":"b1","name":"Dr. Lagos","role":"Nutritionist","model":"p/m"},{"id":"b2","name":"Ada","model":"p/n"}]}`
	out, _, _ := cli(t, "", "bots", "list")
	if !strings.Contains(out, "Dr. Lagos") || !strings.Contains(out, "Nutritionist     p/m") || !strings.Contains(out, "-                p/n") {
		t.Errorf("list: %s", out)
	}
}

// `assistants models` says where each model is hosted: in the server's
// words (a host this client never heard of included), and from the
// provider for a server that sends none.
func TestModelsListSaysWhereEachIsHosted(t *testing.T) {
	newAdminServer(t)
	out, errb, code := cli(t, "", "models")
	if code != 0 {
		t.Fatalf("models: %s", errb)
	}
	for _, want := range []string{"ID", "HOSTED", "ollama-cloud/g  Gemma  Ollama API      sees images",
		"OpenRouter API  text only; unavailable: The server has no API key for openrouter.", "Local Mac"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q:\n%s", want, out)
		}
	}
}
