package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
)

// The pictures of a chat: SVG blocks in answers, and files a tool made
// (a tool result's details.images). /save and /open take them by
// number, counted from the top; the last one without a number.

// ToolImage is a picture a tool made, a file in the agent's home.
type ToolImage struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// maxToolImages bounds what one tool result may list.
const maxToolImages = 20

// toolImages reads details.images of a tool result (an event's result
// or a history message: both carry "details"). The name is shown, so
// it is made printable; the path only ever goes into a request.
func toolImages(raw json.RawMessage) []ToolImage {
	var r struct {
		Details struct {
			Images []ToolImage `json:"images"`
		} `json:"details"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &r) != nil {
		return nil
	}
	var out []ToolImage
	for _, im := range r.Details.Images {
		if im.Path == "" || len(out) == maxToolImages {
			continue
		}
		im.Name = oneLine(client.Printable(im.Name))
		if im.Name == "" {
			im.Name = client.SafeFileName(im.Path, "picture")
		}
		out = append(out, im)
	}
	return out
}

// picture is one picture of the chat: SVG source, or a file.
type picture struct {
	svg  string
	file ToolImage
}

// chatPictures lists the pictures on screen, in order.
func chatPictures(items []Item) []picture {
	var out []picture
	for _, it := range items {
		switch it.Kind {
		case KindAssistant:
			for _, src := range svgPictures(it.Text) {
				out = append(out, picture{svg: src})
			}
		case KindTool:
			for _, im := range it.Images {
				out = append(out, picture{file: im})
			}
		}
	}
	return out
}

// pickPicture takes the leading number off the arguments and returns
// that picture (the last one without a number), its number, and the
// rest of the arguments.
func (m *Model) pickPicture(arg string) (pic picture, n int, rest string, err error) {
	pics := chatPictures(m.allItems())
	if len(pics) == 0 {
		return pic, 0, "", errors.New("there is no picture in this chat")
	}
	n, rest = len(pics), arg
	word, tail, _ := strings.Cut(arg, " ")
	if num, perr := strconv.Atoi(word); perr == nil {
		n, rest = num, strings.TrimSpace(tail)
	}
	switch {
	case n >= 1 && n <= len(pics):
	case len(pics) == 1:
		return pic, 0, "", errors.New("this chat has one picture, number 1")
	default:
		return pic, 0, "", errors.New("this chat has pictures 1 to " + itoa(len(pics)))
	}
	return pics[n-1], n, rest, nil
}

// load returns the picture's bytes and the file name to give it. A
// file is fetched as a picture: the server serves it that way only
// when its content is one, and the extension follows the type the
// server declared, not the name the bot chose.
func (p picture) load(be Backend, n int) (name string, data []byte, err error) {
	if p.svg != "" {
		return "picture-" + itoa(n) + ".svg", []byte(p.svg), nil
	}
	data, ext, err := be.InlineImage(p.file.Path)
	if err != nil {
		return "", nil, err
	}
	stem := strings.TrimSuffix(client.SafeFileName(p.file.Name, "picture"), filepath.Ext(p.file.Name))
	return client.SafeFileName(stem, "picture") + ext, data, nil
}

// savePicture is /save [n] [path].
func (m *Model) savePicture(arg string) tea.Cmd {
	// "/save file [n] [path]" is a file the bot wrote (filechips.go);
	// so is a bare /save in a chat that has such files and no picture.
	if word, rest, _ := strings.Cut(arg, " "); word == "file" {
		return m.saveChatFile(strings.TrimSpace(rest))
	}
	if len(chatPictures(m.allItems())) == 0 && len(chatFiles(m.allItems(), m.tr.Running)) > 0 {
		return m.saveChatFile(arg)
	}
	pic, n, dest, err := m.pickPicture(arg)
	if err != nil {
		return m.setNotify(capital(err.Error())+".", noticeTime) // a sentence, like the other notices
	}
	if pic.svg == "" {
		if cmd := m.needLevel2(); cmd != nil {
			return cmd
		}
	}
	be := m.be
	dest = m.localDir.destination(dest)
	return m.do("save", func() (func() tea.Cmd, error) {
		name, data, err := pic.load(be, n)
		if err != nil {
			return nil, err
		}
		file, err := saveNew(dest, name, data)
		return func() tea.Cmd { return m.setNotify("Saved "+file, noticeTime) }, err
	})
}

// saveNew writes a download where file downloads go: the directory the
// client runs in, or dest (a file, or a directory to put name into).
// Never over a file that is there.
func saveNew(dest, name string, data []byte) (string, error) {
	file := "./" + name
	if dest != "" {
		file = dest
		if st, err := os.Stat(dest); err == nil && st.IsDir() {
			file = filepath.Join(dest, name)
		}
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		// Said in words, with what to do: "open ./x.md: file exists"
		// did not say that a path after the command gives another name.
		return "", errors.New("not saved, " + file + " is there already: give another name or directory after the command")
	}
	if err != nil {
		return "", errors.New("not saved: " + err.Error())
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return "", errors.New("not saved: " + err.Error())
	}
	return file, nil
}

// The programs /open uses; tests replace them.
var (
	lookPath = exec.LookPath
	// startViewer hands a file to the desktop's viewer and does not wait.
	startViewer = func(file string) error {
		opener := "xdg-open"
		if runtime.GOOS == "darwin" {
			opener = "open"
		}
		cmd := exec.Command(opener, file)
		if err := cmd.Start(); err != nil {
			return errors.New("could not start " + opener + ": " + err.Error())
		}
		go func() { _ = cmd.Wait() }()
		return nil
	}
	// svgToPNG converts with rsvg-convert, which draws and runs nothing:
	// the source goes in on standard input, so it has no directory to
	// load other files from either.
	svgToPNG = func(converter, src, pngFile string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, converter, "--format=png", "--output", pngFile)
		cmd.Stdin = strings.NewReader(src)
		if out, err := cmd.CombinedOutput(); err != nil {
			return errors.New("rsvg-convert: " + first(oneLine(client.Printable(string(out))), err.Error()))
		}
		return nil
	}
)

const textNoConverter = "/open needs rsvg-convert (librsvg) for an SVG; /save writes the file." // short: the status line is one row

// openPicture is /open [n]: show a picture in the desktop's viewer.
// An SVG is never opened as it is: the desktop would give it to a
// browser, where the scripts in it run. It is drawn to a PNG first.
func (m *Model) openPicture(arg string) tea.Cmd {
	pic, n, _, err := m.pickPicture(arg)
	if err != nil {
		return m.setNotify(capital(err.Error())+".", noticeTime)
	}
	converter := ""
	if pic.svg != "" {
		if converter, err = lookPath("rsvg-convert"); err != nil {
			return m.setNotify(textNoConverter, 2*noticeTime)
		}
	} else if cmd := m.needLevel2(); cmd != nil {
		return cmd
	}
	dir, err := m.pictureDir()
	if err != nil {
		return m.setNotify(err.Error(), noticeTime)
	}
	be := m.be
	return m.do("open", func() (func() tea.Cmd, error) {
		file, err := pictureFile(be, pic, n, converter, dir)
		if err == nil {
			err = startViewer(file)
		}
		return func() tea.Cmd { return m.setNotify("Opened picture "+itoa(n), noticeTime/2) }, err
	})
}

// pictureFile writes the picture as a file a viewer can take.
func pictureFile(be Backend, pic picture, n int, converter, dir string) (string, error) {
	if pic.svg != "" {
		file := filepath.Join(dir, "picture-"+itoa(n)+"-"+newClientID()[:8]+".png")
		return file, svgToPNG(converter, pic.svg, file)
	}
	data, ext, err := be.InlineImage(pic.file.Path)
	if err != nil {
		return "", err
	}
	// A fixed name with the extension of the declared type.
	file := filepath.Join(dir, "picture-"+itoa(n)+"-"+newClientID()[:8]+ext)
	return file, os.WriteFile(file, data, 0o600)
}

// pictureDir is this run's directory for the files handed to a
// viewer; shutdown removes it.
func (m *Model) pictureDir() (string, error) {
	if m.tmpDir == "" {
		dir, err := os.MkdirTemp("", "assistants-pictures-*")
		if err != nil {
			return "", err
		}
		m.tmpDir = dir
	}
	return m.tmpDir, nil
}

// needLevel2 returns the notice that the server lacks what was asked
// for, nil when it has it. A server that has not answered /api/info
// (yet) is not refused: its own answer will say.
func (m *Model) needLevel2() tea.Cmd {
	if m.info != nil && !m.info.Supports(2) {
		return m.setNotify(capital(client.ErrTooOld.Error())+".", 2*noticeTime)
	}
	return nil
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// shutdown is everything quitting has to tidy up.
func (m *Model) shutdown() {
	m.saveDraftNow()
	m.stopShell(textShellLeft)
	m.closeConn()
	m.speaker.Stop()
	if m.tmpDir != "" {
		_ = os.RemoveAll(m.tmpDir)
	}
}
