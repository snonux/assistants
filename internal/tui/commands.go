package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/version"
)

// The slash commands this client runs itself. Their names, other names
// and one-line descriptions are the same in the web UI and the Android
// app: commandSpecs (commandtable.go) is this client's part of
// testdata/commands.json, and a test holds it to that file.

// commandSpec is one command of that list.
type commandSpec struct {
	name    string
	aliases []string
	args    string // "[name]": what may follow, as a hint
	group   string // chat, bot, bots, app, or terminal (this client's own)
	does    string // one line for /help and the completion
	level   int    // the API level of the server it needs
	feature string // what must be on at the server: temporary, shares, browser, vault, group, or ""
}

// usage is a command as it is written: "/rename [name]".
func (c commandSpec) usage() string {
	if c.args == "" {
		return "/" + c.name
	}
	return "/" + c.name + " " + c.args
}

// findCommand is the command of a name or of one of its other names
// (without the slash).
func findCommand(name string) (commandSpec, bool) {
	name = strings.ToLower(name)
	for _, c := range commandSpecs {
		if c.name == name {
			return c, true
		}
		for _, a := range c.aliases {
			if a == name {
				return c, true
			}
		}
	}
	return commandSpec{}, false
}

// tooOld is the sentence for what came with an API level.
func tooOld(level int) error {
	switch level {
	case 2:
		return client.ErrTooOld
	case 3:
		return client.ErrTooOld3
	case 4:
		return client.ErrTooOld4
	case 5:
		return client.ErrTooOld5
	}
	return client.ErrTooOld6
}

// unavailable says why the server cannot serve a command, "" when it
// can (or when the server has not said yet what it can do). Such a
// command stays in the lists, with this sentence: one that silently
// is not there looks like a typo.
func (m *Model) unavailable(c commandSpec) string {
	switch {
	case m.info == nil:
		return ""
	case !m.info.Supports(c.level):
		return capital(tooOld(c.level).Error()) + "."
	case c.feature == "shares" && !m.info.Shares:
		return "Public links are switched off on this server."
	case c.feature == "temporary":
		return m.info.TemporaryOff()
	case c.feature == "browser":
		return m.info.BrowserOff()
	case c.feature == "vault":
		return m.info.VaultOff()
	case c.feature == "group":
		return m.info.GroupChatOff()
	}
	return ""
}

// appCommand runs the commands that came with the shared list: the
// ones about the chat, the bots and this client that had no command
// before (they had a key, or only the web UI had them).
func (m *Model) appCommand(name, arg string) (tea.Cmd, bool) {
	switch name {
	case "rename":
		return m.renameCommand(arg), true
	case "effort":
		if arg != "" {
			return nil, false // "/effort high" is the server's to set
		}
		return m.pickThinking(), true
	case "search":
		return m.searchCommand(arg), true
	case "settings":
		return m.botCommand("edit"), true
	case "newbot":
		m.newBotForm(arg)
		return nil, true
	case "temps":
		return m.tempArg("list"), true
	case "theme":
		return m.themeCommand(arg), true
	case "browser":
		return m.browserCommand(arg), true
	case "vault":
		return m.vaultCommand(), true
	case "group":
		if off := m.info.GroupChatOff(); off != "" {
			return m.setNotify(off, noticeTime), true
		}
		return m.openGroup(), true
	}
	return m.clientCommand(name, arg)
}

// clientCommand is the commands about this client itself.
func (m *Model) clientCommand(name, arg string) (tea.Cmd, bool) {
	switch name {
	case "sidebar":
		m.showSidebar, m.sidebarSet = !m.sidebarVisible(), true
		m.layout()
		return nil, true
	case "shortcuts":
		m.mode = modeHelp
		m.layout()
		return nil, true
	case "logout":
		return m.logout(), true
	case "about":
		return m.setNotify(m.aboutText(), 2*noticeTime), true
	case "help":
		m.openHelp(arg)
		return nil, true
	}
	return nil, false
}

// renameCommand is /rename: with a name at once, without one it asks.
func (m *Model) renameCommand(arg string) tea.Cmd {
	if m.chatID == "" || m.tempLive() {
		return m.setNotify("there is no saved chat to rename yet", noticeTime)
	}
	if arg == "" {
		return m.renameChat(m.botID, m.chatID)
	}
	bot, chat := m.botID, m.chatID
	return m.do("rename", func() (func() tea.Cmd, error) {
		err := m.be.RenameChat(bot, chat, arg)
		return func() tea.Cmd { return m.loadChats(bot) }, err
	})
}

// pickThinking is /effort (or /thinking) without a level: the list of
// them. The choice is sent as the server's command, as typing it is.
func (m *Model) pickThinking() tea.Cmd {
	items := thinkingChoices()
	sel := 0
	for i, it := range items {
		if it.value == m.thinking {
			sel = i
		}
	}
	m.openPicker(&picker{title: "Thinking in this chat", items: items, sel: sel, hint: "Enter sets it · Esc",
		onPick: func(it pickItem) tea.Cmd {
			m.closeOverlay()
			return m.sendText("/thinking " + it.value)
		}})
	return nil
}

