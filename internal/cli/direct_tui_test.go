package cli

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/direct"
)

const testServer = "https://server.invalid"

// A key that is merely in the environment is no consent to send chats to
// OpenRouter; a line in the file is.
func TestDirectStartsByItselfOnlyWhenSetUp(t *testing.T) {
	directEnv(t)
	t.Setenv("OPENROUTER_API_KEY", "fixture")
	for _, c := range []struct {
		cfg  Config
		auto bool
	}{{Config{}, false}, {Config{DirectModel: "a/b"}, true}, {Config{DirectKeyCmd: "printf key"}, true}} {
		d, err := directOptions(c.cfg, testServer)
		if err != nil || d.Auto != c.auto {
			t.Errorf("%+v: auto %v, %v", c.cfg, d.Auto, err)
		}
	}
	if _, err := directOptions(Config{DirectModel: "no model"}, testServer); err == nil {
		t.Error("a model that is none was accepted")
	}
}

func TestDirectOpensWithoutServer(t *testing.T) {
	directEnv(t)
	d, err := directOptions(Config{DirectModel: "a/b"}, testServer)
	if err != nil {
		t.Fatal(err)
	}
	if openOffline(d, testServer) {
		t.Fatal("opened without knowing any bot")
	}
	d.SaveBots([]client.BotSummary{{Bot: bots.Bot{ID: "1", Name: "Ada", Persona: "kind", Web: true}}, {Bot: bots.Bot{ID: "2", Name: "Bob"}}})
	if !openOffline(d, testServer) || !d.Offline || len(d.Bots) != 2 {
		t.Fatalf("got %+v", d)
	}
	if ada, bob := d.Bots[0], d.Bots[1]; ada.Persona != "kind" || !ada.Web || bob.Web {
		t.Errorf("profiles lost something: %+v %+v", ada, bob)
	}
	d.Auto = false
	if openOffline(d, testServer) {
		t.Error("opened although Direct mode was not set up")
	}
}

// The web is a bot's default, also in a file from before it was kept.
func TestDirectOldProfilesHaveWeb(t *testing.T) {
	directEnv(t)
	if err := saveProfiles(testServer, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profilePath(testServer), []byte(`[{"ID":"1","Name":"Ada"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if list, err := directBots(testServer); err != nil || len(list) != 1 || !list[0].Web {
		t.Errorf("got %+v, %v", list, err)
	}
}

func TestDirectKeyIsAskedForOnce(t *testing.T) {
	directEnv(t)
	count := t.TempDir() + "/count"
	key := onceKey(Config{DirectKeyCmd: "echo x >> " + count + "; printf fixture"})
	for range 2 {
		if k, err := key(); k != "fixture" || err != nil {
			t.Fatalf("got %q, %v", k, err)
		}
	}
	if data, _ := os.ReadFile(count); string(data) != "x\n" {
		t.Errorf("the command ran %d times", strings.Count(string(data), "x"))
	}
}

func TestLogoutDeletesDirectData(t *testing.T) {
	directEnv(t)
	// The password is the one of both servers, so both are left.
	const other = "https://secondary.invalid"
	if err := writeConfigFile(Config{URL: testServer, SecondaryURL: other + "/", Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	store, second := directStore(testServer), directStore(other)
	turns := []client.Exchange{{ID: "1", Prompt: "q", Answer: "a"}, {ID: "2", Prompt: "q", Answer: "a"}}
	if err := errors.Join(saveProfiles(testServer, nil), store.Save(&direct.Thread{Bot: "1", Turns: turns}),
		saveProfiles(other, nil), second.SaveLast(direct.Thread{Bot: "1", Chat: "c", History: turns})); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runLogout(&out); err != nil || !strings.Contains(out.String(), "2 answers of Direct mode") {
		t.Errorf("said %q, %v", out.String(), err)
	}
	for _, path := range []string{profilePath(testServer), store.Dir, profilePath(other), second.Dir} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there", path)
		}
	}
}
