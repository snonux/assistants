package api

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/sessions"
)

func (s *Server) chatRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/bots/{bot}/chats", s.listChats)
	mux.HandleFunc("POST /api/bots/{bot}/chats", s.createChat)
	mux.HandleFunc("GET /api/bots/{bot}/chats/{chat}", s.getChat)
	mux.HandleFunc("PATCH /api/bots/{bot}/chats/{chat}", s.patchChat)
	mux.HandleFunc("DELETE /api/bots/{bot}/chats/{chat}", s.deleteChat)
	mux.HandleFunc("GET /api/bots/{bot}/chats/{chat}/messages", s.getMessages)
	mux.HandleFunc("POST /api/bots/{bot}/chats/{chat}/messages/delete", s.deleteMessages)
	mux.HandleFunc("PUT /api/bots/{bot}/chats/{chat}/model", s.putModel)
	mux.HandleFunc("PUT /api/bots/{bot}/chats/{chat}/thinking", s.putThinking)
	mux.HandleFunc("POST /api/bots/{bot}/chats/{chat}/restore", s.restoreChat)
	mux.HandleFunc("POST /api/bots/{bot}/chats/{chat}/fork", s.forkChat)
	mux.HandleFunc("GET /api/bots/{bot}/chats/{chat}/tree", s.chatTree)
	mux.HandleFunc("POST /api/bots/{bot}/chats/{chat}/read", s.readChat)
	mux.HandleFunc("POST /api/bots/{bot}/chats/{chat}/shell", s.userShell)
	mux.HandleFunc("GET /api/bots/{bot}/chats/{chat}/export", s.exportChat)
	mux.HandleFunc("GET /api/unread", s.unread)
	mux.HandleFunc("GET /api/bots/{bot}/commands", s.botCommands)
	mux.HandleFunc("GET /api/bots/{bot}/chats/{chat}/commands", s.getCommands)
	mux.HandleFunc("GET /api/bots/{bot}/chats/{chat}/stream", s.stream)
}

func (s *Server) listChats(w http.ResponseWriter, r *http.Request) {
	bot, err := s.Bots.Get(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	list, err := s.Sessions.List(bot.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]any{"chats": s.chatList(bot.ID, list)})
}

// chatInfo is a chat as the lists show it: what the session file says,
// plus whether the bot is answering in it right now.
type chatInfo struct {
	sessions.Info
	Running    bool       `json:"running"`
	RunStarted *time.Time `json:"run_started,omitempty"`
}

// chatList merges the chats on disk with what only the manager knows:
// chats whose first answer is still being written have no file yet, and
// a run in flight is not in any file.
func (s *Server) chatList(botID string, onDisk []sessions.Info) []chatInfo {
	infos := append(onDisk, s.Chats.Pending(botID, onDisk)...)
	sort.SliceStable(infos, func(i, j int) bool { return infos[i].Modified.After(infos[j].Modified) })
	live := s.Chats.Live(botID)
	list := make([]chatInfo, 0, len(infos))
	for _, info := range infos {
		item := chatInfo{Info: s.marked(info)}
		if l, ok := live[info.ID]; ok {
			item.Running, item.RunStarted = true, &l.RunStarted
		}
		list = append(list, item)
	}
	return list
}

