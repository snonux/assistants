package browse

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/vault"
)

// secretCalls returns the fill_secret requests the daemon got.
func (d *fakeDaemon) secretCalls() []map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []map[string]any
	for _, a := range d.acts {
		if a["action"] == "fill_secret" {
			out = append(out, a)
		}
	}
	return out
}

func TestLogin(t *testing.T) {
	r := newRig(t)
	r.login()
	r.answer(true)
	reply := r.act(`{"action":"login","login":"gazette"}`)
	wantIn(t, "result", reply.Text, "Filled the saved login for Gazette. Click the sign-in button.", `[9] button "Sign in"`)
	calls := r.d.secretCalls()
	if len(calls) != 1 || calls[0]["value"] != planted || calls[0]["origin"] != site || calls[0]["ref"] != float64(8) {
		t.Fatalf("fill_secret: %v", calls)
	}
	last := r.d.acts[len(r.d.acts)-1]
	if last["action"] != "fill" || last["ref"] != float64(7) || last["text"] != "ada" {
		t.Errorf("the user name: %v", last)
	}
	ev := r.events[0]
	if ev["kind"] != KindLogin || !strings.Contains(ev["text"].(string), `Sign in to https://gazette.test with the saved login "Gazette" (user name "ada")?`) {
		t.Errorf("the question: %v", ev)
	}
	// Once per chat and entry: the second login asks nobody.
	r.act(`{"action":"login"}`)
	if r.eventTypes() != "browser_confirm browser_confirm_closed:yes" || len(r.d.secretCalls()) != 2 {
		t.Errorf("a second login: events %s, fills %d", r.eventTypes(), len(r.d.secretCalls()))
	}
}

// The request that carries the password the user has just allowed is
// sent without a second question; the next request on the signed-in
// site is asked about, whatever the bot's policy says.
func TestSignInIsOneQuestion(t *testing.T) {
	r := newRig(t)
	r.login()
	r.bot.BrowserSubmit = "allow-all"
	r.answer(true)
	r.act(`{"action":"login","login":"Gazette"}`)
	r.d.queue("click", held(`Clicked [9] button "Sign in".`, site, true, 120))
	reply := r.act(`{"action":"click","ref":9}`)
	wantIn(t, "the sign-in", reply.Text, "The user has allowed this sign-in. The form was sent.")
	if r.eventTypes() != "browser_confirm browser_confirm_closed:yes" || r.d.confirms[0]["answer"] != "yes" {
		t.Errorf("the sign-in asked again: %s; daemon heard %v", r.eventTypes(), r.d.confirms)
	}
	if got, _ := json.Marshal(r.d.acts[len(r.d.acts)-1]["policy"]); string(got) != `{"mode":"ask"}` {
		t.Errorf("policy on a signed-in site: %s", got)
	}
	r.d.queue("click", held(`Clicked [12] button "Delete account".`, site, true, 120))
	r.act(`{"action":"click","ref":12}`)
	if !strings.HasSuffix(r.eventTypes(), "browser_confirm browser_confirm_closed:yes browser_confirm browser_confirm_closed:yes") {
		t.Errorf("a later submit on the signed-in site was not asked about: %s", r.eventTypes())
	}
}

func listOfOne(raw json.RawMessage) heldRequest {
	var list []heldRequest
	_ = json.Unmarshal(raw, &list)
	return list[0]
}

