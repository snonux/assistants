package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"golang.org/x/term"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/version"
)

// prompter asks questions on a terminal, or reads plain lines from a
// pipe (which is how the tests and `assistants login < answers` work).
type prompter struct {
	in  *bufio.Reader
	out io.Writer
	fd  int // the terminal to read secrets from; -1 for none
}

func newPrompter(stdin io.Reader, out io.Writer) *prompter {
	p := &prompter{in: bufio.NewReader(stdin), out: out, fd: -1}
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		p.fd = int(f.Fd())
	}
	return p
}

// line asks for a value; an empty answer returns def.
func (p *prompter) line(label, def string) (string, error) {
	if def != "" {
		fmt.Fprintf(p.out, "%s [%s]: ", label, def)
	} else {
		fmt.Fprintf(p.out, "%s: ", label)
	}
	text, err := p.in.ReadString('\n')
	if err != nil && (err != io.EOF || text == "") {
		return "", err
	}
	if text = strings.TrimSpace(text); text == "" {
		return def, nil
	}
	return text, nil
}

// saidYes reads the answer to a [y/N] question. Anything but a clear yes
// is a no.
func saidYes(answer string) bool {
	return strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes")
}

// secret asks for a value without echoing it. An empty answer keeps
// the old value, which is not shown.
func (p *prompter) secret(label string, have bool) (string, error) {
	if have {
		label += " [keep the saved one]"
	}
	fmt.Fprintf(p.out, "%s: ", label)
	if p.fd < 0 {
		text, err := p.in.ReadString('\n')
		if err != nil && (err != io.EOF || text == "") {
			return "", err
		}
		return strings.TrimSpace(text), nil
	}
	data, err := term.ReadPassword(p.fd)
	fmt.Fprintln(p.out)
	return strings.TrimSpace(string(data)), err
}

// normalizeURL adds a missing scheme and drops a trailing slash.
func normalizeURL(u string) string {
	u = strings.TrimSpace(u)
	if u != "" && !strings.Contains(u, "://") {
		u = "https://" + u
	}
	return strings.TrimRight(u, "/")
}

// runLogin asks for the server details, checks them in three steps and
// saves them. The password is typed or piped, never an argument: arguments
// end up in ps and in the shell history.
func runLogin(stdin io.Reader, stdout io.Writer) error {
	return loginWithOptions(nil, stdin, stdout)
}

func loginWithOptions(args []string, stdin io.Reader, stdout io.Writer) error {
	cur, err := readConfigFile()
	if err != nil {
		return err
	}
	if len(args) != 0 {
		if len(args) != 2 || args[0] != "--secondary-url" {
			return usagef("assistants login [--secondary-url URL]")
		}
		cur.SecondaryURL = normalizeURL(args[1])
		if cur.SecondaryURL == "" {
			cur.Backend = ""
		}
		if err := checkBackend(cur); err != nil {
			return err
		}
	}
	p := newPrompter(stdin, stdout)
	url, err := p.line("Server URL", cur.activeURL())
	if err != nil {
		return err
	}
	if url = normalizeURL(url); url == "" {
		return usagef("a server URL is required")
	}
	cfg := cur
	if cfg.Backend == "secondary" {
		cfg.SecondaryURL = url
		if err := checkBackend(cfg); err != nil {
			return err
		}
		tok, err := p.secret("Server password", cur.Token != "" || cur.TokenCmd != "")
		if err != nil {
			return err
		}
		if tok != "" {
			cfg.Token = tok
		}
	} else {
		cfg.URL = url
		if err := askCredentials(p, cur, &cfg); err != nil {
			return err
		}
	}
	return checkAndSave(cfg, stdout)
}

