package tui

import (
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/snonux/assistants/internal/client"
)

// /files: everything the bots have written (memory, notes, research),
// read-only, as the web UI's file page. Enter opens a directory or
// shows a file in $EDITOR (a temporary copy: changes are not sent
// back); Ctrl-S downloads it into the directory the client runs in.
// (/view, for the files an answer wrote, renders Markdown here and
// has the editor one key away: filechips.go.)

// openFiles lists a directory of the agent's home; "" is the open
// bot's own directory.
func (m *Model) openFiles(dir string) tea.Cmd {
	if dir == "" && m.botID != "" {
		dir = "bots/" + m.botID
	}
	dir = strings.Trim(dir, "/") // "/" is the top of the home
	return m.do("files", func() (func() tea.Cmd, error) {
		listing, data, err := m.be.Browse(dir)
		return func() tea.Cmd {
			if listing == nil {
				return m.viewFile(dir, data) // /files <a file>
			}
			m.showFiles(dir, listing)
			return nil
		}, err
	})
}

func (m *Model) showFiles(dir string, listing *client.Dir) {
	entries := listing.Entries
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return entries[i].Name < entries[j].Name
	})
	p := &picker{title: "Files: /" + dir, filter: true, hint: "Enter opens · Ctrl-S saves the file here · read-only · Esc"}
	if dir != "" {
		p.items = append(p.items, pickItem{label: "..", value: ".."})
	}
	for _, e := range entries {
		it := pickItem{label: e.Name, value: e.Name, desc: strconv.FormatInt((e.Size+1023)/1024, 10) + " KB"}
		if e.Dir {
			it.label, it.desc, it.value = e.Name+"/", "", e.Name+"/"
		}
		p.items = append(p.items, it)
	}
	if len(entries) == 0 {
		p.hint = "Nothing here yet. · Esc"
	}
	p.onPick = func(it pickItem) tea.Cmd {
		switch {
		case it.value == "..":
			return m.openFiles(parentDir(dir))
		case strings.HasSuffix(it.value, "/"):
			return m.openFiles(path.Join(dir, it.value))
		}
		return m.fetchFile(path.Join(dir, it.value), m.viewFile)
	}
	p.onKey = func(key string, it pickItem) (tea.Cmd, bool) {
		if key != "ctrl+s" || it.value == ".." || strings.HasSuffix(it.value, "/") {
			return nil, false
		}
		return m.fetchFile(path.Join(dir, it.value), m.saveFile), true
	}
	m.openPicker(p)
}

// parentDir is the directory above; the bot's own directory (what
// /files starts with) is not left towards the other bots by "..":
// from "bots/<id>" it goes to the top, where they are all listed.
func parentDir(dir string) string {
	if up := path.Dir(dir); up != "." {
		return up
	}
	return "/"
}

func (m *Model) fetchFile(file string, then func(file string, data []byte) tea.Cmd) tea.Cmd {
	return m.do("files", func() (func() tea.Cmd, error) {
		_, data, err := m.be.Browse(file)
		return func() tea.Cmd { return then(file, data) }, err
	})
}

// viewFile shows a file in the editor. What the bot wrote may hold
// escape sequences; an editor shows them as text, where printing the
// file would let them drive the terminal. The copy is thrown away:
// changes are not sent back.
func (m *Model) viewFile(file string, data []byte) tea.Cmd {
	f, err := os.CreateTemp("", "assistants-*-"+path.Base(file))
	if err != nil {
		return m.setNotify(err.Error(), noticeTime)
	}
	_, _ = f.Write(data)
	f.Close()
	return m.runEditorFor(f.Name(), func(string, error) tea.Cmd { return nil })
}

// saveFile writes a download into the current directory, never over a
// file that is there.
func (m *Model) saveFile(file string, data []byte) tea.Cmd {
	name := path.Base(file)
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return m.setNotify("not saved: "+err.Error(), noticeTime)
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return m.setNotify("not saved: "+err.Error(), noticeTime)
	}
	return m.setNotify("Saved ./"+name, noticeTime)
}
