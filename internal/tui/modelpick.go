package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
)

// The model picker (Alt-M, or /model without an id): every model with
// its name, what it can do and who serves it. A model the server has
// no key for is listed with the reason, not hidden: "why is it gone"
// has no answer on a screen that does not show it.

// modelDesc is the line of a model in a list: where it is hosted
// first (the server's words; what one asks before picking), then what
// it can do and its id.
func modelDesc(md client.Model) string {
	parts := []string{md.Flags(), md.ID}
	if where := md.Where(); where != "" {
		parts = append([]string{where}, parts...)
	}
	return strings.Join(parts, " · ")
}

// nameAndHost is a chosen model in one line, with where it is hosted:
// "gemma4 31B · Ollama". A model the list does not have is its name.
func (m *Model) nameAndHost(id string) string {
	if md, ok := m.modelByID(id); ok {
		return md.NameAndHost()
	}
	return m.nameOf(id)
}

// unavailable is why a model cannot be used, "" when it can.
func unavailable(md client.Model) string {
	switch {
	case md.Available:
		return ""
	case md.Reason != "":
		return md.Reason
	}
	return "the server has no key for its provider"
}

// modelByID finds a model in the server's list.
func (m *Model) modelByID(id string) (client.Model, bool) {
	for _, md := range m.models {
		if md.ID == id {
			return md, true
		}
	}
	return client.Model{}, false
}

// nameOf is a model's name for a person: the server's name for it,
// else the id without its provider.
func (m *Model) nameOf(id string) string {
	if md, ok := m.modelByID(id); ok && md.Name != "" {
		return md.Name
	}
	if i := strings.LastIndex(id, "/"); i >= 0 {
		return id[i+1:]
	}
	return id
}

// currentModelID is the model the open chat answers with.
func (m *Model) currentModelID() string {
	if m.chatModel != "" {
		return m.chatModel
	}
	if b := m.bot(); b != nil {
		return b.Model
	}
	return ""
}

// modelPicker builds the list; current gets the check mark.
func (m *Model) modelPicker(title, current string, onPick func(id string) tea.Cmd) *picker {
	p := &picker{title: title, filter: true, hint: "Enter picks · type to filter · Esc cancels"}
	for i, md := range m.models {
		name := md.Name
		if name == "" {
			name = md.ID
		}
		desc := modelDesc(md)
		p.items = append(p.items, pickItem{label: name, desc: desc, value: md.ID, disabled: unavailable(md), mark: md.ID == current})
		if md.ID == current {
			p.sel = i
		}
	}
	p.onPick = func(it pickItem) tea.Cmd { return onPick(it.value) }
	return p
}

// pickChatModel opens the picker for the open chat.
func (m *Model) pickChatModel() tea.Cmd {
	if len(m.models) == 0 {
		return m.setNotify("the server listed no models", 4*time.Second)
	}
	m.openPicker(m.modelPicker("Model of this chat", m.currentModelID(), func(id string) tea.Cmd {
		m.closeOverlay()
		if id == m.currentModelID() {
			return nil
		}
		return m.switchModel(id)
	}))
	return nil
}

// switchModel is what picking a model, or accepting the offer of one
// that sees images, does: the same as typing /model <id>.
func (m *Model) switchModel(id string) tea.Cmd {
	cmd, handled := m.modelCommand(id)
	if !handled {
		return m.sendText("/model " + id) // an empty chat: the server's command
	}
	return cmd
}

// visionModel is the model to offer when the chat's cannot see a
// picture: the first that can, has a key, and is not a simulated one
// (those are slow on purpose; nobody wants one as a fix).
func (m *Model) visionModel() (client.Model, bool) {
	for _, md := range m.models {
		if md.Vision && md.Available && !md.Simulated {
			return md, true
		}
	}
	return client.Model{}, false
}
