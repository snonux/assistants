package daemon

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"git.buetow.org/assistants/internal/browse"
)

//go:embed mail_sender.py
var mailSender string

type emailDraft struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

const (
	maxSubject = 200  // characters, as the tool's schema in assistants.ts says
	maxBody    = 8000 // bytes
	// maxDraft leaves room for the longest valid draft as JSON: a line
	// break sent as CR LF takes four bytes there and counts as one.
	maxDraft = 40 << 10
)

// readDraft reads the draft of a tool call. ok is false for a request
// that is none. A draft the owner must not be asked about comes with the
// reason, in words for the bot: it can only correct what it is told.
func readDraft(r io.Reader) (d emailDraft, refusal string, ok bool) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		var tooLong *http.MaxBytesError
		if errors.As(err, &tooLong) {
			return d, fmt.Sprintf("The email is too long: the subject may have at most %d characters and the body %d bytes.", maxSubject, maxBody), true
		}
		return d, "", false
	}
	// Before the owner sees it, so that what is approved is what is sent.
	d.Body = strings.ReplaceAll(d.Body, "\r\n", "\n")
	return d, d.refusal(), true
}

// refusal names the field that keeps the draft from being sent and why,
// "" for a draft the owner can be asked about.
func (d emailDraft) refusal() string {
	a, err := mail.ParseAddress(d.To)
	if err != nil || a.Address != d.To || len(d.To) > 254 || strings.ContainsAny(d.To, "\"<> ,;") ||
		strings.IndexFunc(d.To, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return "The recipient (to) must be one bare email address in ASCII, without a name, of at most 254 characters."
	}
	if strings.ContainsAny(d.Subject, "\r\n") {
		return "The subject must be one line."
	}
	if n := utf8.RuneCountInString(d.Subject); n > maxSubject {
		return fmt.Sprintf("The subject has %d characters, at most %d are allowed.", n, maxSubject)
	}
	if len(d.Body) > maxBody {
		return fmt.Sprintf("The body has %d bytes, at most %d are allowed.", len(d.Body), maxBody)
	}
	if why := textRefusal(d.Subject, ""); why != "" {
		return "The subject " + why
	}
	if why := textRefusal(d.Body, "\n\t"); why != "" {
		return "The body " + why
	}
	return ""
}

// textRefusal says why a text cannot be approved: it is blank, or has a
// character the owner would not see. controls are the ones it may have.
func textRefusal(s, controls string) string {
	if strings.TrimSpace(s) == "" {
		return "is empty."
	}
	text := []rune(s)
	for i, r := range text {
		if !unicode.IsControl(r) && !unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) ||
			strings.ContainsRune(controls, r) || r == joiner && joinsEmoji(text[:i], text[i+1:]) {
			continue
		}
		return fmt.Sprintf("contains the control or invisible character %U, which is not allowed. Remove it.", r)
	}
	return ""
}

// joiner makes one picture of the emoji around it (a family, a
// profession). Anywhere else it is invisible, like the characters above.
const joiner = '\u200d'

// emoji are the blocks the joined emoji are made of, without the skin
// tones. Go's unicode tables do not have the property.
var emoji = &unicode.RangeTable{
	R16: []unicode.Range16{{Lo: 0x2194, Hi: 0x2195, Stride: 1}, {Lo: 0x2600, Hi: 0x27bf, Stride: 1}, {Lo: 0x2b00, Hi: 0x2bff, Stride: 1}},
	R32: []unicode.Range32{{Lo: 0x1f300, Hi: 0x1f3fa, Stride: 1}, {Lo: 0x1f400, Hi: 0x1faff, Stride: 1}},
}

// joinsEmoji reports whether a joiner between the two texts has an emoji
// on both sides. The one before it may have a skin tone or the mark that
// asks for the coloured form.
func joinsEmoji(before, after []rune) bool {
	i := len(before) - 1
	for i >= 0 && (before[i] == 0xfe0f || before[i] >= 0x1f3fb && before[i] <= 0x1f3ff) {
		i--
	}
	return i >= 0 && unicode.Is(emoji, before[i]) && len(after) > 0 && unicode.Is(emoji, after[0])
}

func (t *tools) sendMail(w http.ResponseWriter, r *http.Request, ticket string) {
	svc := t.srv.Browser
	cfg := os.Getenv("ASSISTANTS_MAIL_CONFIG")
	if svc == nil || (cfg == "" && t.srv.MailRelay == nil) || os.Getenv("ASSISTANTS_MAIL_SEND") != "1" {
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
	d, refusal, ok := readDraft(http.MaxBytesReader(w, r.Body, maxDraft))
	if r.Method != "POST" || !ok {
		toolError(w, 400, "invalid email")
		return
	}
	msg := "Email not sent. " + refusal + " The owner was not asked. Correct the draft and call mail_send again."
	if refusal == "" {
		msg = approveEmail(r.Context(), svc.Confirms, c, d, allowed, func(ctx context.Context) error {
			if relay := t.srv.MailRelay; relay != nil {
				_, err := relay.Call(ctx, c.BotID, "mail-send", d)
				return err
			}
			_, err := mailCommand(ctx, mailSender, cfg, d)
			return err
		})
	}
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
