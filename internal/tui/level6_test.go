package tui

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/sessions"
)

// Tests of API level 6 in the terminal client: the card of what the
// bot's browser asks before it sends, the saved logins (/vault), and
// the browser rows of the bot form.

// fakeLevel6 is the server's side of it.
type fakeLevel6 struct {
	mu6          sync.Mutex
	confirms     map[string][]client.Confirmation // by chat: what the list route answers
	answered     []string                         // "chat/id=yes"
	answerErr    error
	vault        []client.VaultEntry
	vaultMade    []client.VaultChange
	vaultChanged []client.VaultChange
	vaultGone    []string
	vaultErr     error
}

func (f *fakeLevel6) Confirmations(_, chat string) ([]client.Confirmation, error) {
	f.mu6.Lock()
	defer f.mu6.Unlock()
	return f.confirms[chat], nil
}

func (f *fakeLevel6) AnswerConfirmation(_, chat, id string, yes bool) error {
	f.mu6.Lock()
	defer f.mu6.Unlock()
	if f.answerErr != nil {
		return f.answerErr
	}
	f.answered = append(f.answered, chat+"/"+id+"="+map[bool]string{true: "yes", false: "no"}[yes])
	return nil
}

func (f *fakeLevel6) Vault() ([]client.VaultEntry, error) {
	f.mu6.Lock()
	defer f.mu6.Unlock()
	return slices.Clone(f.vault), nil
}

func (f *fakeLevel6) CreateVaultEntry(c client.VaultChange) (*client.VaultEntry, error) {
	f.mu6.Lock()
	defer f.mu6.Unlock()
	if f.vaultErr != nil {
		return nil, f.vaultErr
	}
	f.vaultMade = append(f.vaultMade, c)
	e := client.VaultEntry{ID: "v-new-0001", Label: *c.Label, Origins: *c.Origins, Username: *c.Username, TOTP: c.TOTP != nil && *c.TOTP != ""}
	f.vault = append(f.vault, e)
	return &e, nil
}

func (f *fakeLevel6) UpdateVaultEntry(id string, c client.VaultChange) (*client.VaultEntry, error) {
	f.mu6.Lock()
	defer f.mu6.Unlock()
	if f.vaultErr != nil {
		return nil, f.vaultErr
	}
	f.vaultChanged = append(f.vaultChanged, c)
	for i := range f.vault {
		if f.vault[i].ID == id {
			if c.Label != nil {
				f.vault[i].Label = *c.Label
			}
			if c.TOTP != nil {
				f.vault[i].TOTP = *c.TOTP != ""
			}
			return &f.vault[i], nil
		}
	}
	return nil, &client.Error{Status: 404, Message: "Not found. It may have been deleted."}
}

func (f *fakeLevel6) DeleteVaultEntry(id string) error {
	f.mu6.Lock()
	defer f.mu6.Unlock()
	f.vaultGone = append(f.vaultGone, id)
	f.vault = slices.DeleteFunc(f.vault, func(e client.VaultEntry) bool { return e.ID == id })
	return nil
}

// level6 makes the fake server one with a browser and a vault.
func (d *driver) level6() {
	info := &client.Info{API: 6, Shares: true, Browser: true, Vault: true}
	d.be.info = info
	d.send(infoMsg{info: info})
}

// later moves the driver's clock on: past the moment in which a new
// question takes no letter for an answer.
func (d *driver) later(by time.Duration) {
	now := d.m.now().Add(by)
	d.m.now = func() time.Time { return now }
}

const submitEvent = `{"type":"browser_confirm","id":"q1","kind":"submit",
 "text":"The page wants to send this to https://example.org/form (POST):\n- Name: Ada\n",
 "requests":[{"origin":"https://example.org","path":"/form","method":"POST",
   "fields":[{"label":"Na\u001b[31mme","value":"Ada"},{"label":"Password","value":"••••••","masked":true}],
   "files":["report.pdf"],"other_fields":["csrf","newsletter"]}],
 "expires_at":"1970-01-01T00:18:30Z","expires_in_seconds":110}`

func (d *driver) answered() []string {
	d.be.mu6.Lock()
	defer d.be.mu6.Unlock()
	return slices.Clone(d.be.answered)
}

