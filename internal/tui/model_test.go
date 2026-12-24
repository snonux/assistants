package tui

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// ---- a fake server side ----

type fakeConn struct {
	mu      sync.Mutex
	prompts []sentPrompt
	aborts  int
	answers []map[string]any
	closed  bool
	in      chan *client.Record // blocks readers; tests feed records by hand instead
}

type sentPrompt struct {
	id, text string
	atts     []string
	followUp bool
}

func newFakeConn() *fakeConn { return &fakeConn{in: make(chan *client.Record)} }

func (c *fakeConn) NextIdle(time.Duration) (*client.Record, error) {
	rec, ok := <-c.in
	if !ok {
		return nil, errors.New("closed")
	}
	return rec, nil
}
func (c *fakeConn) PromptAs(id, text string, atts []string, followUp bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prompts = append(c.prompts, sentPrompt{id, text, atts, followUp})
	return id, nil
}
func (c *fakeConn) Abort() error { c.mu.Lock(); c.aborts++; c.mu.Unlock(); return nil }
func (c *fakeConn) AnswerDialog(id string, a map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answers = append(c.answers, map[string]any{"id": id, "answer": a})
	return nil
}
func (c *fakeConn) Close() error { c.mu.Lock(); c.closed = true; c.mu.Unlock(); return nil }

// isClosed reports whether Close was called; it waits briefly because
// the model closes connections in the background.
func (c *fakeConn) isClosed() bool {
	for i := 0; i < 100; i++ {
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return true
		}
		time.Sleep(time.Millisecond)
	}
	return false
}

func (c *fakeConn) promptCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.prompts)
}

type openCall struct {
	bot, chat string
	since     int64
	epoch     string
}

type fakeBackend struct {
	mu                sync.Mutex
	bots              []client.BotSummary
	chats             map[string][]client.ChatInfo
	cmds              []client.Command
	models            []client.Model
	hits              []sessions.Hit
	opens             []openCall
	created           int
	madeBots          []bots.Bot // what CreateBot was given
	deleted, restored []string
	models_set        []string
	uploads           []string
	conn              *fakeConn
	settings          client.Settings // what the server keeps
	settingsErr       error           // PutSettings fails with it
	puts              []client.Settings
	fakeLevel2        // fork, read marks, export, pictures, shares (level2_test.go)
	fakeAdmin         // the routes of the bot form, the library, files and memory (parity_test.go)
	// temporary chats (level4_test.go)
	temps         int
	tempErr       error // CreateTemporaryChat fails with it
	tempExpires   time.Time
	tempUploads   []string // "chat:path" of the uploads with ?chat=
	tempUploadErr error
	tempList      []client.TemporaryChat // GET /api/temporary
	tempEndAlls   int                    // DELETE /api/temporary
	fakeLevel3                           // schedules, the profile picture from a prompt (parity_helpers_test.go)
	fakeLevel6                           // the browser's questions and the saved logins (level6_test.go)
	fakeGroup                            // the group chat (grouproom_test.go)
	fakeEvents                           // what to load again (changes_test.go)
}

func (b *fakeBackend) Settings() (client.Settings, error) { return b.settings, nil }
func (b *fakeBackend) PutSettings(change client.Settings) (client.Settings, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.settingsErr != nil {
		return client.Settings{}, b.settingsErr
	}
	b.puts = append(b.puts, change)
	b.settings = change
	return b.settings, nil
}

