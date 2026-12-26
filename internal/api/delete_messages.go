package api

import (
	"bytes"
	"encoding/json"
	"git.buetow.org/assistants/internal/journal"
	"git.buetow.org/assistants/internal/replica"
	"git.buetow.org/assistants/internal/sessions"
	"net/http"
)

func (s *Server) deleteMessages(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Entries []string `json:"entries"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	bot, chat := r.PathValue("bot"), r.PathValue("chat")
	if !uuidPattern.MatchString(bot) || !uuidPattern.MatchString(chat) || len(body.Entries) == 0 || len(body.Entries) > 1024 {
		fail(w, 400, replica.ErrInvalid)
		return
	}
	importLock.Lock()
	defer importLock.Unlock()
	err := s.Chats.WithIdleSession(bot, chat, func() error {
		d := ReplicaFiles{s}
		obj := object{"chat", bot, chat}
		data, err := d.read(obj)
		if err != nil {
			return err
		}
		changed, err := removeMessages(data, body.Entries)
		if err != nil {
			return err
		}
		return d.write(obj, replica.Hash(data), changed)
	})
	if err != nil {
		fail(w, 409, replica.ErrChanged)
		return
	}
	s.Journal.Record(journal.Event{Bot: bot, Chat: chat, Kind: "message.delete"})
	s.Changes.Chats(bot)
	writeJSON(w, map[string]bool{"ok": true})
}

type deletionRecord struct {
	ID        string          `json:"id"`
	Parent    *string         `json:"parentId"`
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Message   json.RawMessage `json:"message"`
}

// Pi references entry IDs from children, compaction boundaries and
// branches. Keep an inert marker in that position, with no message body.
func removeMessages(data []byte, ids []string) ([]byte, error) {
	wanted := map[string]bool{}
	for _, id := range ids {
		if id == "" || wanted[id] {
			return nil, replica.ErrInvalid
		}
		wanted[id] = true
	}
	tools := map[string]bool{}
	var out bytes.Buffer
	for line := range bytes.Lines(data) {
		var e deletionRecord
		if json.Unmarshal(line, &e) != nil {
			return nil, replica.ErrInvalid
		}
		if e.Type != "message" || !shouldRemove(e, wanted, tools) {
			out.Write(line)
			continue
		}
		delete(wanted, e.ID)
		marker := fields{"type": "custom", "customType": "assistants.deleted", "id": e.ID, "parentId": e.Parent, "timestamp": e.Timestamp}
		if err := json.NewEncoder(&out).Encode(marker); err != nil {
			return nil, err
		}
	}
	if len(wanted) != 0 {
		return nil, replica.ErrChanged
	}
	return out.Bytes(), nil
}

func shouldRemove(e deletionRecord, wanted, tools map[string]bool) bool {
	switch sessions.Role(e.Message) {
	case "user":
		return wanted[e.ID]
	case "assistant":
		// Some providers count their call ids from the start in every
		// message: an id means the call of the latest message that has it.
		var msg struct{ Content []struct{ Type, ID string } }
		if json.Unmarshal(e.Message, &msg) == nil {
			for _, part := range msg.Content {
				if part.Type == "toolCall" && part.ID != "" {
					tools[part.ID] = wanted[e.ID]
				}
			}
		}
		return wanted[e.ID]
	case "toolResult":
		var result struct{ ToolCallID string }
		return json.Unmarshal(e.Message, &result) == nil && tools[result.ToolCallID]
	}
	return false
}