func TestBrowserQuestionIsACardAboveTheMessageBox(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level6()
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, submitEvent)
	d.wantView("Send this form?", "To: https://example.org", "POST /form", "Na[31mme: Ada", "Password: ••••••", "File: report.pdf",
		"Also in the request, not typed by the browser: csrf, newsletter", "1:50 left", "y Send", "n or Esc Don't send", "Enter does not answer")
	if strings.Contains(d.view(), "\x1b[31m") {
		t.Error("an escape sequence of the page reached the screen")
	}
	// The card stands right above the rule of the message box, and an
	// overlay or a notice opens above it, never over it.
	d.key("ctrl+k")
	d.wantView("switch ", "Send this form?", "To: https://example.org")
	rows := strings.Split(d.view(), "\n")
	card := slices.IndexFunc(rows, func(r string) bool { return strings.Contains(r, "Enter does not answer") })
	if card < 0 || !strings.Contains(rows[card+1], "───") {
		t.Errorf("the card is not right above the message box:\n%s", d.view())
	}
	d.key("esc") // closes the list, not the question
	d.wantView("Send this form?")
	if got := d.answered(); len(got) != 0 {
		t.Fatalf("Esc on a list answered the question: %v", got)
	}
}

func TestBrowserQuestionNeedsAnExplicitYes(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level6()
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, submitEvent)
	d.key("y") // typed as the card appeared: part of a word, not an answer
	d.later(2 * time.Second)
	d.key("enter")
	d.wantView("Enter does not answer")
	d.typeText("ok ")
	d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("yes"), Paste: true})
	if got := d.answered(); len(got) != 0 {
		t.Fatalf("answered without a y: %v", got)
	}
	if d.m.ta.Value() != "" {
		t.Errorf("typing went into the message box while the question waited: %q", d.m.ta.Value())
	}
	d.key("y")
	if got := d.answered(); len(got) != 1 || got[0] != "c1/q1=yes" {
		t.Fatalf("answered = %v", got)
	}
	d.wantNotView("Send this form?")
	d.wantView("You allowed sending to https://example.org.")
	// The closing event of the same question adds no second line.
	d.event(8, `{"type":"browser_confirm_closed","id":"q1","answer":"yes"}`)
	if n := strings.Count(d.view(), "You allowed sending"); n != 1 {
		t.Errorf("the outcome is on screen %d times", n)
	}
}

func TestBrowserQuestionDeclinedExpiredAndGone(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level6()
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, submitEvent)
	d.later(2 * time.Second)
	d.key("n")
	if got := d.answered(); len(got) != 1 || got[0] != "c1/q1=no" {
		t.Fatalf("answered = %v", got)
	}
	d.wantView("Not sent: you declined.")

	// A saved login, declined with Esc at once: the safe answer needs
	// no waiting, and it does not stop the run.
	d.event(8, `{"type":"browser_confirm","id":"q2","kind":"login","text":"…","login":{"label":"Gazette","origin":"https://gazette.example","username":"ada"},"expires_at":"1970-01-01T00:18:30Z"}`)
	d.wantView("Sign in with a saved login?", "To: https://gazette.example", "Saved login: Gazette", "User name: ada", "y Sign in", "Don't sign in")
	d.key("esc")
	if got := d.answered(); len(got) != 2 || got[1] != "c1/q2=no" || d.be.conn.aborts != 0 {
		t.Fatalf("answered = %v, aborts = %d", got, d.be.conn.aborts)
	}
	d.wantView("Saved login not used: you declined.")

	// Nobody answered: the server closes it.
	d.event(9, strings.Replace(submitEvent, `"q1"`, `"q3"`, 1))
	d.event(10, `{"type":"browser_confirm_closed","id":"q3","answer":"expired"}`)
	d.wantNotView("Send this form?")
	d.wantView("Not sent: nobody answered in time.")

	// Another client was faster: 404 confirmation_gone.
	d.event(11, strings.Replace(submitEvent, `"q1"`, `"q4"`, 1))
	d.later(2 * time.Second)
	d.be.answerErr = &client.Error{Status: 404, Code: "confirmation_gone", Message: "This question is not waiting any more."}
	d.key("y")
	d.wantNotView("Send this form?")
	d.wantView(client.ConfirmGone)

	// A failure that is not an answer leaves the question standing.
	d.event(12, strings.Replace(submitEvent, `"q1"`, `"q5"`, 1))
	d.later(2 * time.Second)
	d.be.answerErr = &client.Error{Status: 502, Message: "bad gateway"}
	d.key("y")
	d.wantView("Send this form?", "The answer was not sent: bad gateway")
	d.event(13, `{"type":"browser_confirm_closed","id":"q5","answer":"aborted"}`)
	d.wantView("Not sent: the run was stopped.")
}

