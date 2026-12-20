package client

import (
	"errors"
	"net/url"
	"strings"
	"time"
)

// What level 6 of the API added (docs/API.md, "Browser and vault"): a
// headless browser for a bot, the questions it asks before it sends
// something (confirmations), and the vault of saved logins. A client
// asks Info().Supports(6) first: an older server ignores the bot's
// fields without a word and has none of the routes.

// ErrTooOld6 is ErrTooOld for what came with level 6.
var ErrTooOld6 = errors.New("the server is too old for this (it needs assistants 0.5.0 or newer)")

// BrowserOff is why no bot can be given a browser on this server, ""
// when one can: too old, or it has none (then in the server's own
// sentence where it gave one).
func (i *Info) BrowserOff() string {
	switch {
	case i == nil || (i.Supports(6) && i.Browser):
		return ""
	case !i.Supports(6):
		return ErrTooOld6.Error()
	case i.BrowserReason != "":
		return Printable(i.BrowserReason)
	}
	return "This server has no browser."
}

// VaultOff is why this server keeps no saved logins, "" when it does.
func (i *Info) VaultOff() string {
	switch {
	case i == nil || (i.Supports(6) && i.Vault):
		return ""
	case !i.Supports(6):
		return ErrTooOld6.Error()
	}
	return "This server keeps no saved logins."
}

// The submit policies of a bot's browser, in the order a client lists
// them, with the words every client uses for them.
var SubmitPolicies = []struct{ ID, Label, Help string }{
	{"ask", "Ask every time", "you confirm every form and every send"},
	{"allow-domains", "Allow the listed domains", "sends to the listed domains go through; all others are asked"},
	{"allow-all", "Allow everything", AllowAllWarning},
}

// AllowAllWarning is the plain warning beside "Allow everything".
const AllowAllWarning = "The bot may send anything it typed to any site without asking."

// SubmitLabel names a policy; "" and unknown words read as they are
// stored ("" is ask, the server's default).
func SubmitLabel(id string) string {
	if id == "" {
		id = "ask"
	}
	for _, p := range SubmitPolicies {
		if p.ID == id {
			return p.Label
		}
	}
	return Printable(id)
}

// ImpliedSkills are the skills a bot has through its Browser switch
// and its saved logins, not through the list of skills: a form hides
// them from the toggles, where switching one off would do nothing.
var ImpliedSkills = []string{"browse", "vault"}

// ConfirmField is one value the browser typed that a held request
// carries. A password comes as dots with Masked, never as its value.
type ConfirmField struct {
	Label  string `json:"label"`
	Value  string `json:"value"`
	Masked bool   `json:"masked"`
}

// ConfirmRequest is one request the browser holds: where it goes and
// what is in it. OtherFields are names only: sent, but not typed by
// the browser.
type ConfirmRequest struct {
	Origin      string         `json:"origin"`
	Path        string         `json:"path"`
	Method      string         `json:"method"`
	Fields      []ConfirmField `json:"fields"`
	Files       []string       `json:"files"`
	OtherFields []string       `json:"other_fields"`
}

// ConfirmLogin is what a login question names: which saved login, for
// which site, with which user name. Never a password.
type ConfirmLogin struct {
	Label    string `json:"label"`
	Origin   string `json:"origin"`
	Username string `json:"username"`
}

// Confirmation is a question the browser asks before it sends
// something: the browser_confirm event, and an entry of the list
// route. Every string in it may come from a web page.
type Confirmation struct {
	ID        string           `json:"id"`
	Kind      string           `json:"kind"` // submit, login or mail
	Recipient string           `json:"recipient,omitempty"`
	Text      string           `json:"text"`
	Requests  []ConfirmRequest `json:"requests"`
	Login     *ConfirmLogin    `json:"login"`
	ExpiresAt time.Time        `json:"expires_at"`
}

// ConfirmationAt is a question from the all-chats route, with the
// chat it waits in. A per-chat answer has no such fields; they belong
// to the all-chats listing.
type ConfirmationAt struct {
	Confirmation
	BotID  string `json:"bot_id"`
	ChatID string `json:"chat_id"`
}

// The words of a confirmation, the same in every client.
const (
	ConfirmGone    = "This question was already answered or has expired."
	WaitingForYou  = "waiting for you"
	kindLogin      = "login"
	answerYes      = "yes"
	answerNo       = "no"
	answerExpired  = "expired"
	notSentPrefix  = "Not sent: "
	notUsedPrefix  = "Saved login not used: "
	whyDeclined    = "you declined."
	whyExpired     = "nobody answered in time."
	whyAborted     = "the run was stopped."
	unknownOrigin  = "an unknown site"
	otherFieldsPre = "Also in the request, not typed by the browser: "
)

