package tui

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
	"git.buetow.org/assistants/internal/speech"
	"git.buetow.org/assistants/internal/workspace"
)

// Options configure Run and New.
type Options struct {
	Workspace string
	Backend   Backend
	// Bot and Chat select what to open (name or id). Empty: the last
	// chat of the last session, else the first bot's newest chat.
	Bot, Chat string
	// LoadLast and SaveLast remember the open chat between runs.
	LoadLast func() (bot, chat string)
	SaveLast func(bot, chat string)
	Dark     bool   // the terminal background is dark
	Editor   string // $EDITOR for Ctrl-E
	// EditorKeys is the composer key set: standard, vi or helix. Set,
	// it is this machine's own choice (its config file) and stands;
	// empty, the setting kept on the server is used.
	EditorKeys string
	Out        io.Writer
	Now        func() time.Time
	URL        string // shown when there are no bots
	// SignIn is called with the password typed after the server refused
	// the old one. It checks it, makes the backend use it and returns a
	// note for the user (where it was saved). nil: the chat screen can
	// only say to run `assistants login`.
	SignIn func(password string) (note string, err error)
	// OtherServer names the destination offered by F7. The caller opens
	// a fresh model only after the current connections and workspace close.
	OtherServer string
	// SignOut forgets the stored password (/logout) and returns what to
	// tell the user once the screen is gone. nil: the command says to
	// run `assistants logout`.
	SignOut func() (note string, err error)
	// Theme is this machine's theme: "" or "system" for the look the
	// terminal's own colours give (as before there were themes), or the
	// name of a theme. ThemeLight and ThemeDark are the themes "system"
	// uses on a light and on a dark terminal, when the person chose
	// some. SaveTheme keeps a change (the config file); nil: it lasts
	// for this run.
	Theme, ThemeLight, ThemeDark string
	SaveTheme                    func(theme, light, dark string) error
	// LoadDraft and SaveDraft keep the unsent text of each chat between
	// runs. The key is the chat id, or "new:<bot>" for a bot's draft.
	LoadDraft func(key string) string
	SaveDraft func(key, text string)
	// Links: the terminal gets OSC 8 hyperlinks for the pages a bot read.
	Links bool
	// Direct lets a chat go on without the server (directmode.go). nil:
	// not offered.
	Direct *DirectOptions
	// SpeakCommand is the program /speak pipes the text to (an argument
	// list, never a shell line); empty: the first one found installed.
	SpeakCommand []string
}

// noticeTime is how long a passing message stays in the status line.
const noticeTime = 6 * time.Second