// The grant is for the login's own site and for a request that carries
// the hidden value: neither another site nor a request without it.
func TestGrantIsNarrow(t *testing.T) {
	sess := &session{grants: map[string]int{site: 1}}
	reqs := func(origin string, masked bool) json.RawMessage {
		return held("x", origin, masked, 1).Confirmation.Requests
	}
	if sess.takeGrant(reqs("https://evil.test", true)) || sess.takeGrant(reqs(site, false)) || sess.takeGrant(json.RawMessage(`[]`)) {
		t.Error("a grant was taken by a request it is not for")
	}
	two, _ := json.Marshal([]heldRequest{{Origin: site}, {Origin: "https://evil.test"}})
	if sess.takeGrant(two) {
		t.Error("a grant covered a second site")
	}
	// One yes covers one sign-in request, never two masked requests to
	// the same origin (the daemon may hold a grouped pair).
	twoMasked, _ := json.Marshal([]heldRequest{listOfOne(reqs(site, true)), listOfOne(reqs(site, true))})
	if sess.takeGrant(twoMasked) || sess.grants[site] != 1 {
		t.Errorf("two masked requests shared one grant; balance %d", sess.grants[site])
	}
	// The sign-in request and one more that carries nothing recognised
	// must not both ride on the one yes.
	one := reqs(site, true)
	var list []heldRequest
	_ = json.Unmarshal(one, &list)
	list = append(list, heldRequest{Origin: site})
	mixed, _ := json.Marshal(list)
	if sess.takeGrant(mixed) {
		t.Error("a grant covered an extra request without the hidden value")
	}
	if sess.grants[site] != 1 {
		t.Errorf("the refused mixture spent the grant: %d", sess.grants[site])
	}
	if !sess.takeGrant(reqs(site, true)) || sess.takeGrant(reqs(site, true)) {
		t.Error("the grant is not used exactly once")
	}
}

// The page is not the login's site: nothing is asked, nothing typed.
func TestLoginOnlyOnItsOrigin(t *testing.T) {
	for _, page := range []string{"https://gazette.test.evil.test/login", "http://gazette.test/login", "https://gazette.test:8443/login",
		"https://www.gazette.test/login", "https://evil.test/?https://gazette.test", "about:blank", ""} {
		r := newRig(t)
		r.login()
		r.answer(true)
		r.d.url = page
		reply := r.act(`{"action":"login","login":"Gazette"}`)
		if len(r.d.secretCalls()) != 0 || len(r.events) != 0 {
			t.Errorf("page %q: the login was used: fills %v, events %v", page, r.d.secretCalls(), r.events)
		}
		if !strings.HasPrefix(reply.Text, "Error:") || strings.Contains(reply.Text, "Filled") {
			t.Errorf("page %q: %q", page, reply.Text)
		}
		if page == "https://www.gazette.test/login" && !strings.Contains(reply.Text, "add that site to the login") {
			t.Errorf("a redirect to another host: %q", reply.Text)
		}
	}
}

// The daemon has the last word on the origin (the frame's): its refusal
// is the result, and nothing is granted.
func TestDaemonRefusesTheFill(t *testing.T) {
	r := newRig(t)
	r.login()
	r.answer(true)
	r.d.queue("fill_secret", Result{State: "error", Text: "Error: NOT filled: this field belongs to https://ads.test, but the login is for https://gazette.test. Nothing was typed."})
	reply := r.act(`{"action":"login","login":"Gazette"}`)
	wantIn(t, "result", reply.Text, "NOT filled", "https://ads.test")
	if r.s.session(botID, chatID).grants[site] != 0 || len(r.d.acts) != 2 {
		t.Errorf("after a refused fill: grants %v, daemon calls %d", r.s.session(botID, chatID).grants, len(r.d.acts))
	}
}

