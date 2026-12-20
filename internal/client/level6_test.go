package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The routes of the browser's questions and of the saved logins.
func TestConfirmationAndVaultRoutes(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.Path+" "+string(body))
		switch {
		case r.URL.Path == "/api/confirmations":
			io.WriteString(w, `{"confirmations":[{"id":"q2","kind":"submit","text":"all","bot_id":"b2","chat_id":"c2",
				"requests":[{"origin":"https://example.org","path":"/f","method":"POST","fields":[]}],"expires_at":"2026-12-19T10:02:00Z"}]}`)
		case strings.HasSuffix(r.URL.Path, "/confirmations"):
			io.WriteString(w, `{"confirmations":[{"id":"q1","kind":"submit","text":"t","requests":[{"origin":"https://ex\u001b[2Jample.org","path":"/f","method":"POST",
				"fields":[{"label":"Password","value":"••••••","masked":true}],"other_fields":["csrf"]}],"expires_at":"2026-12-19T10:02:00Z"}]}`)
		case strings.HasSuffix(r.URL.Path, "/confirmations/gone"):
			w.WriteHeader(404)
			io.WriteString(w, `{"error":"This question is not waiting any more.","code":"confirmation_gone"}`)
		case r.URL.Path == "/api/vault" && r.Method == "GET":
			io.WriteString(w, `{"entries":[{"id":"v1","label":"Gazette","origins":["https://gazette.example"],"username":"ada","totp":true,"updated":"2026-12-19T10:00:00Z"}]}`)
		case r.URL.Path == "/api/vault" && r.Method == "POST" && strings.Contains(string(body), "ftp"):
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"A site is an address like https://example.org.","code":"bad_request"}`)
		default:
			io.WriteString(w, `{"id":"v1","label":"Gazette","ok":true}`)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "t")
	all, err := c.AllConfirmations()
	if err != nil || len(all) != 1 || all[0].ID != "q2" || all[0].BotID != "b2" || all[0].ChatID != "c2" || all[0].Origin() != "https://example.org" {
		t.Fatalf("all confirmations: %+v %v", all, err)
	}
	list, err := c.Confirmations("b1", "c1")
	if err != nil || len(list) != 1 || list[0].Origin() != "https://ex[2Jample.org" || !list[0].Requests[0].Fields[0].Masked {
		t.Fatalf("confirmations: %+v %v", list, err)
	}
	if err := c.AnswerConfirmation("b1", "c1", "q1", true); err != nil {
		t.Error(err)
	}
	if err := c.AnswerConfirmation("b1", "c1", "gone", false); !IsConfirmationGone(err) {
		t.Errorf("a question that is gone: %v", err)
	}
	entries, err := c.Vault()
	if err != nil || len(entries) != 1 || entries[0].Label != "Gazette" || !entries[0].TOTP || entries[0].Updated.IsZero() {
		t.Fatalf("vault: %+v %v", entries, err)
	}
	label, sites, pw, bad := "Bank", []string{"https://bank.example"}, "s3cret", []string{"ftp://x"}
	totp := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if _, err := c.CreateVaultEntry(VaultChange{Label: &label, Origins: &sites, Password: &pw, TOTP: &totp}); err != nil {
		t.Error(err)
	}
	var refused *Error
	if _, err := c.CreateVaultEntry(VaultChange{Label: &label, Origins: &bad, Password: &pw}); err == nil || !asError(err, &refused) || refused.Message != "A site is an address like https://example.org." {
		t.Errorf("a refused site: %v", err)
	}
	// An edit sends only what is set: no password field keeps the stored one.
	if _, err := c.UpdateVaultEntry("v1", VaultChange{Label: &label}); err != nil {
		t.Error(err)
	}
	if _, err := c.UpdateVaultEntry("v1", VaultChange{TOTP: &totp}); err != nil {
		t.Error(err)
	}
	clear := ""
	if _, err := c.UpdateVaultEntry("v1", VaultChange{TOTP: &clear}); err != nil {
		t.Error(err)
	}
	if err := c.DeleteVaultEntry("v1"); err != nil {
		t.Error(err)
	}
	want := []string{"GET /api/confirmations ", "GET /api/bots/b1/chats/c1/confirmations ", `POST /api/bots/b1/chats/c1/confirmations/q1 {"answer":"yes"}`,
		`POST /api/bots/b1/chats/c1/confirmations/gone {"answer":"no"}`, "GET /api/vault ",
		`POST /api/vault {"label":"Bank","origins":["https://bank.example"],"password":"s3cret","totp_secret":"GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"}`,
		`POST /api/vault {"label":"Bank","origins":["ftp://x"],"password":"s3cret"}`,
		`PUT /api/vault/v1 {"label":"Bank"}`,
		`PUT /api/vault/v1 {"totp_secret":"GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"}`,
		`PUT /api/vault/v1 {"totp_secret":""}`, "DELETE /api/vault/v1 "}
	for i, w := range want {
		if i >= len(seen) || seen[i] != w {
			t.Errorf("request %d: got %q, want %q", i, seen, w)
		}
	}
}

func asError(err error, target **Error) bool {
	e, ok := err.(*Error)
	*target = e
	return ok
}

func TestConfirmationWordsAndCleaning(t *testing.T) {
	var submit, login Confirmation
	mustJSON(t, `{"id":"q1","kind":"submit","text":"The page wants…","requests":[
		{"origin":"https://a.example","path":"/x","method":"POST","fields":[{"label":"Na\nme","value":"A\u202edA"}],"files":["r.pdf"],"other_fields":["csrf","n"]},
		{"origin":"https://b.example","path":"/y","method":"POST","fields":[]}]}`, &submit)
	mustJSON(t, `{"id":"q2","kind":"login","text":"…","login":{"label":"Gazette","origin":"https://gazette.example","username":"ada"}}`, &login)
	submit, login = submit.Clean(), login.Clean()
	if submit.Title() != "Send this form?" || submit.YesLabel() != "Send" || submit.NoLabel() != "Don't send" || submit.Origin() != "https://a.example, https://b.example" {
		t.Errorf("submit: %q %q %q %q", submit.Title(), submit.YesLabel(), submit.NoLabel(), submit.Origin())
	}
	if login.Title() != "Sign in with a saved login?" || login.YesLabel() != "Sign in" || login.NoLabel() != "Don't sign in" || login.Origin() != "https://gazette.example" {
		t.Errorf("login: %q %q %q %q", login.Title(), login.YesLabel(), login.NoLabel(), login.Origin())
	}
	body := strings.Join(submit.Body(), "|")
	if body != "POST https://a.example/x|  Na me: AdA|  File: r.pdf|Also in the request, not typed by the browser: csrf, n|POST https://b.example/y" {
		t.Errorf("body = %q", body)
	}
	if got := strings.Join(login.Body(), "|"); got != "Saved login: Gazette|User name: ada" {
		t.Errorf("login body = %q", got)
	}
	outcomes := map[string][2]string{
		"yes":     {"You allowed sending to https://a.example, https://b.example.", "You allowed the saved login Gazette."},
		"no":      {"Not sent: you declined.", "Saved login not used: you declined."},
		"expired": {"Not sent: nobody answered in time.", "Saved login not used: nobody answered in time."},
		"aborted": {"Not sent: the run was stopped.", "Saved login not used: the run was stopped."},
	}
	for answer, want := range outcomes {
		if submit.Outcome(answer) != want[0] || login.Outcome(answer) != want[1] {
			t.Errorf("%s: %q, %q", answer, submit.Outcome(answer), login.Outcome(answer))
		}
	}
	// Without the structured form the server's text is the body.
	bare := Confirmation{Kind: "submit", Text: "line one\nline two\n"}
	if got := bare.Body(); len(got) != 2 || bare.Origin() != "an unknown site" {
		t.Errorf("bare: %q %q", got, bare.Origin())
	}
}

func mustJSON(t *testing.T, js string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(js), v); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserAndVaultAvailability(t *testing.T) {
	var none *Info
	old, off, on := &Info{API: 5}, &Info{API: 6, BrowserReason: "No browser pod is configured."}, &Info{API: 6, Browser: true, Vault: true}
	if none.BrowserOff() != "" || none.VaultOff() != "" || on.BrowserOff() != "" || on.VaultOff() != "" {
		t.Error("nothing known, or everything there: nothing is held against the server")
	}
	if !strings.Contains(old.BrowserOff(), "0.5.0") || !strings.Contains(old.VaultOff(), "0.5.0") {
		t.Errorf("old: %q %q", old.BrowserOff(), old.VaultOff())
	}
	if off.BrowserOff() != "No browser pod is configured." || off.VaultOff() != "This server keeps no saved logins." || (&Info{API: 6}).BrowserOff() != "This server has no browser." {
		t.Errorf("off: %q %q", off.BrowserOff(), off.VaultOff())
	}
	list := []VaultEntry{{ID: "v1", Label: "Gazette"}, {ID: "v2", Label: "gazette"}, {ID: "v3", Label: "Bank"}}
	if e, err := PickVaultEntry(list, "bank"); err != nil || e.ID != "v3" {
		t.Errorf("by label: %v %v", e, err)
	}
	if e, err := PickVaultEntry(list, "v2"); err != nil || e.ID != "v2" {
		t.Errorf("by id: %v %v", e, err)
	}
	if _, err := PickVaultEntry(list, "Gazette"); err == nil {
		t.Error("a label two entries share must be refused")
	}
	if _, err := PickVaultEntry(list, "nope"); err == nil {
		t.Error("an unknown label")
	}
	if SubmitLabel("") != "Ask every time" || SubmitLabel("allow-all") != "Allow everything" {
		t.Error("policy labels")
	}
}

func TestEmailConfirmation(t *testing.T) {
	c := Confirmation{Kind: "mail", Recipient: "a@example.org", Text: "Subject: Hello\n\nBody"}.Clean()
	if c.Title() != "Send this email?" || c.Origin() != "a@example.org" || len(c.Body()) != 3 || c.Body()[2] != "Body" {
		t.Fatal(c)
	}
}