func TestBrowserQuestionsAreAskedOneAfterTheOther(t *testing.T) {
	d := newDriver(t, 100)
	d.open()
	d.level6()
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, submitEvent)
	d.event(8, strings.NewReplacer(`"q1"`, `"q2"`, "https://example.org", "https://second.example").Replace(submitEvent))
	d.event(9, submitEvent) // the same question again (a replay): once
	d.wantView("To: https://example.org", "1 more waiting")
	d.wantNotView("second.example")
	d.later(2 * time.Second)
	d.key("y")
	d.wantView("To: https://second.example")
	d.wantNotView("more waiting")
	d.key("y") // the second one has its own moment of grace
	if got := d.answered(); len(got) != 1 {
		t.Fatalf("the y of the first question answered the second: %v", got)
	}
	d.later(2 * time.Second)
	d.key("n")
	if got := d.answered(); len(got) != 2 || got[1] != "c1/q2=no" {
		t.Fatalf("answered = %v", got)
	}
}

func TestChatOpenedLaterShowsTheWaitingQuestion(t *testing.T) {
	d := newDriver(t, 130)
	d.level6()
	waits := client.Confirmation{ID: "q9", Kind: "submit", Requests: []client.ConfirmRequest{{Origin: "https://example.org", Path: "/buy", Method: "POST"}}}
	d.be.confirms = map[string][]client.Confirmation{"c1": {waits}, "c2": {waits}}
	d.be.chats["b1"][1].Running = true // c2 answers, and its browser asks
	d.open()
	d.wantView("Send this form?", "To: https://example.org", "POST /buy")
	// The other chat that waits is marked in the list; the open one is not.
	if n := strings.Count(d.view(), client.WaitingForYou); n != 1 {
		t.Errorf("%d marks, want one (for c2):\n%s", n, d.view())
	}
	// Leaving the chat with its question open marks it too.
	d.send(d.m.openChat("b2", "g1"))
	d.wantNotView("Send this form?")
	if !d.m.waiting["c1"] {
		t.Error("the chat that was left with a question is not marked")
	}
	d.send(chatsMsg{bot: "b1", chats: []client.ChatInfo{{Info: sessions.Info{ID: "c1"}}}})
	if d.m.waiting["c1"] {
		t.Error("a chat that no longer answers still counts as waiting")
	}
}

