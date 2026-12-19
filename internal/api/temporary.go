package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/snonux/assistants/internal/chats"
	"github.com/snonux/assistants/internal/sessions"
	"github.com/snonux/assistants/internal/uploads"
)

// Temporary chats: chats that are not kept (package chats, temp.go).
// What the API adds is the honest edges: such a chat is created on
// request, appears in no list, cannot be shared, branched or restored,
// takes only files uploaded for it, and answers "ended" by name once it
// is over.

// temporaryCode is the code of what a temporary chat refuses.
const temporaryCode = "temporary"

// temporaryEnded is the code of the 404 for an id the server remembers
// as a temporary chat that is over; an id it does not know stays
// not_found.
const (
	temporaryEnded     = "temporary_ended"
	temporaryEndedText = "This temporary chat has ended."
)

// tempRoutes are the two routes over all open temporary chats. They
// exist because such a chat is in no list: a client that lost an id
// (a crashed tab, a killed app) could otherwise neither open nor end
// the chat, and five of those block the next one until their time is
// up.
func (s *Server) tempRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/temporary", s.listTemporary)
	mux.HandleFunc("DELETE /api/temporary", s.endTemporary)
}

// tempItem is one open temporary chat in the list. It has no preview
// and no count of messages: the list must not carry the conversation.
type tempItem struct {
	Bot     string    `json:"bot"`
	BotName string    `json:"bot_name"`
	BotRole string    `json:"bot_role"` // "" for a bot without a role
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	Running bool      `json:"running"`
}

func (s *Server) listTemporary(w http.ResponseWriter, _ *http.Request) {
	items, limit := []tempItem{}, 0
	if s.Chats.Temp != nil {
		limit = s.Chats.Temp.Max
		for _, t := range s.Chats.Temps() {
			b, err := s.Bots.Get(t.BotID)
			if err != nil {
				continue // deleted this moment; Temps ends it next time
			}
			items = append(items, tempItem{Bot: t.BotID, BotName: b.Name, BotRole: b.Role, ID: t.ID, Name: t.Name,
				Created: t.Created, Expires: t.Expires, Running: t.Running})
		}
	}
	writeJSON(w, map[string]any{"chats": items, "limit": limit})
}

// endTemporary ends all open temporary chats, each as its DELETE would.
func (s *Server) endTemporary(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"ok": true, "ended": s.Chats.EndTemps()})
}

// wantsTemporary reads the optional body of POST …/chats. No body at
// all is an ordinary chat, as before this level.
func wantsTemporary(w http.ResponseWriter, r *http.Request) (temporary, ok bool) {
	var body struct {
		Temporary bool `json:"temporary"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, errors.New("bad JSON body: "+err.Error()))
		return false, false
	}
	return body.Temporary, true
}

// createTemporary answers POST …/chats {"temporary":true}.
func (s *Server) createTemporary(w http.ResponseWriter, botID string) {
	c, err := s.Chats.CreateTemp(botID)
	var off *chats.TempOffError
	switch {
	case errors.As(err, &off):
		failCode(w, http.StatusForbidden, "temporary_off", off.Reason)
	case errors.Is(err, chats.ErrTempLimit):
		failCode(w, http.StatusTooManyRequests, "temporary_limit",
			fmt.Sprintf("There are already %d temporary chats. Close one of them first.", s.Chats.Temp.Max))
	case err != nil:
		fail(w, http.StatusNotFound, err)
	default:
		sess, _ := s.Chats.ReadTemp(c)
		created201(w, s.marked(sess.Info))
	}
}

// refuseTemporary answers for what is not done with a temporary chat:
// 409 with a sentence that says why while the chat lives, and the 404
// of an ended one for an id that was one (the store behind the route
// would only say "not found"). It reports whether it answered.
func (s *Server) refuseTemporary(w http.ResponseWriter, botID, chatID, why string) bool {
	if s.Chats.Temporary(botID, chatID) != nil {
		failCode(w, http.StatusConflict, temporaryCode, why)
		return true
	}
	if s.Chats.Ended(chatID) {
		fail(w, http.StatusNotFound, chats.ErrTempEnded)
		return true
	}
	return false
}

// settled reads a chat's history for the routes that need a chat with a
// file (export): an ordinary chat from the home, a temporary one from
// its scratch.
func (s *Server) settled(botID, chatID string) (*sessions.Session, error) {
	if c := s.Chats.Temporary(botID, chatID); c != nil {
		return s.Chats.ReadTemp(c)
	}
	if s.Chats.Ended(chatID) {
		return nil, chats.ErrTempEnded
	}
	return s.Sessions.Read(botID, chatID)
}

// errNoTempChat refuses an upload for an id that is no temporary chat
// the server knows of. The sentence is the one of an ended chat: to the
// person it is the same thing, only the code tells them apart.
var errNoTempChat = fmt.Errorf("%w: no such temporary chat", sessions.ErrNotFound)

// saveUpload stores an upload: in the home, or with ?chat= in the
// scratch of that temporary chat. The parameter is for temporary chats
// only and strict: an id that is not a live one is refused, never
// stored in the home instead, where the file would stay for good when
// the chat it was meant for has just ended.
func (s *Server) saveUpload(chatID, name string, data []byte) (*uploads.Upload, error) {
	if chatID == "" {
		return s.Uploads.Save(name, data)
	}
	c := s.Chats.TemporaryByID(chatID)
	if c == nil || s.TempUploads == nil {
		if s.Chats.Ended(chatID) {
			return nil, chats.ErrTempEnded
		}
		return nil, errNoTempChat // an id the server never knew: not_found
	}
	up, err := s.TempUploads.Save(chatID, name, data)
	if err == nil {
		c.Touch() // attaching a file is something done in the chat
	}
	return up, err
}

// openUpload finds an attachment: in the home, or among the files of
// the temporary chats that live. temporary says which.
func (s *Server) openUpload(id string) (up *uploads.Upload, data []byte, temporary bool, err error) {
	if up, data, err = s.Uploads.Open(id); err == nil || s.TempUploads == nil {
		return up, data, false, err
	}
	up, data, err = s.TempUploads.Open(id)
	return up, data, true, err
}
