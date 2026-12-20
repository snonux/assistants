package cli

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/client"
)

const ouraUsage = "usage: assistants oura status | connect | enable <bot> | disable <bot>"

// Match oura-today so the owner can reuse the same registered redirect.
const ouraCallback = "http://localhost:18733/callback"

func runOura(args []string, stdin io.Reader, out io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, writeErr := fmt.Fprintln(out, ouraUsage)
		return writeErr
	}
	toggle := len(args) == 2 && (args[0] == "enable" || args[0] == "disable") && strings.TrimSpace(args[1]) != ""
	if !toggle && (len(args) != 1 || (args[0] != "status" && args[0] != "connect")) {
		return usagef(ouraUsage)
	}
	c, err := connect()
	if err != nil {
		return err
	}
	if args[0] == "connect" && !ouraServerURL(c.URL) {
		return errors.New("use HTTPS or a local Assistants server for Oura setup")
	}
	// Never forward the owner's credentials or authorization code on redirects.
	c.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if toggle {
		return setOuraSkill(c, args[1], args[0] == "enable", out)
	}
	status, err := c.OuraStatus()
	if err != nil {
		return err
	}
	if args[0] == "status" {
		_, writeErr := fmt.Fprintf(out, "Oura configured: %t, authorization stored: %t\n", status.Configured, status.Authorized)
		return writeErr
	}
	return connectOura(c, newPrompter(stdin, out), status.Configured)
}

func setOuraSkill(c *client.Client, selector string, enable bool, out io.Writer) error {
	list, err := c.Bots()
	if err != nil {
		return err
	}
	// A display name can match more than one bot. Never guess which
	// one should have access to the owner's health data.
	matches := 0
	for _, b := range list {
		if b.ID == selector || strings.EqualFold(b.Name, selector) {
			matches++
		}
	}
	if matches > 1 {
		return usagef("multiple bots match, use a unique bot ID")
	}
	bot, err := client.PickBot(list, selector)
	if err != nil {
		return err
	}
	if slices.Contains(bot.Skills, "oura") != enable {
		skills := bot.Skills
		if enable {
			skills = append(skills, "oura")
		} else {
			skills = slices.DeleteFunc(skills, func(s string) bool { return s == "oura" })
		}
		if _, err = c.PatchBot(bot.ID, map[string]any{"skills": skills}); err != nil {
			return err
		}
	}
	_, writeErr := fmt.Fprintf(out, "%s — Oura enabled: %t\n", client.Printable(bot.Name), enable)
	return writeErr
}

func ouraServerURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	return u.Scheme == "https" || (u.Scheme == "http" && local)
}

func connectOura(c *client.Client, p *prompter, configured bool) error {
	if _, err := fmt.Fprintf(p.out, "Register %s with Oura. Bots with the oura skill can send readings to their model provider and save them in chat history.\n", ouraCallback); err != nil {
		return err
	}
	if configured {
		if _, err := fmt.Fprintln(p.out, "Changing app credentials or redirect URI clears the existing authorization."); err != nil {
			return err
		}
	}
	label := "Oura client ID"
	if configured {
		label += " (press Enter to reuse saved app)"
	}
	id, err := p.line(label, "")
	if err != nil {
		return err
	}
	var secret string
	if id != "" {
		secret, err = p.secret("Oura client secret", false)
		if err != nil {
			return err
		}
		if secret == "" {
			return usagef("Oura client secret is required")
		}
	} else if !configured {
		return usagef("Oura client ID is required")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:18733")
	if err != nil {
		return fmt.Errorf("close oura-today and retry: %w", err)
	}
	defer func() { _ = ln.Close() }()
	return authorizeOura(c, ln, id, secret, p.out)
}

func authorizeOura(c *client.Client, ln net.Listener, id, secret string, out io.Writer) error {
	if id != "" {
		if err := c.ConfigureOura(id, secret, ouraCallback); err != nil {
			return errors.New("could not save Oura configuration")
		}
	}
	link, err := c.OuraAuthorizeURL()
	if err != nil {
		return err
	}
	return finishOura(c, ln, link, out)
}

func finishOura(c *client.Client, ln net.Listener, link string, out io.Writer) error {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host != "cloud.ouraring.com" || u.Path != "/oauth/authorize" ||
		u.User != nil || u.Query().Get("redirect_uri") != ouraCallback || u.Query().Get("state") == "" {
		return errors.New("unexpected Oura consent URL")
	}
	state := u.Query().Get("state")
	codes := make(chan string, 1)
	srv := &http.Server{Handler: ouraHandler(state, codes), ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	defer func() { _ = srv.Close() }()
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Serve(ln) }()
	if _, err := fmt.Fprintln(out, "Open this link on this computer within ten minutes and approve access in Oura.\n"+client.Printable(link)); err != nil {
		return err
	}
	select {
	case err := <-stopped:
		return err
	case <-time.After(10 * time.Minute):
		return errTimeout
	case code := <-codes:
		if code == "" {
			return errors.New("Oura consent declined")
		}
		if err := c.ExchangeOura(code, state); err != nil {
			return errors.New("Oura authorization failed, run assistants oura connect again")
		}
		_, writeErr := fmt.Fprintln(out, "Oura connected. Use assistants oura enable <bot> to grant access.")
		return writeErr
	}
}

func ouraHandler(state string, codes chan<- string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		q := r.URL.Query()
		hasCode, denied := q.Get("code") != "", q.Get("error") != ""
		if r.Method != "GET" || r.Host != "localhost:18733" || r.URL.Path != "/callback" ||
			q.Get("state") != state || hasCode == denied {
			http.Error(w, "Invalid callback", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintln(w, "Return to the Assistants terminal to check the result. You can close this tab.")
		_ = http.NewResponseController(w).Flush()
		select {
		case codes <- q.Get("code"):
		default:
		}
	}
}
