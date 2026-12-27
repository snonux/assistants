package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"sync"
	"time"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/sessions"
)

// One completed exchange per receipt. Android chains them using the
// returned assistant entry as the next base, even after a lost response.
type exchange struct {
	ID, Chat, Base, Resolution, Expected string
	Prompt, Answer, Model                string
	Sent, Finished                       time.Time
	Attachments                          []string
}

var importLock sync.Mutex
var uuidPattern = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
var modelPattern = regexp.MustCompile("^[A-Za-z0-9_.-]+/[A-Za-z0-9_.:/-]+$")
var errImportConflict = errors.New("The conversation changed. Choose merge or branch.")

type receipt struct{ Chat, Revision string }

func (x exchange) valid() bool {
	if x.Chat == "" && (x.Resolution != "" || x.Base != "") {
		return false
	}
	if x.Chat != "" && (!uuidPattern.MatchString(x.Chat) || x.Base == "") {
		return false
	}
	if len(x.Base) > 128 || len(x.Expected) > 128 || !uuidPattern.MatchString(x.ID) {
		return false
	}
	if x.Answer == "" || (x.Prompt == "" && len(x.Attachments) == 0) || len(x.Attachments) > 16 {
		return false
	}
	return !x.Sent.IsZero() && !x.Finished.IsZero() && len(x.Model) <= 200 && modelPattern.MatchString(x.Model)
}

func (s *Server) importChat(w http.ResponseWriter, r *http.Request) {
	var x exchange
	if !readJSON(w, r, &x) {
		return
	}
	bot := r.PathValue("bot")
	if !x.valid() || !uuidPattern.MatchString(bot) || s.Config == "" {
		fail(w, 400, errors.New("Invalid direct exchange."))
		return
	}
	importLock.Lock()
	defer importLock.Unlock()
	if _, err := s.Bots.Get(bot); err != nil {
		fail(w, 404, err)
		return
	}
	result, err := s.importOnce(bot, x)
	if errors.Is(err, errImportConflict) {
		fail(w, 409, err)
		return
	}
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, map[string]string{"chat": result.Chat, "revision": result.Revision})
}

func (s *Server) importOnce(bot string, x exchange) (receipt, error) {
	dir := path.Join(s.Config, "state", "imports", bot)
	target := x.Chat
	if target == "" || x.Resolution == "branch" {
		target = bots.NewID()
	}
	result := receipt{target, x.ID}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return result, err
	}
	p := path.Join(dir, x.ID)
	if old, found, err := s.priorReceipt(bot, p, x.ID); found || err != nil {
		return old, err
	}
	lock := x.Chat
	if lock == "" {
		lock = target
	}
	if x.Chat != "" {
		if _, err := s.Sessions.Find(bot, lock); err != nil {
			return result, err
		}
	}
	err := s.Chats.WithIdleSession(bot, lock, func() error {
		data, file, err := s.buildImport(bot, target, x)
		if err != nil {
			return err
		}
		b, _ := json.Marshal(result)
		if err = os.WriteFile(p+".tmp", b, 0600); err != nil {
			return err
		}
		if err = os.Rename(p+".tmp", p+".pending"); err != nil {
			return err
		}
		if err = s.Home.Write(file, data); err != nil {
			return err
		}
		return os.Rename(p+".pending", p)
	})
	return result, err
}

func (s *Server) priorReceipt(bot, p, id string) (receipt, bool, error) {
	var result receipt
	if b, err := os.ReadFile(p); err == nil {
		if json.Unmarshal(b, &result) != nil {
			return result, true, errors.New("Invalid import receipt.")
		}
		return result, true, nil
	} else if !os.IsNotExist(err) {
		return result, true, err
	}
	// Reserve the generated id before writing. A crash between the runner
	// commit and receipt rename can then be recovered from the session.
	if b, err := os.ReadFile(p + ".pending"); err == nil {
		if json.Unmarshal(b, &result) != nil {
			return result, true, errors.New("Invalid pending import.")
		}
		if sess, err := s.Sessions.Read(bot, result.Chat); err == nil {
			for _, e := range sess.Entries {
				if e.ID == id {
					return result, true, os.Rename(p+".pending", p)
				}
			}
		}
	} else if !os.IsNotExist(err) {
		return result, true, err
	}
	return result, false, nil
}

