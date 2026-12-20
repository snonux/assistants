package daemon

import (
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"net/mail"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"git.buetow.org/assistants/internal/browse"
)

//go:embed mail_sender.py
var mailSender string

type emailDraft struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

func (d emailDraft) valid() bool {
	a, err := mail.ParseAddress(d.To)
	if err != nil || a.Address != d.To || len(d.To) > 254 || strings.ContainsAny(d.To, "\"<> ,;") ||
		strings.IndexFunc(d.To, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return false
	}
	if len(d.Subject) > 200 || len(d.Body) > 8000 || strings.Contains(d.Subject, "\n") {
		return false
	}
	for _, s := range []string{d.Subject, d.Body} {
		if strings.TrimSpace(s) == "" || strings.IndexFunc(s, func(r rune) bool {
			return (r != '\n' && unicode.IsControl(r)) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
		}) >= 0 {
			return false
		}
	}
	return true
}

func (t *tools) sendMail(w http.ResponseWriter, r *http.Request, ticket string) {
	svc := t.srv.Browser
	cfg := os.Getenv("ASSISTANTS_MAIL_CONFIG")
	if svc == nil || cfg == "" || os.Getenv("ASSISTANTS_MAIL_SEND") != "1" {
		toolError(w, 503, "mail sending unavailable")
		return
	}
	c := svc.Lookup(ticket)
	if c == nil {
		toolError(w, 401, "unknown ticket")
		return
	}
	allowed := func() bool {
		bot, err := t.srv.Bots.Get(c.BotID)
		return err == nil && slices.Contains(bot.Skills, "mail-send")
	}
	if !allowed() {
		toolError(w, 403, "mail-send skill required")
		return
	}
	var d emailDraft
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	dec.DisallowUnknownFields()
	if r.Method != "POST" || dec.Decode(&d) != nil || !d.valid() {
		toolError(w, 400, "invalid email")
		return
	}
	msg := approveEmail(r.Context(), svc.Confirms, c, d, allowed, func(ctx context.Context) error {
		_, err := mailCommand(ctx, mailSender, cfg, d)
		return err
	})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"text": msg})
}

// Older tabs ignore the mail confirmation kind. They can still show a
// status line and recover the same pending draft by reloading the chat.
func askEmail(ctx context.Context, registry *browse.Confirms, c *browse.Caller, d emailDraft) string {
	q := &browse.Pending{Kind: browse.KindMail, Recipient: d.To, Text: "To: " + d.To + "\nSubject: " + d.Subject + "\n\n" + d.Body}
	status := func(text string) {
		c.Note("extension_ui_request", map[string]any{"method": "setStatus", "statusKey": "assistants", "statusText": text})
	}
	status("Email approval pending. If you see no Send button, reload this chat.")
	defer status("")
	return registry.Ask(ctx, c, q, 2*time.Minute)
}

func approveEmail(ctx context.Context, registry *browse.Confirms, c *browse.Caller, d emailDraft, allowed func() bool, send func(context.Context) error) string {
	over := c.RunDone()
	if over == nil || c.Unattended() {
		return "Email not sent. An active interactive chat is required. Do not retry."
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-over:
			cancel()
		case <-ctx.Done():
		}
	}()
	// Approval always covers this immutable draft. Browser auto-submit rules
	// do not apply, even when the owner has allowed every site.
	switch askEmail(ctx, registry, c, d) {
	case browse.AnswerExpired:
		return "Email not sent. Approval expired after two minutes. If the Send button was missing, reload the chat before requesting a fresh approval. Do not retry automatically."
	case browse.AnswerNo:
		return "Email not sent. Approval was declined or unavailable. Do not retry."
	case browse.AnswerYes:
		if ctx.Err() != nil || c.RunDone() != over || c.Unattended() {
			return "Email not sent. The run ended before submission. Do not retry."
		}
		if !allowed() {
			return "Email not sent. Mail sending access was revoked. Do not retry."
		}
	default:
		return "Email not sent. Approval was cancelled. Do not retry."
	}
	sendCtx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	if err := send(sendCtx); err != nil {
		return "Email submission unconfirmed. Check Sent before retrying. Do not retry automatically."
	}
	return "Proton Mail Bridge accepted the approved email for delivery."
}
