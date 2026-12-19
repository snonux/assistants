// Package uploads takes the files a user attaches to a message.
//
// A file is stored in the agent's home (through the runner, which owns
// the home) so the bot can open it with its tools. Images also go to
// the model inline. Documents (PDF, docx, ...) are converted to text in
// the agent container, the one without secrets, because document
// parsers are a classic way in.
package uploads

import (
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/snonux/assistants/internal/safefile"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/pirpc"
	"github.com/snonux/assistants/internal/sessions"
)

// MaxBytes caps one upload.
const MaxBytes = 25 << 20

// textSuffix marks the converted text next to a document.
const textSuffix = ".extracted.txt"

// Home is the runner's part: writing and converting inside the home.
type Home interface {
	Write(path string, data []byte) error
	Convert(from, to string) error
}

// Upload describes a stored file.
type Upload struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"` // image, text, document, file
	Mime string `json:"mime"`
	Size int64  `json:"size"`
	// Extracted is set for a document: whether its text could be read.
	// false usually means a scan without a text layer.
	Extracted *bool `json:"extracted,omitempty"`
}

// Store saves and resolves uploads.
type Store struct {
	root      *os.Root // the home, read-only here
	home      Home
	agentHome string // the home's path as the bot sees it
	// prefix is where the files are below root when root is not what
	// home writes into: the scratch volume, whose writer works inside
	// one chat's directory (see Scratch). Empty for the home.
	prefix string
}

// MaxInline bounds the images of one message. They travel inline, as
// base64, through pi, the model proxy (which takes 48 MB a request) and
// back as events; more than this and the message could not be delivered
// anyway, after costing the server several times its size in memory.
const MaxInline = 30 << 20

// ErrTooLarge says the images of one message are over MaxInline.
var ErrTooLarge = errors.New("these pictures are too large for one message (30 MB together): send fewer at a time")

// NewStore reads through root and writes through home. agentHome is
// where the agent container mounts the home.
func NewStore(root *os.Root, home Home, agentHome string) *Store {
	return &Store{root: root, home: home, agentHome: agentHome}
}

var (
	idRE     = regexp.MustCompile(`^[0-9a-f-]{36}$`)
	unsafeRE = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// safeName keeps a file name's letters and extension and nothing that
// means something to a shell or a path.
func safeName(name string) string {
	name = unsafeRE.ReplaceAllString(path.Base(strings.ReplaceAll(name, "\\", "/")), "_")
	name = strings.TrimLeft(name, ".-_")
	// Two patterns belong to this package's own helper files (find
	// tells them from the upload by name): an upload must not look
	// like one, or it could never be opened again.
	name = strings.ReplaceAll(name, ".tmp-", "_tmp-")
	for strings.HasSuffix(name, textSuffix) {
		name = strings.TrimSuffix(name, textSuffix) + "_extracted.txt"
	}
	if len(name) > 100 {
		name = name[len(name)-100:]
	}
	if name == "" {
		name = "file"
	}
	return name
}

var documentExts = map[string]bool{".pdf": true, ".docx": true, ".odt": true, ".epub": true, ".rtf": true, ".html": true, ".htm": true}

var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// classify decides by content first: the name is the uploader's claim.
func classify(name string, data []byte) (kind, mime string) {
	mime = http.DetectContentType(data)
	switch {
	case imageTypes[mime]:
		return "image", mime
	case documentExts[strings.ToLower(path.Ext(name))]:
		return "document", mime
	case utf8.Valid(data):
		return "text", "text/plain; charset=utf-8"
	}
	return "file", mime
}

// Save stores one upload and converts it if it is a document.
func (s *Store) Save(name string, data []byte) (*Upload, error) {
	if len(data) == 0 {
		return nil, errors.New("the file is empty")
	}
	if len(data) > MaxBytes {
		return nil, fmt.Errorf("the file is larger than %d MB", MaxBytes>>20)
	}
	up := &Upload{ID: bots.NewID(), Name: safeName(name), Size: int64(len(data))}
	up.Kind, up.Mime = classify(up.Name, data)
	file := path.Join("uploads", up.ID, up.Name)
	if err := s.home.Write(file, data); err != nil {
		return nil, err
	}
	if up.Kind == "document" {
		// A failed conversion is not a failed upload: the bot still has
		// the file and tools of its own to try.
		ok := s.home.Convert(file, file+textSuffix) == nil
		if ok {
			st, err := s.root.Stat(path.Join(s.prefix, file+textSuffix))
			ok = err == nil && st.Size() > 0
		}
		up.Extracted = &ok
	}
	return up, nil
}

// find returns an upload's file name (not the converted text).
func (s *Store) find(id string) (string, bool, error) {
	if !idRE.MatchString(id) {
		return "", false, fmt.Errorf("bad attachment id %q", id)
	}
	entries, err := fs.ReadDir(s.root.FS(), path.Join(s.prefix, "uploads", id))
	if err != nil {
		return "", false, fmt.Errorf("attachment %s not found", id)
	}
	name, hasText := "", false
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), textSuffix) {
			hasText = true
		} else if !strings.Contains(e.Name(), ".tmp-") {
			name = e.Name()
		}
	}
	if name == "" {
		return "", false, fmt.Errorf("attachment %s not found", id)
	}
	return name, hasText, nil
}

