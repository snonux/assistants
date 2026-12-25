package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"git.buetow.org/assistants/internal/chats"
)

// forkChat branches a chat at one of the user's messages: the answer is
// a new chat with the history before it, and the message itself (text
// and files) for the client's composer. Editing an earlier message is
// done this way, so nothing that was said is ever rewritten.
func (s *Server) forkChat(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Entry string `json:"entry"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Entry == "" {
		fail(w, http.StatusBadRequest, errors.New("Entry is the id of the message to branch at."))
		return
	}
	if s.refuseTemporary(w, r.PathValue("bot"), r.PathValue("chat"), "A temporary chat cannot be branched: a branch would be a chat that is kept.") {
		return
	}
	// A helper pi is started for the fork: the time of a start and three
	// commands, bounded like every call that waits for the agent side.
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	br, err := s.Chats.Fork(ctx, r.PathValue("bot"), r.PathValue("chat"), body.Entry)
	if err != nil {
		status := http.StatusBadGateway // the helper process failed; not_found and busy are mapped by fail
		if chats.ErrInvalid(err) {
			status = http.StatusBadRequest
		}
		fail(w, status, err)
		return
	}
	s.keepOrigin(br.Chat.ID, r.PathValue("chat"))
	// A branch starts as read: its answers are copies the user has seen.
	if br.Chat.LastAnswer != nil {
		s.markRead(br.Chat.ID, *br.Chat.LastAnswer)
	}
	created201(w, map[string]any{"chat": s.marked(br.Chat), "text": br.Text, "attachments": br.Attachments})
}
