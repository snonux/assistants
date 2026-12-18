package tui

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
	"github.com/snonux/assistants/internal/sessions"
)

// Options configure Run and New.
type Options struct {
	Backend Backend
	// Bot and Chat select what to open (name or id). Empty: the last
	// chat of the last session, else the first bot's newest chat.
	Bot, Chat string
	// LoadLast and SaveLast remember the open chat between runs.
	LoadLast func() (bot, chat string)
	SaveLast func(bot, chat string)
	Dark     bool   // the terminal background is dark
	Editor   string // $EDITOR for Ctrl-E
	// EditorKeys is the composer key set: standard (default), vi or helix.
	EditorKeys string
	Out        io.Writer
	Now        func() time.Time
	URL        string // shown when there are no bots
}

// Model is the Bubble Tea model of the chat screen.
type Model struct {
	be   Backend
	opts Options
	st   styles
	now  func() time.Time

	width, height int

	// what the server told us
	bots     []client.BotSummary
	chats    map[string][]client.ChatInfo
	commands map[string][]client.Command
	models   []client.Model

	// the open chat; chatID is "" for a draft that has no server chat yet
	botID, chatID string
	tr            *Transcript
	conn          Conn
	gen           int       // bumped whenever the connection is replaced; stale messages are dropped
	keys          keyState  // modal composer editing (vi, helix)
	switchTo      string    // the model /model asks about (modeModelAsk)
	freshModel    string    // the model a fresh draft chat gets when it is created
	earlier       []Item    // display-only items above the divider after "start fresh"
	undo          *undoable // the chat /clear just deleted
	abortWanted   bool      // Stop pressed while disconnected
	lastEv        int64
	epoch         string
	connected     bool
	reconnecting  bool
	attempt       int
	outbox        map[string]outgoing
	chatModel     string
	running       bool
	starting      bool
	runStarted    time.Time
	ticking       bool
	statuses      map[string]string
	notify        string
	notifyID      int
	fatal         string // set after a fatal error event: "r" retries
	lastPrompt    string
	draftSent     bool // the first message of a draft is on its way (the chat is being created)

	// screen
	vp                      viewport.Model
	ta                      textarea.Model
	rend                    *Renderer
	rendWidth               int
	showSidebar, sidebarSet bool
	showTools, showThinking bool
	quitArmed               bool
	mode                    mode
	popup                   []popupItem
	popupSel                int
	atts                    []*attachment
	switcher                switcherState
	search                  searchState
	dlg                     *dialogState
	offer                   string // path offered for attaching
	noBots                  bool
	err                     string // a startup failure, shown instead of the chat
	reveal                  string // entry id to scroll to once the history is shown (search)
	input                   textinput.Model
}

// outgoing is a prompt that has not been acknowledged yet.
type outgoing struct {
	text string
	atts []string
}

type mode int

const (
	modeChat mode = iota
	modeSwitcher
	modeSearch
	modeHelp
	modeDialog
	modeOffer
	modeModelAsk // /model on a chat that has messages: continue or start fresh
)

// New builds the model. Init loads the bots and opens a chat.
func New(opts Options) *Model {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	ta := textarea.New()
	ta.ShowLineNumbers = false
	ta.Prompt = "› "
	ta.Placeholder = "Message… (Enter sends, Alt-Enter new line, ? for keys)"
	ta.KeyMap.InsertNewline.SetKeys("alt+enter", "ctrl+j")
	ta.CharLimit = 0
	ta.SetHeight(1)
	ta.Focus()
	st := newStyles(opts.Dark)
	ta.FocusedStyle.CursorLine = ta.FocusedStyle.Base
	ta.FocusedStyle.Prompt = st.accent
	ta.FocusedStyle.Placeholder = st.dim
	in := textinput.New()
	in.Prompt = ""
	m := &Model{
		be: opts.Backend, opts: opts, st: st, now: opts.Now,
		chats: map[string][]client.ChatInfo{}, commands: map[string][]client.Command{},
		outbox: map[string]outgoing{}, statuses: map[string]string{},
		tr: NewTranscript(), ta: ta, vp: viewport.New(80, 20), input: in,
		width: 80, height: 24,
	}
	m.setKeys(opts.EditorKeys)
	return m
}