type records struct {
	bytes.Buffer
	parent string
}
type fields = map[string]any

func (d *records) add(id, kind string, at time.Time, v fields) {
	v["type"], v["id"], v["timestamp"] = kind, id, at.UTC()
	if kind != "session" {
		v["parentId"] = nil
		if d.parent != "" {
			v["parentId"] = d.parent
		}
		d.parent = id
	}
	_ = json.NewEncoder(d).Encode(v)
}

// The visible entry is the client's revision. Non-message records after
// it (for instance a rename) are still preserved by ImportPrefix.
func (x exchange) branchPoint(entries []sessions.Entry) (string, error) {
	if len(entries) == 0 {
		return "", errImportConflict
	}
	head := entries[len(entries)-1].ID
	if x.Resolution == "" && head == x.Base {
		return "", nil
	}
	if head != x.Expected {
		return "", errImportConflict
	}
	if x.Resolution == "merge" {
		return "", nil
	}
	if x.Resolution == "branch" && slices.ContainsFunc(entries, func(e sessions.Entry) bool { return e.ID == x.Base }) {
		return x.Base, nil
	}
	return "", errImportConflict
}

func (s *Server) buildImport(bot, target string, x exchange) ([]byte, string, error) {
	var d records
	file := path.Join(sessions.Dir(bot), x.Sent.UTC().Format("2006-01-02T15-04-05.000Z")+"_"+target+".jsonl")
	if target != x.Chat {
		h := fields{"version": 3, "cwd": path.Join(s.AgentHome, "bots", bot)}
		if x.Chat != "" {
			h["parentSession"] = "phone_" + x.Chat + ".jsonl"
		}
		d.add(target, "session", x.Sent, h)
	}
	if x.Chat != "" {
		sess, err := s.Sessions.Read(bot, x.Chat)
		if err != nil {
			return nil, "", err
		}
		through, err := x.branchPoint(sess.Entries)
		if err != nil {
			return nil, "", err
		}
		source := path.Join(sessions.Dir(bot), sess.File)
		prefix, parent, err := s.Sessions.ImportPrefix(source, through)
		if err != nil {
			return nil, "", err
		}
		d.Write(prefix)
		d.parent = parent
		if through == "" {
			file = source
		}
	}
	if err := s.appendExchange(&d, bot, x); err != nil {
		return nil, "", err
	}
	if d.Len() > sessions.MaxFile {
		return nil, "", errors.New("Conversation is too large.")
	}
	return d.Bytes(), file, nil
}

func (s *Server) appendExchange(d *records, bot string, x exchange) error {
	if x.Chat == "" || x.Resolution == "branch" {
		name := clean(x.Prompt, 60)
		if name == "" {
			name = "Phone chat"
		}
		if x.Chat != "" {
			name += " (branch)"
		}
		d.add(bots.NewID(), "session_info", x.Sent, fields{"name": name})
	}
	if x.Resolution == "merge" {
		d.add(bots.NewID(), "custom_message", x.Sent, fields{"display": true, "customType": "phone", "content": "What follows was said in Direct mode, without the server, while this chat went on here."})
	}
	text, images, err := s.Uploads.AttachFor(bot)(x.Prompt, x.Attachments, true)
	if err != nil {
		return err
	}
	parts := []any{fields{"type": "text", "text": text}}
	for _, img := range images {
		parts = append(parts, img)
	}
	d.add(bots.NewID(), "message", x.Sent, fields{"message": fields{"role": "user", "content": parts, "timestamp": x.Sent.UnixMilli()}})
	usage := fields{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 0, "cost": fields{"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "total": 0}}
	msg := fields{"role": "assistant", "content": []fields{{"type": "text", "text": x.Answer}}, "timestamp": x.Finished.UnixMilli(), "provider": "openrouter", "model": x.Model, "api": "openai-completions", "stopReason": "stop", "usage": usage}
	d.add(x.ID, "message", x.Finished, fields{"message": msg})
	return nil
}
