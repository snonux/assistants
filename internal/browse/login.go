package browse

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/vault"
)

// A saved login is typed by the server, into the page the chat's
// browser shows, and only there:
//
//   - the bot may use the entry (its profile lists it);
//   - the page's origin is exactly one of the entry's origins, checked
//     here against the address the browser reports and again by the
//     daemon against the frame the field is in;
//   - the user said yes, once per chat and entry;
//   - the password goes from the vault to the daemon's fill_secret and
//     nowhere else. The model reads "Filled the saved login for …".
//
// The request that then carries the password is held by the daemon like
// any other; the user's yes covers that one request (session.grants).

const loginHelp = `Example: {"action":"login","login":"the login's label"}. The vault tool lists the saved logins.`

// field is a text field of the page's outline.
type field struct {
	num   int
	label string
	// password: the browser said so (the field's own mark in the
	// outline), whatever its label says or does not say.
	password bool
}

var (
	// The browser marks a password field with "(password)" after its
	// name; a field without any name is written "(no label)".
	textboxRE = regexp.MustCompile(`\[(\d+)\] textbox (?:"((?:[^"\\]|\\.)*)"|(\(no label\)))( \(password\))?`)
	// Labels of password and of user-name fields, in the languages the
	// outline was seen in: for a page whose password field the browser
	// did not mark, and for the user-name field. A page whose labels say
	// nothing is helped by the model too: it names the password field
	// with ref.
	passwordRE = regexp.MustCompile(`(?i)pass(?:word|phrase)?|pwd|kennwort|парол|contrase|senha|wachtwoord|şifre`)
	userRE     = regexp.MustCompile(`(?i)user|e-?mail|login|account|benutzer|name|phone|потребител|имейл`)
	// A second-factor code field. Password-like words win here too:
	// "one-time password" is the TOTP, not the stored password.
	codeRE = regexp.MustCompile(`(?i)totp|one[- ]time|2fa|two[- ]factor|verification code|security code|authenticat|(?:^|\W)otp(?:\W|$)|passcode`)
)

func textboxes(outline string) []field {
	var out []field
	for _, m := range textboxRE.FindAllStringSubmatch(outline, -1) {
		n, _ := strconv.Atoi(m[1])
		out = append(out, field{num: n, label: m[2], password: m[4] != ""})
	}
	return out
}

// loginFields picks the fields of a sign-in form: the password field
// (the one the model named with ref, else the first the browser marked
// as one, else the first whose label says so) and the user-name field
// (the nearest one before the password whose label says so, else the
// field right before it; without a password field, the first whose
// label says so). Either may be nil.
func loginFields(boxes []field, ref any) (user, pass *field) {
	pi := -1
	for i, b := range boxes {
		if named(b, ref) && !codeRE.MatchString(b.label) {
			pi = i
			break
		}
	}
	for i := 0; pi < 0 && i < len(boxes); i++ {
		if boxes[i].password && !codeRE.MatchString(boxes[i].label) {
			pi = i
			break
		}
	}
	for i := 0; pi < 0 && i < len(boxes); i++ {
		if passwordRE.MatchString(boxes[i].label) && !codeRE.MatchString(boxes[i].label) {
			pi = i
		}
	}
	if pi < 0 {
		for i, b := range boxes {
			if userRE.MatchString(b.label) {
				return &boxes[i], nil
			}
		}
		return nil, nil
	}
	for i := pi - 1; i >= 0; i-- {
		if userRE.MatchString(boxes[i].label) {
			return &boxes[i], &boxes[pi]
		}
	}
	if pi > 0 {
		return &boxes[pi-1], &boxes[pi]
	}
	return nil, &boxes[pi]
}

// named reports whether ref (a number, "7", "[7]" or a label) is b.
func named(b field, ref any) bool {
	switch v := ref.(type) {
	case float64:
		return int(v) == b.num
	case string:
		v = strings.Trim(strings.TrimSpace(v), "[]")
		if n, err := strconv.Atoi(v); err == nil {
			return n == b.num
		}
		return v != "" && strings.EqualFold(v, b.label)
	}
	return false
}

// codeField is a text box whose label says one-time code, not the
// password. A page may show it together with the password, or on the
// next step after the password was sent.
func codeField(boxes []field, ref any) *field {
	for i := range boxes {
		if named(boxes[i], ref) && codeRE.MatchString(boxes[i].label) {
			return &boxes[i]
		}
	}
	for i := range boxes {
		if codeRE.MatchString(boxes[i].label) {
			return &boxes[i]
		}
	}
	return nil
}