func checkAndSave(cfg Config, stdout io.Writer) error {
	use, err := resolveSecrets(cfg.selected())
	if err != nil {
		return err
	}
	c := client.New(use.URL, use.Token)
	c.BasicUser, c.BasicPass = use.BasicUser, use.BasicPass
	res := checkServer(c)
	for _, l := range res.lines {
		fmt.Fprintln(stdout, client.Printable(l)) // the lines can echo server text
	}
	if !res.ok {
		if res.err != nil {
			return fmt.Errorf("the settings were not saved: %w", res.err)
		}
		return errors.New("the settings were not saved")
	}
	if err := writeConfigFile(cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Saved to", configFile())
	return nil
}

// askCredentials fills the proxy login and the password. A blank answer
// keeps what the config file already has.
func askCredentials(p *prompter, cur Config, cfg *Config) error {
	user, err := p.line("Reverse-proxy user (blank for none)", cur.BasicUser)
	if err != nil {
		return err
	}
	cfg.BasicUser = user
	if user != "" {
		pass, err := p.secret("Reverse-proxy password", cur.BasicPass != "" || cur.BasicPassCmd != "")
		if err != nil {
			return err
		}
		if cfg.BasicPass = pass; pass == "" {
			cfg.BasicPass = cur.BasicPass
		}
	}
	tok, err := p.secret("Server password", cur.Token != "" || cur.TokenCmd != "")
	if err != nil {
		return err
	}
	if cfg.Token = tok; tok == "" {
		cfg.Token = cur.Token
	}
	return nil
}

// resolveSecrets returns a copy of cfg with the secrets that are only
// given as commands filled in, for the server check. The copy is never
// written: a command's output in the file would win over the command
// from then on, so a rotated password would be ignored.
func resolveSecrets(cfg Config) (Config, error) {
	var err error
	if cfg.Token == "" && cfg.TokenCmd != "" {
		if cfg.Token, err = runSecretCmd(cfg.TokenCmd); err != nil {
			return cfg, err
		}
	}
	if cfg.BasicPass == "" && cfg.BasicPassCmd != "" {
		cfg.BasicPass, err = runSecretCmd(cfg.BasicPassCmd)
	}
	return cfg, err
}

// checkResult is the outcome of the three login checks.
type checkResult struct {
	ok    bool
	lines []string
	// err is why the check failed, so the exit code can tell a refused
	// login (3) from an unreachable server (4).
	err error
}

// checkServer runs the three checks with a message for each failure,
// because "login failed" would not say which door is shut:
//  1. /healthz: a 401 with WWW-Authenticate: Basic is the reverse proxy
//     rejecting the user name or password.
//  2. the password: a 401 from the app is a wrong password, or the
//     server throttling a source that guessed wrong ten times in a row.
//  3. the API level against this client's.
func checkServer(c *client.Client) checkResult {
	var res checkResult
	say := func(format string, args ...any) { res.lines = append(res.lines, fmt.Sprintf(format, args...)) }
	reachable, err := checkReachable(c, say)
	if res.err = err; !reachable {
		return res
	}
	body, ok, err := checkPassword(c, say)
	if res.err = err; !ok {
		return res
	}
	say("2/3 password accepted")
	res.ok = true
	say("%s", compareAPI(body))
	return res
}

// isBasic reports a reverse proxy's 401: it asks for basic auth.
func isBasic(status int, hdr http.Header) bool {
	return status == 401 && strings.HasPrefix(strings.ToLower(hdr.Get("WWW-Authenticate")), "basic")
}

// checkReachable is step 1.
func checkReachable(c *client.Client, say func(string, ...any)) (ok bool, err error) {
	status, hdr, _, err := c.Probe("/healthz")
	switch {
	case err != nil:
		say("1/3 cannot reach %s: %v", c.URL, err)
		return false, err
	case isBasic(status, hdr):
		say("1/3 the reverse proxy rejected the user name or password (HTTP 401 with Basic auth)")
		return false, &client.Error{Status: 401}
	case status != 200:
		say("1/3 %s/healthz answered HTTP %d, not 200: is this the assistants server?", c.URL, status)
		return false, nil
	}
	say("1/3 server reachable, proxy login ok")
	return true, nil
}

// checkPassword is step 2; it returns the body of /api/info for step 3.
// The login route is asked first: its 401 carries the server's own
// words (it knows whether the password was wrong or too many wrong
// ones came before it), where a refused API call only says
// "authentication required". Anything else from that route (an older
// server, a proxy) leaves the verdict to /api/info.
func checkPassword(c *client.Client, say func(string, ...any)) (body []byte, ok bool, err error) {
	var refused *client.Error
	if err := c.Login(); errors.As(err, &refused) && refused.Status == 401 && refused.Code != "" {
		say("2/3 %s (HTTP 401 from the server)", refused.Message)
		return nil, false, refused
	}
	status, hdr, body, err := c.Probe("/api/info")
	switch {
	case err != nil:
		say("2/3 %v", err)
		return nil, false, err
	case isBasic(status, hdr):
		say("2/3 the reverse proxy rejected the user name or password")
		return nil, false, &client.Error{Status: 401}
	case status == 401 || status == 403:
		say("2/3 wrong password, or too many wrong tries: wait a minute (HTTP %d from the server)", status)
		return nil, false, &client.Error{Status: status}
	case status != 200:
		say("2/3 /api/info answered HTTP %d", status)
		return nil, false, nil
	}
	return body, true, nil
}

// compareAPI says how the server's API level relates to this client's.
func compareAPI(body []byte) string {
	var info struct {
		API     int    `json:"api"`
		Version string `json:"version"`
		Ready   *bool  `json:"ready"`
	}
	if json.Unmarshal(body, &info) != nil || info.API == 0 {
		return "3/3 the server did not report an API level; it may be too old for this client"
	}
	switch {
	case info.API > version.API:
		return fmt.Sprintf("3/3 the server (%s) speaks API level %d, this client level %d: update assistants", info.Version, info.API, version.API)
	case info.API < version.API:
		return fmt.Sprintf("3/3 the server (%s) speaks API level %d, older than this client's %d: some features will not work until you update the server", info.Version, info.API, version.API)
	case info.Ready != nil && !*info.Ready:
		return fmt.Sprintf("3/3 API level %d matches; the server is still starting (no starter bot yet)", info.API)
	}
	return fmt.Sprintf("3/3 API level %d matches (server %s)", info.API, info.Version)
}
