// Package browser is the headless browser of the bots: one Chromium per
// bot, each spoken to over a private pipe, with one isolated context
// per chat and a small set of verbs whose results are text a small
// model can act on.
// docs/browserd.md is its contract with the server.
package browser

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Config is everything the daemon is told from outside.
type Config struct {
	Bin       string // Chromium binary (headless_shell)
	Listen    string
	Token     string
	Scratch   string // private directory: profile, downloads, uploads
	UserAgent string // empty: the browser's own without "Headless"
	Locale    string // e.g. en-US
	Timezone  string // IANA name; empty: the container's
	NoSandbox bool   // last resort, see docs/browserd.md
	uid       uint32 // child identity when running in the browser pod
	// AllowHosts lets these host:port pairs through the address rules.
	// For development and tests only: the fixture site lives on loopback.
	AllowHosts []string

	IdleTTL     time.Duration // a chat's context is closed after this long without a call
	Recycle     time.Duration // a bot's Chromium is stopped after this long without any context
	MaxContexts int           // live chat contexts in one bot's browser
	// The limits the bots' browsers share (limits.go).
	MaxBrowsers int           // live Chromium processes, one per bot
	MaxPages    int           // contexts over all browsers
	EvictIdle   time.Duration // a browser gives way to another bot's only after this long without a call
	ShedPercent int           // of the memory limit: above it idle browsers are stopped
	// sweepEvery is how often the pool looks at the memory; 0: every
	// five seconds. Shorter in tests.
	sweepEvery time.Duration
	// memory replaces the reading of the container's memory in tests.
	memory func() (used, limit int64)

	NavPerMinute  int // page loads per context per minute
	ActionTimeout time.Duration
	HoldTimeout   time.Duration // an unanswered confirmation counts as "no"
	MaxDownload   int64         // bytes per file
	MaxDownloads  int           // files per context
	MaxUpload     int64
	MaxPageText   int // characters of page text kept
	PopupsPerMin  int
}

// minToken is the shortest bearer token the daemon starts with.
const minToken = 32

// Defaults fills what is unset. Tests build a Config by hand and call it.
func (c *Config) Defaults() {
	if c.uid == 0 && os.Geteuid() == 0 {
		c.uid = probeUID
	}
	str := func(p *string, v string) {
		if *p == "" {
			*p = v
		}
	}
	dur := func(p *time.Duration, v time.Duration) {
		if *p <= 0 {
			*p = v
		}
	}
	num := func(p *int, v int) {
		if *p <= 0 {
			*p = v
		}
	}
	str(&c.Listen, ":8090")
	str(&c.Scratch, os.TempDir()+"/assistants-browser")
	str(&c.Locale, "en-US")
	dur(&c.IdleTTL, 20*time.Minute)
	dur(&c.Recycle, 5*time.Minute)
	dur(&c.ActionTimeout, 30*time.Second)
	dur(&c.HoldTimeout, 120*time.Second)
	num(&c.MaxContexts, 3)
	num(&c.MaxBrowsers, 4)
	num(&c.MaxPages, 8)
	dur(&c.EvictIdle, 60*time.Second)
	num(&c.ShedPercent, 85)
	if c.ShedPercent > 100 {
		c.ShedPercent = 100
	}
	num(&c.NavPerMinute, 30)
	num(&c.MaxDownloads, 20)
	num(&c.MaxPageText, 400_000)
	num(&c.PopupsPerMin, 5)
	if c.MaxDownload <= 0 {
		c.MaxDownload = 50 << 20
	}
	if c.MaxUpload <= 0 {
		c.MaxUpload = 50 << 20
	}
}

func envDur(name string, unit time.Duration) time.Duration {
	// Fractions are allowed so that a test can ask for seconds where
	// production counts minutes.
	f, err := strconv.ParseFloat(os.Getenv(name), 64)
	if err != nil || f <= 0 {
		return 0
	}
	return time.Duration(f * float64(unit))
}

func envInt(name string) int {
	n, _ := strconv.Atoi(os.Getenv(name))
	return n
}

// FromEnv reads the ASSISTANTS_BROWSER_* variables. The token is
// required: a browser that anyone in the cluster can drive is an open
// proxy into the internet with a person's sessions in it.
func FromEnv() (Config, error) {
	c := Config{
		Bin:           os.Getenv("ASSISTANTS_BROWSER_BIN"),
		Listen:        os.Getenv("ASSISTANTS_BROWSER_LISTEN"),
		Token:         os.Getenv("ASSISTANTS_BROWSER_TOKEN"),
		Scratch:       os.Getenv("ASSISTANTS_BROWSER_SCRATCH"),
		UserAgent:     os.Getenv("ASSISTANTS_BROWSER_USER_AGENT"),
		Locale:        os.Getenv("ASSISTANTS_BROWSER_LOCALE"),
		Timezone:      os.Getenv("ASSISTANTS_BROWSER_TZ"),
		NoSandbox:     os.Getenv("ASSISTANTS_BROWSER_NO_SANDBOX") == "1",
		IdleTTL:       envDur("ASSISTANTS_BROWSER_IDLE_MINUTES", time.Minute),
		Recycle:       envDur("ASSISTANTS_BROWSER_RECYCLE_MINUTES", time.Minute),
		ActionTimeout: envDur("ASSISTANTS_BROWSER_ACTION_SECONDS", time.Second),
		HoldTimeout:   envDur("ASSISTANTS_BROWSER_HOLD_SECONDS", time.Second),
		MaxContexts:   envInt("ASSISTANTS_BROWSER_MAX_CONTEXTS"),
		MaxBrowsers:   envInt("ASSISTANTS_BROWSER_MAX_BROWSERS"),
		MaxPages:      envInt("ASSISTANTS_BROWSER_MAX_PAGES"),
		EvictIdle:     envDur("ASSISTANTS_BROWSER_EVICT_IDLE_SECONDS", time.Second),
		ShedPercent:   envInt("ASSISTANTS_BROWSER_MEMORY_SHED_PERCENT"),
		NavPerMinute:  envInt("ASSISTANTS_BROWSER_NAV_PER_MINUTE"),
	}
	for _, h := range strings.Split(os.Getenv("ASSISTANTS_BROWSER_ALLOW_HOSTS"), ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			c.AllowHosts = append(c.AllowHosts, h)
		}
	}
	c.Defaults()
	if len(c.Token) < minToken {
		// The length is named, the token never.
		return c, fmt.Errorf("ASSISTANTS_BROWSER_TOKEN must be set and at least %d characters long", minToken)
	}
	if c.Bin == "" {
		c.Bin = FindBinary()
	}
	if c.Bin == "" {
		return c, fmt.Errorf("no Chromium found: set ASSISTANTS_BROWSER_BIN to headless_shell")
	}
	return c, nil
}

// FindBinary looks for a Chromium: the variable first, then where
// Fedora's chromium-headless puts headless_shell, then the usual names
// on PATH. Empty when there is none; the browser tests skip then.
func FindBinary() string {
	if b := os.Getenv("ASSISTANTS_BROWSER_BIN"); b != "" {
		return b
	}
	for _, p := range []string{"/usr/lib64/chromium-browser/headless_shell", "/usr/lib/chromium-browser/headless_shell"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	for _, n := range []string{"headless_shell", "chromium-headless", "chromium-browser", "chromium"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}