// loginName is what the model called the login: small models put it in
// any of these arguments.
func loginName(args map[string]any) string {
	for _, key := range []string{"login", "label", "site", "name", "text", "url"} {
		if v, ok := args[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// login runs the `login` action and returns the result text.
func (s *Service) login(c *call, args map[string]any) string {
	if s.Vault == nil || len(c.bot.Vault) == 0 {
		return "Error: this bot has no saved logins. Tell the user: they can add one in the vault and allow it for this bot. Never ask for a password in the chat."
	}
	page, err := s.act(c, map[string]any{"action": "outline"})
	if err != nil {
		return downText
	}
	if page.State != "ok" {
		// No page is open, or a confirmation waits: the daemon's text
		// says which and what to do.
		return s.finish(c, page)
	}
	origin, _ := vault.Origin(page.URL)
	entry, err := s.Vault.Pick(c.bot.Vault, loginName(args), origin)
	if err != nil {
		return "Error: " + err.Error() + ". " + loginHelp
	}
	if !contains(entry.Origins, origin) {
		// Opening the login's own site is not enough when that site
		// redirects to another host: the page that is open is the one
		// the password would be typed into, and the match is exact.
		return fmt.Sprintf("Error: the saved login %q is for %s, but the page that is open is %s. Nothing was typed. A saved login is typed only into a page of exactly one of its sites. If the site redirected to %s, tell the user to add that site to the login, then call login again. Otherwise open the sign-in page of the login's site first.",
			entry.Label, strings.Join(entry.Origins, ", "), origin, origin)
	}
	boxes := textboxes(page.Text)
	user, pass := loginFields(boxes, args["ref"])
	code := codeField(boxes, args["ref"])
	if pass == nil && (user == nil || entry.Username == "") && code == nil {
		return "Error: no sign-in form was found on this page. Nothing was typed. Open the site's sign-in page first. " +
			"If this page has a password field, call login again with ref set to the field's number."
	}
	if refusal := s.allowLogin(c, entry, origin); refusal != "" {
		return refusal
	}
	return s.typeLogin(c, entry, origin, user, pass, code)
}

// allowLogin asks the user whether the saved login may be used, once
// per chat and entry, and returns "" for yes or the text of the refusal.
func (s *Service) allowLogin(c *call, entry vault.Info, origin string) string {
	c.sess.mu.Lock()
	allowed := c.sess.allowed[entry.ID]
	c.sess.mu.Unlock()
	if allowed {
		return ""
	}
	if c.caller.Unattended != nil && c.caller.Unattended() {
		return "Error: this is a scheduled run and nobody is here to allow a saved login, so nothing was typed. Say in your answer that you could not sign in."
	}
	wait := s.LoginWait
	if wait <= 0 {
		wait = 2 * time.Minute
	}
	who := ""
	if entry.Username != "" {
		who = fmt.Sprintf(" (user name %q)", entry.Username)
	}
	ask := &Pending{Kind: KindLogin, Login: &LoginAsk{Label: entry.Label, Origin: origin, Username: entry.Username},
		Text: fmt.Sprintf("Sign in to %s with the saved login %q%s? The password is typed into the page and sent when the sign-in form is sent. The assistant does not see it.",
			origin, entry.Label, who)}
	switch s.Confirms.Ask(c.ctx, c.caller, ask, wait) {
	case AnswerYes:
		c.sess.mu.Lock()
		c.sess.allowed[entry.ID] = true
		c.sess.mu.Unlock()
		return ""
	case AnswerExpired:
		return fmt.Sprintf("The user was asked whether the saved login %q may be used and did not answer in time. Nothing was typed. "+
			"Tell the user that you are waiting for their permission to sign in; never ask for the password in the chat.", entry.Label)
	}
	return fmt.Sprintf("The user did NOT allow the saved login %q. Nothing was typed. Do not try again unless the user asks for it, and never ask for the password in the chat.", entry.Label)
}

// typeLogin fills the fields. The password goes first: its fill is the
// one the daemon checks the origin for, and if that fails nothing at
// all has been typed.
func (s *Service) typeLogin(c *call, entry vault.Info, origin string, user, pass, codeField *field) string {
	var last *Result
	markSignedIn := func() {
		c.sess.mu.Lock()
		c.sess.grants[origin]++
		c.sess.signedIn = true
		c.sess.mu.Unlock()
	}
	if pass != nil {
		secret, err := s.Vault.Secret(entry.ID)
		if err != nil {
			return "Error: the saved login is gone from the vault. Tell the user."
		}
		res, err := s.act(c, map[string]any{"action": "fill_secret", "ref": pass.num, "value": secret, "origin": origin})
		if err != nil {
			return downText
		}
		if res.State != "ok" {
			return res.Text // the daemon's refusal: wrong site, or no such field
		}
		markSignedIn()
		last = res
	}
	if user != nil && entry.Username != "" {
		res, err := s.act(c, map[string]any{"action": "fill", "ref": user.num, "text": entry.Username})
		if err != nil {
			return downText
		}
		last = res
	}
	if codeField != nil {
		code, err := s.Vault.TOTP(entry.ID)
		if err != nil {
			return "Error: the saved login is gone from the vault. Tell the user."
		}
		if code == "" {
			return "Error: the saved login has no one-time-code seed. Tell the user to add the site's authenticator seed to the saved login. Never ask for a code or the seed in the chat."
		}
		res, err := s.act(c, map[string]any{"action": "fill_secret", "ref": codeField.num, "value": code, "origin": origin})
		if err != nil {
			return downText
		}
		if res.State != "ok" {
			return res.Text
		}
		// The code step is part of the sign-in too: its Verify request
		// is the one the user's login yes covers, and later sends ask.
		if pass == nil {
			markSignedIn()
		}
		last = res
	}
	if last == nil {
		return "Error: no sign-in form was found on this page. Nothing was typed. Open the site's sign-in page first."
	}
	form := "\n\n" + formList(last.Text) + "\n"
	if pass == nil && codeField == nil {
		return fmt.Sprintf("Filled the user name of the saved login for %s. This page has no password field yet: click the button that goes on (Next or Continue), then call login again.", entry.Label) + form
	}
	return fmt.Sprintf("Filled the saved login for %s. Click the sign-in button.", entry.Label) + form
}

// formList takes the list of the form's elements out of the daemon's
// result of a fill and wraps it anew. The daemon gives the list inside
// its wrapper for page text, together with the line that says what was
// typed; that line is replaced by this package's own sentence, the
// list stays what it is: words of the page.
func formList(text string) string {
	const head = "Elements of the form:"
	_, list, _ := strings.Cut(text, head)
	list, _, _ = strings.Cut(list, "\n</untrusted-content>")
	list, _, _ = strings.Cut(list, "\nNext:")
	return untrusted("web page", head+"\n"+strings.Trim(list, "\n"), "")
}