// IsLogin reports a question about a saved login (the other kind is a
// send).
func (c Confirmation) IsLogin() bool { return c.Kind == kindLogin }

// Title is the question in a few words.
func (c Confirmation) Title() string {
	if c.IsLogin() {
		return "Sign in with a saved login?"
	}
	if c.Kind == "mail" {
		return "Send this email?"
	}
	return "Send this form?"
}

// YesLabel and NoLabel name the two answers.
func (c Confirmation) YesLabel() string {
	if c.IsLogin() {
		return "Sign in"
	}
	return "Send"
}

// NoLabel is the safe answer, the default of every dialog.
func (c Confirmation) NoLabel() string {
	if c.IsLogin() {
		return "Don't sign in"
	}
	return "Don't send"
}

// Origin is where the data goes: the saved login's site, or the held
// requests' origins (one, usually). It is shown first and whole.
func (c Confirmation) Origin() string {
	if c.Kind == "mail" {
		return c.Recipient
	}
	if c.Login != nil && c.Login.Origin != "" {
		return c.Login.Origin
	}
	var seen []string
	for _, r := range c.Requests {
		if r.Origin != "" && !contains(seen, r.Origin) {
			seen = append(seen, r.Origin)
		}
	}
	if len(seen) == 0 {
		return unknownOrigin
	}
	return strings.Join(seen, ", ")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Outcome is the one line a client leaves when the question closed
// with that answer (yes, no, expired, aborted).
func (c Confirmation) Outcome(answer string) string {
	if answer == answerYes {
		if c.IsLogin() {
			label := ""
			if c.Login != nil {
				label = c.Login.Label
			}
			return "You allowed the saved login " + label + "."
		}
		return "You allowed sending to " + c.Origin() + "."
	}
	prefix := notSentPrefix
	if c.IsLogin() {
		prefix = notUsedPrefix
	}
	switch answer {
	case answerNo:
		return prefix + whyDeclined
	case answerExpired:
		return prefix + whyExpired
	}
	return prefix + whyAborted
}

// OtherFieldsLine is the line about what a request carries that the
// browser did not type, "" when there is nothing.
func (r ConfirmRequest) OtherFieldsLine() string {
	if len(r.OtherFields) == 0 {
		return ""
	}
	return otherFieldsPre + strings.Join(r.OtherFields, ", ")
}

// Body is what the question is about, one fact per line: for a
// saved login which one, for a send every request with the values the
// browser typed (a password as the dots the server sent), the files,
// and the names of what else is in it. Without the structured form the
// server's own text stands in.
func (c Confirmation) Body() []string {
	if c.IsLogin() && c.Login != nil {
		return []string{"Saved login: " + c.Login.Label, "User name: " + c.Login.Username}
	}
	if len(c.Requests) == 0 {
		return strings.Split(strings.TrimSpace(c.Text), "\n")
	}
	var lines []string
	for _, r := range c.Requests {
		where := r.Path
		if len(c.Requests) > 1 {
			where = r.Origin + r.Path // several requests: each says where to
		}
		lines = append(lines, strings.TrimSpace(r.Method+" "+where))
		for _, f := range r.Fields {
			lines = append(lines, "  "+f.Label+": "+f.Value)
		}
		for _, f := range r.Files {
			lines = append(lines, "  File: "+f)
		}
		if other := r.OtherFieldsLine(); other != "" {
			lines = append(lines, other)
		}
	}
	return lines
}

// Clean makes every string of the question fit for a terminal: no
// control characters or escape sequences, no characters that turn the
// reading direction around (an origin must read as it is), and one
// line for everything but the text. A page wrote these strings.
func (c Confirmation) Clean() Confirmation {
	c.Recipient = line(c.Recipient)
	c.ID, c.Kind, c.Text = line(c.ID), line(c.Kind), plain(c.Text)
	if c.Login != nil {
		l := ConfirmLogin{line(c.Login.Label), line(c.Login.Origin), line(c.Login.Username)}
		c.Login = &l
	}
	reqs := make([]ConfirmRequest, len(c.Requests))
	for i, r := range c.Requests {
		out := ConfirmRequest{Origin: line(r.Origin), Path: line(r.Path), Method: line(r.Method)}
		for _, f := range r.Fields {
			out.Fields = append(out.Fields, ConfirmField{line(f.Label), line(f.Value), f.Masked})
		}
		for _, f := range r.Files {
			out.Files = append(out.Files, line(f))
		}
		for _, f := range r.OtherFields {
			out.OtherFields = append(out.OtherFields, line(f))
		}
		reqs[i] = out
	}
	c.Requests = reqs
	return c
}

// plain is Printable without the characters that reorder text.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x200e || r == 0x200f || r == 0x061c {
			return -1
		}
		return r
	}, Printable(s))
}

