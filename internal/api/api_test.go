package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"git.buetow.org/assistants/internal/auth"
	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/runner"
	"git.buetow.org/assistants/internal/schedules"
	"git.buetow.org/assistants/internal/sessions"
	"git.buetow.org/assistants/internal/uploads"
)

const testToken = "test-token-0123456789"

// dirHome plays the runner: it writes into the home directory directly.
type dirHome struct{ dir string }

func (h dirHome) full(p string) string         { return filepath.Join(h.dir, filepath.FromSlash(p)) }
func (h dirHome) Mkdir(p string) error         { return os.MkdirAll(h.full(p), 0o755) }
func (h dirHome) Remove(p string) error        { return os.RemoveAll(h.full(p)) }
func (h dirHome) Convert(string, string) error { return nil }
func (h dirHome) Write(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(h.full(p)), 0o755); err != nil {
		return err
	}
	return os.WriteFile(h.full(p), data, 0o644)
}
func (h dirHome) Rename(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(h.full(to)), 0o755); err != nil {
		return err
	}
	return os.Rename(h.full(from), h.full(to))
}

// fakePi answers the RPC commands a chat sends: a prompt streams one
// answer and settles; "hold" keeps the run open until it is aborted.
type fakePi struct {
	in     *io.PipeReader
	inW    *io.PipeWriter
	out    *io.PipeReader
	outW   *io.PipeWriter
	queued []string
	// running: a run is in flight. An idle pi starts one whatever
	// streamingBehavior says.
	running bool
}

func (f *fakePi) Read(p []byte) (int, error)  { return f.out.Read(p) }
func (f *fakePi) Write(p []byte) (int, error) { return f.inW.Write(p) }
func (f *fakePi) Kill() error                 { return f.Close() }
func (f *fakePi) Close() error                { return f.inW.Close() }
func (f *fakePi) emit(v string)               { _, _ = f.outW.Write([]byte(v + "\n")) }

