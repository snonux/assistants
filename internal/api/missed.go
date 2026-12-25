package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"time"

	"git.buetow.org/assistants/internal/schedules"
	"git.buetow.org/assistants/internal/sessions"
)

// askMissedRun writes an unread chat with the question through the
// runner. A restart can retry the same file without starting Pi.
func (s *Server) askMissedRun(sch schedules.Schedule, chat string, missed, asked time.Time) error {
	if !sessions.ValidID(sch.Bot) || !sessions.ValidID(chat) {
		return sessions.ErrNotFound
	}
	if _, err := s.Sessions.Find(sch.Bot, chat); !errors.Is(err, sessions.ErrNotFound) {
		return err // nil: it is there already; else it cannot be known, and is tried again
	}
	title := sch.Title
	if title == "" {
		title = clean(sch.Prompt, 80)
	}
	text := fmt.Sprintf("The scheduled job %q was due at %s while the server was offline. Run it now? Reply **run missed** or **skip missed** in this chat.", title, missed.UTC().Format("2006-01-02 15:04 UTC"))
	name := path.Join("bots", sch.Bot, "sessions", asked.UTC().Format("2006-01-02T15-04-05.000Z")+"_"+chat+".jsonl")
	return s.Home.Write(name, missedRunSession(chat, asked.UTC(), text))
}

// missedRunStarted tells whoever has the question's chat open which chat
// its run works in, so that the client can go there and show the work
// while it is done. It is said once and not kept: a client that comes
// later finds the run in the chat list and in the list of tasks.
func (s *Server) missedRunStarted(bot, question, chat string) {
	c, err := s.Chats.Open(bot, question)
	if err != nil {
		return // the question was deleted meanwhile: nobody looks at it
	}
	c.RunStartedIn(chat)
}

func missedRunSession(chat string, asked time.Time, text string) []byte {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	_ = enc.Encode(map[string]any{"type": "session", "version": 3, "id": chat, "timestamp": asked})
	_ = enc.Encode(map[string]any{"type": "session_info", "id": "00000001", "parentId": nil, "timestamp": asked, "name": "Missed scheduled job"})
	_ = enc.Encode(map[string]any{
		"type": "message", "id": "00000002", "parentId": "00000001", "timestamp": asked,
		"message": map[string]any{"role": "assistant", "timestamp": asked.UnixMilli(), "stopReason": "stop",
			"content": []map[string]string{{"type": "text", "text": text}}},
	})
	return out.Bytes()
}
