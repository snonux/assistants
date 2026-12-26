package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/themes"
)

// Config is the connection to a server. The file is flat TOML:
//
//	url = "https://assistants.example.org"
//	password_cmd = "pass show assistants/password"
//	basic_user = "paul"
//	basic_pass_cmd = "pass show assistants/proxy"
//
// A *_cmd value is a shell command whose trimmed output replaces the
// plain key, so a secret can stay in a password manager. The server's
// one secret is its password; `token` and `token_cmd` are the older
// names and are still read (the password wins when both are set).
type Config struct {
	SecondaryURL string `json:"-"`
	Backend      string `json:"-"`
	DirectModel  string `json:"-"`
	DirectKeyCmd string `json:"-"`
	URL          string `json:"url"`
	Token        string `json:"token"`
	TokenCmd     string `json:"token_cmd,omitempty"`
	BasicUser    string `json:"basic_user,omitempty"`
	BasicPass    string `json:"basic_pass,omitempty"`
	BasicPassCmd string `json:"basic_pass_cmd,omitempty"`
	// EditorKeys is the key set of the TUI composer: standard, vi or
	// helix. Empty means the setting kept on the server (what the
	// web UI or /keys chose); a value here wins on this machine. Not a secret, but it lives here so
	// one file holds the client's settings.
	EditorKeys string `json:"-"`
	// Theme is the theme of the chat screen on this machine: "system"
	// (or nothing: the terminal's own colours) or a theme's name
	// (internal/themes). ThemeLight and ThemeDark are the themes
	// "system" uses on a light and on a dark terminal. /theme writes
	// them. They are this machine's and not the account's: what suits
	// a browser says nothing about a terminal.
	Theme      string `json:"-"`
	ThemeLight string `json:"-"`
	ThemeDark  string `json:"-"`
	// SpeakCommand is the program that reads answers aloud (/speak,
	// ask --speak), as an argument list:
	//
	//	speak_command = ["espeak-ng", "--stdin"]
	//
	// The text is piped to it. A list and not a shell line: nothing of
	// this ever goes through a shell, where a model's text would be
	// one quote away from being a command. Empty: the first of spd-say,
	// espeak-ng (say on macOS) that is installed.
	SpeakCommand []string `json:"-"`
}

// xdgDir returns $env if set, else ~/<fallback>.
func xdgDir(env, fallback string) string {
	if d := os.Getenv(env); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return filepath.Join(home, fallback)
}

// configFile is ~/.config/assistants/config.toml (or under
// $XDG_CONFIG_HOME).
func configFile() string {
	return filepath.Join(xdgDir("XDG_CONFIG_HOME", ".config"), "assistants", "config.toml")
}

// legacyConfigFile is the JSON file earlier versions wrote. It is still
// read when there is no TOML file, so an upgrade breaks nothing.
func legacyConfigFile() string {
	return filepath.Join(xdgDir("XDG_CONFIG_HOME", ".config"), "assistants", "config.json")
}

func stateDir() string {
	return filepath.Join(xdgDir("XDG_STATE_HOME", filepath.Join(".local", "state")), "assistants")
}

// parseTOML reads the flat `key = "value"` subset the config uses:
// comments, blank lines, basic strings with escapes, literal strings.
// Tables and other value types are not supported and are an error, so
// a typo does not silently drop a setting.
func parseTOML(text string) (map[string]string, error) {
	out, _, err := parseTOMLLists(text)
	return out, err
}

// parseTOMLLists is parseTOML that also takes one-line lists of
// strings (`key = ["a", "b"]`), returned apart from the plain values.
func parseTOMLLists(text string) (map[string]string, map[string][]string, error) {
	out, lists := map[string]string{}, map[string][]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return nil, nil, fmt.Errorf("line %d: expected key = \"value\"", n)
		}
		if val = strings.TrimSpace(val); strings.HasPrefix(val, "[") {
			list, err := parseTOMLList(val)
			if err != nil {
				return nil, nil, fmt.Errorf("line %d: %w", n, err)
			}
			lists[strings.TrimSpace(key)] = list
			continue
		}
		v, err := parseTOMLString(val)
		if err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", n, err)
		}
		out[strings.TrimSpace(key)] = v
	}
	return out, lists, sc.Err()
}

// parseTOMLList parses `["a", 'b']` on one line; a comment may follow.
func parseTOMLList(v string) ([]string, error) {
	list := []string{}
	rest := strings.TrimSpace(v[1:])
	for !strings.HasPrefix(rest, "]") {
		s, after, err := scanTOMLString(rest)
		if err != nil {
			return nil, fmt.Errorf("in the list: %w", err)
		}
		list = append(list, s)
		rest = strings.TrimSpace(after)
		if strings.HasPrefix(rest, ",") {
			rest = strings.TrimSpace(rest[1:])
		} else if !strings.HasPrefix(rest, "]") {
			return nil, errors.New("the list must be [\"a\", \"b\"] on one line")
		}
	}
	if tail := strings.TrimSpace(rest[1:]); tail != "" && !strings.HasPrefix(tail, "#") {
		return nil, errors.New("unexpected text after the list")
	}
	return list, nil
}