func (f *fakePi) run() {
	defer f.outW.Close()
	br := bufio.NewReader(f.in)
	for {
		line, err := br.ReadBytes('\n')
		if err != nil {
			return
		}
		var cmd struct{ ID, Type, Message, StreamingBehavior string }
		_ = json.Unmarshal(line, &cmd)
		ok := func(data string) {
			f.emit(`{"id":"` + cmd.ID + `","type":"response","command":"` + cmd.Type + `","success":true,"data":` + data + `}`)
		}
		switch {
		case cmd.Type == "clear_queue":
			q, _ := json.Marshal(f.queued)
			f.queued = nil
			ok(`{"steering":` + string(q) + `,"followUp":[]}`)
		case cmd.Type == "abort":
			f.running = false
			f.emit(`{"type":"agent_settled","aborted":true}`)
			ok(`{}`)
		case cmd.Type != "prompt":
			ok(`{}`)
		case f.running:
			f.queued = append(f.queued, cmd.Message)
			ok(`{"disposition":"queued"}`)
		default:
			ok(`{"disposition":"started"}`)
			f.emit(`{"type":"agent_start"}`)
			f.emit(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"re: ` + cmd.Message + `"}}`)
			f.running = cmd.Message == "hold"
			if !f.running {
				f.emit(`{"type":"agent_settled","aborted":false}`)
			}
		}
	}
}

type fakeSpawner struct{ spawns chan *runner.Spawn }

func (s fakeSpawner) Spawn(sp *runner.Spawn) (chats.Proc, error) {
	p := &fakePi{}
	p.in, p.inW = io.Pipe()
	p.out, p.outW = io.Pipe()
	go p.run()
	select {
	case s.spawns <- sp:
	default:
	}
	return p, nil
}

type env struct {
	t      *testing.T
	srv    *httptest.Server
	server *Server
	home   string
	config string
	spawns chan *runner.Spawn // what the chats asked the runner to start
}

func newEnv(t *testing.T) *env {
	t.Helper()
	home, config := t.TempDir(), t.TempDir()
	h := dirHome{home}
	botStore, err := bots.NewStore(config, h)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	sess := sessions.NewStore(root)
	up := uploads.NewStore(root, h, "/home/agent")
	spawns := make(chan *runner.Spawn, 8)
	manager := chats.NewManager(fakeSpawner{spawns}, botStore, sess, up.Attach)
	t.Cleanup(manager.Shutdown)
	s := &Server{Auth: auth.New(testToken), Bots: botStore, Sessions: sess, Chats: manager, Uploads: up, Home: h, HomeRoot: root,
		Config: config, Usage: func() llmproxy.Usage { return llmproxy.Usage{Day: "2026-12-18", Requests: 7} },
		Limits: llmproxy.Limits{Requests: 100}, Providers: map[string]bool{"ollama": true, "openrouter": false},
		Web: os.DirFS(t.TempDir()), Scripts: os.DirFS(t.TempDir())}
	manager.Vision = s.HasVision
	store, err := schedules.Open(filepath.Join(config, "schedules.json"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	// Not started: the tests ask for the runs they want.
	s.Schedules = schedules.NewScheduler(store, s.ScheduleDeps(func(string) string { return "" }), time.Minute)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, server: s, home: home, config: config, spawns: spawns}
}

// do sends a request with the app token and decodes a JSON answer.
func (e *env) do(method, path string, body any, out any) int {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		rd = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	req.Header.Set("X-Assistants-Token", testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			e.t.Fatalf("%s %s: %v in %q", method, path, err, data)
		}
	}
	return resp.StatusCode
}

func (e *env) bot(name string) bots.Bot {
	e.t.Helper()
	var b bots.Bot
	if code := e.do("POST", "/api/bots", map[string]any{"name": name, "skills": []string{"nutrition"}}, &b); code != http.StatusCreated {
		e.t.Fatalf("create bot: %d", code)
	}
	return b
}

func TestAuthIsRequiredAndErrorsAreJSON(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/api/bots", "/api/info", "/api/models", "/api/files?path=", "/api/uploads/x"} {
		resp, err := http.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		var body struct{ Error, Code string }
		_ = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode != 401 || body.Code != "auth" || body.Error == "" {
			t.Errorf("%s without a token: %d %+v", path, resp.StatusCode, body)
		}
	}
	if resp, _ := http.Get(e.srv.URL + "/healthz"); resp.StatusCode != 200 {
		t.Errorf("healthz: %d", resp.StatusCode)
	}
	var body struct{ Error, Code string }
	if code := e.do("GET", "/api/bots/11111111-2222-3333-4444-555555555555", nil, &body); code != 404 || body.Code != "not_found" {
		t.Errorf("unknown bot: %d %+v", code, body)
	}
	// A request another website makes with the user's cookie is refused.
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/bots", strings.NewReader(`{"name":"x"}`))
	req.Header.Set("X-Assistants-Token", testToken)
	req.Header.Set("Origin", "https://evil.example")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin POST: %d", resp.StatusCode)
	}
}

func TestInfoSaysWhetherTheServerCanWork(t *testing.T) {
	e := newEnv(t)
	var info struct {
		API       int
		Ready     bool
		Providers map[string]bool
		Limits    map[string]int64
		Usage     llmproxy.Usage
		ResetsAt  time.Time `json:"resets_at"`
	}
	e.do("GET", "/api/info", nil, &info)
	if info.API != 7 || !info.Ready || !info.Providers["ollama"] || info.Providers["openrouter"] ||
		info.Limits["requests"] != 100 || info.Usage.Requests != 7 || !info.ResetsAt.After(time.Now()) {
		t.Errorf("info: %+v", info)
	}
}

func TestModelsMarkWhatHasNoKey(t *testing.T) {
	e := newEnv(t)
	pi := filepath.Join(e.config, "pi")
	_ = os.MkdirAll(pi, 0o755)
	_ = os.WriteFile(filepath.Join(pi, "models.json"), []byte(`{"providers":{
		"ollama-cloud":{"models":[{"id":"gemma","name":"Gemma","input":["text","image"],"contextWindow":1000}]},
		"openrouter":{"models":[{"id":"q:online","name":"Q","input":["text"],"reasoning":true}]}}}`), 0o644)
	var out struct{ Models []Model }
	e.do("GET", "/api/models", nil, &out)
	by := map[string]Model{}
	for _, m := range out.Models {
		by[m.ID] = m
	}
	g, q := by["ollama-cloud/gemma"], by["openrouter/q:online"]
	if !g.Available || !g.Vision || g.Provider != "ollama" || g.ContextWindow != 1000 {
		t.Errorf("gemma: %+v", g)
	}
	if q.Available || q.Reason == "" || q.Vision || !q.Reasoning || !q.WebBuiltin {
		t.Errorf("q: %+v", q)
	}
	if e.server.HasVision("openrouter/q:online") || !e.server.HasVision("ollama-cloud/gemma") || !e.server.HasVision("unknown/model") {
		t.Error("HasVision")
	}
}

// Every model says where it is hosted, in words the server makes: a
// client shows them and needs no list of hosts of its own.
func TestModelsSayWhereTheyAreHosted(t *testing.T) {
	e := newEnv(t)
	sim := filepath.Join(e.config, "pi", "extensions", "mac-studio-sim")
	_ = os.MkdirAll(sim, 0o755)
	_ = os.WriteFile(filepath.Join(e.config, "pi", "models.json"), []byte(`{"providers":{
		"ollama-cloud":{"models":[{"id":"gemma","name":"Gemma"}]},
		"openrouter":{"models":[{"id":"q","name":"Q"}]},
		"garage":{"models":[{"id":"x","name":"X"}]}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(sim, "config.json"), []byte(`{"label":"sim M5 Max 64GB","models":{"q":{"upstream":{"provider":"openrouter","model":"q"}}}}`), 0o644)
	var out struct{ Models []Model }
	e.do("GET", "/api/models", nil, &out)
	by := map[string]Model{}
	for _, m := range out.Models {
		by[m.ID] = m
	}
	if g := by["ollama-cloud/gemma"]; g.Host != (Host{ID: "ollama", Label: "Ollama API", Short: "Ollama", Kind: "cloud"}) || g.Hosted != "Ollama API" || g.HostedShort != "Ollama" {
		t.Errorf("gemma: %+v", g)
	}
	if q := by["openrouter/q"]; q.Host.ID != "openrouter" || q.Hosted != "OpenRouter API" {
		t.Errorf("q: %+v", q)
	}
	// A simulated model is at its upstream's host, and says both.
	if s := by["mac-studio-sim/q"]; s.Host.ID != "openrouter" || s.Hosted != "OpenRouter API, paced like a Mac Studio M5 Max 64GB" || s.HostedShort != "OpenRouter · simulated Mac" {
		t.Errorf("simulated: %+v", s)
	}
	// A provider the table does not have is named by its own name.
	if x := by["garage/x"]; x.Host.Label != "garage" || x.Hosted != "garage" || x.Host.Kind != "cloud" {
		t.Errorf("unknown host: %+v", x)
	}
}

func TestBotCommandsComeFromFiles(t *testing.T) {
	e := newEnv(t)
	_ = os.MkdirAll(filepath.Join(e.config, "prompts"), 0o755)
	_ = os.MkdirAll(filepath.Join(e.config, "skills", "nutrition"), 0o755)
	_ = os.WriteFile(filepath.Join(e.config, "prompts", "remember.md"), []byte("---\ndescription: Save a fact\nargument-hint: \"<fact>\"\n---\nbody"), 0o644)
	_ = os.WriteFile(filepath.Join(e.config, "skills", "nutrition", "SKILL.md"), []byte("---\nname: nutrition\ndescription: Estimate calories\n---\n"), 0o644)
	b := e.bot("Ada")
	var out struct{ Commands []Command }
	e.do("GET", "/api/bots/"+b.ID+"/commands", nil, &out)
	by := map[string]Command{}
	for _, c := range out.Commands {
		by[c.Name] = c
	}
	if by["remember"].Description != "Save a fact" || by["remember"].Hint != "<fact>" || by["remember"].Source != "prompt" {
		t.Errorf("remember: %+v", by["remember"])
	}
	if by["skill:nutrition"].Description != "Estimate calories" || by["compact"].Source != "builtin" {
		t.Errorf("commands: %+v", out.Commands)
	}
}

func TestBotListShowsActivity(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	writeSession(t, e.home, b.ID, "aaaaaaaa-0000-0000-0000-000000000001")
	var out struct {
		Bots []struct {
			ID          string
			Chats       int
			LastPreview string `json:"last_preview"`
			LastRole    string `json:"last_role"`
			LastChat    string `json:"last_chat"`
		}
	}
	e.do("GET", "/api/bots", nil, &out)
	if len(out.Bots) != 1 || out.Bots[0].Chats != 1 || out.Bots[0].LastPreview != "The answer" || out.Bots[0].LastRole != "assistant" ||
		out.Bots[0].LastChat != "aaaaaaaa-0000-0000-0000-000000000001" {
		t.Errorf("bots: %+v", out.Bots)
	}
}

// writeSession puts a small session file where pi would.
func writeSession(t *testing.T, home, botID, chatID string) string {
	t.Helper()
	dir := filepath.Join(home, "bots", botID, "sessions")
	_ = os.MkdirAll(dir, 0o755)
	file := filepath.Join(dir, "2026-12-18T10-00-00-000Z_"+chatID+".jsonl")
	lines := []string{
		`{"type":"session","version":3,"id":"` + chatID + `","timestamp":"2026-12-18T10:00:00.000Z"}`,
		`{"type":"message","id":"m1","parentId":null,"timestamp":"2026-12-18T10:00:01.000Z","message":{"role":"user","content":[{"type":"text","text":"The question"}]}}`,
		`{"type":"message","id":"m2","parentId":"m1","timestamp":"2026-12-18T10:00:02.000Z","message":{"role":"assistant","content":[{"type":"text","text":"**The** answer"}]}}`,
	}
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestDeleteAndRestoreChat(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	chatID := "aaaaaaaa-0000-0000-0000-000000000002"
	file := writeSession(t, e.home, b.ID, chatID)
	base := "/api/bots/" + b.ID + "/chats/" + chatID
	if code := e.do("DELETE", base, nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("the session file is still in place")
	}
	if code := e.do("GET", base+"/messages", nil, nil); code != 404 {
		t.Errorf("a deleted chat answers %d", code)
	}
	if code := e.do("POST", base+"/restore", nil, nil); code != 200 {
		t.Fatalf("restore: %d", code)
	}
	var sess sessions.Session
	if code := e.do("GET", base+"/messages", nil, &sess); code != 200 || len(sess.Entries) != 2 {
		t.Errorf("after restore: %d, %d entries", code, len(sess.Entries))
	}
	if code := e.do("POST", base+"/restore", nil, nil); code != 404 {
		t.Errorf("restoring what is not in the trash: %d", code)
	}
}

func TestUploadRoundTrip(t *testing.T) {
	e := newEnv(t)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "../../notes one.txt")
	_, _ = fw.Write([]byte("hello file"))
	mw.Close()
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/uploads", &buf)
	req.Header.Set("X-Assistants-Token", testToken)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var up uploads.Upload
	_ = json.NewDecoder(resp.Body).Decode(&up)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || up.Kind != "text" || strings.ContainsAny(up.Name, "/ ") {
		t.Fatalf("upload: %d %+v", resp.StatusCode, up)
	}
	req, _ = http.NewRequest("GET", e.srv.URL+"/api/uploads/"+up.ID, nil)
	req.Header.Set("X-Assistants-Token", testToken)
	resp, _ = http.DefaultClient.Do(req)
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	// Not an image: a download, never rendered by the browser.
	if string(data) != "hello file" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("download: %q %v", data, resp.Header)
	}
}

// stream is a test client of the websocket.
type stream struct {
	t    *testing.T
	conn *websocket.Conn
}

func (e *env) stream(botID, chatID, query string) *stream {
	e.t.Helper()
	url := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/api/bots/" + botID + "/chats/" + chatID + "/stream" + query
	conn, _, err := websocket.DefaultDialer.Dial(url, http.Header{"X-Assistants-Token": {testToken}})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { conn.Close() })
	return &stream{e.t, conn}
}