func (b *fakeBackend) BotList() ([]client.BotSummary, error) { return b.bots, b.botsErr }
func (b *fakeBackend) ChatList(bot string) ([]client.ChatInfo, error) {
	return b.chats[bot], nil
}
func (b *fakeBackend) CreateChat(bot string) (*sessions.Info, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.created++
	return &sessions.Info{ID: "new-chat"}, nil
}
func (b *fakeBackend) SetModel(bot, chat, model string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.models_set = append(b.models_set, bot+"/"+chat+"="+model)
	return nil
}
func (b *fakeBackend) DeleteChat(bot, chat string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.deleted = append(b.deleted, bot+"/"+chat)
	for i, t := range b.tempList {
		if t.ID == chat {
			b.tempList = append(b.tempList[:i:i], b.tempList[i+1:]...)
			break
		}
	}
	return nil
}
func (b *fakeBackend) RestoreChat(bot, chat string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.restored = append(b.restored, bot+"/"+chat)
	return nil
}
func (b *fakeBackend) Commands(string) ([]client.Command, error) { return b.cmds, nil }
func (b *fakeBackend) Models() ([]client.Model, error)           { return b.models, nil }
func (b *fakeBackend) Search(_, q string) ([]sessions.Hit, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.searches = append(b.searches, q)
	return b.hits, nil
}
func (b *fakeBackend) UploadFile(p string) (*client.Upload, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.uploads = append(b.uploads, p)
	if b.upload != nil {
		return b.upload, b.uploadErr
	}
	return &client.Upload{ID: "up1", Name: filepath.Base(p), Kind: "text"}, b.uploadErr
}
func (b *fakeBackend) UploadFileFor(chat, p string) (*client.Upload, error) {
	if chat == "" {
		return b.UploadFile(p)
	}
	b.mu.Lock()
	b.tempUploads = append(b.tempUploads, chat+":"+p)
	err := b.tempUploadErr
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &client.Upload{ID: "tup1", Name: filepath.Base(p), Kind: "text"}, nil
}
func (b *fakeBackend) CreateTemporaryChat(bot string) (*client.ChatInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tempErr != nil {
		return nil, b.tempErr
	}
	b.temps++
	exp := b.tempExpires
	info := &client.ChatInfo{}
	info.ID, info.Temporary, info.Expires = "temp-"+strconv.Itoa(b.temps), true, &exp
	return info, nil
}
func (b *fakeBackend) TemporaryChats() (*client.TemporaryList, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return &client.TemporaryList{Chats: append([]client.TemporaryChat{}, b.tempList...), Limit: 5}, nil
}
func (b *fakeBackend) EndTemporaryChats() (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.tempList)
	b.tempList, b.tempEndAlls = nil, b.tempEndAlls+1
	return n, nil
}
func (b *fakeBackend) Open(_ context.Context, bot, chat string, since int64, epoch string) (Conn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.opens = append(b.opens, openCall{bot, chat, since, epoch})
	b.conn = newFakeConn()
	return b.conn, nil
}

var recently = time.Unix(900, 0)

func newBackend() *fakeBackend {
	return &fakeBackend{
		bots: []client.BotSummary{
			// Active a moment ago (the driver's clock stands at 1000 s):
			// opening Ada continues c1.
			{Bot: bots.Bot{ID: "b1", Name: "Ada", Model: "ollama-cloud/gemma4:31b-cloud"}, LastChat: "c1", LastActive: &recently},
			{Bot: bots.Bot{ID: "b2", Name: "Grace", Model: "x/y"}},
		},
		chats: map[string][]client.ChatInfo{
			"b1": {{Info: sessions.Info{ID: "c1", Name: "Espresso talk"}}, {Info: sessions.Info{ID: "c2", Preview: "tax questions"}}},
			"b2": {{Info: sessions.Info{ID: "g1", Name: "Compilers"}}},
		},
		cmds: []client.Command{
			{Name: "memory", Description: "Show what this bot remembers", Hint: "[topic]", Source: "prompt"},
			{Name: "remember", Description: "Save a note", Source: "prompt"},
			{Name: "model", Description: "Switch model", Hint: "provider/id", Source: "builtin"},
		},
		fakeAdmin: fakeAdmin{skills: map[string]string{}, prompts: map[string]string{}, memory: map[string]string{},
			dirs: map[string][]client.FileEntry{}, homeFiles: map[string]string{}},
		models: []client.Model{
			{ID: "ollama-cloud/gemma4:31b-cloud", Name: "gemma4 31B", Available: true},
			{ID: "other/unavailable", Name: "nope", Available: false, Reason: "no key for other"},
			{ID: "mac-studio-sim/gemma4-31b", Name: "gemma4 31B (sim)", Available: true, Simulated: true},
		},
	}
}

// ---- a driver that plays the Bubble Tea runtime ----

type driver struct {
	t    *testing.T
	m    *Model
	be   *fakeBackend
	quit bool
}

func newDriver(t *testing.T, width int) *driver {
	t.Helper()
	t.Setenv("NO_COLOR", "1") // plain Markdown, so the text can be matched
	be := newBackend()
	m := New(Options{Backend: be, Dark: true, Now: func() time.Time { return time.Unix(1000, 0) }})
	d := &driver{t: t, m: m, be: be}
	d.send(tea.WindowSizeMsg{Width: width, Height: 30})
	d.send(modelsMsg{models: be.models})
	return d
}

// send feeds a message and then the messages its commands produce, as
// the runtime would. Commands that block (a stream read, a tick) are
// given a moment and dropped: the tests feed those records by hand.
func (d *driver) send(msg tea.Msg) {
	_, cmd := d.m.Update(msg)
	d.run(cmd)
}

func (d *driver) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	res := make(chan tea.Msg, 1)
	go func() { res <- cmd() }()
	if msg, ok := soon(res); ok {
		switch v := msg.(type) {
		case tea.BatchMsg:
			for _, c := range v {
				d.run(c)
			}
		case nil, tea.QuitMsg, tickMsg, refreshMsg, expireNotifyMsg, disarmQuitMsg, sentMsg:
			if _, ok := msg.(tea.QuitMsg); ok {
				d.quit = true
			}
		default:
			d.send(msg)
		}
	}
}

