package api

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"git.buetow.org/assistants/internal/sessions"
)

// readMarks says up to when each chat was read. There is one person, so
// one mark per chat, kept on the server: a chat read on the phone is
// read in the browser too.
//
// A chat is unread when its newest answer is later than its mark. The
// server does not guess who is looking: a client that shows the newest
// answer says so (POST …/read).
type readMarks struct {
	// Baseline is when this file was first written. Everything answered
	// before it counts as read: without it, every chat that existed
	// before this feature would light up at once.
	Baseline time.Time            `json:"baseline"`
	Chats    map[string]time.Time `json:"chats"` // by chat id
	// Origins says for each branch which chat it was made from. The
	// branch's file says it too, but not one made at a chat's first
	// message (nothing was copied, so pi starts an ordinary file), and
	// not once the branch is deleted, when branches of its own still
	// lead through it. So it stays when a chat goes to the trash.
	Origins map[string]string `json:"origins,omitempty"`
}

// readState is the marks in memory, with the lock that also serialises
// the writes of their file.
type readState struct {
	once  sync.Once
	mu    sync.Mutex
	marks readMarks
}

// readFile is next to the proxy's usage count: state of the server, on
// the config volume, which the bots can read and cannot write.
func (s *Server) readFile() string { return filepath.Join(s.Config, "state", "read.json") }

// LoadReadMarks reads the marks, or starts them with a baseline of now.
// The server calls it at start, so that the baseline is the moment this
// version first ran and not the moment somebody first asked.
func (s *Server) LoadReadMarks() {
	s.read.once.Do(func() {
		s.read.mu.Lock()
		defer s.read.mu.Unlock()
		data, err := os.ReadFile(s.readFile())
		if err == nil && json.Unmarshal(data, &s.read.marks) == nil && !s.read.marks.Baseline.IsZero() {
			if s.read.marks.Chats == nil {
				s.read.marks.Chats = map[string]time.Time{}
			}
			return
		}
		// Missing, or broken: start over. All that is lost is which
		// chats were unread.
		s.read.marks = readMarks{Baseline: time.Now().UTC(), Chats: map[string]time.Time{}}
		s.saveReadLocked()
	})
}

// saveReadLocked writes the file, whole, through a rename. A failure is
// logged and not answered: the mark holds in memory, and a mark lost at
// a restart shows a chat as unread once more, nothing worse.
func (s *Server) saveReadLocked() {
	data, _ := json.Marshal(s.read.marks)
	if err := os.MkdirAll(filepath.Dir(s.readFile()), 0o755); err != nil {
		log.Printf("api: saving read marks: %v", err)
		return
	}
	tmp := s.readFile() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		log.Printf("api: saving read marks: %v", err)
		return
	}
	if err := os.Rename(tmp, s.readFile()); err != nil {
		log.Printf("api: saving read marks: %v", err)
	}
}

// marked returns a chat's info with what is not in its file: Unread,
// from the marks, the schedule that made it with its title of then, if
// one did, and the origin of a branch whose file does not name it.
func (s *Server) marked(info sessions.Info) sessions.Info {
	if c := s.Chats.TemporaryByID(info.ID); c != nil {
		// Never unread, never a schedule's: it has no read mark, because
		// a mark is a line in a file that is kept.
		expires := c.Expires()
		info.Temporary, info.Expires, info.Unread = true, &expires, false
		return info
	}
	if info.ForkedFrom == "" {
		info.ForkedFrom = s.origin(info.ID)
	}
	if s.Schedules != nil {
		info.ScheduledBy, info.ScheduledTitle = s.Schedules.Scheduled(info.ID)
	}
	s.LoadReadMarks()
	s.read.mu.Lock()
	defer s.read.mu.Unlock()
	info.Unread = s.unreadLocked(info)
	return info
}

func (s *Server) unreadLocked(info sessions.Info) bool {
	if info.LastAnswer == nil {
		return false
	}
	read := s.read.marks.Baseline
	if mark, ok := s.read.marks.Chats[info.ID]; ok && mark.After(read) {
		read = mark
	}
	return info.LastAnswer.After(read)
}