// Init loads the bots and the model list.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.loadBots(true), m.loadModels(), tea.Tick(20*time.Second, func(time.Time) tea.Msg { return refreshMsg{} }))
}

// Messages. Each result of background work is a message; the stream
// ones carry the generation they were started for.
type (
	botsMsg struct {
		bots  []client.BotSummary
		err   error
		first bool // the initial load: also opens a chat
	}
	chatsMsg struct {
		bot   string
		chats []client.ChatInfo
		err   error
	}
	commandsMsg struct {
		bot  string
		cmds []client.Command
	}
	modelsMsg struct{ models []client.Model }
	openedMsg struct {
		gen  int
		conn Conn
		err  error
	}
	recMsg struct {
		gen int
		rec *client.Record
		err error
	}
	reconnectMsg   struct{ gen int }
	chatCreatedMsg struct {
		gen  int
		bot  string
		info *sessions.Info
		err  error
	}
	uploadedMsg struct {
		att *attachment
		up  *client.Upload
		err error
	}
	searchMsg struct {
		hits []sessions.Hit
		err  error
	}
	editorDoneMsg struct {
		text string
		err  error
		id   string // set when the editor answers an extension dialog
	}
	tickMsg         struct{}
	refreshMsg      struct{}
	expireNotifyMsg struct{ id int }
	disarmQuitMsg   struct{}
	sentMsg         struct{ err error }
)

func (m *Model) loadBots(first bool) tea.Cmd {
	return func() tea.Msg {
		bs, err := m.be.BotList()
		return botsMsg{bots: bs, err: err, first: first}
	}
}

func (m *Model) loadChats(botID string) tea.Cmd {
	return func() tea.Msg {
		cs, err := m.be.ChatList(botID)
		return chatsMsg{bot: botID, chats: cs, err: err}
	}
}

func (m *Model) loadCommands(botID string) tea.Cmd {
	if _, ok := m.commands[botID]; ok {
		return nil
	}
	return func() tea.Msg {
		cs, _ := m.be.Commands(botID)
		return commandsMsg{bot: botID, cmds: cs}
	}
}

func (m *Model) loadModels() tea.Cmd {
	return func() tea.Msg {
		ms, _ := m.be.Models()
		return modelsMsg{models: ms}
	}
}

// bot returns the open bot's summary.
func (m *Model) bot() *client.BotSummary {
	for i := range m.bots {
		if m.bots[i].ID == m.botID {
			return &m.bots[i]
		}
	}
	return nil
}

func (m *Model) botName() string {
	if b := m.bot(); b != nil {
		return b.Name
	}
	return "assistant"
}

// modelName is the display name of the chat's model: the server's name
// for it when the list is loaded, else the id without its provider.
func (m *Model) modelName() string {
	id := m.chatModel
	if id == "" {
		if b := m.bot(); b != nil {
			id = b.Model
		}
	}
	for _, md := range m.models {
		if md.ID == id && md.Name != "" {
			return md.Name
		}
	}
	if i := strings.LastIndex(id, "/"); i >= 0 {
		return id[i+1:]
	}
	return id
}

// chatTitle is how a chat is listed.
func chatTitle(c client.ChatInfo) string {
	switch {
	case c.Name != "":
		return c.Name
	case c.Preview != "":
		return TitleFrom(c.Preview, 60)
	}
	return "(empty chat)"
}

func (m *Model) setNotify(text string, d time.Duration) tea.Cmd {
	m.notify = client.Printable(text)
	m.notifyID++
	id := m.notifyID
	return tea.Tick(d, func(time.Time) tea.Msg { return expireNotifyMsg{id} })
}

func elapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int(d.Seconds())
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
