package client

import "strings"

// Where a model is hosted. The server names it (GET /api/models:
// host, hosted, hosted_short) so that a new host needs no change here;
// the table below is only for a server before 0.4.4, which sends
// none of it.

// Host is where a model runs: Kind is "cloud" or "local".
type Host struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Short string `json:"short"`
	Kind  string `json:"kind"`
}

// oldHosts are the labels of the two providers an older server names,
// long and short.
var oldHosts = map[string][2]string{
	"ollama":     {"Ollama API", "Ollama"},
	"openrouter": {"OpenRouter API", "OpenRouter"},
}

// Where is the line a model list shows beside the model's name:
// "Ollama API", or for a simulated model both facts ("OpenRouter API,
// paced like a Mac Studio M5 Max 64GB"). "" when nothing is known.
func (m Model) Where() string {
	if m.Hosted != "" {
		return Printable(m.Hosted)
	}
	return m.oldWhere(0, ", paced like a Mac Studio", "paced like a Mac Studio")
}

// WhereShort is Where for a place with little room: "OpenRouter",
// "OpenRouter · simulated Mac".
func (m Model) WhereShort() string {
	if m.HostedShort != "" {
		return Printable(m.HostedShort)
	}
	return m.oldWhere(1, " · simulated Mac", "simulated Mac")
}

// oldWhere makes the line from provider and simulated, as a server
// before 0.4.4 sends them: sim is added to a host, alone stands for a
// simulated model whose host is not known.
func (m Model) oldWhere(form int, sim, alone string) string {
	host := Printable(m.Provider) // a provider this client has no words for: its name
	if labels, ok := oldHosts[m.Provider]; ok {
		host = labels[form]
	}
	switch {
	case !m.Simulated:
		return host
	case host == "":
		return alone
	}
	return host + sim
}

// HostShort is the host alone, short ("OpenRouter"), also for a
// simulated model: for the status line, where the model's name already
// says that it is simulated and the row has no room to say it twice.
func (m Model) HostShort() string {
	if m.Host.Short != "" {
		return Printable(m.Host.Short)
	}
	sim := m
	sim.Simulated = false
	return sim.oldWhere(1, "", "")
}

// NameAndHost is a chosen model in one line: "gemma4 31B · Ollama".
// The name comes first, so that a line that is cut keeps it.
func (m Model) NameAndHost() string {
	name := m.Name
	if name == "" {
		name = m.ID
	}
	return strings.TrimSuffix(name+" · "+m.WhereShort(), " · ")
}
