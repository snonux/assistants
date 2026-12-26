package cli

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/version"
)

func TestBackendSwitch(t *testing.T) {
	directEnv(t)
	primary := loginServer(t, "user", "proxy", "shared", version.API)
	backup := loginServer(t, "", "", "shared", version.API)
	input := strings.NewReader(primary.URL + "\nuser\nproxy\nshared\n")
	if err := loginWithOptions([]string{"--secondary-url", backup.URL + "/"}, input, io.Discard); err != nil {
		t.Fatal(err)
	}
	saveDraft("same-chat", "primary draft")
	var out bytes.Buffer
	if Main([]string{"backend", "secondary"}, nil, &out, io.Discard) != 0 {
		t.Fatal("switch failed")
	}
	if !strings.Contains(out.String(), backup.URL) || strings.Contains(out.String(), "shared") {
		t.Fatal("unexpected status")
	}
	if loadState().Drafts["same-chat"] != "" {
		t.Fatal("cross-server draft")
	}
	c, err := connect()
	if err != nil || c.URL != backup.URL || c.BasicUser != "" || c.BasicPass != "" {
		t.Fatal("wrong secondary connection")
	}
	if _, err = c.Info(); err != nil {
		t.Fatal(err)
	}
	if _, err = doLogin(t, "\n\n"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := readConfigFile()
	if directServer(cfg) != backup.URL || cfg.URL != primary.URL {
		t.Fatal("login lost the selected server")
	}
	if err = runBackend([]string{"primary"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	c, err = connect()
	if err != nil || c.URL != primary.URL || loadState().Drafts["same-chat"] != "primary draft" {
		t.Fatal("primary state lost")
	}
	if _, err = c.Info(); err != nil {
		t.Fatal(err)
	}
}

func TestBackendRejectsMissingInvalidAndOverriddenSelection(t *testing.T) {
	directEnv(t)
	cfg := Config{URL: "https://primary.example.org", TokenCmd: "printf shared"}
	if err := writeConfigFile(cfg); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"unknown", "secondary"} {
		if runBackend([]string{name}, io.Discard) == nil {
			t.Fatal("accepted", name)
		}
	}
	for _, raw := range []string{"file:///path", "https://user@example.org", "https://example.org/?query"} {
		cfg.SecondaryURL = raw
		if checkBackend(cfg) == nil {
			t.Fatal("accepted", raw)
		}
	}
	cfg.SecondaryURL = "https://backup.example.org"
	if err := writeConfigFile(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASSISTANTS_URL", "https://override.example.org")
	if runBackend([]string{"secondary"}, io.Discard) == nil {
		t.Fatal("ignored environment override")
	}
	got, _ := readConfigFile()
	if got.Backend != "" || got.Token != "" || got.TokenCmd != cfg.TokenCmd {
		t.Fatal("modified file")
	}
}

func TestBackendReadsTheOldNamesAndSavesTheNew(t *testing.T) {
	directEnv(t)
	if err := writeConfigFile(Config{URL: "https://primary.example.org"}); err != nil {
		t.Fatal(err)
	}
	old := "url = \"https://primary.example.org\"\nfallback_url = \"https://second.example.org\"\nbackend = \"fallback\"\n"
	if err := os.WriteFile(configFile(), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfigFile()
	if err != nil || cfg.Backend != "secondary" || cfg.activeURL() != "https://second.example.org" {
		t.Fatalf("the old file was read as %q %q: %v", cfg.Backend, cfg.activeURL(), err)
	}
	if err := writeConfigFile(cfg); err != nil {
		t.Fatal(err)
	}
	saved, _ := os.ReadFile(configFile())
	if strings.Contains(string(saved), "fallback") || !strings.Contains(string(saved), "secondary_url = ") {
		t.Fatalf("saved as:\n%s", saved)
	}
}
