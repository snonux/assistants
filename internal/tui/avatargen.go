package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
)

// "Generate picture" in the bot form: a profile picture from a prompt
// (docs/API.md, "Pictures"). The server suggests the prompt; a picture
// is made as a preview, which the desktop's viewer shows (the terminal
// cannot), and becomes the bot's picture only with "Use". Every
// picture made is one of the day's cap and costs a few cents, so one
// is only ever made by Enter on a row that says so.
//
// For a bot that is being made (bot "", API level 5) the preview
// belongs to no bot: its PNG is loaded at once and "Use" keeps it in
// the draft, which sends it when the bot is created.

// textNoPictures is why the picture rows of the bot form do nothing.
const textNoPictures = "this server makes no pictures"

// avatarDraft is a preview waiting for a decision.
type avatarDraft struct {
	bot     string
	prompt  string
	preview string // the server's id of it
	png     []byte // the picture itself, for a bot that is being made
}

// avatarPrompt asks the server for its suggestion and shows it for
// changing.
func (m *Model) avatarPrompt(botID string) tea.Cmd {
	if cmd := m.needLevel3(); cmd != nil {
		return cmd
	}
	be := m.be
	draft, isDraft := m.formBot("")
	if botID == "" {
		// Before the bot exists the picture needs the routes of level 5.
		if cmd := m.needLevel5(); cmd != nil || !isDraft {
			return cmd
		}
	}
	return m.do("picture", func() (func() tea.Cmd, error) {
		var prompt string
		var err error
		if botID == "" {
			prompt, err = be.DraftAvatarPrompt(draft.Name, draft.Role, draft.Persona)
		} else {
			prompt, err = be.AvatarPrompt(botID)
		}
		return func() tea.Cmd { m.askAvatarPrompt(botID, prompt); return nil }, err
	})
}

// askAvatarPrompt is the prompt box; Enter makes the picture.
func (m *Model) askAvatarPrompt(botID, prompt string) {
	generate := func(text string) tea.Cmd {
		if text = strings.TrimSpace(text); text == "" {
			m.askAvatarPrompt(botID, prompt)
			return m.setNotify("Describe the picture first.", noticeTime)
		}
		return m.generateAvatar(avatarDraft{bot: botID, prompt: text})
	}
	m.openAsk("Describe "+m.formName(botID)+"'s picture · Enter makes it (one of today's pictures)", "Ctrl-E writes it in $EDITOR", oneLine(prompt), false, generate)
	// From the editor the text comes back into the box: saving a file
	// must not be what spends a picture.
	m.ask.onEditor = func(text string) tea.Cmd {
		return m.editThen(text, func(edited string) tea.Cmd { m.askAvatarPrompt(botID, edited); return nil })
	}
}

// generateAvatar makes one picture (3 to 20 seconds) and shows what
// can be done with its preview.
func (m *Model) generateAvatar(d avatarDraft) tea.Cmd {
	be := m.be
	work := m.do("picture", func() (func() tea.Cmd, error) {
		var err error
		if d.bot != "" {
			d.preview, err = be.GenerateAvatar(d.bot, d.prompt)
		} else if d.preview, err = be.GenerateDraftAvatar(d.prompt); err == nil {
			d.png, err = be.DraftAvatarPreview(d.preview)
		}
		return func() tea.Cmd {
			m.showAvatarPreview(d, 0)
			return tea.Batch(m.setNotify("The picture is ready.", noticeTime/2), m.loadInfo()) // the day's count moved
		}, err
	})
	return tea.Batch(work, m.setNotify("Making a picture… (3 to 20 seconds)", 4*noticeTime))
}

// showAvatarPreview is the choice after a picture was made.
func (m *Model) showAvatarPreview(d avatarDraft, row int) {
	p := &picker{title: "A picture for " + m.formName(d.bot) + " is ready", sel: row, hint: "Enter picks · Esc drops the picture", items: []pickItem{
		{label: "Open preview", desc: "in the desktop's picture viewer", value: "open"},
		{label: "Use", desc: "make it the bot's picture", value: "use"},
		{label: "Try again", desc: "another picture from the same prompt (one more of today's)", value: "again"},
		{label: "Change the prompt", value: "prompt"},
	}}
	p.onPick = func(it pickItem) tea.Cmd {
		switch it.value {
		case "open":
			return m.openAvatarPreview(d)
		case "use":
			return m.useAvatar(d)
		case "again":
			m.closeOverlay()
			return m.generateAvatar(d)
		}
		m.askAvatarPrompt(d.bot, d.prompt)
		return nil
	}
	p.onEsc = func() tea.Cmd {
		m.openBotForm(d.bot, slices.Index(formRows, "avatar"))
		return nil
	}
	m.openPicker(p)
}

// openAvatarPreview downloads the preview (a 256×256 PNG, as it would
// be stored) and hands it to the desktop's viewer.
func (m *Model) openAvatarPreview(d avatarDraft) tea.Cmd {
	dir, err := m.pictureDir()
	if err != nil {
		return m.setNotify(err.Error(), noticeTime)
	}
	be := m.be
	return m.do("preview", func() (func() tea.Cmd, error) {
		data, err := d.png, error(nil)
		if data == nil {
			data, err = be.AvatarPreview(d.bot, d.preview)
		}
		if client.IsNotFound(err) {
			return func() tea.Cmd { return m.setNotify(textPreviewGone, 2*noticeTime) }, nil
		}
		if err != nil {
			return nil, err
		}
		file := filepath.Join(dir, "avatar-"+newClientID()[:8]+".png")
		if err = os.WriteFile(file, data, 0o600); err == nil {
			err = startViewer(file)
		}
		return func() tea.Cmd { return m.setNotify("Opened the preview.", noticeTime/2) }, err
	})
}

const textPreviewGone = "The preview is gone (the server keeps one for 15 minutes). Try again makes a new picture."

// useAvatar makes the preview the bot's picture and goes back to the
// bot form. A bot that is being made keeps it until it is created.
func (m *Model) useAvatar(d avatarDraft) tea.Cmd {
	if d.bot == "" {
		if m.draft == nil {
			return nil
		}
		m.draft.picture, m.draft.from = d.png, fromPrompt
		m.openBotForm("", slices.Index(formRows, "avatar"))
		return m.setNotify(textDraftPicture, noticeTime)
	}
	be := m.be
	return m.do("picture", func() (func() tea.Cmd, error) {
		saved, err := be.UseAvatar(d.bot, d.preview)
		if client.IsNotFound(err) {
			return func() tea.Cmd { return m.setNotify(textPreviewGone, 2*noticeTime) }, nil
		}
		return func() tea.Cmd {
			for i := range m.bots {
				if m.bots[i].ID == d.bot {
					m.bots[i].Bot = *saved
				}
			}
			m.openBotForm(d.bot, slices.Index(formRows, "avatar"))
			return m.setNotify(m.nameOfBot(d.bot)+" has a new picture. The other clients show it.", noticeTime)
		}, err
	})
}