type record struct {
	Type, Epoch, Disposition, Code, Message, Reason string
	ClientID                                        string `json:"client_id"`
	Seq                                             int64
	Running                                         bool
	Event                                           json.RawMessage
}

// until reads records until one matches.
func (s *stream) until(what string, match func(record) bool) record {
	s.t.Helper()
	_ = s.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var rec record
		if err := s.conn.ReadJSON(&rec); err != nil {
			s.t.Fatalf("waiting for %s: %v", what, err)
		}
		if match(rec) {
			return rec
		}
	}
}

// untilAll reads until every matcher has matched once, in any order: an
// ack and the events of the run it started are written by two
// goroutines. It returns the matching records in the matchers' order.
func (s *stream) untilAll(what string, matchers ...func(record) bool) []record {
	s.t.Helper()
	found := make([]*record, len(matchers))
	left := len(matchers)
	for left > 0 {
		rec := s.until(what, func(record) bool { return true })
		for i, m := range matchers {
			if found[i] == nil && m(rec) {
				found[i], left = &rec, left-1
				break
			}
		}
	}
	out := make([]record, len(found))
	for i, r := range found {
		out[i] = *r
	}
	return out
}

func isType(typ string) func(record) bool { return func(r record) bool { return r.Type == typ } }

func event(typ string) func(record) bool {
	return func(r record) bool { return strings.Contains(string(r.Event), `"type":"`+typ+`"`) }
}

