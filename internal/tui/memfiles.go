package tui

import (
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
)

// /mem: the bot's memory files, as the web UI's memory page: the index
// with its size against the 16 KB the bot sees, the topic files with a
// warning on those the index does not name, edit in $EDITOR, new and
// delete with the index kept in step. (/memory is the bot's own
// command: it asks the bot what it remembers.)

// openMemory lists the files, or with a name ("family", "MEMORY.md",
// "memory/family.md") opens that file in the editor at once: that is
// how a "Remembered → file" line of the transcript is followed.
func (m *Model) openMemory(open string) tea.Cmd {
	bot := m.botID
	return m.do("memory", func() (func() tea.Cmd, error) {
		files, err := m.be.Memory(bot)
		return func() tea.Cmd {
			m.memFiles = files
			if open == "" {
				m.showMemory()
				return nil
			}
			name := memoryFileName(open)
			for _, f := range files {
				if f.Name == name {
					return m.editMemoryFile(f)
				}
			}
			return m.setNotify(m.botName()+" has no memory file "+name, noticeTime)
		}, err
	})
}

// memoryFileName turns what was typed or shown into a file's name.
func memoryFileName(arg string) string {
	arg = strings.TrimSpace(arg)
	if arg == client.MemoryIndex {
		return arg
	}
	arg = strings.TrimPrefix(arg, "memory/")
	if !strings.HasSuffix(arg, ".md") {
		arg += ".md"
	}
	return "memory/" + arg
}

func (m *Model) showMemory() {
	warn := client.MemoryWarnings(m.memFiles, m.botName())
	index := client.MemoryFile{Name: client.MemoryIndex}
	for _, f := range m.memFiles {
		if f.Name == client.MemoryIndex {
			index = f
		}
	}
	p := &picker{title: "What " + m.botName() + " remembers · " + warn[0], hint: "Enter edits in $EDITOR · n new topic file · d deletes · Esc",
		items: []pickItem{{label: "The index", desc: orDefault(TitleFrom(index.Content, 60), "Empty so far."), value: client.MemoryIndex}}}
	for _, f := range m.memFiles {
		if f.Name == client.MemoryIndex {
			continue
		}
		short := strings.TrimPrefix(f.Name, "memory/")
		desc := TitleFrom(f.Content, 60)
		if !client.Listed(index.Content, short) {
			desc = "Not in the index: " + m.botName() + " will not find this file. Add a line for it to the index."
		}
		p.items = append(p.items, pickItem{label: short, desc: desc, value: f.Name})
	}
	p.onPick = func(it pickItem) tea.Cmd {
		for _, f := range m.memFiles {
			if f.Name == it.value {
				return m.editMemoryFile(f)
			}
		}
		return m.editMemoryFile(index) // an index that does not exist yet
	}
	p.onKey = func(key string, it pickItem) (tea.Cmd, bool) {
		switch {
		case key == "n":
			return m.newMemoryTopic(), true
		case key == "d" && it.value != client.MemoryIndex:
			return m.deleteMemoryFile(it.value), true
		}
		return nil, false
	}
	m.openPicker(p)
}

// editMemoryFile edits one file. The bot writes these files too, so
// the save names the version that was loaded; when the file has
// changed since, nothing is written and the user's text is kept in a
// file instead of being lost or overwriting the bot's.
func (m *Model) editMemoryFile(f client.MemoryFile) tea.Cmd {
	m.closeOverlay()
	bot := m.botID
	version := orDefault(f.Version, client.NewMemoryFile)
	return m.editThen(f.Content, func(text string) tea.Cmd {
		if text == f.Content {
			return m.setNotify("no changes", noticeTime/2)
		}
		return func() tea.Msg {
			_, err := m.be.PutMemoryIf(bot, f.Name, text, version)
			if client.IsConflict(err) {
				return actionMsg{then: func() tea.Cmd { return m.keepConflict(f.Name, text) }}
			}
			return actionMsg{what: "save", err: err, then: func() tea.Cmd { return m.setNotify("Saved "+f.Name, noticeTime) }}
		}
	})
}

// keepConflict saves the text that could not be written and says where.
func (m *Model) keepConflict(name, text string) tea.Cmd {
	where := "it could not be kept either"
	if f, err := os.CreateTemp("", "assistants-memory-conflict-*.md"); err == nil {
		_, _ = f.WriteString(text)
		f.Close()
		where = "your text is in " + f.Name()
	}
	m.tr.Notice("memory-conflict", name+" changed while you were editing (the bot, or another window, wrote to it). Nothing was saved; "+where+". Open it again with /mem and bring over what you want to keep.")
	m.refreshView(true)
	return nil
}

// newMemoryTopic asks for a name and the index line, then creates the
// file and adds the line to the index as it is on the server now.
func (m *Model) newMemoryTopic() tea.Cmd {
	bot := m.botID
	m.openAsk("File name (letters, digits, dashes), for example: family", "", "", false, func(name string) tea.Cmd {
		name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".md")
		if !client.ValidTopic(name) {
			return m.setNotify("Use letters, digits and dashes.", noticeTime)
		}
		m.openAsk("One line for the index: what is in this file?", "", "", false, func(about string) tea.Cmd {
			return m.do("new topic", func() (func() tea.Cmd, error) {
				_, err := m.be.PutMemoryIf(bot, "memory/"+name+".md", "# "+name+"\n\n", client.NewMemoryFile)
				if client.IsConflict(err) {
					return func() tea.Cmd { return m.setNotify("There is a file "+name+".md already.", noticeTime) }, nil
				}
				if err == nil {
					line := client.IndexLine(name, strings.TrimSpace(about))
					err = m.be.UpdateIndex(bot, func(index string) string { return client.WithIndexLine(index, line) })
				}
				return func() tea.Cmd { return m.openMemory("") }, err
			})
		})
		return nil
	})
	return nil
}

// deleteMemoryFile deletes a topic file (the server deletes a file
// that is written empty) and its line in the index.
func (m *Model) deleteMemoryFile(name string) tea.Cmd {
	bot, short := m.botID, strings.TrimPrefix(name, "memory/")
	m.openConfirm("Delete "+short+"?", m.botName()+" forgets what is in it.", func() tea.Cmd {
		return m.do("delete", func() (func() tea.Cmd, error) {
			if _, err := m.be.PutMemoryIf(bot, name, "", ""); err != nil {
				return nil, err
			}
			err := m.be.UpdateIndex(bot, func(index string) string { return client.WithoutIndexLine(index, short) })
			if err != nil {
				return func() tea.Cmd {
					return m.setNotify("The file is deleted, but its line is still in the index: "+errText(err), 2*noticeTime)
				}, nil
			}
			return func() tea.Cmd { return m.openMemory("") }, nil
		})
	})
	return nil
}
