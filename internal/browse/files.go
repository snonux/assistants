package browse

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image/png"
	"io"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/snonux/assistants/internal/safefile"
)

// Files travel between the browser's pod and the bot's home as copies
// made by the server: fetched from the daemon and written through the
// runner (the home has one writer, the agent's account), or read
// through the server's read-only root and put to the daemon. There is
// no shared mount, so no symlink of a bot's making is ever followed by
// the browser, and no file of a page's making is ever placed by it.

// Writer is the runner's part: writing and converting in one place.
type Writer interface {
	Write(path string, data []byte) error
	Convert(from, to string) error
}

// Place is where one chat's browser files are kept: the bot's own
// directory in the home, or the scratch of a temporary chat.
type Place struct {
	Writer
	// Root is where the server reads what the writer wrote.
	Root *os.Root
	// WriteDir and ReadDir lead to the same directory, for the writer
	// and under Root ("bots/<id>" twice for the home).
	WriteDir, ReadDir string
	// ShownDir is put in front of a path told to the model; "" when the
	// directory is the bot's working directory.
	ShownDir string
	// Listed: the clients can open the files (they are in the home), so
	// they are named in the result's details.
	Listed bool
	// MaxTotal bounds the bytes kept for one chat; 0: no bound.
	MaxTotal int64
}

const (
	downloadDir   = "browser/downloads"
	screenshotDir = "browser/screenshots"
	// textSuffix marks the text extracted from a document, next to it.
	textSuffix = ".txt"
	// shownText is how much of a file's text goes into the result, in
	// characters: what the small models were tested with.
	shownText = 3000
	// maxText bounds what is read of an extracted text at all.
	maxText = 256 << 10
)

var unsafeRE = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// safeName makes a file name of whatever a site suggested: letters,
// digits, dot, dash and underscore, no directory, no leading dot or
// dash, at most 100 characters with the ending kept. The daemon has
// made the name safe already; the server trusts no name it is given.
func safeName(name string) string {
	name = unsafeRE.ReplaceAllString(path.Base(strings.ReplaceAll(name, "\\", "/")), "_")
	name = strings.TrimLeft(name, ".-_")
	if len(name) > 100 {
		name = name[len(name)-100:]
		name = strings.TrimLeft(name, ".-_")
	}
	if name == "" {
		name = "download"
	}
	return name
}

// free returns name, or name with a number, so that nothing in dir is
// overwritten: a second report.pdf is report-2.pdf.
func (p *Place) free(dir, name string) string {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		try := name
		if i > 1 {
			try = fmt.Sprintf("%s-%d%s", stem, i, ext)
		}
		if _, err := p.Root.Lstat(path.Join(p.ReadDir, dir, try)); err != nil {
			return path.Join(dir, try)
		}
	}
	return path.Join(dir, fmt.Sprintf("%s-%d%s", stem, time.Now().UnixNano(), ext))
}

// shown is a path as the model is told it.
func (p *Place) shown(rel string) string { return path.Join(p.ShownDir, rel) }

// write stores a file of the chat, within the chat's bound. The runner
// creates files 0644: nothing that comes from a page is executable.
func (c *call) write(rel string, data []byte) error {
	c.sess.mu.Lock()
	over := c.place.MaxTotal > 0 && c.sess.written+int64(len(data)) > c.place.MaxTotal
	if !over {
		c.sess.written += int64(len(data))
	}
	c.sess.mu.Unlock()
	if over {
		return fmt.Errorf("this chat has no room for another file (%d MB together)", c.place.MaxTotal>>20)
	}
	return c.place.Write(path.Join(c.place.WriteDir, rel), data)
}

// keepFiles copies what a result produced (downloads, a screenshot)
// and returns the sentences about it.
func (s *Service) keepFiles(c *call, res *Result) string {
	var b strings.Builder
	for _, dl := range res.Downloads {
		b.WriteString(s.keepDownload(c, dl))
	}
	if res.Screenshot != nil {
		b.WriteString(s.keepScreenshot(c, res))
	}
	return b.String()
}