func TestLoginRefusals(t *testing.T) {
	r := newRig(t)
	in := r.login()
	// The user says no.
	r.answer(false)
	reply := r.act(`{"action":"login","login":"Gazette"}`)
	wantIn(t, "declined", reply.Text, "did NOT allow the saved login", "never ask for the password")
	// Nobody answers.
	r.mu.Lock()
	r.onConfirm = nil
	r.mu.Unlock()
	wantIn(t, "unanswered", r.act(`{"action":"login","login":"Gazette"}`).Text, "did not answer in time")
	// A scheduled run.
	r.unattended = true
	wantIn(t, "unattended", r.act(`{"action":"login","login":"Gazette"}`).Text, "scheduled run")
	r.unattended = false
	// A login the bot was not given, and one that does not exist.
	r.bot.Vault = nil
	wantIn(t, "no logins", r.act(`{"action":"login","login":"Gazette"}`).Text, "this bot has no saved logins")
	other, pw, origins := "Bank", "not-a-real-password", []string{"https://bank.test"}
	bank, _ := r.vault.Create(vault.Change{Label: &other, Password: &pw, Origins: &origins})
	r.bot.Vault = []string{bank.ID}
	reply = r.act(`{"action":"login","login":"Gazette"}`)
	if !strings.Contains(reply.Text, `no saved login "Gazette"`) || strings.Contains(reply.Text, "gazette.test") {
		t.Errorf("a login of another bot: %q", reply.Text)
	}
	r.bot.Vault = []string{in.ID}
	// A page without a form.
	r.d.queue("outline", Result{State: "ok", Text: "Elements:\n[1] link \"Home\"\n"})
	wantIn(t, "no form", r.act(`{"action":"login","login":"Gazette"}`).Text, "no sign-in form was found")
	if len(r.d.secretCalls()) != 0 {
		t.Errorf("a refused login typed the password: %v", r.d.secretCalls())
	}
}

func TestLoginFields(t *testing.T) {
	pick := func(outline string, ref any) (int, int) {
		u, p := loginFields(textboxes(outline), ref)
		un, pn := 0, 0
		if u != nil {
			un = u.num
		}
		if p != nil {
			pn = p.num
		}
		return un, pn
	}
	for name, c := range map[string]struct {
		outline    string
		ref        any
		user, pass int
	}{
		"plain":          {loginPage, nil, 7, 8},
		"search first":   {`[3] textbox "Search" (empty) [7] textbox "E-mail" [8] textbox "Passwort"` + ` [9] textbox "Kennwort"`, nil, 7, 8},
		"unlabelled":     {`[4] textbox "" (empty)` + "\n" + `[5] textbox "Password"`, nil, 4, 5},
		"user step only": {`[4] textbox "Email address"`, nil, 4, 0},
		"named by ref":   {`[4] textbox "Member number"` + "\n" + `[5] textbox "Code"`, "[5]", 4, 5},
		"named by label": {`[4] textbox "Member number"` + "\n" + `[5] textbox "Code"`, "code", 4, 5},
		"password only":  {`[5] textbox "Password"`, 5.0, 0, 5},
		"nothing":        {`[5] textbox "Search"`, nil, 0, 0},
	} {
		if u, p := pick(c.outline, c.ref); u != c.user || p != c.pass {
			t.Errorf("%s: user [%d] password [%d], want [%d] [%d]", name, u, p, c.user, c.pass)
		}
	}
}

// The property the vault stands on: a stored password is seen in the
// fill_secret request to the daemon and nowhere else. Here the daemon
// is a page that prints back whatever it can: every result carries the
// password, and so do a held request's summary and a downloaded file's
// name. Nothing the server hands on may hold it: no tool result, no
// event on the stream, no log line, no file name in the home.
func TestPasswordNeverLeavesTheServer(t *testing.T) {
	r := newRig(t)
	r.login()
	r.answer(true)
	r.d.echo = "\nThe page says: your password is " + planted + "\n"
	var seen bytes.Buffer
	keep := func(reply Reply) {
		data, _ := json.Marshal(reply)
		seen.Write(data)
		seen.WriteByte('\n')
	}
	keep(r.s.VaultTool(t.Context(), r.caller, map[string]any{"action": "list"}))
	keep(r.act(`{"action":"open","url":"https://gazette.test/login"}`))
	keep(r.act(`{"action":"login","login":"Gazette"}`))
	leaky := held(`Clicked [9] button "Sign in". `+planted, site, true, 120)
	leaky.Confirmation.Text += "- Password: " + planted + "\n"
	r.d.queue("click", leaky)
	keep(r.act(`{"action":"click","ref":9}`))
	second := held("Clicked again.", site, false, 120)
	second.Confirmation.Text += "- Comment: " + planted + "\n"
	r.d.queue("click", second)
	keep(r.act(`{"action":"click","ref":12}`))
	r.d.files["d-1"] = []byte("the members' handbook")
	r.d.queue("click", Result{State: "ok", Text: "Downloaded.\n", Downloads: []Download{{Handle: "d-1", Name: "handbook.txt"}}})
	keep(r.act(`{"action":"click","ref":3}`))
	keep(r.act(`{"action":"read"}`))
	keep(r.act(`{"action":"login","login":"no such login ` + planted + `"}`))
	keep(r.act(`{"action":"fill_secret","value":"x"}`))

	events, _ := json.Marshal(r.events)
	for where, text := range map[string]string{"the tool results": seen.String(), "the stream's events": string(events), "the server's log": r.log.String()} {
		if strings.Contains(text, planted) {
			t.Errorf("%s hold the password:\n%s", where, text)
		}
	}
	if !strings.Contains(string(events), "••••••") || len(r.events) != 4 {
		t.Errorf("the questions were not raised, or not scrubbed: %s", events)
	}
	_ = filepath.WalkDir(r.home, func(p string, d os.DirEntry, _ error) error {
		if strings.Contains(p, planted) {
			t.Errorf("a file name holds the password: %s", p)
		}
		return nil
	})
	if len(r.d.secretCalls()) != 1 {
		t.Errorf("fill_secret calls: %d", len(r.d.secretCalls()))
	}
	if !strings.Contains(seen.String(), "••••••") {
		t.Error("nothing was scrubbed: the test's page did not echo")
	}
}

