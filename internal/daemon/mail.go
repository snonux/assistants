package daemon

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"time"

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/replica"
)

//go:embed mail_reader.py
var mailReader string

func (t *tools) mail(w http.ResponseWriter, r *http.Request, ticket string) {
	chat := t.manager.ByTicket(ticket)
	if chat == nil {
		toolError(w, 401, "unknown ticket")
		return
	}
	// Check the persisted profile even for a running chat after revocation.
	bot, err := t.srv.Bots.Get(chat.BotID)
	if err != nil || !slices.Contains(bot.Skills, "mail") {
		toolError(w, 403, "mail skill required")
		return
	}
	var req map[string]any
	if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || req == nil {
		toolError(w, 400, "invalid mail request")
		return
	}
	cfg := os.Getenv("ASSISTANTS_MAIL_CONFIG")
	if cfg == "" && t.srv.MailRelay == nil {
		toolError(w, 503, "mail is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var text string
	if relay := t.srv.MailRelay; relay != nil {
		text, err = relay.Call(ctx, chat.BotID, "mail", req)
	} else {
		text, err = mailCommand(ctx, mailReader, cfg, req)
	}
	if err != nil {
		toolError(w, 502, "mail unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"text": text})
}

// Python's standard IMAP and MIME parsers run in the server container.
// Only stdin carries the configuration. Never relay stderr to the bot.
func mailCommand(ctx context.Context, script, cfg string, req any) (string, error) {
	input, err := json.Marshal([]any{cfg, req})
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "python3", "-I", "-c", script)
	cmd.Env = []string{"LANG=C.UTF-8"}
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// The peer handles owner confirmation. Recheck the local grant too, so
// a revocation on the coordinator takes effect even before the next sync.
func coordinatorMail(s *api.Server) replica.RelayHandler {
	return func(ctx context.Context, id, skill string, raw json.RawMessage) (string, error) {
		b, err := s.Bots.Get(id)
		cfg := os.Getenv("ASSISTANTS_MAIL_CONFIG")
		if err != nil || cfg == "" || !slices.Contains(b.Skills, skill) {
			return "", replica.ErrInvalid
		}
		switch skill {
		case "mail":
			var req map[string]any
			if len(raw) <= 4096 && json.Unmarshal(raw, &req) == nil && req != nil {
				return mailCommand(ctx, mailReader, cfg, req)
			}
		case "mail-send":
			d, why, ok := readDraft(bytes.NewReader(raw))
			if ok && why == "" && os.Getenv("ASSISTANTS_MAIL_SEND") == "1" {
				return mailCommand(ctx, mailSender, cfg, d)
			}
		}
		return "", replica.ErrInvalid
	}
}
