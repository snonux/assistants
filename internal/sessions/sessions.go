// Package sessions reads pi's session files (JSONL, one tree of entries
// per file) without a running pi. Chat lists, history, search and
// cross-bot reads all come from here, so a chat costs a pi process only
// while somebody is talking in it.
//
// The files belong to the agent, which is treated as hostile: they are
// opened through an os.Root, so a symlink planted in a bot's directory
// cannot lead the server to a file outside the agent's home.
package sessions

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"git.buetow.org/assistants/internal/safefile"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// idRE matches bot and chat ids (uuids). Ids become path elements, so
// nothing else is accepted.
var idRE = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)

// ValidID reports whether s can be a bot or chat id.
func ValidID(s string) bool { return idRE.MatchString(s) }

// ErrNotFound is returned for a chat that has no session file.
var ErrNotFound = errors.New("sessions: chat not found")

// Info describes one chat.
type Info struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	Modified time.Time `json:"modified"`
	Preview  string    `json:"preview"` // start of the first user message
	// The end of the conversation, for a list that shows where it stands.
	LastPreview string `json:"last_preview"`
	LastRole    string `json:"last_role"`          // user or assistant
	Messages    int    `json:"messages"`           // user and assistant messages on the active branch
	Model       string `json:"model"`              // "provider/id" selected last
	Thinking    string `json:"thinking,omitempty"` // thinking level selected last, "" before any
	// LastAnswer is when the newest assistant message was written; nil
	// before the first. It is what a read mark is compared with.
	LastAnswer *time.Time `json:"last_answer,omitempty"`
	// Unread is not in the file: the API sets it from its read marks
	// (LastAnswer later than what was marked read). It lives here so
	// that every answer that carries a chat's info has the same shape.
	Unread bool `json:"unread"`
	// ForkedFrom is the chat this one was branched from, from the
	// header pi's fork writes. That chat may be gone.
	ForkedFrom string `json:"forked_from,omitempty"`
	// Own and OwnAt are where a branch goes its own way: the start of
	// the first message the user wrote in this chat itself, and which of
	// the user's messages that is, from 1. A chat that is no branch goes
	// its own way with its first message; 0: nothing was written yet.
	// For the tree of branches (api/tree.go), not for the lists.
	Own   string `json:"-"`
	OwnAt int    `json:"-"`
	// ScheduledBy is the id of the schedule whose run made this chat.
	// Like Unread it is not in the file: the API sets it.
	ScheduledBy string `json:"scheduled_by,omitempty"`
	// ScheduledTitle is that schedule's title when the run started. It
	// is kept with the chat's mark, so it outlives the schedule.
	ScheduledTitle string `json:"scheduled_title,omitempty"`
	// Temporary marks a chat that is not kept (see chats.Manager), and
	// Expires is when it ends unless something is said in it before.
	// Neither is in the file: the API sets them.
	Temporary bool       `json:"temporary,omitempty"`
	Expires   *time.Time `json:"expires,omitempty"`
	File      string     `json:"-"` // base name of the session file
}

// Entry is one entry of the active branch as the clients get it.
type Entry struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"` // message, compaction, custom_message
	Timestamp string          `json:"timestamp"`
	Message   json.RawMessage `json:"message,omitempty"`
	Summary   string          `json:"summary,omitempty"` // compaction
	// ClientID is the sender's own id of a user message, as on its
	// events. It is not in the file: the API sets it where it knows it.
	ClientID string `json:"client_id,omitempty"`
}

// Session is a chat with its history.
type Session struct {
	Info
	Entries []Entry `json:"entries"`
}

// Store reads the sessions below one home directory.
type Store struct {
	root *os.Root
	// scratch: the root is the scratch of the temporary chats, where
	// every chat has a directory of its own (see NewScratchStore).
	scratch bool
	mu      sync.Mutex
	cache   map[string]cached // by file path
}

type cached struct {
	size int64
	mod  time.Time
	info Info
}

// NewStore reads sessions under root, the agent's home.
func NewStore(root *os.Root) *Store {
	return &Store{root: root, cache: map[string]cached{}}
}

// NewScratchStore reads the session files of temporary chats under
// root, the scratch volume, where the runner keeps one directory per
// chat: <chat id>/session/. Such a store finds a chat by its id and
// lists nothing: a temporary chat is known to the server only while the
// chats manager holds it, never by looking at what is on the volume.
// It also keeps no cache, so nothing of a chat stays in this process
// after its file is gone.
func NewScratchStore(root *os.Root) *Store {
	return &Store{root: root, scratch: true, cache: map[string]cached{}}
}

