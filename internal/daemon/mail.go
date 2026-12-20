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
	if cfg == "" {
		toolError(w, 503, "mail is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	text, err := mailCommand(ctx, mailReader, cfg, req)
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
