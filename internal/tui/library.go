package tui

import (
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
)

// /skills and /prompts: the Markdown files that teach the bots (skills,
// turned on per bot in /bot) and the slash commands (prompts). The web
// UI's "Skills and prompts" page; `assistants skills|prompts` from a
// shell.

// editThen opens $EDITOR on text and hands what was saved to then. The
// text is taken as it is: these are files, and a trailing newline is
// part of them.
func (m *Model) editThen(text string, then func(text string) tea.Cmd) tea.Cmd {
	file, err := tempFile(text)
	if err != nil {
		return m.setNotify(err.Error(), noticeTime)
	}
	return m.runEditorFor(file, func(data string, err error) tea.Cmd {
		if err != nil {
			return m.setNotify("editor: "+err.Error(), noticeTime)
		}
		return then(data)
	})
}

// runEditorFor suspends the screen, runs the editor on a file and gives
// its content (and then removes it) to then.
func (m *Model) runEditorFor(file string, then func(text string, err error) tea.Cmd) tea.Cmd {
	run := m.execProcess
	if run == nil {
		run = func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd { return tea.ExecProcess(c, done) }
	}
	return run(m.editorCmd(file), func(err error) tea.Msg {
		data, rerr := os.ReadFile(file)
		_ = os.Remove(file)
		if err == nil {
			err = rerr
		}
		return editorDoneMsg{text: string(data), err: err, then: then}
	})
}

// openLibrary lists the skills or the prompts.
func (m *Model) openLibrary(kind string) tea.Cmd {
	return m.do(kind, func() (func() tea.Cmd, error) {
		list, err := m.be.Resources(kind)
		return func() tea.Cmd {
			m.showLibrary(kind, list)
			return nil
		}, err
	})
}

func (m *Model) showLibrary(kind string, list []client.Resource) {
	one := strings.TrimSuffix(kind, "s")
	p := &picker{title: strings.ToUpper(kind[:1]) + kind[1:], filter: true,
		hint:  "Enter edits in $EDITOR · Ctrl-D deletes · saving restarts idle assistants · Esc",
		items: []pickItem{{label: "+ New " + one, value: ""}}}
	for _, r := range list {
		p.items = append(p.items, pickItem{label: r.Name, desc: r.Summary(), value: r.Name})
	}
	content := func(name string) string {
		for _, r := range list {
			if r.Name == name {
				return r.Content
			}
		}
		return ""
	}
	p.onPick = func(it pickItem) tea.Cmd {
		if it.value != "" {
			return m.editResource(kind, it.value, content(it.value))
		}
		m.openAsk("Name (letters, digits, dashes)", "", "", false, func(name string) tea.Cmd {
			if name = strings.ToLower(strings.TrimSpace(name)); !client.ValidTopic(name) {
				return m.setNotify("Use letters, digits and dashes.", noticeTime)
			}
			return m.editResource(kind, name, content(name))
		})
		return nil
	}
	p.onKey = func(key string, it pickItem) (tea.Cmd, bool) {
		if key != "ctrl+d" || it.value == "" {
			return nil, false
		}
		m.openConfirm("Delete "+it.value+"?", "Bots that use it lose it.", func() tea.Cmd {
			return m.do("delete", func() (func() tea.Cmd, error) {
				err := m.be.DeleteResource(kind, it.value)
				return func() tea.Cmd { return m.openLibrary(kind) }, err
			})
		})
		return nil, true
	}
	m.openPicker(p)
}

// editResource edits one file and saves a change.
func (m *Model) editResource(kind, name, old string) tea.Cmd {
	m.closeOverlay()
	return m.editThen(old, func(text string) tea.Cmd {
		if text == old {
			return m.setNotify("no changes", noticeTime/2)
		}
		return m.do("save", func() (func() tea.Cmd, error) {
			err := m.be.PutResource(kind, name, text)
			return func() tea.Cmd { return m.setNotify("Saved "+name+". Idle assistants restart to read it.", noticeTime) }, err
		})
	})
}
