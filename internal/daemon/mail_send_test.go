package daemon

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/browse"
)

// submitDraft posts a draft to the tool route of an attended chat whose
// owner says no. It returns the answer to the bot and what the owner was
// shown, "" if nobody was asked.
func submitDraft(t *testing.T, body string) (reply, shown string) {
	t.Helper()
	dir := t.TempDir()
	store, bot, profile := testToolBot(t, dir)
	profile(`{"model":"openrouter/model","skills":["mail-send"]}`)
	t.Setenv("ASSISTANTS_MAIL_CONFIG", "{}")
	t.Setenv("ASSISTANTS_MAIL_SEND", "1")
	registry, over := browse.NewConfirms(), make(chan struct{})
	c := &browse.Caller{BotID: bot, ChatID: "b", RunDone: func() <-chan struct{} { return over }, Unattended: func() bool { return false }}
	c.Note = func(kind string, fields map[string]any) {
		if kind == "browser_confirm" {
			shown = fields["text"].(string)
			_ = registry.Answer(bot, "b", fields["id"].(string), false)
		}
	}
	svc := &browse.Service{Confirms: registry, Lookup: func(string) *browse.Caller { return c }}
	w := httptest.NewRecorder()
	(&tools{srv: &api.Server{Bots: store, Browser: svc}}).sendMail(w, httptest.NewRequest("POST", "/tools/mail_send", strings.NewReader(body)), "ticket")
	return w.Body.String(), shown
}

func draftJSON(t *testing.T, d emailDraft) string {
	t.Helper()
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEmailDraftAccepted(t *testing.T) {
	const to = "a@example.org"
	family := "\U0001f468\u200d\U0001f469\u200d\U0001f467"
	for name, c := range map[string]struct{ subject, body, shown string }{
		"tab":            {"Hi", "a\tb", "a\tb"},
		"CRLF":           {"Hi", "one\r\ntwo\r\n", "one\ntwo\n"},
		"family":         {"Hi " + family, family, family},
		"heart on fire":  {"Hi", "\u2764\ufe0f\u200d\U0001f525", "\u2764\ufe0f\u200d\U0001f525"},
		"skin tone":      {"Hi", "\U0001f469\U0001f3fd\u200d\U0001f4bb", "\U0001f469\U0001f3fd\u200d\U0001f4bb"},
		"Cyrillic":       {strings.Repeat("я", 200), "hello", "hello"},
		"longest escape": {"Hi", strings.Repeat("\r\n", 7999) + "x", strings.Repeat("\n", 7999) + "x"},
	} {
		t.Run(name, func(t *testing.T) {
			reply, shown := submitDraft(t, draftJSON(t, emailDraft{to, c.subject, c.body}))
			if want := "To: " + to + "\nSubject: " + c.subject + "\n\n" + c.shown; shown != want {
				t.Fatalf("the owner was shown %.200q, want %.200q; reply %s", shown, want, reply)
			}
		})
	}
}

func TestEmailDraftRefused(t *testing.T) {
	const to = "a@example.org"
	for name, c := range map[string]struct {
		draft emailDraft
		want  []string
	}{
		"two recipients":   {emailDraft{"a@example.org,b@example.org", "Hi", "hello"}, []string{"recipient (to)", "one bare"}},
		"header in to":     {emailDraft{"a@example.org\nBcc: other@example.org", "Hi", "hello"}, []string{"recipient (to)"}},
		"long to":          {emailDraft{strings.Repeat("a", 250) + "@example.org", "Hi", "hello"}, []string{"recipient (to)"}},
		"header":           {emailDraft{to, "Hello\r\nBcc: other@example.org", "hello"}, []string{"subject", "one line"}},
		"subject tab":      {emailDraft{to, "a\tb", "hello"}, []string{"subject", "U+0009"}},
		"empty subject":    {emailDraft{to, " ", "hello"}, []string{"subject", "empty"}},
		"long subject":     {emailDraft{to, strings.Repeat("я", 201), "hello"}, []string{"subject", "201 characters", "200"}},
		"empty body":       {emailDraft{to, "Hi", "\r\n\t"}, []string{"body", "empty"}},
		"long body":        {emailDraft{to, "Hi", strings.Repeat("x", 8001)}, []string{"body", "8001 bytes", "8000"}},
		"bidi":             {emailDraft{to, "Hi", "hello\u202e"}, []string{"body", "U+202E"}},
		"bidi subject":     {emailDraft{to, "Hi\u2066", "hello"}, []string{"subject", "U+2066"}},
		"zero width space": {emailDraft{to, "Hi", "a\u200bb"}, []string{"body", "U+200B"}},
		"line separator":   {emailDraft{to, "Hi", "a\u2028b"}, []string{"body", "U+2028"}},
		"lone CR":          {emailDraft{to, "Hi", "good\rbad"}, []string{"body", "U+000D"}},
		"escape":           {emailDraft{to, "Hi", "\x1b[31m"}, []string{"body", "U+001B"}},
		"joined letters":   {emailDraft{to, "Hi", "a\u200db"}, []string{"body", "U+200D"}},
		"joiner at start":  {emailDraft{to, "Hi", "\u200d\U0001f469"}, []string{"body", "U+200D"}},
		"joiner at end":    {emailDraft{to, "Hi", "\U0001f469\u200d"}, []string{"body", "U+200D"}},
		"two joiners":      {emailDraft{to, "Hi", "\U0001f469\u200d\u200d\U0001f469"}, []string{"body", "U+200D"}},
		"joined to letter": {emailDraft{to, "Hi", "\U0001f469\u200da"}, []string{"body", "U+200D"}},
	} {
		t.Run(name, func(t *testing.T) {
			reply, shown := submitDraft(t, draftJSON(t, c.draft))
			if shown != "" {
				t.Fatalf("the owner was asked about %q", shown)
			}
			for _, want := range append(c.want, "Email not sent.") {
				if !strings.Contains(reply, want) {
					t.Errorf("%q is missing in %s", want, reply)
				}
			}
		})
	}
	for name, body := range map[string]string{
		"not JSON": "bad", "unknown field": `{"to":"a@example.org","subject":"Hi","body":"x","bcc":"b@example.org"}`,
	} {
		if reply, shown := submitDraft(t, body); shown != "" || !strings.Contains(reply, "invalid email") {
			t.Errorf("%s: %s", name, reply)
		}
	}
	reply, shown := submitDraft(t, draftJSON(t, emailDraft{to, "Hi", strings.Repeat("x", 1<<17)}))
	if shown != "" || !strings.Contains(reply, "too long") || !strings.Contains(reply, "8000 bytes") {
		t.Errorf("far too long: %s", reply)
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
				if why := d.refusal(); why != "" {
					t.Fatal(why)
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