func TestVaultListsCreatesEditsAndDeletes(t *testing.T) {
	d := newDriver(t, 120)
	d.open()
	d.level6()
	d.be.vault = []client.VaultEntry{{ID: "v-0001-aaaa", Label: "Gazette", Origins: []string{"https://gazette.example"}, Username: "ada", Updated: time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)}}
	d.be.bots[0].Vault = []string{"v-0001-aaaa"}
	d.send(botsMsg{bots: d.be.bots})
	d.command("/logins")
	d.wantView("Saved logins", "+ New saved login", "Gazette", "https://gazette.example · ada · changed 19 Dec 2026")

	// A new one: the password is typed hidden and goes with Save.
	d.key("enter")
	d.wantView("New saved login", "label, sites and password are needed")
	for _, step := range []struct{ row, text string }{{"label", "Bank"}, {"origins", "https://bank.example/login"}, {"username", "ada"}, {"password", "s3cret-pw"}, {"totp", "ABCDEFGHIJKLMNOP"}} {
		for range d.m.pick.sel - slices.Index(vaultRows, step.row) {
			d.key("up")
		}
		for range slices.Index(vaultRows, step.row) - d.m.pick.sel {
			d.key("down")
		}
		d.key("enter")
		d.typeText(step.text)
		if strings.Contains(d.view(), "s3cret-pw") {
			t.Fatal("the password is shown while it is typed")
		}
		d.key("enter")
	}
	d.wantView("typed · sent with Save")
	d.wantNotView("s3cret-pw")
	for range 5 {
		d.key("down")
	}
	d.key("enter")
	if len(d.be.vaultMade) != 1 || *d.be.vaultMade[0].Password != "s3cret-pw" || *d.be.vaultMade[0].Label != "Bank" || (*d.be.vaultMade[0].Origins)[0] != "https://bank.example/login" || d.be.vaultMade[0].TOTP == nil || *d.be.vaultMade[0].TOTP != "ABCDEFGHIJKLMNOP" {
		t.Fatalf("created = %+v", d.be.vaultMade)
	}
	if d.m.vaultNew != nil {
		t.Error("the draft, and its password, were kept after the save")
	}
	d.wantView("Saved the login Bank")

	// Editing: an empty password keeps the stored one and sends nothing.
	d.key("down") // Gazette
	d.key("enter")
	d.wantView("Saved login Gazette", "stored · Enter replaces it")
	for range 3 {
		d.key("down")
	}
	d.key("enter")
	d.wantView("empty keeps the stored one")
	d.key("enter")
	if len(d.be.vaultChanged) != 0 {
		t.Fatalf("an empty password was sent: %+v", d.be.vaultChanged)
	}
	d.wantView("The stored password was kept.")
	d.key("enter")
	d.typeText("new-pw")
	d.key("enter")
	if len(d.be.vaultChanged) != 1 || *d.be.vaultChanged[0].Password != "new-pw" || d.be.vaultChanged[0].Label != nil {
		t.Fatalf("changed = %+v", d.be.vaultChanged)
	}

	// Deleting says which bots lose it, and Enter is not a yes.
	for range 3 {
		d.key("down")
	}
	d.key("enter")
	d.wantView("Delete the saved login Gazette?", "These bots lose it: Ada.")
	d.key("enter")
	if len(d.be.vaultGone) != 0 {
		t.Fatal("Enter deleted the login")
	}
	d.command("/vault")
	d.key("down")
	d.key("ctrl+d")
	d.key("y")
	if len(d.be.vaultGone) != 1 || d.be.vaultGone[0] != "v-0001-aaaa" {
		t.Fatalf("deleted = %v", d.be.vaultGone)
	}
}

func TestVaultOneTimeCodeIsConfiguredWithoutShowingSeed(t *testing.T) {
	d := newDriver(t, 120)
	d.open()
	d.level6()
	d.be.vault = []client.VaultEntry{{ID: "v1", Label: "Gazette", Origins: []string{"https://example.org"}, TOTP: true}}
	d.command("/vault")
	d.wantView("One-time code configured")
	d.key("down")
	d.key("enter")
	d.m.pick.sel = slices.Index(vaultRows, "totp")
	d.key("enter")
	d.key("enter")
	if len(d.be.vaultChanged) != 0 {
		t.Fatal("blank input changed the stored seed")
	}
	d.key("enter")
	d.typeText("ABCDEFGHIJKLMNOP")
	d.wantNotView("ABCDEFGHIJKLMNOP")
	d.key("enter")
	if len(d.be.vaultChanged) != 1 || d.be.vaultChanged[0].TOTP == nil || *d.be.vaultChanged[0].TOTP != "ABCDEFGHIJKLMNOP" {
		t.Fatal("replacement setup key was not sent")
	}
	d.m.pick.sel = len(vaultRows)
	d.key("enter")
	d.wantView("Remove one-time code for Gazette?")
	d.key("y")
	if len(d.be.vaultChanged) != 2 || d.be.vaultChanged[1].TOTP == nil || *d.be.vaultChanged[1].TOTP != "" {
		t.Fatal("explicit clear did not send an empty seed")
	}
}

func TestVaultShowsTheServersRefusalAndAsksAboutHTTP(t *testing.T) {
	d := newDriver(t, 120)
	d.open()
	d.level6()
	d.command("/vault")
	d.key("enter")
	d.m.vaultNew.label, d.m.vaultNew.password = "Bank", "pw"
	d.showDraftRow("origins")
	d.typeText("http://bank.example")
	d.key("enter")
	d.wantView("http://bank.example is not https. Save it anyway?", "without encryption")
	d.key("enter") // not a yes
	if d.m.vaultNew.origins != nil {
		t.Fatal("Enter took the http site")
	}
	d.m.vaultNew.origins = []string{"ftp://x"}
	d.be.vaultErr = &client.Error{Status: 400, Message: "A site is an address like https://example.org."}
	d.showDraftRow("save")
	d.wantView("New saved login", "A site is an address like https://example.org.", "not set")
	if d.m.vaultNew == nil || d.m.vaultNew.password != "" {
		t.Error("after a refusal the form is back, without the typed password")
	}
}