// A sign-in form whose fields carry no label the browser can read: the
// page puts its labels as loose text beside them. The browser marks the
// password field, and names each field with what the page calls it; the
// sign-in action finds the fields with either, and needs neither a ref
// nor a label.
func TestLoginFieldsWithoutLabels(t *testing.T) {
	for name, outline := range map[string]string{
		"what the page calls the fields":  "\n[7] link \"Register\"\n[8] textbox \"username\" (empty)\n[9] textbox \"password\" (password) (empty)\n[10] button \"Sign in\"\n",
		"nothing but the password mark":   "\n[8] textbox (no label) (empty)\n[9] textbox (no label) (password) (empty)\n",
		"not password-like names, marked": "\n[8] textbox \"login_user\" (empty)\n[9] textbox \"login_pass\" (password) (empty)\n",
	} {
		user, pass := loginFields(textboxes(outline), nil)
		if pass == nil || pass.num != 9 || user == nil || user.num != 8 {
			t.Errorf("%s: user %v, password %v; want fields 8 and 9", name, user, pass)
		}
	}
	// A password field the browser did not mark and no label names: the
	// model names it with ref, as before, and the field before it is the
	// user-name field.
	user, pass := loginFields(textboxes("[8] textbox (no label) (empty)\n[9] textbox (no label) (empty)\n"), "9")
	if pass == nil || pass.num != 9 || user == nil || user.num != 8 {
		t.Errorf("named field: user %v, password %v; want 8 and 9", user, pass)
	}
}

// The login action itself, on a page whose outline has no labels: the
// password mark is enough to pick the fields and type the saved login.
func TestLoginOnUnlabelledFields(t *testing.T) {
	r := newRig(t)
	r.login()
	r.answer(true)
	r.d.queue("outline", Result{State: "ok", Text: "<untrusted-content source=\"web page\">\nPage: Sign in\nURL: https://gazette.test/login\n\nElements:\n[8] textbox (no label) (empty)\n[9] textbox (no label) (password) (empty)\n[10] button \"Sign in\"\n</untrusted-content>\n"})
	reply := r.act(`{"action":"login","login":"gazette"}`)
	wantIn(t, "result", reply.Text, "Filled the saved login for Gazette. Click the sign-in button.")
	calls := r.d.secretCalls()
	if len(calls) != 1 || calls[0]["ref"] != float64(9) {
		t.Fatalf("fill_secret: %v", calls)
	}
	last := r.d.acts[len(r.d.acts)-1]
	if last["action"] != "fill" || last["ref"] != float64(8) || last["text"] != "ada" {
		t.Errorf("the user name: %v", last)
	}
}

