package bots

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// The ways a bot's browser may send what it typed (Browsing.BrowserSubmit).
const (
	// SubmitAsk: the user confirms every request that carries a filled
	// value, and every form submit.
	SubmitAsk = "ask"
	// SubmitAllowDomains: as SubmitAsk, except on the hosts listed in
	// BrowserDomains and their subdomains.
	SubmitAllowDomains = "allow-domains"
	// SubmitAllowAll: nothing is asked. For a bot whose pages and
	// prompts the owner trusts entirely.
	SubmitAllowAll = "allow-all"
)

// MaxBrowserDomains bounds the list of hosts that need no confirmation.
const MaxBrowserDomains = 50

// Browsing is the part of a profile about the headless browser and the
// vault. Everything is off in a profile that does not say otherwise:
// a browser that can type and send is not something a bot has by
// default, and a stored login is used only by the bots it was given to.
type Browsing struct {
	// Browser gives the bot the `browser` tool, where the server has a
	// browser (see /api/info).
	Browser bool `json:"browser"`
	// BrowserSubmit is one of the Submit constants; "" reads as ask.
	BrowserSubmit string `json:"browser_submit"`
	// BrowserDomains are the hosts SubmitAllowDomains trusts.
	BrowserDomains []string `json:"browser_domains"`
	// Vault holds the ids of the vault entries the bot may use. The
	// profile is readable by the bot: ids and nothing else are in it.
	Vault []string `json:"vault"`
}

var (
	hostRE    = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	vaultIDRE = regexp.MustCompile(`^[0-9a-f-]{8,64}$`)
)

func (b *Browsing) normalize() error {
	if b.BrowserSubmit == "" {
		b.BrowserSubmit = SubmitAsk
	}
	switch b.BrowserSubmit {
	case SubmitAsk, SubmitAllowDomains, SubmitAllowAll:
	default:
		return fmt.Errorf("bad browser_submit %q (want %s, %s or %s)", b.BrowserSubmit, SubmitAsk, SubmitAllowDomains, SubmitAllowAll)
	}
	for i, d := range b.BrowserDomains {
		d = strings.ToLower(strings.TrimSpace(d))
		if !hostRE.MatchString(d) {
			return fmt.Errorf("bad domain %q (want a host name like example.org)", d)
		}
		b.BrowserDomains[i] = d
	}
	b.BrowserDomains, b.Vault = clean(b.BrowserDomains), clean(b.Vault)
	if len(b.BrowserDomains) > MaxBrowserDomains {
		return fmt.Errorf("at most %d domains", MaxBrowserDomains)
	}
	for _, id := range b.Vault {
		if !vaultIDRE.MatchString(id) {
			return errors.New("bad vault entry id")
		}
	}
	return nil
}
