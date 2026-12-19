package tui

import (
	"errors"
	"os"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/client"
)

// /bot: create, edit, duplicate and delete bots without leaving the
// chat. The form is a list of the profile's fields; Enter on a row
// changes that field and saves it at once (there is no Save step to
// forget). `assistants bots create|edit|…` does the same from a shell.

// botForm is the bot the form shows.
type botForm struct {
	id  string
	row int // the row to come back to after a save
}

const botUsage = "usage: /bot [edit] | new <name> | duplicate | delete | avatar <path>"

// botCommand is /bot and its subcommands, for the open bot.
func (m *Model) botCommand(arg string) tea.Cmd {
	sub, rest, _ := strings.Cut(arg, " ")
	rest = strings.TrimSpace(rest)
	b := m.bot()
	if b == nil && sub != "new" {
		return m.setNotify("no bot is open", noticeTime)
	}
	switch sub {
	case "", "edit":
		m.openBotForm(b.ID, 0)
		return nil
	case "new":
		if rest == "" {
			return m.setNotify("The bot needs a name.  "+botUsage, noticeTime)
		}
		return m.do("create the bot", func() (func() tea.Cmd, error) {
			made, err := m.be.CreateBot(client.NewBot(rest))
			return func() tea.Cmd { return m.botMade(made, made.Name+" is ready. /bot edits it.") }, err
		})
	case "duplicate":
		id := b.ID
		return m.do("duplicate", func() (func() tea.Cmd, error) {
			made, err := m.be.DuplicateBot(id)
			return func() tea.Cmd {
				return m.botMade(made, made.Name+" is ready: the profile and the picture, not the chats or the memory.")
			}, err
		})
	case "delete":
		return m.confirmDeleteBot(*b)
	case "avatar":
		return m.setAvatar(*b, expandHome(rest))
	}
	return m.setNotify(botUsage, noticeTime)
}

// botMade shows a new bot at once (the list is reloaded behind it) and
// opens a chat with it.
func (m *Model) botMade(made *bots.Bot, note string) tea.Cmd {
	m.bots = append([]client.BotSummary{{Bot: *made}}, m.bots...)
	m.noBots = false
	return tea.Batch(m.openChat(made.ID, ""), m.loadBots(false), m.setNotify(note, noticeTime))
}

func (m *Model) confirmDeleteBot(b client.BotSummary) tea.Cmd {
	m.openConfirm("Delete "+b.Name+"?", "Its chats and its memory move to the trash on the server. They no longer show up here.", func() tea.Cmd {
		return m.do("delete the bot", func() (func() tea.Cmd, error) {
			err := m.be.DeleteBot(b.ID)
			return func() tea.Cmd { return m.botDeleted(b) }, err
		})
	})
	return nil
}

// botDeleted leaves the deleted bot: for another bot's chat, or for
// the "no bots" screen when it was the last one.
func (m *Model) botDeleted(b client.BotSummary) tea.Cmd {
	m.bots = slices.DeleteFunc(m.bots, func(x client.BotSummary) bool { return x.ID == b.ID })
	if len(m.bots) == 0 {
		m.closeConn()
		m.gen++
		m.botID, m.chatID, m.noBots = "", "", true
		return m.loadBots(true)
	}
	next := m.bots[0]
	return tea.Batch(m.openChat(next.ID, m.continueChat(next)), m.setNotify("Deleted "+b.Name+".", noticeTime))
}

// setAvatar uploads a picture as the bot's avatar. The terminal cannot
// show it; the other clients do.
func (m *Model) setAvatar(b client.BotSummary, path string) tea.Cmd {
	if path == "" {
		return m.setNotify("usage: /bot avatar <picture>", noticeTime)
	}
	return m.do("picture", func() (func() tea.Cmd, error) {
		st, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if st.Size() > 8<<20 {
			return nil, errors.New("the picture is larger than 8 MB")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		err = m.be.PutAvatar(b.ID, data)
		return func() tea.Cmd { return m.setNotify(b.Name+" has a new picture.", noticeTime) }, err
	})
}

// openBotForm shows the profile of a bot as rows to change.
func (m *Model) openBotForm(id string, row int) {
	var b *client.BotSummary
	for i := range m.bots {
		if m.bots[i].ID == id {
			b = &m.bots[i]
		}
	}
	if b == nil {
		return
	}
	m.form = &botForm{id: id, row: row}
	onOff := map[bool]string{true: "on: it can search the web and read pages", false: "off"}
	preset := "Custom: a set of tools chosen through the API"
	if p, ok := client.Preset(client.PresetOf(b.DisabledTools)); ok {
		preset = p.Label
	}
	// Pictures need an image model on the server: without one the two
	// rows are shown and say why they do nothing.
	noPictures := ""
	if m.info == nil || !m.info.Images.Enabled {
		noPictures = textNoPictures
	}
	p := &picker{title: "Edit " + b.Name, sel: row, hint: "Enter changes the row and saves · Esc closes", items: []pickItem{
		{label: "Name", desc: b.Name, value: "name"},
		{label: "Persona", desc: TitleFrom(b.Persona, 60), value: "persona"},
		{label: "Model", desc: m.nameOf(b.Model) + " (new chats; open chats keep theirs)", value: "model"},
		{label: "Thinking", desc: thinkingLabel(orDefault(b.Thinking, "off")), value: "thinking"},
		{label: "Web access", desc: onOff[b.Web], value: "web"},
		{label: "Pictures", desc: map[bool]string{true: "on: it can make pictures when asked", false: "off"}[b.Images && noPictures == ""], value: "images", disabled: noPictures},
		{label: "Skills", desc: orDefault(strings.Join(b.Skills, ", "), "none"), value: "skills"},
		{label: "Tools", desc: preset, value: "tools"},
		{label: "Accent", desc: accentStyle(b.Accent).Render("■ " + b.Accent), value: "accent"},
		{label: "Generate picture", desc: map[bool]string{true: "a profile picture from a prompt"}[noPictures == ""], value: "avatar", disabled: noPictures},
		{label: "Duplicate", desc: "a copy of the profile and the picture", value: "duplicate"},
		{label: "Delete bot", desc: "its chats and memory go to the trash", value: "delete"},
	}}
	p.rows = len(p.items) // twelve rows: none of them hidden below the fold
	p.onPick = func(it pickItem) tea.Cmd { return m.botField(*b, it.value) }
	m.openPicker(p)
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// formRows is the order of the form's rows, to find one by its field.
var formRows = []string{"name", "persona", "model", "thinking", "web", "images", "skills", "tools", "accent", "avatar", "duplicate", "delete"}

// patchBot saves fields of a bot and comes back to the form (or to
// what reopen shows: the skills list stays open while boxes are
// ticked).
func (m *Model) patchBot(id, field string, fields map[string]any, reopen func()) tea.Cmd {
	return m.do("save", func() (func() tea.Cmd, error) {
		saved, err := m.be.PatchBot(id, fields)
		return func() tea.Cmd {
			for i := range m.bots {
				if m.bots[i].ID == id {
					m.bots[i].Bot = *saved
				}
			}
			if reopen != nil {
				reopen()
			} else {
				m.openBotForm(id, slices.Index(formRows, field))
			}
			return m.setNotify("Saved. It applies from your next message.", noticeTime)
		}, err
	})
}