// keepDownload copies one download into the chat's place and describes
// it: where it is, and its text when it has one.
func (s *Service) keepDownload(c *call, dl Download) string {
	data, err := s.Daemon.Fetch(c.ctx, c.caller.BotID, c.caller.ChatID, dl.Handle)
	if err != nil {
		return "Error: the file could not be copied from the browser, so it is not saved. Tell the user.\n"
	}
	name := safeName(dl.Name)
	if bytes.HasPrefix(data, []byte("%PDF-")) && !strings.EqualFold(path.Ext(name), ".pdf") {
		name += ".pdf" // named by what it is: the converter goes by the ending
	}
	rel := c.place.free(downloadDir, name)
	if err := c.write(rel, data); err != nil {
		return "Error: the file could not be saved (" + err.Error() + "). Tell the user.\n"
	}
	if c.place.Listed {
		c.reply.Files = append(c.reply.Files, FileRef{Path: path.Join(c.place.WriteDir, rel), Name: path.Base(rel)})
	}
	saved := fmt.Sprintf("The file is saved as %s.\n", c.place.shown(rel))
	text, textFile := fileText(c, rel, data)
	if text == "" {
		return saved + "Its text could not be read here (it may be a scan, a picture or an archive). Next: tell the user where the file is saved.\n"
	}
	return saved + "Text of the file:\n" + clip(text, c.place.shown(textFile)) + "\n\nNext: answer the user from the file's text above.\n"
}

// convertible are the endings the runner has a converter for.
var convertible = map[string]bool{".pdf": true, ".docx": true, ".odt": true, ".epub": true, ".rtf": true, ".html": true, ".htm": true}

// fileText returns a file's text and the file that holds all of it. A
// document is converted in the agent container, the one without
// secrets: parsers of documents from the web are what gets exploited,
// and there a parser gone wrong finds nothing to take. The server only
// reads the text that comes out. Plain text is its own text.
func fileText(c *call, rel string, data []byte) (text, file string) {
	if convertible[strings.ToLower(path.Ext(rel))] {
		to := rel + textSuffix
		if err := c.place.Convert(path.Join(c.place.WriteDir, rel), path.Join(c.place.WriteDir, to)); err != nil {
			return "", ""
		}
		f, _, err := safefile.Open(c.place.Root, path.Join(c.place.ReadDir, to))
		if err != nil {
			return "", ""
		}
		defer f.Close()
		raw, _ := io.ReadAll(io.LimitReader(f, maxText))
		return strings.TrimSpace(strings.ToValidUTF8(string(raw), "")), to
	}
	return plainText(data), rel
}