// searchCommand is /search: the search of this bot's chats, with the
// words already asked for when some were given.
func (m *Model) searchCommand(words string) tea.Cmd {
	m.openSearch()
	if words == "" {
		return nil
	}
	m.input.SetValue(words)
	m.input.CursorEnd()
	return m.runSearch()
}

// switchBot is /bot: the bot whose name or role was given (or starts
// so) opens; without a word, the list of the bots.
func (m *Model) switchBot(word string) tea.Cmd {
	if word == "" {
		return m.pickBot()
	}
	b, ok := findBot(m.bots, word)
	if !ok {
		return m.setNotify("no bot is called "+word+" ("+botUsage+")", noticeTime)
	}
	return m.openChat(b.ID, m.continueChat(b))
}

// findBot is the bot a word means: the one of that name, else of that
// role, else the first whose name or role starts with it.
func findBot(list []client.BotSummary, word string) (client.BotSummary, bool) {
	w := strings.ToLower(word)
	tests := []func(b client.BotSummary) bool{
		func(b client.BotSummary) bool { return strings.ToLower(b.Name) == w },
		func(b client.BotSummary) bool { return strings.ToLower(b.Role) == w },
		func(b client.BotSummary) bool { return strings.HasPrefix(strings.ToLower(b.Name), w) },
		func(b client.BotSummary) bool { return b.Role != "" && strings.HasPrefix(strings.ToLower(b.Role), w) },
	}
	for _, match := range tests {
		for _, b := range list {
			if match(b) {
				return b, true
			}
		}
	}
	return client.BotSummary{}, false
}

// pickBot lists the bots, each with its role; typing narrows the list
// by either.
func (m *Model) pickBot() tea.Cmd {
	var items []pickItem
	sel := 0
	for i, b := range m.bots {
		if b.ID == m.botID {
			sel = i
		}
		items = append(items, pickItem{label: client.Printable(b.Name), desc: client.Printable(b.Role), value: b.ID, mark: b.ID == m.botID})
	}
	m.openPicker(&picker{title: "Switch bot", items: items, sel: sel, filter: true, hint: "Enter opens · type to filter · Esc",
		onPick: func(it pickItem) tea.Cmd {
			m.closeOverlay()
			for _, b := range m.bots {
				if b.ID == it.value {
					return m.openChat(b.ID, m.continueChat(b))
				}
			}
			return nil
		}})
	return nil
}

// logout is /logout: the stored password is forgotten and the client
// ends; what was forgotten, and what still signs in, is said once the
// screen is gone (Run).
func (m *Model) logout() tea.Cmd {
	if m.opts.SignOut == nil {
		return m.setNotify("run `assistants logout` to forget the stored password", noticeTime)
	}
	note, err := m.opts.SignOut()
	if err != nil {
		return m.setNotify("could not sign out: "+errText(err), 2*noticeTime)
	}
	m.quitNote = note
	return m.quit()
}

// aboutText is /about: what is running, here and on the server.
func (m *Model) aboutText() string {
	text := "assistants " + version.Version
	if m.info == nil {
		return text
	}
	if m.info.Version != "" {
		text += " · server " + m.info.Version
	}
	return text + " · API level " + itoa(max(1, m.info.API))
}

// helpItems is every command with its line: this client's own (one
// the server cannot serve says why), then the bot's.
func (m *Model) helpItems() []pickItem {
	var items []pickItem
	for _, c := range commandSpecs {
		desc := c.does
		if len(c.aliases) > 0 {
			desc += " (also /" + strings.Join(c.aliases, ", /") + ")"
		}
		why := m.unavailable(c)
		if why != "" {
			desc = "" // the reason has the row: both do not fit, and it matters more
		}
		items = append(items, pickItem{label: c.usage(), desc: desc, value: "/" + c.name, disabled: why})
	}
	for _, c := range m.commands[m.botID] {
		if _, ours := findCommand(c.Name); ours {
			continue
		}
		label := "/" + c.Name
		if c.Hint != "" {
			label += " " + c.Hint
		}
		items = append(items, pickItem{label: label, desc: oneLine(c.Description), value: "/" + c.Name})
	}
	return items
}

// openHelp is /help: the list of the commands, narrowed by what is
// typed. Enter puts the chosen one into the message box.
func (m *Model) openHelp(word string) {
	m.openPicker(&picker{title: "Commands", items: m.helpItems(), filter: true,
		hint: "type to filter · Enter puts it into the message box · ? (empty box) lists the keys · Esc",
		onPick: func(it pickItem) tea.Cmd {
			m.closeOverlay()
			m.ta.SetValue(it.value + " ")
			m.ta.CursorEnd()
			m.updatePopup()
			return nil
		}})
	if word != "" {
		m.pick.input.SetValue(strings.TrimPrefix(word, "/"))
		m.pick.input.CursorEnd()
	}
}
