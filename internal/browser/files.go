package browser

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"git.buetow.org/assistants/internal/browser/cdp"
)

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // no randomness: no tokens, no daemon
	}
	return hex.EncodeToString(b)
}

// Download is a file a page made the browser save. It lies in the
// chat's private directory under the name the browser chose (a guid);
// the name the site suggested never touches the file system here.
type Download struct {
	Handle  string `json:"handle"`
	Name    string `json:"name"`               // the suggestion, made safe for a file system
	RawName string `json:"raw_name_untrusted"` // as the site sent it: for display only
	Size    int64  `json:"size"`

	guid, ctxID string
	state       string // inProgress, completed, canceled
	problem     string // why it was stopped, as a sentence
	done        chan struct{}
	seen        bool // reported to the model already
}

// Upload is a file the caller put here for a page's file input.
type Upload struct {
	Handle string `json:"handle"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	path   string
}

// fileStore is a chat's files: what it downloaded, what it may upload.
type fileStore struct {
	dlDir, upDir string
	maxDownloads int
	maxUpload    int64
	uid          uint32

	mu        sync.Mutex
	downloads []*Download
	uploads   []*Upload
}

func newFileStore(dir string, cfg Config) (*fileStore, error) {
	fs := &fileStore{dlDir: filepath.Join(dir, "downloads"), upDir: filepath.Join(dir, "uploads"),
		maxDownloads: cfg.MaxDownloads, maxUpload: cfg.MaxUpload, uid: cfg.uid}
	for _, d := range []string{dir, fs.upDir} {
		if err := browserDir(d, cfg.uid, false); err != nil {
			return nil, err
		}
	}
	if err := browserDir(fs.dlDir, cfg.uid, true); err != nil {
		return nil, err
	}
	return fs, nil
}

// SafeName turns a file name a site suggested into one that is safe to
// hand on: no directories, no control characters, no leading dot, not
// endless. It is still only a suggestion; the server chooses where the
// file goes.
func SafeName(raw string) string {
	s := strings.ReplaceAll(raw, "\\", "/")
	s = s[strings.LastIndex(s, "/")+1:]
	var sb strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			sb.WriteRune(' ')
		case unicode.IsControl(r) || strings.ContainsRune(`<>:"|?*`, r) || !unicode.IsPrint(r):
		default:
			sb.WriteRune(r)
		}
	}
	s = strings.Trim(strings.Join(strings.Fields(sb.String()), " "), ". ")
	if r := []rune(s); len(r) > 120 {
		ext := filepath.Ext(s)
		if len([]rune(ext)) > 12 {
			ext = ""
		}
		s = strings.TrimRight(string(r[:120-len([]rune(ext))]), ". ") + ext
	}
	if s == "" {
		return "download"
	}
	return s
}

// take returns the downloads not yet reported, waiting for those still
// running until the deadline.
func (fs *fileStore) take(deadline time.Time) []*Download {
	fs.mu.Lock()
	var out []*Download
	for _, d := range fs.downloads {
		if !d.seen {
			d.seen = true
			out = append(out, d)
		}
	}
	fs.mu.Unlock()
	for _, d := range out {
		select {
		case <-d.done:
		case <-time.After(time.Until(deadline)):
			d.fail("it did not finish in time")
		}
	}
	return out
}

func (d *Download) fail(why string) {
	if d.problem == "" {
		d.problem = why
	}
}

func (fs *fileStore) download(handle string) *Download {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	for _, d := range fs.downloads {
		if d.Handle == handle && d.state == "completed" && d.problem == "" {
			return d
		}
	}
	return nil
}

// upload finds a stored upload by its handle or, forgiving, by its name.
func (fs *fileStore) upload(key string) *Upload {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	for _, u := range fs.uploads {
		if u.Handle == key || strings.EqualFold(u.Name, strings.TrimSpace(key)) {
			return u
		}
	}
	return nil
}

func (fs *fileStore) uploadNames() string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	var n []string
	for _, u := range fs.uploads {
		n = append(n, u.Name)
	}
	return strings.Join(n, ", ")
}

// ErrTooLarge is returned for an upload over the cap.
var ErrTooLarge = errors.New("the file is too large")

