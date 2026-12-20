package tui

import (
	"encoding/json"
	"errors"
	"path"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"git.buetow.org/assistants/internal/client"
)

// The files a bot wrote for the person (a tool result's details.files,
// docs/API.md "Files the bot wrote"): a line under the answer for each,
// /view [n] to read one and /save file [n] to keep one. The report
// of a deep research run arrives this way.

// ToolFile is a file a tool wrote, in the agent's home.
type ToolFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// maxToolFiles bounds what one tool result may list.
const maxToolFiles = 20

// toolFiles reads details.files of a tool result (an event's result or
// a history message). The name is shown, so it is made printable; the
// path only ever goes into a request (and is shown through fileLabel).
func toolFiles(raw json.RawMessage) []ToolFile {
	var r struct {
		Details struct {
			Files []ToolFile `json:"files"`
		} `json:"details"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &r) != nil {
		return nil
	}
	var out []ToolFile
	for _, f := range r.Details.Files {
		if f.Path == "" || len(out) == maxToolFiles {
			continue
		}
		if f.Name = oneLine(client.Printable(f.Name)); f.Name == "" {
			f.Name = client.SafeFileName(f.Path, "file")
		}
		out = append(out, f)
	}
	return out
}

// answerFiles lists the files of the answer that item i belongs to:
// one per distinct path among its tool results (a file written twice
// is one chip), in the order they were first written.
func answerFiles(items []Item, i int) []ToolFile {
	start := i
	for start > 0 && !delivered(items[start-1]) {
		start--
	}
	var out []ToolFile
	seen := map[string]bool{}
	for j := start; j < len(items) && !delivered(items[j]); j++ {
		for _, f := range items[j].Files {
			if items[j].Kind == KindTool && !seen[f.Path] {
				seen[f.Path] = true
				out = append(out, f)
			}
		}
	}
	return out
}

// chatFiles lists every chip on screen, in order: what /view counts.
// A file a later answer wrote again is a chip of that answer too.
func chatFiles(items []Item, running bool) []ToolFile {
	var out []ToolFile
	for i := range items {
		if answerEnd(items, i, running) {
			out = append(out, answerFiles(items, i)...)
		}
	}
	return out
}

// fileLabel is how a file is named on screen: its path inside the
// bot's own directory ("research/2026-12-19-x.md"), as the bot's
// summary names it; the whole path for a file somewhere else.
func fileLabel(f ToolFile, botID string) string {
	label := strings.TrimPrefix(f.Path, "bots/"+botID+"/")
	return first(oneLine(client.Printable(label)), f.Name)
}

// fileChip is the line under an answer for one file it wrote.
func fileChip(f ToolFile, botID string) string {
	return "▤ " + fileLabel(f, botID) + " · /view · /save file"
}

// pickFile takes the leading number off the arguments and returns that
// file (the last one without a number) and the rest of the arguments.
func (m *Model) pickFile(arg string) (f ToolFile, rest string, err error) {
	files := chatFiles(m.allItems(), m.tr.Running)
	if len(files) == 0 {
		return f, "", errors.New("no answer in this chat wrote a file")
	}
	n, rest := len(files), arg
	word, tail, _ := strings.Cut(arg, " ")
	if num, perr := strconv.Atoi(word); perr == nil {
		n, rest = num, strings.TrimSpace(tail)
	}
	switch {
	case n >= 1 && n <= len(files):
		return files[n-1], rest, nil
	case len(files) == 1:
		return f, "", errors.New("this chat has one file, number 1")
	}
	return f, "", errors.New("this chat has files 1 to " + itoa(len(files)))
}

// needLevel3 is needLevel2 for what came with assistants 0.4.1.
func (m *Model) needLevel3() tea.Cmd {
	if m.info != nil && !m.info.Supports(3) {
		return m.setNotify(capital(client.ErrTooOld3.Error())+".", 2*noticeTime)
	}
	return nil
}

// viewCommand is /view [n]: read a file the bot wrote, here.
func (m *Model) viewCommand(arg string) tea.Cmd {
	if cmd := m.needLevel3(); cmd != nil {
		return cmd
	}
	f, _, err := m.pickFile(arg)
	if err != nil {
		return m.setNotify(capital(err.Error())+". (/files browses everything the bots wrote.)", noticeTime)
	}
	return m.fetchFile(f.Path, m.showFile)
}

// showFile shows a file an answer wrote: Markdown (what the bots write
// for a person) rendered here, as the answers are; anything else where
// /files shows a file, in the editor.
func (m *Model) showFile(file string, data []byte) tea.Cmd {
	if isMarkdown(file) {
		m.openViewer(file, data)
		return nil
	}
	return m.viewFile(file, data)
}

// saveChatFile is /save file [n] [path]: download a file the bot wrote
// to where downloads go, never over a file that is there.
func (m *Model) saveChatFile(arg string) tea.Cmd {
	if cmd := m.needLevel3(); cmd != nil {
		return cmd
	}
	f, dest, err := m.pickFile(arg)
	if err != nil {
		return m.setNotify(capital(err.Error())+".", noticeTime)
	}
	be := m.be
	dest = m.localDir.destination(dest)
	return m.do("save", func() (func() tea.Cmd, error) {
		_, data, err := be.Browse(f.Path)
		if err != nil {
			return nil, err
		}
		file, err := saveNew(dest, client.SafeFileName(f.Name, "file"), data)
		return func() tea.Cmd { return m.setNotify("Saved "+file, noticeTime) }, err
	})
}

// ---- the viewer: a file read in the main column ----

// fileViewer is a file shown in place of the chat: Markdown rendered
// as the answers are, anything else as its text. Read-only.
type fileViewer struct {
	path string // in the agent's home
	data []byte
	vp   viewport.Model
	// width is what the text was rendered for; a resize renders again.
	width int
}

// isMarkdown reports a file the viewer renders.
func isMarkdown(file string) bool {
	ext := strings.ToLower(path.Ext(file))
	return ext == ".md" || ext == ".markdown"
}

// openViewer shows a Markdown file in the main column.
func (m *Model) openViewer(file string, data []byte) {
	m.popup = nil
	m.pick, m.ask, m.confirm, m.mode = nil, nil, nil, modeChat
	m.viewer = &fileViewer{path: file, data: data, vp: viewport.New(1, 1)}
	m.layout()
}

// layoutViewer sizes the viewer and renders the file for that width.
// What the bot wrote may hold escape sequences: only printable text
// reaches the renderer.
func (m *Model) layoutViewer() {
	v, width := m.viewer, m.mainWidth()
	v.vp.Width, v.vp.Height = width, max(3, m.height-2)
	if v.width == width {
		return
	}
	v.width = width
	text := client.Printable(string(v.data))
	if isMarkdown(v.path) {
		text = NewRenderer(width-2, m.glamourStyle()).Render(text)
	} else {
		text = ansi.Wrap(text, width-1, "")
	}
	v.vp.SetContent(text)
}

// viewerKey scrolls; s saves the file, e opens it in $EDITOR (the copy
// is thrown away), Esc or q closes.
func (m *Model) viewerKey(msg tea.KeyMsg) tea.Cmd {
	v := m.viewer
	switch msg.String() {
	case "esc", "q", "ctrl+c":
		m.viewer = nil
		m.layout()
		return nil
	case "s", "ctrl+s":
		return m.saveFile(v.path, v.data)
	case "e", "ctrl+e":
		return m.viewFile(v.path, v.data)
	case "up", "k":
		v.vp.ScrollUp(1)
	case "down", "j", "enter":
		v.vp.ScrollDown(1)
	case "pgup", "b":
		v.vp.ScrollUp(max(1, v.vp.Height-1))
	case "pgdown", " ", "f":
		v.vp.ScrollDown(max(1, v.vp.Height-1))
	case "home", "g":
		v.vp.GotoTop()
	case "end", "G":
		v.vp.GotoBottom()
	}
	return nil
}

// viewerView is the main column while a file is shown.
func (m *Model) viewerView() string {
	v, width := m.viewer, m.mainWidth()
	head := m.st.accent.Render(truncate("▤ "+fileLabel(ToolFile{Path: v.path}, m.botID), width))
	pct := itoa(int(v.vp.ScrollPercent()*100)) + "%"
	foot := m.st.dim.Render(truncate("↑/↓ PgUp/PgDn scroll · s saves it here · e opens it in $EDITOR · Esc closes · "+pct, width))
	if m.notify != "" {
		foot = m.st.status.Width(width).Render(truncate(" "+m.notify, width-1)) // "Saved ./x.md" must be seen
	}
	return strings.Join([]string{head, v.vp.View(), foot}, "\n")
}