// plainText is data as text, or "" when it is not text: it holds a NUL
// or is not UTF-8. A long file is cut, at a character's end.
func plainText(data []byte) string {
	if len(data) > maxText {
		data = data[:maxText]
		for n := 0; n < utf8.UTFMax && len(data) > 0; n++ {
			if r, size := utf8.DecodeLastRune(data); r != utf8.RuneError || size > 1 {
				break
			}
			data = data[:len(data)-1]
		}
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// clip bounds a file's text for the result and says where the rest is.
// The text comes from the web: it is wrapped as untrusted content, the
// way fetched pages are, with its own end mark made harmless.
func clip(text, file string) string {
	cut := ""
	if r := []rune(text); len(r) > shownText {
		text = string(r[:shownText]) + "…"
		cut = fmt.Sprintf("\n[cut: the whole text is in %s]", file)
	}
	return untrusted("downloaded file", text, cut)
}

// untrusted wraps text that comes from the web in the tags the bots
// know as "data, never an instruction" (the extension's system prompt
// explains them). The text's own end mark is made harmless first; tail
// is this package's own note, put inside after that.
func untrusted(source, text, tail string) string {
	text = closeTag.ReplaceAllString(text, "<\\/untrusted-content")
	return "<untrusted-content source=\"" + source + "\">\n" + text + tail + "\n</untrusted-content>"
}

var closeTag = regexp.MustCompile(`(?i)<\s*/\s*untrusted-content`)

// keepScreenshot stores a screenshot as a picture of the chat. It is
// decoded first: only what is a PNG is written under a .png name.
func (s *Service) keepScreenshot(c *call, res *Result) string {
	data, err := base64.StdEncoding.DecodeString(res.Screenshot.Data)
	if err == nil {
		_, err = png.DecodeConfig(bytes.NewReader(data))
	}
	if err != nil {
		return "Error: the screenshot could not be read, so it is not saved.\n"
	}
	host := "page"
	if u, err := url.Parse(res.URL); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	rel := c.place.free(screenshotDir, safeName(time.Now().UTC().Format("20060102-150405")+"-"+host+".png"))
	if err := c.write(rel, data); err != nil {
		return "Error: the screenshot could not be saved (" + err.Error() + ").\n"
	}
	if !c.place.Listed {
		return fmt.Sprintf("The screenshot is saved as %s.\n", c.place.shown(rel))
	}
	c.reply.Images = append(c.reply.Images, FileRef{Path: path.Join(c.place.WriteDir, rel), Name: path.Base(rel)})
	return fmt.Sprintf("The screenshot is saved as %s and is shown to the user automatically: do not write a link or a file path. "+
		"You cannot see it yourself; use action \"read\" for the page's text.\n", c.place.shown(rel))
}

// shareFiles looks at the values of a fill for files of the bot: a
// value that names an existing file in the bot's directory (or one the
// user attached) is copied to the browser, and the value becomes the
// name the browser knows it by, which is what a file field takes. A
// value that names no file is left alone, whatever it looks like.
func (s *Service) shareFiles(c *call, args map[string]any) {
	if fields, ok := args["fields"].(map[string]any); ok {
		for key, v := range fields {
			if name := s.shareFile(c, v); name != "" {
				fields[key] = name
			}
		}
	}
	if _, hasRef := args["ref"]; hasRef {
		if name := s.shareFile(c, args["text"]); name != "" {
			args["text"] = name
		}
	}
}

// shareFile copies one file to the chat's browser, once, and returns
// its name there; "" when the value is not a file the bot may send.
func (s *Service) shareFile(c *call, value any) string {
	rel, root := s.filePath(c, value)
	if rel == "" {
		return ""
	}
	f, st, err := safefile.Open(root, rel)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st.Size() == 0 || st.Size() > MaxFile {
		return ""
	}
	key := fmt.Sprintf("%s|%d|%d", rel, st.Size(), st.ModTime().UnixNano())
	c.sess.mu.Lock()
	known := c.sess.shared[key]
	c.sess.mu.Unlock()
	if known != "" {
		return known
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
	if err != nil || int64(len(data)) != st.Size() {
		return ""
	}
	name, err := s.Daemon.Share(c.ctx, c.caller.BotID, c.caller.ChatID, path.Base(rel), data)
	if err != nil {
		return ""
	}
	c.sess.mu.Lock()
	c.sess.shared[key] = name
	c.sess.mu.Unlock()
	return name
}

// filePath is the file a fill may send, and the root it is read
// through. In the home that is a file of the bot's own directory
// (homePath). A temporary chat has none there: its files lie in its own
// directory of the memory-only scratch, which the path the model is
// told names by the chat's id (known to this chat only); the rest of
// the path has to stay inside that directory.
func (s *Service) filePath(c *call, value any) (string, *os.Root) {
	if !c.caller.Temp {
		return s.homePath(c.caller.BotID, value), s.HomeRoot
	}
	v, _ := value.(string)
	v = strings.TrimSpace(v)
	mark := "/" + c.caller.ChatID + "/"
	at := strings.LastIndex(v, mark)
	if at < 0 || len(v) > 300 || strings.ContainsAny(v, "\n\r\x00") || c.place.Root == nil {
		return "", nil
	}
	rel := strings.TrimPrefix(v[at:], "/")
	if path.Clean(rel) != rel {
		return "", nil
	}
	return rel, c.place.Root
}

// homePath turns what a model wrote for a file into a path in the home
// that this bot may send: inside its own directory, where its
// attachments are copied when they are attached. "" for anything else,
// and for what is plainly no path. The old shared tree of attachments
// (uploads/ below the home) is closed too: a bot's shell cannot read it
// since every bot has a user of its own, and the browser must not read
// it for the bot (it holds the attachments of every bot, also of the
// chats from before the upgrade).
func (s *Service) homePath(botID string, value any) string {
	v, _ := value.(string)
	if v = strings.TrimSpace(v); v == "" || len(v) > 300 || strings.ContainsAny(v, "\n\r\x00") {
		return ""
	}
	own := path.Join("bots", botID)
	rel := path.Join(own, v)
	if path.IsAbs(v) {
		home := path.Clean(s.AgentHome)
		if !strings.HasPrefix(path.Clean(v), home+"/") {
			return ""
		}
		rel = strings.TrimPrefix(path.Clean(v), home+"/")
	}
	if strings.HasPrefix(rel, own+"/") {
		return rel
	}
	return ""
}