// Dir is a bot's session directory, relative to the home.
func Dir(botID string) string { return path.Join("bots", botID, "sessions") }

// dirOf is the directory that holds a chat's session file.
func (s *Store) dirOf(botID, chatID string) string {
	if s.scratch {
		return path.Join(chatID, "session")
	}
	return Dir(botID)
}

// List returns a bot's chats, newest first.
func (s *Store) List(botID string) ([]Info, error) {
	if !ValidID(botID) {
		return nil, ErrNotFound
	}
	if s.scratch {
		return []Info{}, nil // never listed: see NewScratchStore
	}
	dir := Dir(botID)
	entries, err := fs.ReadDir(s.root.FS(), dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []Info{}, nil
	}
	if err != nil {
		return nil, err
	}
	infos := []Info{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := s.info(path.Join(dir, e.Name()))
		if err != nil {
			continue // a half-written or foreign file is not a chat
		}
		infos = append(infos, info)
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Modified.After(infos[j].Modified) })
	return infos, nil
}

// info parses a file once per change: listing a bot's chats must not
// re-read every pasted photo on each request.
func (s *Store) info(file string) (Info, error) {
	st, err := s.root.Stat(file)
	if err != nil {
		return Info{}, err
	}
	s.mu.Lock()
	c, ok := s.cache[file]
	s.mu.Unlock()
	if ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		return c.info, nil
	}
	sess, err := s.parse(file)
	if err != nil {
		return Info{}, err
	}
	s.mu.Lock()
	s.cache[file] = cached{size: st.Size(), mod: st.ModTime(), info: sess.Info}
	s.mu.Unlock()
	return sess.Info, nil
}

// Find returns the session file of a chat, relative to the home. Only a
// directory that was read and does not hold the chat is ErrNotFound. A
// home that cannot be read (a network volume that is just coming back
// after a restart) is that error: clients let go of a chat they are told
// does not exist, and its history would be gone from their screens.
func (s *Store) Find(botID, chatID string) (string, error) {
	if !ValidID(botID) || !ValidID(chatID) {
		return "", ErrNotFound
	}
	dir := s.dirOf(botID, chatID)
	entries, err := fs.ReadDir(s.root.FS(), dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	// pi names files <timestamp>_<session id>.jsonl.
	suffix := "_" + chatID + ".jsonl"
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), suffix) {
			return path.Join(dir, e.Name()), nil
		}
	}
	return "", ErrNotFound
}

// Read returns a chat with the entries of its active branch.
func (s *Store) Read(botID, chatID string) (*Session, error) {
	file, err := s.Find(botID, chatID)
	if err != nil {
		return nil, err
	}
	return s.parse(file)
}

// raw is one line of a session file.
type raw struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	ParentID  *string         `json:"parentId"`
	Timestamp string          `json:"timestamp"`
	Message   json.RawMessage `json:"message"`
	Name      string          `json:"name"`
	Provider  string          `json:"provider"`
	ModelID   string          `json:"modelId"`
	Thinking  string          `json:"thinkingLevel"`
	Summary   string          `json:"summary"`
	Content   json.RawMessage `json:"content"`
	Display   *bool           `json:"display"`
	// ParentSession is in the header of a forked session: the path of
	// the file it was branched from, as the agent container saw it.
	ParentSession string `json:"parentSession"`
}