// Model is the Bubble Tea model of the chat screen.
type Model struct {
	localDir  LocalDir
	shell     shellState
	following bool // connected to the stream of changes, or on the way to it
	// shellNote is the line of the newest command that is over. The
	// server's history does not know it, so a reconnect draws it again,
	// until the next message or command follows it.
	shellNote shellDone
	laptop    laptopState
	direct    directState // Direct mode of the open chat (directmode.go)
	// unsynced is what the background sync of earlier Direct mode turns
	// is doing, for the chats that are not open.
	unsynced directBacklog
	be       Backend
	opts     Options
	st       styles
	now      func() time.Time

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
	keysChosen    bool      // /keys was used in this run: the server's answer at start no longer applies
	switchTo      string    // the model /model asks about (modeModelAsk)
	freshModel    string    // the model a fresh draft chat gets when it is created
	earlier       []Item    // display-only items above the divider after "start fresh"
	undo          *undoable // the chat /clear just deleted
	abortWanted   bool      // Stop was pressed, and the run is not known to have ended
	runID         string    // when the run in flight began, as the last opening said
	blurred       bool      // another window has the keyboard: nobody is reading here
	readLater     bool      // an answer came meanwhile; it is read when the focus is back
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
	framePending  bool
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
	cycle                   []popupItem // the lines Tab cycles through, once it has begun one
	cycleSel                int         // the line the next Tab inserts
	cycleAfter              string      // the box text that keeps the cycle going
	atts                    []*attachment
	switcher                switcherState
	search                  searchState
	dlg                     *dialogState
	offer                   string // path offered for attaching
	noBots                  bool
	err                     string // a startup failure, shown instead of the chat
	reveal                  string // entry id to scroll to once the history is shown (search)
	input                   textinput.Model

	// the shared overlays (picker.go)
	pick    *picker
	ask     *asker
	confirm *confirmer

	// what the bot's browser asks before it sends (confirmcard.go):
	// the questions of the open chat, how many rows their card takes,
	// and the other chats known to wait for an answer.
	asks     confirmState
	cardRows int
	waiting  map[string]bool
	// vaultNew is the saved login that is being made (/vault): the one
	// place a typed password stays, until Save or Esc.
	vaultNew *vaultDraft

	info       *client.Info      // readiness, providers, usage (info.go)
	conflicts  int               // last known count, even if the latest info omitted it
	saidNoKey  bool              // the "no LLM key" notice was shown once
	phase      string            // what the bot is doing right now (stream.go)
	lastSaved  map[string]string // by bot: the saved chat open last, where /saved goes back to
	drafting   toolDraft         // the tool call the model is writing (stream.go)
	unseen     bool              // the transcript grew while the view was scrolled up
	contentLen int               // the rendered transcript's size at the last refresh
	sel        selectState       // Ctrl-X: choosing what to copy (selectmode.go)
	searchID   int               // the search debounce in flight
	draftID    int               // the draft-save debounce in flight
	draftKey   string            // which draft the composer holds
	draftSaved string            // its text as last written
	thinking   string            // the chat's level after /thinking, "" when not told
	signingIn  bool              // the password question is open or being checked
	signedNote string            // what to say once the first chat is open after signing in at start
	form       *botForm          // /bot: the bot being edited (botform.go)
	draft      *botDraft         // /bot new: the bot being made, until "Create bot"
	// execProcess runs the editor; nil means Bubble Tea's own way
	// (suspend the screen, run, resume). Tests put a fake editor here.
	execProcess func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd
	memFiles    []client.MemoryFile
	mem         *memEditor // the memory editor while it is open (memedit.go)
	helpTop     int        // the first row of the help shown, when it does not fit
	overlayRows int        // the overlay's height at the last layout (see Update)
	// deleting is the open chat while this client's own delete of it
	// (/clear, Ctrl-D) is in flight. The stream says "closed: deleted"
	// before the DELETE request returns; without this the chat would be
	// taken for one deleted elsewhere and the undo would be lost.
	deleting string

	speaker    *speech.Speaker // /speak (speak.go)
	autoSpeak  bool            // /speak on: read every answer when it is complete
	forkedFrom string          // the chat the open one was branched from (branch.go)
	editing    *editState      // a sent message is in the box to be changed (edit.go)
	branching  bool            // a fork request is in flight: a second one waits
	// parked holds the files of a message being written in a chat that
	// is not the open one, by chat (swapBranchFiles).
	parked map[string][]*attachment
	tmpDir string // files handed to a picture viewer; removed at the end

	// Level 3 of the API.
	viewer *fileViewer // /view: a file the bot wrote, shown in the main column (filechips.go)
	group  *groupRoom  // /group while it is open (grouproom.go)
	// groupDraft is what was typed there and not sent when it was closed.
	groupDraft string
	groupPost  groupPost
	sched      *schedView // /schedules: the list, and the runs waited for (schedules.go)
	// scheduledBy is the task whose run made the open chat; schedTitles
	// are the tasks' names by id, as far as a list has told them, and
	// schedAsked the bots whose list was fetched for a name already.
	scheduledBy string
	schedTitles map[string]string
	schedAsked  map[string]bool
	// scheduledTitle is the task's title as the chat's own info has it
	// (the title when the run started; it outlives the task).
	scheduledTitle string

	// Level 4 of the API: temporary chats (temp.go). temp is set while
	// the open chat is one; tempAway is the last one left for another
	// chat (/temp goes back to it); temps is every live one this
	// session opened, so quit can warn about and end all of them.
	// All three are in memory only.
	temp, tempAway *tempChat
	temps          []*tempChat
	bannerRows     int   // the banner's height at the last layout (see Update)
	quitting       bool  // the temporary chat is being ended on the way out
	quitErr        error // that failed: Run says so after the screen is gone
	switchServer   bool
	quitNote       string // what /logout has to say, printed by Run after the screen
	// termDark: the terminal's own background is dark (opts.Dark follows
	// the theme once one is chosen). paintFg and paintBg: the theme's
	// colours for every row, "" for the terminal's own.
	termDark         bool
	paintFg, paintBg string
}