// Open returns an upload for download: its name, type and content.
func (s *Store) Open(id string) (*Upload, []byte, error) {
	name, _, err := s.find(id)
	if err != nil {
		return nil, nil, fs.ErrNotExist
	}
	data, err := s.read(path.Join("uploads", id, name))
	if err != nil {
		return nil, nil, err
	}
	up := &Upload{ID: id, Name: name, Size: int64(len(data))}
	up.Kind, up.Mime = classify(name, data)
	return up, data, nil
}

// AttachFor is Attach for a chat of one bot. Every bot runs as a Linux
// user of its own and cannot read the uploads as they were sent (they
// are the runner's, and stay as they were sent whatever a bot does).
// So what is attached to a bot's chat is first copied into that bot's
// directory, to bots/<bot>/uploads/<id>/, written by the runner as the
// bot; the note in the prompt names the copy. Attaching the same file
// to another bot's chat gives that bot a copy of its own.
func (s *Store) AttachFor(botID string) func(text string, ids []string, vision bool) (string, []pirpc.Image, error) {
	return func(text string, ids []string, vision bool) (string, []pirpc.Image, error) {
		own := path.Join("bots", botID)
		for _, id := range ids {
			if err := s.give(own, id); err != nil {
				return "", nil, err
			}
		}
		return s.attach(path.Join(s.agentHome, own), text, ids, vision)
	}
}

// give copies an upload, and the text extracted from it, into the
// directory own. A copy that is there is not made again.
func (s *Store) give(own, id string) error {
	name, hasText, err := s.find(id)
	if err != nil {
		return err
	}
	names := []string{name}
	if hasText {
		names = append(names, name+textSuffix)
	}
	for _, n := range names {
		rel := path.Join("uploads", id, n)
		data, err := s.read(rel)
		if err != nil {
			return err
		}
		if st, err := s.root.Stat(path.Join(own, rel)); err == nil && st.Size() == int64(len(data)) {
			continue
		}
		if err := s.home.Write(path.Join(own, rel), data); err != nil {
			return err
		}
	}
	return nil
}

// Attach turns attachment ids into the prompt pi gets: the user's text
// with a note that names each file, plus the images inline. A model
// without vision gets no image and is told so: it would otherwise
// describe a picture it never saw. The note's format is parsed again by
// sessions.Lean, which gives it to the clients as data.
func (s *Store) Attach(text string, ids []string, vision bool) (string, []pirpc.Image, error) {
	return s.attach(s.agentHome, text, ids, vision)
}

// attach is Attach with the directory the bot finds the files in: the
// one that holds "uploads".
func (s *Store) attach(dir, text string, ids []string, vision bool) (string, []pirpc.Image, error) {
	var notes []string
	var images []pirpc.Image
	inline := 0
	for _, id := range ids {
		name, hasText, err := s.find(id)
		if err != nil {
			return "", nil, err
		}
		rel := path.Join("uploads", id, name)
		full := path.Join(dir, rel)
		data, err := s.read(rel)
		if err != nil {
			return "", nil, err
		}
		kind, mime := classify(name, data)
		switch {
		case kind == "image" && !vision:
			notes = append(notes, fmt.Sprintf("- %s (image; your current model cannot see images: say so, do not guess what it shows)", full))
		case kind == "image":
			if inline += len(data); inline > MaxInline {
				return "", nil, ErrTooLarge
			}
			images = append(images, pirpc.Image{Type: "image", Data: base64.StdEncoding.EncodeToString(data), MimeType: mime})
			notes = append(notes, fmt.Sprintf("- %s (image, shown to you with this message)", full))
		case hasText:
			notes = append(notes, fmt.Sprintf("- %s (its text is in %s)", full, full+textSuffix))
		default:
			notes = append(notes, "- "+full)
		}
	}
	if len(notes) > 0 {
		text = strings.TrimSpace(text + "\n\n" + sessions.NoteStart + strings.Join(notes, "\n") + "]")
	}
	return text, images, nil
}

func (s *Store) read(rel string) ([]byte, error) {
	f, _, err := safefile.Open(s.root, path.Join(s.prefix, rel))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, MaxBytes+1))
}
