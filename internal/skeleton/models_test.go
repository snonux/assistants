package skeleton

import (
	"encoding/json"
	"os"
	"testing"
)

// The provider caches (and a local model's own prompt cache) only help
// while every request starts with the bytes of the one before. pi keeps
// it so when a model may get system messages mid-conversation: a changed
// memory index or date is then appended as a patch. Without the flag pi
// rewrites the leading system message, and the whole conversation is
// read again after every /remember. OpenRouter also needs the session
// header to keep a chat on the upstream that holds its cache; pi only
// sends it by itself when the address is openrouter.ai, and ours is the
// proxy's.
func TestModelsKeepThePromptCache(t *testing.T) {
	data, err := os.ReadFile("../../agent/pi/models.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Providers map[string]struct {
			Compat map[string]any `json:"compat"`
			Models []struct {
				ID     string         `json:"id"`
				Compat map[string]any `json:"compat"`
			} `json:"models"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	for name, p := range cfg.Providers {
		for _, m := range p.Models {
			flag := func(key string) bool {
				if v, ok := m.Compat[key]; ok {
					return v == true
				}
				return p.Compat[key] == true
			}
			if !flag("supportsMidConvoSystemMessages") {
				t.Errorf("%s/%s: supportsMidConvoSystemMessages is not set", name, m.ID)
			}
			if name == "openrouter" && !flag("sendSessionAffinityHeaders") {
				t.Errorf("%s/%s: sendSessionAffinityHeaders is not set", name, m.ID)
			}
		}
	}
}