// parseTOMLString parses one string value and drops a trailing comment.
func parseTOMLString(v string) (string, error) {
	s, rest, err := scanTOMLString(v)
	if err != nil {
		return "", err
	}
	if rest = strings.TrimSpace(rest); rest != "" && !strings.HasPrefix(rest, "#") {
		return "", errors.New("unexpected text after the string")
	}
	return s, nil
}

// scanTOMLString reads the quoted string v begins with and returns
// what follows it.
func scanTOMLString(v string) (s, rest string, err error) {
	if len(v) < 2 || (v[0] != '"' && v[0] != '\'') {
		return "", "", errors.New("the value must be a quoted string")
	}
	quote := v[0]
	end := -1
	for i := 1; i < len(v); i++ {
		if quote == '"' && v[i] == '\\' {
			i++
			continue
		}
		if v[i] == quote {
			end = i
			break
		}
	}
	if end < 0 {
		return "", "", errors.New("unterminated string")
	}
	if quote == '\'' {
		return v[1:end], v[end+1:], nil // a literal string has no escapes
	}
	s, err = unescapeTOML(v[1:end])
	return s, v[end+1:], err
}

// unescapeTOML resolves the escapes of a TOML basic string.
func unescapeTOML(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i >= len(s) {
			return "", errors.New("dangling backslash")
		}
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '"', '\\':
			b.WriteByte(s[i])
		case 'u', 'U':
			n := 4
			if s[i] == 'U' {
				n = 8
			}
			if i+n >= len(s) {
				return "", errors.New("short \\u escape")
			}
			code, err := strconv.ParseUint(s[i+1:i+1+n], 16, 32)
			if err != nil {
				return "", errors.New("bad \\u escape")
			}
			b.WriteRune(rune(code))
			i += n
		default:
			return "", fmt.Errorf("unknown escape \\%c", s[i])
		}
	}
	return b.String(), nil
}

