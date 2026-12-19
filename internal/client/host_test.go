package client

import "testing"

// The server's words win; without them (a server before 0.4.4) the
// line is made from provider and simulated.
func TestModelWhere(t *testing.T) {
	cases := []struct {
		m                 Model
		where, short, row string
	}{
		{Model{Name: "Q", Provider: "openrouter", Hosted: "Local Mac", HostedShort: "Mac", Host: Host{ID: "mac", Label: "Local Mac", Short: "Mac", Kind: "local"}},
			"Local Mac", "Mac", "Q · Mac"}, // a host this client never heard of
		{Model{Name: "G", Provider: "ollama"}, "Ollama API", "Ollama", "G · Ollama"},
		{Model{Name: "Q", Provider: "openrouter", Simulated: true}, "OpenRouter API, paced like a Mac Studio", "OpenRouter · simulated Mac", "Q · OpenRouter · simulated Mac"},
		{Model{Name: "X", Provider: "garage"}, "garage", "garage", "X · garage"},
		{Model{ID: "a/b"}, "", "", "a/b"},
		{Model{Name: "S", Simulated: true}, "paced like a Mac Studio", "simulated Mac", "S · simulated Mac"},
	}
	for _, c := range cases {
		if got := c.m.Where(); got != c.where {
			t.Errorf("Where(%+v) = %q, want %q", c.m, got, c.where)
		}
		if got := c.m.WhereShort(); got != c.short {
			t.Errorf("WhereShort(%+v) = %q, want %q", c.m, got, c.short)
		}
		if got := c.m.NameAndHost(); got != c.row {
			t.Errorf("NameAndHost(%+v) = %q, want %q", c.m, got, c.row)
		}
	}
	if got := (Model{Provider: "openrouter", Simulated: true}).HostShort(); got != "OpenRouter" {
		t.Errorf("HostShort of a simulated model: %q", got)
	}
}