func (s *stream) send(v map[string]any) {
	if err := s.conn.WriteJSON(v); err != nil {
		s.t.Fatal(err)
	}
}

func TestStreamAckResendAndStop(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	var chat sessions.Info
	e.do("POST", "/api/bots/"+b.ID+"/chats", nil, &chat)
	// A draft is not in the list until a message was sent.
	var list struct{ Chats []chatInfo }
	e.do("GET", "/api/bots/"+b.ID+"/chats", nil, &list)
	if len(list.Chats) != 0 {
		t.Fatalf("a draft is listed: %+v", list.Chats)
	}

	s := e.stream(b.ID, chat.ID, "")
	opening := s.until("the opening", func(r record) bool { return r.Type == "history" })
	if opening.Epoch == "" || opening.Running {
		t.Fatalf("opening: %+v", opening)
	}
	s.send(map[string]any{"type": "prompt", "client_id": "p1", "text": "hello"})
	ack := s.untilAll("the ack and the run's end", isType("ack"), event("agent_settled"))[0]
	if ack.ClientID != "p1" || ack.Disposition != "started" {
		t.Errorf("ack: %+v", ack)
	}

	// The same id again: acked, not run again. The ping after it marks
	// a point by which a second run would have shown its agent_start.
	s.send(map[string]any{"type": "prompt", "client_id": "p1", "text": "hello"})
	again := s.until("the second ack or a run", func(r record) bool { return r.Type == "ack" || event("agent_start")(r) })
	if again.Type != "ack" || again.Disposition != "started" {
		t.Errorf("resend: %+v", again)
	}
	s.send(map[string]any{"type": "ping"})
	if r := s.until("pong or a run", func(r record) bool { return r.Type == "pong" || event("agent_start")(r) }); r.Type != "pong" {
		t.Errorf("the resent prompt ran again: %+v", r)
	}

	// A run that holds, a queued message, then stop: the queue comes back.
	s.send(map[string]any{"type": "prompt", "client_id": "p2", "text": "hold"})
	s.untilAll("ack p2 and the run's start", isType("ack"), event("agent_start"))
	s.send(map[string]any{"type": "prompt", "client_id": "p3", "text": "and this"})
	if q := s.until("ack p3", func(r record) bool { return r.Type == "ack" && r.ClientID == "p3" }); q.Disposition != "queued" {
		t.Errorf("queued ack: %+v", q)
	}
	e.do("GET", "/api/bots/"+b.ID+"/chats", nil, &list)
	if len(list.Chats) != 1 || !list.Chats[0].Running || list.Chats[0].Name != "hello" {
		t.Errorf("list while running: %+v", list.Chats)
	}
	s.send(map[string]any{"type": "abort"})
	cleared := s.untilAll("the cleared queue and the stop", event("queue_cleared"), event("agent_settled"))[0]
	if !strings.Contains(string(cleared.Event), "and this") {
		t.Errorf("cleared: %s", cleared.Event)
	}

	// An unknown command gets an error notice with the client's id.
	s.send(map[string]any{"type": "prompt", "client_id": "p4", "text": "/model nonsense"})
	bad := s.until("the error", func(r record) bool { return r.Type == "error" })
	if bad.ClientID != "p4" || bad.Message == "" {
		t.Errorf("error notice: %+v", bad)
	}
}