// outgoing is a prompt that has not been acknowledged yet.
type outgoing struct {
	files *workspace.Workspace
	text  string
	atts  []string
	// sent: it went to the server at least once and may have arrived,
	// so Direct mode must not answer it a second time.
	sent bool
	// followUp: sent during a run, it waits for the run's end instead
	// of steering it.
	followUp bool
}

type mode int

const (
	modeChat mode = iota
	modeSwitcher
	modeSearch
	modeHelp
	modeMemEdit
	modeDialog
	modeOffer
	modeModelAsk // /model on a chat that has messages: continue or start fresh
	modePicker   // a list to pick from (picker.go)
	modeAsk      // a one-line question
	modeConfirm  // a yes/no question
	modeSelect   // Ctrl-X: choose a message or code block to copy
)

// New builds the model. Init loads the bots and opens a chat.
func New(opts Options) *Model {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	ta := textarea.New()
	ta.ShowLineNumbers = false
	ta.Prompt = "› "
	ta.Placeholder = textComposer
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
		outbox: map[string]outgoing{}, statuses: map[string]string{}, waiting: map[string]bool{},
		tr: NewTranscript(), ta: ta, vp: viewport.New(80, 20), input: in,
		width: 80, height: 24,
		speaker: &speech.Speaker{Argv: opts.SpeakCommand},
	}
	m.tr.Now = opts.Now
	m.setKeys(opts.EditorKeys)
	m.termDark = opts.Dark
	if c := m.themeChoice(); !c.Plain() {
		m.applyTheme(c) // this machine's theme (config.toml); else the look of always
	}
	return m
}

// Init loads the bots and the model list.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.loadBots(true), m.loadModels(), m.loadSettings(), m.loadInfo(), tea.Tick(20*time.Second, func(time.Time) tea.Msg { return refreshMsg{} }))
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
		err  error
	}
	modelsMsg struct{ models []client.Model }
	// settingsMsg: the server's editor keys at start. keysSavedMsg: the
	// answer to sending /keys there.
	settingsMsg  struct{ keys string }
	keysSavedMsg struct{ err error }
	openedMsg    struct {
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
		hits  []sessions.Hit
		err   error
		query string // what was asked: an answer to an older question is dropped
	}
	editorDoneMsg struct {
		text string
		err  error
		id   string // set when the editor answers an extension dialog
		// then, when set, gets the file as it was saved (a file edited
		// for the server: a skill, a memory file, a persona).
		then func(text string, err error) tea.Cmd
	}
	// actionMsg is the result of backend work started by do: then runs
	// on the UI goroutine when it worked.
	actionMsg struct {
		what string
		then func() tea.Cmd
		err  error
	}
	infoMsg     struct{ info *client.Info }
	signedInMsg struct {
		note string
		err  error
	}
	searchTickMsg   struct{ id int }
	draftTickMsg    struct{ id int }
	tickMsg         struct{}
	frameTickMsg    struct{}
	refreshMsg      struct{}
	expireNotifyMsg struct{ id int }
	disarmQuitMsg   struct{}
	sentMsg         struct{ err error }
)

