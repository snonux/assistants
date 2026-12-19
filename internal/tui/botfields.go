package tui

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
)

// botField is Enter on a row of the bot form: each field has its own
// way of being changed.
func (m *Model) botField(b client.BotSummary, field string) tea.Cmd {
	save := func(fields map[string]any) tea.Cmd { return m.patchBot(b.ID, field, fields, nil) }
	switch field {
	case "name":
		m.openAsk("Name", "", b.Name, false, func(name string) tea.Cmd {
			if name = strings.TrimSpace(name); name == "" {
				return m.setNotify("The bot needs a name.", noticeTime)
			}
			return save(map[string]any{"name": name})
		})
	case "persona":
		return m.editThen(b.Persona, func(text string) tea.Cmd {
			if text == b.Persona {
				m.openBotForm(b.ID, 1)
				return nil
			}
			return save(map[string]any{"persona": text})
		})
	case "model":
		m.openPicker(m.modelPicker("Model of "+b.Name, b.Model, func(id string) tea.Cmd { return save(map[string]any{"model": id}) }))
	case "thinking":
		m.openPicker(choicePicker("Thinking: more gives better answers to hard questions and longer waits", b.Thinking, thinkingChoices(),
			func(level string) tea.Cmd { return save(map[string]any{"thinking": level}) }))
	case "web":
		return save(map[string]any{"web": !b.Web})
	case "images":
		return save(map[string]any{"images": !b.Images})
	case "avatar":
		return m.avatarPrompt(b.ID)
	case "skills":
		return m.botSkills(b.ID, 0)
	case "tools":
		m.openPicker(choicePicker("Tools", client.PresetOf(b.DisabledTools), presetChoices(), func(id string) tea.Cmd {
			p, _ := client.Preset(id)
			return save(map[string]any{"disabled_tools": p.Disabled})
		}))
	case "accent":
		m.openPicker(choicePicker("Accent", b.Accent, accentChoices(), func(c string) tea.Cmd { return save(map[string]any{"accent": c}) }))
	case "duplicate":
		m.closeOverlay()
		return m.botCommand("duplicate")
	case "delete":
		return m.confirmDeleteBot(b)
	}
	return nil
}

// choicePicker is a short list of fixed values; current gets the mark.
func choicePicker(title, current string, items []pickItem, onPick func(value string) tea.Cmd) *picker {
	p := &picker{title: title, items: items, hint: "Enter picks · Esc cancels"}
	for i := range p.items {
		if p.items[i].value == current {
			p.items[i].mark, p.sel = true, i
		}
	}
	p.onPick = func(it pickItem) tea.Cmd { return onPick(it.value) }
	return p
}

func thinkingChoices() []pickItem {
	var out []pickItem
	for _, level := range client.ThinkingLevels {
		out = append(out, pickItem{label: thinkingLabel(level), value: level})
	}
	return out
}

func presetChoices() []pickItem {
	var out []pickItem
	for _, p := range client.ToolPresets {
		out = append(out, pickItem{label: p.Label, desc: p.Help, value: p.ID})
	}
	return out
}

func accentChoices() []pickItem {
	var out []pickItem
	for _, c := range client.Accents {
		out = append(out, pickItem{label: accentStyle(c).Render("■■■■ " + c), value: c})
	}
	return out
}

// botSkills lists the skills with a mark on those the bot has; Enter
// switches one and saves, and the list stays open for the next.
func (m *Model) botSkills(id string, sel int) tea.Cmd {
	return m.do("skills", func() (func() tea.Cmd, error) {
		list, err := m.be.Resources("skills")
		return func() tea.Cmd {
			m.showBotSkills(id, list, sel)
			return nil
		}, err
	})
}

func (m *Model) showBotSkills(id string, list []client.Resource, sel int) {
	var on []string
	for _, b := range m.bots {
		if b.ID == id {
			on = b.Skills
		}
	}
	p := &picker{title: "Skills", sel: sel, hint: "Enter turns a skill on or off · Esc back to the bot"}
	for _, r := range list {
		p.items = append(p.items, pickItem{label: r.Name, desc: r.Summary(), value: r.Name, mark: slices.Contains(on, r.Name)})
	}
	p.onPick = func(it pickItem) tea.Cmd {
		next := slices.DeleteFunc(slices.Clone(on), func(s string) bool { return s == it.value })
		if !it.mark {
			next = append(next, it.value)
		}
		if next == nil {
			next = []string{} // the server must get [] to clear the field
		}
		row := m.pick.sel
		return m.patchBot(id, "skills", map[string]any{"skills": next}, func() { m.showBotSkills(id, list, row) })
	}
	p.onEsc = func() tea.Cmd {
		m.openBotForm(id, slices.Index(formRows, "skills"))
		return nil
	}
	m.openPicker(p)
}