func TestStreamResumeNeedsTheEpoch(t *testing.T) {
	e := newEnv(t)
	b := e.bot("Ada")
	var chat sessions.Info
	e.do("POST", "/api/bots/"+b.ID+"/chats", nil, &chat)
	s := e.stream(b.ID, chat.ID, "")
	opening := s.until("the opening", func(r record) bool { return r.Type == "history" })
	s.send(map[string]any{"type": "prompt", "client_id": "p1", "text": "hold"})
	started := s.untilAll("the ack and the run's start", event("agent_start"), isType("ack"))[0]

	resumed := e.stream(b.ID, chat.ID, "?since="+itoa(started.Seq)+"&epoch="+opening.Epoch)
	if r := resumed.until("the opening", func(r record) bool { return r.Type != "" }); r.Type != "resumed" || !r.Running {
		t.Errorf("same epoch: %+v", r)
	}
	other := e.stream(b.ID, chat.ID, "?since="+itoa(started.Seq)+"&epoch=stale")
	if r := other.until("the opening", func(r record) bool { return r.Type != "" }); r.Type != "history" {
		t.Errorf("another epoch must get the history: %+v", r)
	}
	// Deleting the chat tells its clients why the stream ends.
	e.do("DELETE", "/api/bots/"+b.ID+"/chats/"+chat.ID, nil, nil)
	if r := s.until("closed", func(r record) bool { return r.Type == "closed" }); r.Reason != "deleted" {
		t.Errorf("closed: %+v", r)
	}
}

func itoa(n int64) string { return strings.TrimSpace(string(json.RawMessage(mustJSON(n)))) }

func mustJSON(v any) []byte {
	data, _ := json.Marshal(v)
	return data
}

func TestLoginAnswersOnce(t *testing.T) {
	e := newEnv(t)
	resp, err := http.Post(e.srv.URL+"/api/login", "application/json", strings.NewReader("{not json"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	var first, second map[string]any
	if err := dec.Decode(&first); err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("%d %v", resp.StatusCode, err)
	}
	if dec.Decode(&second) == nil {
		t.Errorf("a second answer in the body: %v", second)
	}
}