// line is plain on one line.
func line(s string) string { return strings.Join(strings.Fields(plain(s)), " ") }

func confirmPath(botID, chatID string) string {
	return "/api/bots/" + url.PathEscape(botID) + "/chats/" + url.PathEscape(chatID) + "/confirmations"
}

// Confirmations lists what waits for an answer in a chat right now,
// cleaned for the screen: for a client that opens a chat outside its
// stream, or one that joined after the question was asked.
func (c *Client) Confirmations(botID, chatID string) ([]Confirmation, error) {
	var out struct {
		Confirmations []Confirmation `json:"confirmations"`
	}
	if err := c.json("GET", confirmPath(botID, chatID), nil, &out); err != nil {
		return nil, err
	}
	for i := range out.Confirmations {
		out.Confirmations[i] = out.Confirmations[i].Clean()
	}
	return out.Confirmations, nil
}

// AllConfirmations lists what waits in every chat, for a client that
// watches all of them. A server from before this route answers 404;
// the caller can fall back to Confirmations per chat.
func (c *Client) AllConfirmations() ([]ConfirmationAt, error) {
	var out struct {
		Confirmations []ConfirmationAt `json:"confirmations"`
	}
	if err := c.json("GET", "/api/confirmations", nil, &out); err != nil {
		return nil, err
	}
	for i := range out.Confirmations {
		out.Confirmations[i].Confirmation = out.Confirmations[i].Confirmation.Clean()
	}
	return out.Confirmations, nil
}

// AnswerConfirmation says yes or no to a question. IsConfirmationGone
// tells the 404 of one that is not waiting any more.
func (c *Client) AnswerConfirmation(botID, chatID, id string, yes bool) error {
	answer := answerNo
	if yes {
		answer = answerYes
	}
	return c.json("POST", confirmPath(botID, chatID)+"/"+url.PathEscape(id), map[string]string{"answer": answer}, nil)
}

// IsConfirmationGone reports 404 confirmation_gone: another client
// answered, or the question expired. The dialog closes.
func IsConfirmationGone(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "confirmation_gone"
}

// VaultEntry is a saved login as the server lists it. There is no
// password in it, and no route that returns one.
type VaultEntry struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Origins  []string `json:"origins"`
	Username string   `json:"username"`
	Notes    string   `json:"notes"`
	// TOTP says a one-time-code seed is configured; the seed is never
	// returned by a route.
	TOTP    bool      `json:"totp"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// VaultChange is what a create or an edit sends: the fields that are
// set. A nil or empty Password on an edit keeps the stored one.
type VaultChange struct {
	Label    *string   `json:"label,omitempty"`
	Origins  *[]string `json:"origins,omitempty"`
	Username *string   `json:"username,omitempty"`
	Password *string   `json:"password,omitempty"`
	Notes    *string   `json:"notes,omitempty"`
	// TOTP is a write-only base32 seed; "" clears it, nil keeps it.
	TOTP *string `json:"totp_secret,omitempty"`
}

// Vault lists the saved logins, by label.
func (c *Client) Vault() ([]VaultEntry, error) {
	var out struct {
		Entries []VaultEntry `json:"entries"`
	}
	return out.Entries, c.json("GET", "/api/vault", nil, &out)
}

// CreateVaultEntry saves a login: label, one to five origins and a
// password are required. A refusal is a 400 with a sentence to show.
func (c *Client) CreateVaultEntry(change VaultChange) (*VaultEntry, error) {
	var out VaultEntry
	return &out, c.json("POST", "/api/vault", change, &out)
}

// UpdateVaultEntry changes the fields that are set.
func (c *Client) UpdateVaultEntry(id string, change VaultChange) (*VaultEntry, error) {
	var out VaultEntry
	return &out, c.json("PUT", "/api/vault/"+url.PathEscape(id), change, &out)
}

// DeleteVaultEntry deletes a login; the server takes it off every bot.
func (c *Client) DeleteVaultEntry(id string) error {
	return c.json("DELETE", "/api/vault/"+url.PathEscape(id), nil, nil)
}

// PickVaultEntry finds a saved login by its id or, case-insensitively,
// by its label; a label two entries share is refused rather than
// guessed.
func PickVaultEntry(list []VaultEntry, labelOrID string) (*VaultEntry, error) {
	var found *VaultEntry
	for i := range list {
		if list[i].ID == labelOrID {
			return &list[i], nil
		}
		if strings.EqualFold(list[i].Label, labelOrID) {
			if found != nil {
				return nil, errors.New("two saved logins are called " + labelOrID + ": use the id")
			}
			found = &list[i]
		}
	}
	if found == nil {
		return nil, errors.New("no saved login is called " + labelOrID)
	}
	return found, nil
}