// markRead moves a chat's mark forward to until. Never back: two
// clients show the same chat, and the one that is behind must not make
// unread what the other has read. A time in the future is now, or
// answers that have not been written yet would be read already.
func (s *Server) markRead(chatID string, until time.Time) {
	s.LoadReadMarks()
	if now := time.Now(); until.IsZero() || until.After(now) {
		until = now
	}
	s.read.mu.Lock()
	defer s.read.mu.Unlock()
	if !until.After(s.read.marks.Chats[chatID]) {
		return
	}
	s.read.marks.Chats[chatID] = until.UTC()
	s.saveReadLocked()
}

// keepOrigin notes which chat a branch was made from.
func (s *Server) keepOrigin(branch, from string) {
	s.LoadReadMarks()
	s.read.mu.Lock()
	defer s.read.mu.Unlock()
	if s.read.marks.Origins == nil {
		s.read.marks.Origins = map[string]string{}
	}
	s.read.marks.Origins[branch] = from
	s.saveReadLocked()
}

// origin is the chat a branch was made from as noted by keepOrigin, "".
func (s *Server) origin(chatID string) string {
	s.LoadReadMarks()
	s.read.mu.Lock()
	defer s.read.mu.Unlock()
	return s.read.marks.Origins[chatID]
}

// dropOrigins forgets the origins of a deleted bot's chats.
func (s *Server) dropOrigins(chatIDs ...string) {
	s.LoadReadMarks()
	s.read.mu.Lock()
	defer s.read.mu.Unlock()
	before := len(s.read.marks.Origins)
	for _, id := range chatIDs {
		delete(s.read.marks.Origins, id)
	}
	if len(s.read.marks.Origins) != before {
		s.saveReadLocked()
	}
}

// dropMarks forgets the marks of chats that were deleted.
func (s *Server) dropMarks(chatIDs ...string) {
	s.LoadReadMarks()
	s.read.mu.Lock()
	defer s.read.mu.Unlock()
	dropped := false
	for _, id := range chatIDs {
		if _, ok := s.read.marks.Chats[id]; ok {
			delete(s.read.marks.Chats, id)
			dropped = true
		}
	}
	if dropped {
		s.saveReadLocked()
	}
}

// readChat is POST …/read: the client has shown the chat up to `until`
// (absent: up to now). It answers the chat's info as it is then.
func (s *Server) readChat(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Until *time.Time `json:"until"`
	}
	// The body is optional: "read up to now" needs none.
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, errors.New("Until is a time like 2026-12-19T10:00:00Z."))
		return
	}
	sess, err := s.history(r.PathValue("bot"), r.PathValue("chat"))
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	var until time.Time
	if body.Until != nil {
		until = *body.Until
	}
	if s.Chats.TemporaryByID(sess.ID) == nil { // a temporary chat keeps no mark
		s.markRead(sess.ID, until)
	}
	writeJSON(w, s.marked(sess.Info))
}

// unreadChat is one row of GET /api/unread.
type unreadChat struct {
	Bot         string    `json:"bot"`
	BotName     string    `json:"bot_name"`
	BotRole     string    `json:"bot_role"` // "" for a bot without a role
	Chat        string    `json:"chat"`
	Name        string    `json:"name"`
	LastAnswer  time.Time `json:"last_answer"`
	LastPreview string    `json:"last_preview"`
}

// unread lists the unread chats of all bots, newest answer first: one
// request for a client that checks in the background (a notification, a
// badge) and has no reason to walk every bot.
func (s *Server) unread(w http.ResponseWriter, _ *http.Request) {
	list, err := s.Bots.List()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	out := []unreadChat{}
	for _, b := range list {
		infos, _ := s.Sessions.List(b.ID) // cached per file
		for _, info := range infos {
			if in := s.marked(info); in.Unread {
				out = append(out, unreadChat{Bot: b.ID, BotName: b.Name, BotRole: b.Role, Chat: in.ID, Name: in.Name,
					LastAnswer: *in.LastAnswer, LastPreview: in.LastPreview})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastAnswer.After(out[j].LastAnswer) })
	writeJSON(w, map[string]any{"chats": out})
}