// showDraftRow opens the form of the new login and presses Enter on a row.
func (d *driver) showDraftRow(field string) {
	d.t.Helper()
	row := slices.Index(vaultRows, field)
	if field == "save" {
		row = len(vaultRows)
	}
	d.m.showVaultDraft(row)
	d.key("enter")
}

func TestVaultAndBrowserSayWhyTheyAreOff(t *testing.T) {
	d := newDriver(t, 120)
	d.open()
	d.level5()
	d.command("/vault")
	d.wantView("The server is too old for this (it needs assistants 0.5.0 or newer).")
	d.command("/browser on")
	d.wantView("The server is too old for this (it needs assistants 0.5.0 or newer).")
	if len(d.be.patches) != 0 {
		t.Fatal("an old server was sent the browser switch")
	}
	d.command("/settings")
	d.wantView("Browser", "unavailable: the server is older than 0.5.0: it has no browser")
	d.m.closeOverlay()

	info := &client.Info{API: 6, BrowserReason: "The browser pod does not answer."}
	d.be.info = info
	d.send(infoMsg{info: info})
	d.command("/vault")
	d.wantView("This server keeps no saved logins.")
	d.command("/browser")
	d.wantView("The browser pod does not answer.")
	d.typeText("/brow")
	d.wantView("/browser", "unavailable: The browser pod does not answer.")
	d.m.ta.SetValue("")
	d.typeText("/vaul")
	d.wantView("unavailable: This server keeps no saved logins.")
}

func TestBotFormHasTheBrowserRows(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level6()
	d.be.skills = map[string]string{"browse": "# browse", "vault": "# vault", "cooking": "# cooking"}
	d.be.bots[0].Skills = []string{"browse", "cooking"}
	d.be.vault = []client.VaultEntry{{ID: "v-0001-aaaa", Label: "Gazette", Origins: []string{"https://gazette.example"}}}
	d.send(botsMsg{bots: d.be.bots})
	d.command("/browser")
	d.wantView("Edit Ada", "Browser", "Browser sends", "Allowed domains", "Saved logins", "unavailable: "+textBrowserFirst)
	if it := d.m.pick.items[d.m.pick.sel]; it.value != "browser" {
		t.Fatalf("/browser opened the form on %q", it.value)
	}
	skills := d.m.pick.items[slices.Index(formRows, "skills")]
	if skills.desc != "cooking" {
		t.Errorf("the skills row shows %q: browse is implied by the switch", skills.desc)
	}
	d.key("enter") // the switch
	if len(d.be.patches) != 1 || d.be.patches[0]["browser"] != true {
		t.Fatalf("patches = %v", d.be.patches)
	}
	d.be.bots[0].Browser = true
	d.send(botsMsg{bots: d.be.bots})
	d.m.openBotForm("b1", slices.Index(formRows, "browser_submit"))
	d.key("enter")
	d.wantView("Ask every time", "Allow the listed domains", "Allow everything", client.AllowAllWarning)
	d.key("down")
	d.key("down")
	d.key("enter")
	if got := d.be.patches[len(d.be.patches)-1]["browser_submit"]; got != "allow-all" {
		t.Fatalf("browser_submit = %v", got)
	}
	d.m.openBotForm("b1", slices.Index(formRows, "browser_domains"))
	d.key("enter")
	d.typeText("example.org, shop.example")
	d.key("enter")
	if got := d.be.patches[len(d.be.patches)-1]["browser_domains"].([]string); len(got) != 2 || got[1] != "shop.example" {
		t.Fatalf("browser_domains = %v", got)
	}
	d.m.openBotForm("b1", slices.Index(formRows, "vault"))
	d.key("enter")
	d.wantView("Saved logins Ada may use", "Gazette", "https://gazette.example")
	d.key("enter")
	if got := d.be.patches[len(d.be.patches)-1]["vault"].([]string); len(got) != 1 || got[0] != "v-0001-aaaa" {
		t.Fatalf("vault = %v", got)
	}
	// The list of skills offers neither of the implied two.
	d.m.openBotForm("b1", slices.Index(formRows, "skills"))
	d.key("enter")
	d.wantView("cooking")
	for _, it := range d.m.pick.items {
		if it.value == "browse" || it.value == "vault" {
			t.Errorf("the skills list offers %s", it.value)
		}
	}
}