// soon waits 20 ms for a command's message. Only pauses that ended on time
// count: on a loaded machine the command got as little of the processor as
// this test did, and dropping it then failed tests at random.
func soon(res <-chan tea.Msg) (tea.Msg, bool) {
	const pause = 5 * time.Millisecond
	for calm, rounds := 0, 0; calm < 4 && rounds < 1000; rounds++ {
		start := time.Now()
		select {
		case msg := <-res:
			return msg, true
		case <-time.After(pause):
		}
		if time.Since(start) < 2*pause {
			calm++
		}
	}
	return nil, false
}

// quit records that the program was told to quit.
func (d *driver) quitted() bool { return d.quit }

func (d *driver) key(s string) {
	d.t.Helper()
	d.send(keyMsg(s))
}

func keyMsg(s string) tea.KeyMsg {
	named := map[string]tea.KeyMsg{
		"f6":    {Type: tea.KeyF6},
		"enter": {Type: tea.KeyEnter}, "esc": {Type: tea.KeyEsc}, "tab": {Type: tea.KeyTab},
		"up": {Type: tea.KeyUp}, "down": {Type: tea.KeyDown}, "backspace": {Type: tea.KeyBackspace},
		"alt+enter": {Type: tea.KeyEnter, Alt: true},
		"ctrl+c":    {Type: tea.KeyCtrlC}, "ctrl+b": {Type: tea.KeyCtrlB}, "ctrl+n": {Type: tea.KeyCtrlN},
		"ctrl+p": {Type: tea.KeyCtrlP},
		"ctrl+k": {Type: tea.KeyCtrlK}, "ctrl+r": {Type: tea.KeyCtrlR}, "ctrl+o": {Type: tea.KeyCtrlO},
		"ctrl+t": {Type: tea.KeyCtrlT}, "pgup": {Type: tea.KeyPgUp}, "pgdown": {Type: tea.KeyPgDown},
		"ctrl+l": {Type: tea.KeyCtrlL}, "ctrl+x": {Type: tea.KeyCtrlX}, "ctrl+d": {Type: tea.KeyCtrlD},
		"ctrl+e": {Type: tea.KeyCtrlE}, "ctrl+q": {Type: tea.KeyCtrlQ},
		"ctrl+z": {Type: tea.KeyCtrlZ}, "ctrl+s": {Type: tea.KeyCtrlS}, "ctrl+y": {Type: tea.KeyCtrlY},
		"alt+m": {Type: tea.KeyRunes, Runes: []rune("m"), Alt: true},
		"alt+e": {Type: tea.KeyRunes, Runes: []rune("e"), Alt: true},
	}
	if k, ok := named[s]; ok {
		return k
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func (d *driver) typeText(s string) {
	for _, r := range s {
		d.key(string(r))
	}
}

func (d *driver) view() string { return d.m.View() }

func (d *driver) wantView(substrs ...string) {
	d.t.Helper()
	v := d.view()
	for _, s := range substrs {
		if !strings.Contains(v, s) {
			d.t.Errorf("view lacks %q:\n%s", s, v)
		}
	}
}

func (d *driver) wantNotView(substrs ...string) {
	d.t.Helper()
	v := d.view()
	for _, s := range substrs {
		if strings.Contains(v, s) {
			d.t.Errorf("view should not contain %q:\n%s", s, v)
		}
	}
}

// rec builds a stream record from JSON as the client decodes it.
func rec(t *testing.T, js string) *client.Record {
	t.Helper()
	var r client.Record
	if err := json.Unmarshal([]byte(js), &r); err != nil {
		t.Fatal(err)
	}
	if r.Type == "history" || r.Type == "resumed" {
		r.LastSeq, r.Seq = r.Seq, 0 // what Stream.Next does
	}
	return &r
}

func (d *driver) feed(js string) {
	d.t.Helper()
	d.send(recMsg{gen: d.m.gen, rec: rec(d.t, js)})
}

// event feeds {"seq":n,"event":…}.
func (d *driver) event(seq int, ev string) {
	d.t.Helper()
	d.feed(`{"seq":` + itoa(seq) + `,"event":` + ev + `}`)
}

// open starts the app and opens Ada's chat c1 with a short history.
func (d *driver) open() {
	d.t.Helper()
	d.send(botsMsg{bots: d.be.bots, first: true})
	d.feed(`{"type":"history","seq":5,"epoch":"e1","running":false,"model":"ollama-cloud/gemma4:31b-cloud","entries":[
		{"id":"1","type":"message","message":{"role":"user","content":[{"type":"text","text":"hello there"}]}},
		{"id":"2","type":"message","message":{"role":"assistant","content":[{"type":"text","text":"Hi! How can I help?"}],"stopReason":"stop"}}]}`)
}