func (s *Store) parse(file string) (*Session, error) {
	f, st, err := safefile.Open(s.root, file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st.Size() > MaxFile {
		return nil, fmt.Errorf("sessions: %s: larger than %d MB", file, MaxFile>>20)
	}
	entries, header, err := readEntries(f)
	if err != nil {
		return nil, err
	}
	if header.Type != "session" || header.ID == "" {
		return nil, fmt.Errorf("sessions: %s: no session header", file)
	}
	created, _ := time.Parse(time.RFC3339Nano, header.Timestamp)
	sess := &Session{Info: Info{ID: header.ID, Created: created, Modified: st.ModTime(), File: path.Base(file),
		ForkedFrom: parentID(header.ParentSession)}}
	// Replica imports change filesystem mtimes. Order by the recorded
	// activity, including edits and tool results, on both hosts.
	if !created.IsZero() {
		sess.Modified = created
	}
	for _, e := range entries {
		if at, err := time.Parse(time.RFC3339Nano, e.Timestamp); err == nil && at.After(sess.Modified) {
			sess.Modified = at
		}
	}
	asked := 0
	for _, e := range activeBranch(entries) {
		sess.add(e)
		if e.Type == "message" && Role(e.Message) == "user" {
			asked++
			sess.own(e, asked)
		}
	}
	return sess, nil
}

// own notes the user's nth message if it is the first written in this
// chat itself. pi copies a branch's history with the times it had, and
// the header has the time of the fork: what is not older is the
// branch's own. No look into the origin is needed, which may be gone.
func (s *Session) own(e raw, n int) {
	if s.OwnAt > 0 {
		return
	}
	if at, err := time.Parse(time.RFC3339Nano, e.Timestamp); s.ForkedFrom != "" && err == nil && at.Before(s.Created) {
		return
	}
	s.Own, s.OwnAt = clip(plain(Text(Lean(e.Message))), 120), n
}

// parentID takes the chat id out of a header's parentSession, a path
// that ends in <timestamp>_<id>.jsonl. The agent container wrote it, so
// only something that is plainly an id is passed on.
func parentID(parentSession string) string {
	base := strings.TrimSuffix(path.Base(parentSession), ".jsonl")
	at := strings.LastIndex(base, "_")
	if at < 0 || !ValidID(base[at+1:]) {
		return ""
	}
	return base[at+1:]
}

// MaxFile and maxLine bound what the server reads of a session file.
// The agent container writes these files: without bounds a sparse file
// of a few GB, or one endless line, would be read into memory by the
// next listing. A real chat stays far below both (a line is one message
// with its photos, at most what the model proxy lets through).
const (
	MaxFile = 512 << 20
	maxLine = 64 << 20
)

// readEntries reads every line. Lines are long (images), so there is no
// Scanner here. A line over maxLine and a broken last line, from a pi
// killed while writing, are skipped. Image data is dropped as each line
// is read (Lean), so the memory this needs follows the text of a chat,
// not its photos.
func readEntries(r io.Reader) ([]raw, raw, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	var header raw
	var entries []raw
	for first := true; ; first = false {
		line, err := readLine(br)
		if len(line) > 1 {
			var e raw
			if json.Unmarshal(line, &e) == nil {
				e.Message = Lean(e.Message)
				if first {
					header = e
				} else {
					entries = append(entries, e)
				}
			}
		}
		if err == io.EOF {
			return entries, header, nil
		}
		if err != nil {
			return nil, header, err
		}
	}
}

// readLine returns the next line, or nil for one longer than maxLine,
// which is read to its end and dropped without being kept in memory.
func readLine(br *bufio.Reader) ([]byte, error) {
	var line []byte
	tooLong := false
	for {
		part, err := br.ReadSlice('\n')
		if !tooLong {
			line = append(line, part...)
			if len(line) > maxLine {
				line, tooLong = nil, true
			}
		}
		if err != bufio.ErrBufferFull {
			return line, err
		}
	}
}

// activeBranch walks from the leaf to the root. The leaf is the entry
// appended last: this program never navigates the tree, so the newest
// entry is where the conversation stands. Entries of abandoned branches
// drop out.
func activeBranch(entries []raw) []raw {
	if len(entries) == 0 {
		return nil
	}
	byID := make(map[string]int, len(entries))
	for i, e := range entries {
		byID[e.ID] = i
	}
	var branch []raw
	seen := map[string]bool{}
	for i := len(entries) - 1; i >= 0; {
		e := entries[i]
		if seen[e.ID] {
			break // a cycle in a damaged file
		}
		seen[e.ID] = true
		branch = append(branch, e)
		if e.ParentID == nil {
			break
		}
		next, ok := byID[*e.ParentID]
		if !ok {
			break
		}
		i = next
	}
	for l, r := 0, len(branch)-1; l < r; l, r = l+1, r-1 {
		branch[l], branch[r] = branch[r], branch[l]
	}
	return branch
}

// add folds one entry of the active branch into the session. The whole
// branch is kept, also what a compaction summarised: the model forgets
// it, the reader of the history should not.
func (s *Session) add(e raw) {
	switch e.Type {
	case "session_info":
		s.Name = e.Name
	case "model_change":
		s.Model = e.Provider + "/" + e.ModelID
	case "thinking_level_change":
		s.Thinking = e.Thinking
	case "compaction":
		s.Entries = append(s.Entries, Entry{ID: e.ID, Type: e.Type, Timestamp: e.Timestamp, Summary: e.Summary})
	case "custom_message":
		if e.Display != nil && !*e.Display {
			return
		}
		msg, _ := json.Marshal(map[string]any{"role": "custom", "content": e.Content})
		s.Entries = append(s.Entries, Entry{ID: e.ID, Type: e.Type, Timestamp: e.Timestamp, Message: msg})
	case "message":
		s.addMessage(e)
	}
}

func (s *Session) addMessage(e raw) {
	role := Role(e.Message)
	if role == "system" {
		return // the prompt and tool list: large, and not conversation
	}
	if role == "user" || role == "assistant" {
		s.Messages++
	}
	// Lean: no inline image data, and the attachment note as data. The
	// history a client loads must not weigh megabytes per photo.
	msg := Lean(e.Message)
	if role == "user" || role == "assistant" {
		if text := clip(plain(Text(msg)), 120); text != "" {
			s.LastPreview, s.LastRole = text, role
			if role == "user" && s.Preview == "" {
				s.Preview = text
			}
		}
	}
	if role == "assistant" {
		if when, err := time.Parse(time.RFC3339Nano, e.Timestamp); err == nil {
			s.LastAnswer = &when
		}
		// The figures the file allows: tokens, pi's duration and the
		// context size. The time to first token was only ever known to
		// whoever watched the answer arrive.
		msg = WithStats(msg, MessageStats(msg, Timing{}))
	}
	s.Entries = append(s.Entries, Entry{ID: e.ID, Type: e.Type, Timestamp: e.Timestamp, Message: msg})
}

// Role returns a message's role.
func Role(msg json.RawMessage) string {
	var m struct {
		Role string `json:"role"`
	}
	_ = json.Unmarshal(msg, &m)
	return m.Role
}

// Stamp is the time pi gave a message, in milliseconds; 0 without one.
// It is the same in the event and in the session file, which makes it the
// one thing by which a message can be found in both.
func Stamp(msg json.RawMessage) int64 {
	var m struct {
		Timestamp json.RawMessage `json:"timestamp"`
	}
	_ = json.Unmarshal(msg, &m)
	at, _ := strconv.ParseInt(string(m.Timestamp), 10, 64)
	return at
}

// Text returns the plain text of a message: a string content, or the
// text blocks of a content array. Images, thinking and tool calls are
// left out.
func Text(msg json.RawMessage) string {
	var m struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(msg, &m) != nil {
		return ""
	}
	var str string
	if json.Unmarshal(m.Content, &str) == nil {
		return str
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(m.Content, &blocks)
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// markup matches the Markdown marks that only add noise to a one-line
// preview: heading and quote marks at a line's start, emphasis, code
// ticks.
var markup = regexp.MustCompile("(?m)^\\s{0,3}(#{1,6}|>)\\s+|\\*\\*|__|`+")

// plain strips those marks; a preview is read in a list, not rendered.
func plain(s string) string { return markup.ReplaceAllString(s, "") }

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// Hit is one search result.
type Hit struct {
	ChatID   string `json:"chat_id"`
	ChatName string `json:"chat_name"`
	EntryID  string `json:"entry_id"` // the message, so a client can scroll to it
	Role     string `json:"role"`
	When     string `json:"when"`
	Snippet  string `json:"snippet"`
}

// Search finds query, case-insensitively, in the user and assistant
// text of a bot's chats, newest chats first.
func (s *Store) Search(botID, query string, limit int) ([]Hit, error) {
	infos, err := s.List(botID)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(query))
	hits := []Hit{}
	if needle == "" {
		return hits, nil
	}
	for _, info := range infos {
		sess, err := s.parse(path.Join(Dir(botID), info.File))
		if err != nil {
			continue
		}
		for _, e := range sess.Entries {
			if hit, ok := match(sess, e, needle); ok {
				hits = append(hits, hit)
				if len(hits) >= limit {
					return hits, nil
				}
			}
		}
	}
	return hits, nil
}

func match(sess *Session, e Entry, needle string) (Hit, bool) {
	role := Role(e.Message)
	if e.Type != "message" || (role != "user" && role != "assistant") {
		return Hit{}, false
	}
	text := Text(e.Message)
	lower := strings.ToLower(text)
	at := strings.Index(lower, needle)
	if at < 0 {
		return Hit{}, false
	}
	// Lowering can change a letter's length in bytes, so the offset is
	// carried over by counting runes, which lowering keeps.
	at = byteOffset(text, utf8.RuneCountInString(lower[:at]))
	// A window around the match, cut on rune boundaries.
	start, end := max(0, at-80), min(len(text), at+len(needle)+160)
	for start > 0 && !isRuneStart(text[start]) {
		start--
	}
	for end < len(text) && !isRuneStart(text[end]) {
		end++
	}
	return Hit{ChatID: sess.ID, ChatName: sess.Name, EntryID: e.ID, Role: role, When: e.Timestamp, Snippet: strings.TrimSpace(text[start:end])}, true
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// byteOffset is where the rune with index n starts in s.
func byteOffset(s string, n int) int {
	for i := range s {
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}
