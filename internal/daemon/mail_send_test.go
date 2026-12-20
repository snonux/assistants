package daemon

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"git.buetow.org/assistants/internal/browse"
)

func TestEmailValidation(t *testing.T) {
	for _, d := range []emailDraft{
		{"a@example.org,b@example.org", "Hi", "hello"},
		{"a@example.org\nBcc: other@example.org", "Hi", "hello"},
		{"a@example.org", "Hello\r\nBcc: other@example.org", "hello"},
		{"a@example.org", "Hi", "hello\u202e"},
		{"a@example.org", "Hi", strings.Repeat("x", 8001)},
	} {
		if d.valid() {
			t.Errorf("accepted invalid email to %q", d.To)
		}
	}
}

func TestEmailApproval(t *testing.T) {
	for _, mode := range []string{"yes", "no", "expired", "stopped", "revoked", "scheduled"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				registry := browse.NewConfirms()
				over := make(chan struct{})
				c := &browse.Caller{BotID: "a", ChatID: "b", RunDone: func() <-chan struct{} { return over }, Unattended: func() bool { return mode == "scheduled" }}
				d := emailDraft{"a@example.org", "Привет", "first\nsecond"}
				sent := 0
				var ids, statuses []string
				c.Note = func(kind string, fields map[string]any) {
					if kind == "extension_ui_request" && fields["method"] == "setStatus" {
						statuses = append(statuses, fields["statusText"].(string))
					}
					if kind != "browser_confirm" {
						return
					}
					id := fields["id"].(string)
					ids = append(ids, id)
					if fields["kind"] != "mail" || fields["recipient"] != d.To || fields["text"] != "To: a@example.org\nSubject: Привет\n\nfirst\nsecond" {
						t.Fatal("wrong preview")
					}
					switch mode {
					case "expired":
						return
					case "stopped":
						close(over)
						return
					case "scheduled":
						t.Fatal("prompted for unattended send")
					}
					if registry.Answer("a", "other", id, true) == nil {
						t.Fatal("wrong chat accepted")
					}
					if registry.Answer("a", "b", id, mode != "no") != nil {
						t.Fatal("answer rejected")
					}
					if registry.Answer("a", "b", id, true) == nil {
						t.Fatal("replay accepted")
					}
				}
				if !d.valid() {
					t.Fatal("invalid draft")
				}
				start := time.Now()
				attempt := func() {
					msg := approveEmail(t.Context(), registry, c, d, func() bool { return mode != "revoked" }, func(context.Context) error { sent++; return nil })
					if mode == "expired" && !strings.Contains(msg, "expired after two minutes") {
						t.Errorf("wrong timeout explanation: %s", msg)
					}
					if mode == "no" && !strings.Contains(msg, "declined") {
						t.Errorf("wrong decline explanation: %s", msg)
					}
					if mode != "scheduled" && (len(statuses) < 2 || !strings.Contains(statuses[len(statuses)-2], "reload") || statuses[len(statuses)-1] != "") {
						t.Errorf("missing approval status or cleanup: %v", statuses)
					}
				}
				attempt()
				if mode == "yes" {
					attempt()
					if len(ids) != 2 || ids[0] == ids[1] || sent != 2 {
						t.Fatal("each send requires its own approval")
					}
				} else if sent != 0 {
					t.Fatal("sent without approval")
				}
				if mode == "expired" && time.Since(start) < 2*time.Minute {
					t.Fatal("did not wait")
				}
				if len(registry.ListAll()) != 0 {
					t.Fatal("still pending")
				}
			})
		})
	}
}
