package vault

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Origin reduces an address to its origin as a browser compares it:
// scheme, host and port, in lower case, the scheme's own port left out
// ("HTTPS://Example.org:443/login" is "https://example.org"). A bare
// host is taken as https. Only http and https have logins.
//
// The match that guards a password is equality of two such strings and
// nothing looser: no subdomains, no "ends with", no other port. A login
// for example.org is not typed into login.example.org.evil.test, nor
// into the same host over plain http.
func Origin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("the site is empty")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("%q is not a site like https://example.org", raw)
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%q is not an http or https site", raw)
	}
	if host == "" || strings.ContainsAny(host, " *") {
		return "", fmt.Errorf("%q is not a site like https://example.org", raw)
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]" // an IPv6 literal
	}
	if port == "" || (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		return scheme + "://" + host, nil
	}
	return scheme + "://" + host + ":" + port, nil
}

// Origins normalises a list, without doubles.
func Origins(raw []string) ([]string, error) {
	out := []string{}
	for _, r := range raw {
		if strings.TrimSpace(r) == "" {
			continue
		}
		o, err := Origin(r)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	if len(out) > MaxOrigins {
		return nil, fmt.Errorf("a login is for at most %d sites", MaxOrigins)
	}
	return out, nil
}