func TestBrowserSwitchByCommandAndInTheNewBotForm(t *testing.T) {
	d := newDriver(t, 130)
	d.open()
	d.level6()
	d.command("/browser on")
	if len(d.be.patches) != 1 || d.be.patches[0]["browser"] != true {
		t.Fatalf("patches = %v", d.be.patches)
	}
	d.wantView("Ada's browser is on.")
	d.command("/browser maybe")
	d.wantView("usage: /browser [on|off]")
	// A new bot: the rows change the draft, and the create sends them.
	d.command("/bot new Scout")
	d.m.openBotForm("", slices.Index(formRows, "browser"))
	d.key("enter")
	if !d.m.draft.bot.Browser {
		t.Fatal("the draft has no browser after the switch")
	}
	d.formRow("create")
	if len(d.be.madeBots) != 1 || !d.be.madeBots[0].Browser {
		t.Fatalf("created = %+v", d.be.madeBots)
	}
}

func TestBrowserToolLabels(t *testing.T) {
	cases := []struct{ args, want string }{
		{`{"action":"open","url":"https://example.org/news?x=1"}`, "Browser: open example.org/news"},
		{`{"action":"read"}`, "Browser: read the page"},
		{`{"action":"outline"}`, "Browser: list the elements"},
		{`{"action":"find","text":"price"}`, "Browser: find 'price'"},
		{`{"action":"click","ref":"Sign in"}`, "Browser: click 'Sign in'"},
		{`{"action":"click","ref":7}`, "Browser: click 7"},
		{`{"action":"fill","fields":{"Name":"Ada","Email":"a@b.c","Copy":true}}`, "Browser: fill 3 fields"},
		{`{"action":"fill","ref":"Name","text":"Ada"}`, "Browser: fill 'Name'"},
		{`{"action":"back"}`, "Browser: go back"},
		{`{"action":"screenshot"}`, "Browser: take a screenshot"},
		{`{"action":"login","login":"Gazette"}`, "Browser: sign in with the saved login 'Gazette'"},
		{`{"action":"dance"}`, "Browser: browser dance"},
	}
	for _, c := range cases {
		if got := ToolLabel("browser", []byte(c.args)); got != c.want {
			t.Errorf("%s: %q, want %q", c.args, got, c.want)
		}
	}
	if got := ToolLabel("browser", []byte(`{"action":"fill","fields":{"Password":"hunter2"}}`)); strings.Contains(got, "hunter2") {
		t.Errorf("a typed value is in the label: %q", got)
	}
}

func TestBrowserResultsShowDownloadsAndScreenshots(t *testing.T) {
	d := newDriver(t, 110)
	d.open()
	d.level6()
	d.event(6, `{"type":"agent_start"}`)
	d.event(7, `{"type":"extension_ui_request","id":"s1","method":"setStatus","statusKey":"assistants","statusText":"Browser: opening example.org…"}`)
	d.event(8, `{"type":"tool_execution_start","toolCallId":"t1","toolName":"browser","args":{"action":"screenshot"}}`)
	d.wantView("Browser: opening example.org…")
	d.event(9, `{"type":"tool_execution_end","toolCallId":"t1","toolName":"browser","result":{"content":[{"type":"text","text":"RAW PAGE TEXT"}],
		"details":{"images":[{"path":"bots/b1/browser/screenshots/shot.png","name":"shot.png"}],"files":[{"path":"bots/b1/browser/downloads/report.pdf","name":"report.pdf"}]}}}`)
	d.event(10, `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Done."}],"stopReason":"stop"}}`)
	d.event(11, `{"type":"agent_settled"}`)
	d.wantView("Browser: take a screenshot", "shot.png", "report.pdf")
	d.wantNotView("RAW PAGE TEXT") // the raw result stays folded until Ctrl-O
}