func (s *Server) createChat(w http.ResponseWriter, r *http.Request) {
	temporary, ok := wantsTemporary(w, r)
	if !ok {
		return
	}
	if temporary {
		s.createTemporary(w, r.PathValue("bot"))
		return
	}
	c, err := s.Chats.Create(r.PathValue("bot"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	created201(w, sessions.Info{ID: c.ID, Created: time.Now(), Modified: time.Now()})
}

// history reads a chat's settled entries. A chat that has no file yet
// is an empty chat, not an error. A temporary chat is read from its
// scratch; one that has ended is not found, and says so by name.
func (s *Server) history(botID, chatID string) (*sessions.Session, error) {
	if c := s.Chats.Temporary(botID, chatID); c != nil {
		return s.Chats.ReadTemp(c)
	}
	sess, err := s.Sessions.Read(botID, chatID)
	if errors.Is(err, sessions.ErrNotFound) {
		if _, openErr := s.Chats.Open(botID, chatID); openErr != nil {
			return nil, openErr
		}
		return &sessions.Session{Info: sessions.Info{ID: chatID}, Entries: []sessions.Entry{}}, nil
	}
	return sess, err
}

func (s *Server) getChat(w http.ResponseWriter, r *http.Request) {
	sess, err := s.history(r.PathValue("bot"), r.PathValue("chat"))
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, s.marked(sess.Info))
}

func (s *Server) getMessages(w http.ResponseWriter, r *http.Request) {
	sess, err := s.history(r.PathValue("bot"), r.PathValue("chat"))
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	sess.Info = s.marked(sess.Info)
	if c, err := s.Chats.Open(r.PathValue("bot"), r.PathValue("chat")); err == nil {
		nameSenders(sess.Entries, c.Senders())
	}
	writeJSON(w, sess)
}

// withChat opens the chat of the request and gives the handler a
// deadline that fits a pi start plus one command.
func (s *Server) withChat(w http.ResponseWriter, r *http.Request, fn func(context.Context, *chats.Chat) error) {
	c, err := s.Chats.Open(r.PathValue("bot"), r.PathValue("chat"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if err := fn(ctx, c); err != nil {
		status := http.StatusBadGateway
		if chats.ErrInvalid(err) {
			status = http.StatusBadRequest // the request's fault, not the assistant's
		}
		fail(w, status, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) patchChat(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	name := clean(body.Name, 80)
	if name == "" {
		fail(w, http.StatusBadRequest, errors.New("A chat needs a name."))
		return
	}
	s.withChat(w, r, func(ctx context.Context, c *chats.Chat) error { return c.Rename(ctx, name) })
}

func (s *Server) putModel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model string `json:"model"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	s.withChat(w, r, func(ctx context.Context, c *chats.Chat) error { return c.SetModel(ctx, body.Model) })
}

// putThinking is /thinking for clients with a picker.
func (s *Server) putThinking(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Thinking string `json:"thinking"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	s.withChat(w, r, func(ctx context.Context, c *chats.Chat) error { return c.SetThinking(ctx, body.Thinking) })
}

// trashDir is where a bot's deleted chats go, in the agent's home.
func trashDir(botID string) string { return "trash/chats/" + botID }

// deleteChat moves the chat to the trash (see trashChat). A temporary
// chat has no file in the home to move: closing it, which trashChat
// does first, removes it for good.
func (s *Server) deleteChat(w http.ResponseWriter, r *http.Request) {
	botID, chatID := r.PathValue("bot"), r.PathValue("chat")
	if _, err := s.Chats.Open(botID, chatID); err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	if err := s.trashChat(botID, chatID); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// restoreChat takes a deleted chat back out of the trash: the "undo" of
// deleteChat.
func (s *Server) restoreChat(w http.ResponseWriter, r *http.Request) {
	botID, chatID := r.PathValue("bot"), r.PathValue("chat")
	if _, err := s.Bots.Get(botID); err != nil || !sessions.ValidID(chatID) {
		fail(w, http.StatusNotFound, sessions.ErrNotFound)
		return
	}
	if s.refuseTemporary(w, botID, chatID, "A temporary chat is not kept: there is nothing to restore.") {
		return
	}
	entries, _ := fs.ReadDir(s.HomeRoot.FS(), trashDir(botID))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "_"+chatID+".jsonl") {
			if err := s.Home.Rename(trashDir(botID)+"/"+e.Name(), sessions.Dir(botID)+"/"+e.Name()); err != nil {
				fail(w, http.StatusInternalServerError, err)
				return
			}
			// Its mark went with the delete. Whoever takes a chat back
			// has seen it: it does not return as unread.
			s.markRead(chatID, time.Time{})
			writeJSON(w, map[string]bool{"ok": true})
			return
		}
	}
	fail(w, http.StatusNotFound, sessions.ErrNotFound)
}

func (s *Server) userShell(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Command  string `json:"command"`
		ClientID string `json:"client_id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	chat, err := s.Chats.Open(r.PathValue("bot"), r.PathValue("chat"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	data, err := chat.UserShell(r.Context(), body.ClientID, body.Command)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, data)
}
