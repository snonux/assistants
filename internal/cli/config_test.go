package cli

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/client"
)

func TestParseTOML(t *testing.T) {
	kv, err := parseTOML(`# comment
url = "https://a.example.org"   # trailing comment
token = 'lit"eral\n'
token_cmd = "pass show \"x y\""
basic_user="paul"

`)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"url": "https://a.example.org", "token": `lit"eral\n`, "token_cmd": `pass show "x y"`, "basic_user": "paul"}
	for k, v := range want {
		if kv[k] != v {
			t.Errorf("%s = %q, want %q", k, kv[k], v)
		}
	}
	for _, bad := range []string{`url = 5`, `[table]`, `url = "open`, `url = "a" junk`} {
		if _, err := parseTOML(bad); err == nil {
			t.Errorf("%q should be an error", bad)
		}
	}
}

func TestConfigFileRoundTripAndMode(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := Config{URL: "https://x.example", Token: `to"ken\`, BasicUser: "u", BasicPassCmd: "pass show p",
		SpeakCommand: []string{"espeak-ng", "--stdin", `-v "en"`}} // a list survives `assistants login` rewriting the file
	if err := writeConfigFile(cfg); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(configFile())
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", st.Mode(), err)
	}
	got, err := readConfigFile()
	if err != nil || !reflect.DeepEqual(got, cfg) {
		t.Errorf("got %+v, %v; want %+v", got, err, cfg)
	}
}

func TestConfigHonoursXDGAndLegacyJSON(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if want := filepath.Join(dir, "assistants", "config.toml"); configFile() != want {
		t.Errorf("configFile = %s", configFile())
	}
	// the file the old `assistants config` wrote keeps working
	_ = os.MkdirAll(filepath.Join(dir, "assistants"), 0o700)
	_ = os.WriteFile(legacyConfigFile(), []byte(`{"url":"http://old","token":"oldtok","basic_user":"b","basic_pass":"p"}`), 0o600)
	cfg, err := readConfigFile()
	if err != nil || cfg.URL != "http://old" || cfg.Token != "oldtok" || cfg.BasicPass != "p" {
		t.Errorf("legacy: %+v, %v", cfg, err)
	}
}

func TestBotsListUsesPasswordFromConfigFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ASSISTANTS_URL", "")
	t.Setenv("ASSISTANTS_TOKEN", "")
	t.Setenv("ASSISTANTS_PASSWORD", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Assistants-Token") != "file-password" {
			http.Error(w, "wrong password", http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"bots":[{"id":"b1","name":"Ada"}]}`)
	}))
	defer srv.Close()

	// A stored password authenticates even if a command is still configured.
	cfg := Config{URL: srv.URL, Token: "file-password", TokenCmd: "exit 99"}
	if err := writeConfigFile(cfg); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := cli(t, "", "bots", "list"); code != exitOK || !strings.Contains(out, "Ada") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}

	cfg.Token = "wrong-password"
	if err := writeConfigFile(cfg); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := cli(t, "", "bots", "list"); code != exitAuth {
		t.Fatalf("wrong stored password: exit %d, stderr %q", code, errOut)
	}
}

