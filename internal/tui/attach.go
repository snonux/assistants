package tui

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type attState int

const (
	attUploading attState = iota
	attReady
	attFailed
)

// attachment is a file on its way to the next message. It uploads at
// once, so Enter does not wait for it.
type attachment struct {
	path, name, id, kind string
	state                attState
	err                  string
}

// attach starts the upload of a file.
func (m *Model) attach(path string) tea.Cmd {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return m.setNotify("not a file: "+path, 4*time.Second)
	}
	a := &attachment{path: path, name: filepath.Base(path)}
	m.atts = append(m.atts, a)
	m.layout()
	be := m.be
	return func() tea.Msg {
		up, err := be.UploadFile(path)
		return uploadedMsg{att: a, up: up, err: err}
	}
}

func (m *Model) onUploaded(msg uploadedMsg) {
	if msg.err != nil {
		msg.att.state, msg.att.err = attFailed, msg.err.Error()
	} else {
		msg.att.state, msg.att.id, msg.att.kind = attReady, msg.up.ID, msg.up.Kind
		if msg.up.Name != "" {
			msg.att.name = msg.up.Name
		}
	}
}

// offerKey answers "attach this file?" for a pasted path.
func (m *Model) offerKey(msg tea.KeyMsg) tea.Cmd {
	path := m.offer
	m.mode, m.offer = modeChat, ""
	switch strings.ToLower(msg.String()) {
	case "y", "enter":
		m.layout()
		return m.attach(path)
	case "esc":
	default: // anything else: paste the path as plain text
		m.ta.InsertString(path)
	}
	m.layout()
	return nil
}

// chipsLine shows the pending attachments above the composer.
func (m *Model) chipsLine() string {
	var parts []string
	for _, a := range m.atts {
		mark := "…"
		switch a.state {
		case attReady:
			mark = "✓"
		case attFailed:
			mark = "✗ " + a.err
		}
		parts = append(parts, m.st.chip.Render("["+a.name+" "+mark+"]"))
	}
	return strings.Join(parts, " ")
}

// completePath lists the files that continue a partly typed path.
func completePath(prefix string) []string {
	p := expandHome(prefix)
	dir, base := filepath.Split(p)
	if dir == "" {
		dir = "."
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, base) || (strings.HasPrefix(name, ".") && !strings.HasPrefix(base, ".")) {
			continue
		}
		full := name
		if i := strings.LastIndex(prefix, "/"); i >= 0 {
			full = prefix[:i+1] + name // keep what the user typed (~, ./)
		}
		if e.IsDir() {
			full += "/"
		}
		out = append(out, full)
		if len(out) >= 50 {
			break
		}
	}
	return out
}