func (m *Model) loadBots(first bool) tea.Cmd {
	if first && m.offlineStart() {
		known := m.opts.Direct.Bots
		return func() tea.Msg { return botsMsg{bots: known, first: true} }
	}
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
		cs, err := m.be.Commands(botID)
		return commandsMsg{bot: botID, cmds: cs, err: err}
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

// botTitle is the open bot as the status line names it: its name and,
// when it has one, its role.
func (m *Model) botTitle() string {
	if b := m.bot(); b != nil {
		return botLabel(b.Name, b.Role)
	}
	return m.botName()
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
	if m.direct.on {
		id = "openrouter/" + m.opts.Direct.Model
	}
	if id == "" {
		if b := m.bot(); b != nil {
			id = b.Model
		}
	}
	// With where it is hosted (short: the row is one line): the model
	// in use is the one whose host one wants to know.
	for _, md := range m.models {
		if md.ID == id && md.Name != "" {
			return strings.TrimSuffix(md.Name+" · "+md.HostShort(), " · ")
		}
	}
	if i := strings.LastIndex(id, "/"); i >= 0 {
		return id[i+1:]
	}
	return id
}

// contextWindow is how many tokens the chat's model takes, 0 when the
// model list does not say.
func (m *Model) contextWindow() int64 {
	id := m.chatModel
	if b := m.bot(); id == "" && b != nil {
		id = b.Model
	}
	for _, md := range m.models {
		if md.ID == id {
			return md.ContextWindow
		}
	}
	return 0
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
	text = client.Printable(text)
	if m.tooLongForStatus(text) {
		// The status line is one row and cuts what does not fit: of
		// "not saved: open /a/long/path…" the reason was lost, of
		// /usage the reset time. Such a message becomes a line of the
		// transcript, where it wraps; the newest one replaces the last.
		m.notify = ""
		m.tr.RemoveNotice(longNoticeKey)
		m.tr.Notice(longNoticeKey, text)
		m.refreshView(true)
		// Never nil: callers take a notice for "refused, stop here"
		// (needLevel2, needShares).
		return func() tea.Msg { return nil }
	}
	m.notify = text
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

// do runs backend work off the UI goroutine. work returns what to do
// with its result, which then runs on the UI goroutine, where the model
// may be changed. what names the work for the message when it fails.
func (m *Model) do(what string, work func() (func() tea.Cmd, error)) tea.Cmd {
	return func() tea.Msg {
		then, err := work()
		return actionMsg{what: what, then: then, err: err}
	}
}

// onAction finishes work started by do. A refused password asks for
// the password again instead of reporting an error the user cannot
// act on.
func (m *Model) onAction(msg actionMsg) tea.Cmd {
	if (msg.what == deleteAction || msg.what == endAction) && msg.err != nil {
		m.deleting = "" // nothing was deleted: a later "deleted" is someone else's
	}
	if msg.what == branchAction {
		m.branching = false // answered or failed: the next edit may ask again
	}
	var refused vaultRefused
	if errors.As(msg.err, &refused) {
		refused.back() // the form first, then the server's sentence about it
		return m.setNotify(errText(refused.err), 8*time.Second)
	}
	switch {
	case client.IsAuth(msg.err):
		return m.authLost()
	case msg.err != nil:
		return m.setNotify(msg.what+": "+errText(msg.err), 8*time.Second)
	case msg.then != nil:
		return msg.then()
	}
	return nil
}

// errText is an error as a person reads it: the server's own words
// without the "HTTP 409:" in front, else the error as it is.
func errText(err error) string {
	var apiErr *client.Error
	if errors.As(err, &apiErr) && apiErr.Message != "" {
		return apiErr.Message
	}
	return err.Error()
}