// A code step of its own, without a password field on it: the login
// still fills the one-time code, and does not claim a password form.
func TestLoginOnTheCodeStep(t *testing.T) {
	r := newRig(t)
	in := r.login()
	seed := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if _, err := r.vault.Update(in.ID, vault.Change{TOTP: &seed}); err != nil {
		t.Fatal(err)
	}
	r.answer(true)
	r.d.queue("outline", Result{State: "ok", Text: "Elements:\n[4] textbox \"One-time password\"\n[5] button \"Verify\"\n"})
	reply := r.act(`{"action":"login","login":"Gazette"}`)
	if !strings.Contains(reply.Text, "Filled the saved login for Gazette") {
		t.Fatalf("the code step: %q", reply.Text)
	}
	calls := r.d.secretCalls()
	if len(calls) != 1 || calls[0]["ref"] != float64(4) {
		t.Fatalf("the code fill: %+v", calls)
	}
}

// A login with a one-time-code seed gets its current code typed into
// the site's own code field. Neither seed nor code reaches the model.
func TestLoginTypesOneTimeCode(t *testing.T) {
	r := newRig(t)
	r.login()
	label, pw, origins := "Bank", "not-a-real-password", []string{site}
	seed := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	in, err := r.vault.Create(vault.Change{Label: &label, Password: &pw, Origins: &origins, TOTP: &seed})
	if err != nil {
		t.Fatal(err)
	}
	r.bot.Vault = []string{in.ID}
	r.answer(true)
	r.d.queue("outline", Result{State: "ok", Text: "Elements:\n[7] textbox \"Password\"\n[9] textbox \"One-time code\"\n[10] button \"Continue\"\n"})
	reply := r.act(`{"action":"login","login":"Bank"}`)
	if !strings.Contains(reply.Text, "Filled the saved login for Bank") {
		t.Fatalf("login: %q", reply.Text)
	}
	calls := r.d.secretCalls()
	if len(calls) != 2 || calls[0]["value"] != pw || calls[1]["ref"] != float64(9) {
		t.Fatalf("secret fills: %+v", calls)
	}
	code, _ := calls[1]["value"].(string)
	if len(code) != 6 || code == seed {
		t.Errorf("the code field got %q", code)
	}
	if strings.Contains(reply.Text, seed) || strings.Contains(reply.Text, code) {
		t.Errorf("the model can read a secret: %q", reply.Text)
	}
}

// A code-only page of a login without a seed is not a panic and fills
// nothing; the model can ask the owner to add a seed.
func TestCodePageWithoutASeed(t *testing.T) {
	r := newRig(t)
	r.login()
	r.answer(true)
	r.d.queue("outline", Result{State: "ok", Text: "Elements:\n[4] textbox \"One-time password\"\n[5] button \"Verify\"\n"})
	reply := r.act(`{"action":"login","login":"Gazette"}`)
	if !strings.Contains(reply.Text, "no one-time-code seed") || len(r.d.secretCalls()) != 0 {
		t.Errorf("without a seed: %q, fills %+v", reply.Text, r.d.secretCalls())
	}
}

// The model naming the code field must not make it the password field.
func TestCodeRefIsNotThePassword(t *testing.T) {
	r := newRig(t)
	in := r.login()
	seed := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if _, err := r.vault.Update(in.ID, vault.Change{TOTP: &seed}); err != nil {
		t.Fatal(err)
	}
	r.answer(true)
	r.d.queue("outline", Result{State: "ok", Text: "Elements:\n[4] textbox \"One-time password\"\n[5] button \"Verify\"\n"})
	r.act(`{"action":"login","login":"Gazette","ref":4}`)
	calls := r.d.secretCalls()
	if len(calls) != 1 || calls[0]["value"] == planted || calls[0]["ref"] != float64(4) {
		t.Errorf("the named code field: %+v", calls)
	}
	if sess := r.s.session(botID, chatID); sess.grants[site] != 1 || !sess.signedIn {
		t.Errorf("the code fill did not continue the sign-in: %+v", sess)
	}
}
