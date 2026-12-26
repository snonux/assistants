package cli

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"git.buetow.org/assistants/internal/client"
)

func (cfg Config) activeURL() string {
	if cfg.Backend == "fallback" {
		return cfg.FallbackURL
	}
	return cfg.URL
}

// A secondary server shares the app password, never the primary proxy login.
func (cfg Config) selected() Config {
	if cfg.Backend == "fallback" {
		cfg.URL = cfg.FallbackURL
		cfg.BasicUser, cfg.BasicPass, cfg.BasicPassCmd = "", "", ""
	}
	return cfg
}

func checkBackend(cfg Config) error {
	if cfg.Backend != "" && cfg.Backend != "primary" && cfg.Backend != "fallback" {
		return usagef("backend must be primary or fallback")
	}
	if cfg.FallbackURL == "" && cfg.Backend != "fallback" {
		return nil
	}
	u, err := url.Parse(cfg.FallbackURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		u.User != nil || strings.ContainsAny(cfg.FallbackURL, "?#") {
		return usagef("set fallback_url to an HTTP or HTTPS address without credentials, query or fragment")
	}
	return nil
}

func runBackend(args []string, out io.Writer) error {
	cfg, err := readConfigFile()
	if err != nil {
		return err
	}
	if len(args) > 1 || (len(args) == 1 && args[0] == "") {
		return usagef("assistants backend [primary|fallback]")
	}
	if len(args) == 1 {
		if os.Getenv("ASSISTANTS_URL") != "" {
			return usagef("unset ASSISTANTS_URL before switching servers")
		}
		if cfg.URL == "" {
			return errNotSignedIn
		}
		cfg.Backend = args[0]
		if err := checkBackend(cfg); err != nil {
			return err
		}
		if err := writeConfigFile(cfg); err != nil {
			return err
		}
	}
	if override := os.Getenv("ASSISTANTS_URL"); override != "" {
		fmt.Fprintln(out, "ASSISTANTS_URL overrides the saved selection")
	}
	fmt.Fprintln(out, first(cfg.Backend, "primary"), client.Printable(cfg.activeURL()))
	return nil
}

func otherBackend(cfg Config) (string, string) {
	if os.Getenv("ASSISTANTS_URL") != "" || cfg.FallbackURL == "" || cfg.URL == "" {
		return "", ""
	}
	if cfg.Backend == "fallback" {
		return "primary", cfg.URL
	}
	return "fallback", cfg.FallbackURL
}