// readConfigFile reads the TOML file, else the legacy JSON file. A
// missing file is an empty config; a broken one is an error.
func readConfigFile() (Config, error) {
	var cfg Config
	data, err := os.ReadFile(configFile())
	if errors.Is(err, os.ErrNotExist) {
		if legacy, lerr := os.ReadFile(legacyConfigFile()); lerr == nil {
			return cfg, json.Unmarshal(legacy, &cfg)
		}
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	kv, lists, err := parseTOMLLists(string(data))
	if err != nil {
		return cfg, fmt.Errorf("%s: %w", configFile(), err)
	}
	cfg = Config{SecondaryURL: first(kv["secondary_url"], kv["fallback_url"]), Backend: backendName(kv["backend"]), DirectModel: kv["direct_model"], DirectKeyCmd: kv["direct_key_cmd"], URL: kv["url"], Token: first(kv["password"], kv["token"]), TokenCmd: first(kv["password_cmd"], kv["token_cmd"]),
		BasicUser: kv["basic_user"], BasicPass: kv["basic_pass"], BasicPassCmd: kv["basic_pass_cmd"],
		EditorKeys: kv["editor_keys"], SpeakCommand: lists["speak_command"],
		Theme: kv["theme"], ThemeLight: kv["theme_light"], ThemeDark: kv["theme_dark"]}
	if _, isString := kv["speak_command"]; isString {
		return cfg, fmt.Errorf("%s: speak_command must be a list, e.g. [\"espeak-ng\", \"--stdin\"] (it is not run by a shell)", configFile())
	}
	switch cfg.EditorKeys {
	case "", "standard", "vi", "helix":
	default:
		return cfg, fmt.Errorf("%s: editor_keys must be standard, vi or helix, not %q", configFile(), cfg.EditorKeys)
	}
	if err := checkBackend(cfg); err != nil {
		return cfg, err
	}
	return cfg, checkThemes(cfg)
}

// checkThemes refuses a theme the client does not have, with the list
// of those it has: a typo would otherwise be the default look, silently.
func checkThemes(cfg Config) error {
	names := strings.Join(themes.Names(), ", ")
	switch {
	case cfg.Theme != "" && !themes.Valid(cfg.Theme):
		return fmt.Errorf("%s: theme must be system or one of %s, not %q", configFile(), names, cfg.Theme)
	case cfg.ThemeLight != "" && !themes.ValidFor(cfg.ThemeLight, "light"):
		return fmt.Errorf("%s: theme_light must be a light theme (of %s), not %q", configFile(), names, cfg.ThemeLight)
	case cfg.ThemeDark != "" && !themes.ValidFor(cfg.ThemeDark, "dark"):
		return fmt.Errorf("%s: theme_dark must be a dark theme (of %s), not %q", configFile(), names, cfg.ThemeDark)
	}
	return nil
}

// saveTheme keeps the chat screen's theme in the config file (/theme).
// The file is read again first, so that nothing else in it is lost.
func saveTheme(theme, light, dark string) error {
	cfg, err := readConfigFile()
	if err != nil {
		return err
	}
	cfg.Theme, cfg.ThemeLight, cfg.ThemeDark = theme, light, dark
	return writeConfigFile(cfg)
}

// runSecretCmd runs a *_cmd value with the shell and returns its
// trimmed output. It has no stdin, so it cannot swallow a piped prompt.
func runSecretCmd(cmd string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "sh", "-c", cmd)
	c.Stderr = os.Stderr // a password prompt or its error stays visible
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("%q failed: %w", cmd, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// loadConfig reads the file, lets the environment override it, and
// runs the *_cmd commands for values still missing. A command runs only
// when its value is needed.
func loadConfig() (Config, error) {
	cfg, err := readConfigFile()
	if err != nil {
		return cfg, err
	}
	if override := os.Getenv("ASSISTANTS_URL"); override == "" {
		cfg = cfg.selected()
	} else if cfg.SecondaryURL != "" && strings.TrimRight(override, "/") == strings.TrimRight(cfg.SecondaryURL, "/") {
		cfg.Backend = "secondary"
		cfg = cfg.selected()
	}
	// ASSISTANTS_TOKEN is the older name; ASSISTANTS_PASSWORD wins.
	for _, e := range []struct {
		name string
		dst  *string
	}{
		{"ASSISTANTS_URL", &cfg.URL}, {"ASSISTANTS_TOKEN", &cfg.Token}, {"ASSISTANTS_PASSWORD", &cfg.Token},
		{"ASSISTANTS_BASIC_USER", &cfg.BasicUser}, {"ASSISTANTS_BASIC_PASS", &cfg.BasicPass},
	} {
		if v := os.Getenv(e.name); v != "" {
			*e.dst = v
		}
	}
	for _, s := range []struct{ val, cmd *string }{{&cfg.Token, &cfg.TokenCmd}, {&cfg.BasicPass, &cfg.BasicPassCmd}} {
		if *s.val == "" && *s.cmd != "" {
			if *s.val, err = runSecretCmd(*s.cmd); err != nil {
				return cfg, err
			}
		}
	}
	return cfg, nil
}

// quoteTOML writes s as a TOML basic string.
func quoteTOML(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`, "\r", `\r`)
	return `"` + r.Replace(s) + `"`
}

// writeConfigFile saves the config as TOML with mode 0600: it holds the
// token. Keys with empty values are left out.
func writeConfigFile(cfg Config) error {
	var b strings.Builder
	b.WriteString("# written by `assistants login`\n")
	for _, kv := range []struct{ k, v string }{
		{"url", cfg.URL}, {"secondary_url", cfg.SecondaryURL}, {"backend", cfg.Backend}, {"password", cfg.Token}, {"password_cmd", cfg.TokenCmd},
		{"basic_user", cfg.BasicUser}, {"basic_pass", cfg.BasicPass}, {"basic_pass_cmd", cfg.BasicPassCmd},
		{"editor_keys", cfg.EditorKeys},
		{"direct_model", cfg.DirectModel}, {"direct_key_cmd", cfg.DirectKeyCmd},
		{"theme", cfg.Theme}, {"theme_light", cfg.ThemeLight}, {"theme_dark", cfg.ThemeDark},
	} {
		if kv.v != "" {
			fmt.Fprintf(&b, "%s = %s\n", kv.k, quoteTOML(kv.v))
		}
	}
	if len(cfg.SpeakCommand) > 0 { // `assistants login` rewrites the file: the setting must survive it
		quoted := make([]string, len(cfg.SpeakCommand))
		for i, arg := range cfg.SpeakCommand {
			quoted[i] = quoteTOML(arg)
		}
		fmt.Fprintf(&b, "speak_command = [%s]\n", strings.Join(quoted, ", "))
	}
	if err := os.MkdirAll(filepath.Dir(configFile()), 0o700); err != nil {
		return err
	}
	tmp := configFile() + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, configFile())
}

// errNotSignedIn is a client without a server or a password (never
// set up, or after `assistants logout`). Its exit code is the one of a
// refused password: for a script both mean "sign in first".
var errNotSignedIn = errors.New("no server configured: run `assistants login`, or set ASSISTANTS_URL and ASSISTANTS_PASSWORD")

// connect builds the API client from the configuration.
func connect() (*client.Client, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	if cfg.URL == "" || cfg.Token == "" {
		return nil, errNotSignedIn
	}
	c := client.New(cfg.URL, cfg.Token)
	c.BasicUser, c.BasicPass = cfg.BasicUser, cfg.BasicPass
	if isTTY(os.Stderr) {
		c.OnConflict = func(n int) {
			fmt.Fprintf(os.Stderr, "\033[1;97;41m SYNC PAUSED for conflicting items (%d) \033[0m Run assistants sync on the coordinator.\n", n)
		}
	}
	return c, nil
}

// first returns the first non-empty string.
func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