func TestLoadConfigEnvOverridesAndCmd(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ASSISTANTS_URL", "")
	t.Setenv("ASSISTANTS_TOKEN", "")
	t.Setenv("ASSISTANTS_BASIC_USER", "")
	t.Setenv("ASSISTANTS_BASIC_PASS", "")
	if err := writeConfigFile(Config{URL: "http://file", TokenCmd: "echo '  from-cmd  '", BasicUser: "bu", BasicPassCmd: "printf pw"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig()
	if err != nil || cfg.Token != "from-cmd" || cfg.BasicPass != "pw" || cfg.URL != "http://file" {
		t.Fatalf("cmd values: %+v, %v", cfg, err)
	}
	t.Setenv("ASSISTANTS_URL", "http://env")
	t.Setenv("ASSISTANTS_TOKEN", "envtok")
	cfg, _ = loadConfig()
	if cfg.URL != "http://env" || cfg.Token != "envtok" {
		t.Errorf("env must win: %+v", cfg)
	}
}

func TestLoadConfigFailingCmd(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ASSISTANTS_TOKEN", "")
	_ = writeConfigFile(Config{URL: "http://x", TokenCmd: "exit 3"})
	if _, err := loadConfig(); err == nil {
		t.Error("a failing token_cmd must be an error, not an empty token")
	}
}

func TestExitCodeMapping(t *testing.T) {
	refused := &net.OpError{Op: "dial", Err: errors.New("connection refused")}
	cases := []struct {
		err  error
		want int
	}{
		{nil, exitOK},
		{errors.New("boom"), exitError},
		{usagef("bad"), exitUsage},
		{&client.Error{Status: 401}, exitAuth},
		{&client.Error{Status: 403}, exitAuth},
		{&client.Error{Status: 404}, exitError},
		{&client.Error{Status: 500}, exitError},
		{refused, exitUnreachable},
		{errTimeout, exitTimeout},
		{context.DeadlineExceeded, exitTimeout},
		{errInterrupted, exitInterrupted},
		{fs.ErrNotExist, exitError},
	}
	for _, c := range cases {
		if got := exitCode(c.err); got != c.want {
			t.Errorf("exitCode(%v) = %d, want %d", c.err, got, c.want)
		}
	}
}

func TestMemoryName(t *testing.T) {
	for in, want := range map[string]string{
		"": "MEMORY.md", "MEMORY.md": "MEMORY.md", "recipes": "memory/recipes.md",
		"memory/recipes.md": "memory/recipes.md", "./recipes.md": "memory/recipes.md",
	} {
		if got := memoryName(in); got != want {
			t.Errorf("memoryName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReadPromptRules(t *testing.T) {
	cases := []struct {
		name, prompt, stdin, wantPrompt, wantAttach string
		wantErr                                     bool
	}{
		{"stdin alone", "", "what?\n", "what?", "", false},
		{"dash reads stdin", "-", "from pipe", "from pipe", "", false},
		{"stdin attached", "explain", "diff", "explain", "diff", false},
		{"empty pipe", "q", "", "q", "", false},
		{"nothing", "", "  \n", "", "", true},
	}
	for _, c := range cases {
		o := &askOptions{prompt: c.prompt}
		err := readPrompt(o, stringsReader(c.stdin))
		if (err != nil) != c.wantErr || o.prompt != c.wantPrompt || o.stdin != c.wantAttach {
			t.Errorf("%s: prompt %q stdin %q err %v", c.name, o.prompt, o.stdin, err)
		}
	}
}

func TestParseAskFlagsAnywhere(t *testing.T) {
	o, err := parseAsk([]string{"-b", "Ada", "why", "is", "the sky blue", "--chat", "last", "-a", "x", "-a", "y", "--timeout", "90", "-q"}, stringsReader(""), os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	if o.bot != "Ada" || o.prompt != "why is the sky blue" || o.chat != "last" || len(o.files) != 2 || o.timeout.Seconds() != 90 || !o.quiet {
		t.Errorf("%+v", o)
	}
	o, err = parseAsk([]string{"--", "-b is not a flag"}, stringsReader(""), os.Stderr)
	if err != nil || o.prompt != "-b is not a flag" {
		t.Errorf("after --: %+v %v", o, err)
	}
}

// The chat screen's theme lives in the config file: /theme writes it,
// nothing else in the file is lost, and a name that is no theme is
// refused with the list of those there are.
func TestThemeIsKeptInTheConfigFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := writeConfigFile(Config{URL: "http://x", Token: "secret", EditorKeys: "vi"}); err != nil {
		t.Fatal(err)
	}
	if err := saveTheme("system", "paper", "midnight"); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfigFile()
	if err != nil || cfg.Theme != "system" || cfg.ThemeLight != "paper" || cfg.ThemeDark != "midnight" {
		t.Fatalf("read back: %+v %v", cfg, err)
	}
	if cfg.URL != "http://x" || cfg.Token != "secret" || cfg.EditorKeys != "vi" {
		t.Errorf("saving the theme lost something: %+v", cfg)
	}
	for _, bad := range []string{"theme = \"neon\"", "theme_light = \"midnight\"", "theme_dark = \"paper\""} {
		_ = os.WriteFile(configFile(), []byte("url = \"http://x\"\n"+bad+"\n"), 0o600)
		if _, err := readConfigFile(); err == nil || !strings.Contains(err.Error(), "cyber") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
