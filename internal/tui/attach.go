package tui

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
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
	// noText: a document the server found no text in (usually a scan),
	// so the bot will get nothing out of it.
	noText bool
	// branch is the chat the file stays with (branch.go); "" for one the
	// user attached, which travels on to the next chat.
	branch string
	// scope is the temporary chat the file was uploaded for ("": an
	// ordinary upload). It goes with a message of that chat only.
	scope string
}

// imageExts are the files taken for pictures before the server has
// said what they are, for the warning about a model that cannot see.
var imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true}

func (a *attachment) isImage() bool {
	return a.kind == "image" || (a.kind == "" && imageExts[strings.ToLower(filepath.Ext(a.name))])
}

// attach starts the upload of a file.
func (m *Model) attach(path string) tea.Cmd {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return m.setNotify("not a file: "+path, 4*time.Second)
	}
	if m.tempOver() {
		return m.tempRefused()
	}
	a := &attachment{path: path, name: filepath.Base(path), scope: m.tempScope()}
	m.atts = append(m.atts, a)
	m.layout()
	if st.Size() > client.MaxUpload {
		// Said at once: the server would refuse it after the whole
		// file has travelled.
		a.state, a.err = attFailed, "Larger than 25 MB"
		return nil
	}
	be, scope := m.be, a.scope
	return func() tea.Msg {
		up, err := be.UploadFileFor(scope, path) // a temporary chat's file is kept with it
		return uploadedMsg{att: a, up: up, err: err}
	}
}

func (m *Model) onUploaded(msg uploadedMsg) tea.Cmd {
	if msg.err != nil {
		msg.att.state, msg.att.err = attFailed, client.Printable(errText(msg.err))
		if client.IsNotFound(msg.err) && msg.att.scope != "" && msg.att.scope == m.tempScope() {
			return m.tempEnded(errText(msg.err)) // ?chat= is strict: the chat is gone
		}
		return nil
	}
	msg.att.state, msg.att.id, msg.att.kind = attReady, msg.up.ID, msg.up.Kind
	msg.att.noText = msg.up.NoText()
	if msg.up.Name != "" {
		msg.att.name = client.Printable(msg.up.Name)
	}
	return m.offerVision(msg.att)
}

// blindTo reports that the chat's model is known not to take images
// while a picture waits in the tray. The server would tell the bot it
// cannot see it; better to know before sending.
func (m *Model) blindTo() (client.Model, bool) {
	md, ok := m.modelByID(m.currentModelID())
	if !ok || md.Vision {
		return md, false
	}
	for _, a := range m.atts {
		if a.state != attFailed && a.isImage() {
			return md, true
		}
	}
	return md, false
}

// offerVision asks, once a picture is uploaded for a model that cannot
// see, whether to switch to one that can. The warning itself stays in
// the tray either way.
func (m *Model) offerVision(a *attachment) tea.Cmd {
	md, blind := m.blindTo()
	other, ok := m.visionModel()
	if !blind || !ok || !a.isImage() || m.mode != modeChat {
		return nil
	}
	m.openConfirm(m.nameOf(md.ID)+" cannot see images. Use "+m.nameOf(other.ID)+"?", "", func() tea.Cmd { return m.switchModel(other.ID) })
	return nil
}

// offerKey answers "attach this file?" for a pasted path.
func (m *Model) offerKey(msg tea.KeyMsg) tea.Cmd {
	path := m.offer
	m.mode, m.offer = modeChat, ""
	switch strings.ToLower(msg.String()) {
	case "y", "enter":
		// A terminal can deliver "/attach " and the path separately.
		// Leaving that prefix would consume the next prompt as a path.
		if strings.TrimSpace(m.ta.Value()) == "/attach" {
			m.setComposer("")
			m.updatePopup()
		}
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
			if a.noText {
				mark += " (no text found)"
			}
		case attFailed:
			mark = "✗ " + a.err
		}
		parts = append(parts, m.st.chip.Render("["+a.name+" "+mark+"]"))
	}
	if md, blind := m.blindTo(); blind {
		warn := m.nameOf(md.ID) + " cannot see images."
		if _, ok := m.visionModel(); ok {
			warn += " Alt-M picks another model."
		}
		parts = append(parts, m.st.errText.Render(warn))
	}
	return truncate(strings.Join(parts, " "), m.mainWidth())
}

// completePath lists the files that continue a partly typed path.
func completePath(prefix, root string, dirsOnly bool) []string {
	dir, base := filepath.Split(prefix)
	dir = relativeTo(root, dir)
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
		if dirsOnly && !e.IsDir() {
			continue
		}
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