// store writes an upload into its own directory under its safe name:
// the page sees that name.
func (fs *fileStore) store(name string, r io.Reader) (*Upload, error) {
	u := &Upload{Handle: "u-" + randomHex(8), Name: SafeName(name)}
	dir := filepath.Join(fs.upDir, u.Handle)
	if err := browserDir(dir, fs.uid, false); err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	u.path = filepath.Join(dir, u.Name)
	f, err := os.OpenFile(u.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(f, io.LimitReader(r, fs.maxUpload+1))
	if err == nil && n > fs.maxUpload {
		err = ErrTooLarge
	}
	if err == nil && fs.uid != 0 {
		err = f.Chown(-1, int(fs.uid))
		if err == nil {
			err = f.Chmod(0o640)
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	keep = true
	u.Size = n
	fs.mu.Lock()
	fs.uploads = append(fs.uploads, u)
	fs.mu.Unlock()
	return u, nil
}

// Chromium owns the download directory. Open only regular files in
// that directory, without following a link or waiting on a pipe.
func (fs *fileStore) openDownload(guid string) (*os.File, error) {
	if !filepath.IsLocal(guid) || filepath.Base(guid) != guid {
		return nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(fs.dlDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(guid, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, os.ErrNotExist
	}
	return f, nil
}

// chatOfFrame finds whose page a frame belongs to. Locked by the caller.
func (m *Manager) chatOfFrameLocked(frame string) *chat {
	for _, c := range m.chats {
		if c.tab != nil && c.tab.ownsFrame(frame) {
			return c
		}
	}
	if len(m.chats) == 1 { // a frame not seen yet, but only one candidate
		for _, c := range m.chats {
			return c
		}
	}
	return nil
}

// onDownload follows a download from its start to its end and applies
// the caps: files per context, bytes per file.
func (m *Manager) onDownload(ev cdp.Event) {
	var d struct {
		FrameID           string  `json:"frameId"`
		GUID              string  `json:"guid"`
		URL               string  `json:"url"`
		SuggestedFilename string  `json:"suggestedFilename"`
		State             string  `json:"state"`
		TotalBytes        float64 `json:"totalBytes"`
		ReceivedBytes     float64 `json:"receivedBytes"`
	}
	json.Unmarshal(ev.Params, &d)
	m.mu.Lock()
	dl, p := m.dls[d.GUID], m.proc
	if dl == nil && ev.Method == "Browser.downloadWillBegin" {
		if c := m.chatOfFrameLocked(d.FrameID); c != nil && c.files != nil {
			dl = &Download{Handle: "d-" + randomHex(8), Name: SafeName(d.SuggestedFilename), RawName: d.SuggestedFilename,
				guid: d.GUID, ctxID: c.ctxID, state: "inProgress", done: make(chan struct{})}
			m.dls[d.GUID] = dl
			m.mu.Unlock()
			m.beginDownload(p, c.files, dl)
			return
		}
	}
	m.mu.Unlock()
	if dl == nil || ev.Method != "Browser.downloadProgress" {
		return
	}
	m.progress(p, dl, int64(max(d.ReceivedBytes, d.TotalBytes)), d.State)
}

func (m *Manager) beginDownload(p *proc, fs *fileStore, dl *Download) {
	fs.mu.Lock()
	fs.downloads = append(fs.downloads, dl)
	over := len(fs.downloads) > fs.maxDownloads
	fs.mu.Unlock()
	if over {
		dl.fail(fmt.Sprintf("this chat has reached its limit of %d downloaded files", fs.maxDownloads))
		m.cancelDownload(p, dl)
	}
}

func (m *Manager) cancelDownload(p *proc, dl *Download) {
	if p != nil {
		go p.conn.Call("", "Browser.cancelDownload", cdp.M{"guid": dl.guid, "browserContextId": dl.ctxID}, nil)
	}
}

func (m *Manager) progress(p *proc, dl *Download, size int64, state string) {
	if dl.state != "inProgress" {
		return
	}
	dl.Size = size
	if size > m.cfg.MaxDownload && dl.problem == "" {
		dl.fail(fmt.Sprintf("it is larger than %d MB", m.cfg.MaxDownload>>20))
		m.cancelDownload(p, dl)
	}
	if state == "completed" || state == "canceled" {
		dl.state = state
		if state == "canceled" {
			dl.fail("the download was interrupted")
		}
		m.mu.Lock()
		delete(m.dls, dl.guid)
		m.mu.Unlock()
		close(dl.done)
	}
}

// Download opens a finished download of a chat for reading.
func (m *Manager) Download(chatID, handle string) (*Download, *os.File, error) {
	m.mu.Lock()
	c := m.chats[chatID]
	var fs *fileStore
	if c != nil {
		fs = c.files
		c.last = time.Now()
	}
	m.mu.Unlock()
	if fs == nil {
		return nil, nil, os.ErrNotExist
	}
	d := fs.download(handle)
	if d == nil {
		return nil, nil, os.ErrNotExist
	}
	f, err := fs.openDownload(d.guid)
	if err != nil {
		return nil, nil, err
	}
	return d, f, nil
}

// Upload stores a file for a chat's file inputs. The chat's context is
// started if need be: a file may arrive before the first page.
func (m *Manager) Upload(chatID, name string, r io.Reader) (*Upload, error) {
	c, _, err := m.enter(chatID, true)
	if err != nil {
		return nil, err
	}
	defer m.leave(c)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := m.ensureStarted(c); err != nil {
		return nil, err
	}
	fs := c.files
	fs.mu.Lock()
	n := len(fs.uploads)
	fs.mu.Unlock()
	if n >= m.cfg.MaxDownloads {
		return nil, fmt.Errorf("this chat has reached its limit of %d uploaded files", m.cfg.MaxDownloads)
	}
	return fs.store(name, r)
}
