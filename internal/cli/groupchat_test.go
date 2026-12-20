package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"git.buetow.org/assistants/internal/client"
)

func TestGroupCommandReadsAndSendsThroughTheRoom(t *testing.T) {
	var sent struct{ ID, Text string }
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/group-chat" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPost {
			if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
				t.Error(err)
			}
			w.WriteHeader(http.StatusAccepted)
			return
		}
		_ = json.NewEncoder(w).Encode(client.GroupChat{
			Participants: []client.GroupParticipant{{Handle: "ada"}},
			Messages: []client.GroupMessage{
				{ID: sent.ID, Name: "You", Text: sent.Text},
				{ID: "answer", BotID: "bot-a", Name: "Ada", Text: "Hello, group."},
			},
		})
	}))
	defer srv.Close()
	t.Setenv("ASSISTANTS_URL", srv.URL)
	t.Setenv("ASSISTANTS_PASSWORD", "test-token")
	out, stderr, status := cli(t, "", "group", "Hello", "@ada")
	if status != 0 || !strings.Contains(out, "Ada: Hello, group.") {
		t.Fatalf("group send: exit %d, stdout %q, stderr %q", status, out, stderr)
	}
	out, stderr, status = cli(t, "", "group")
	if status != 0 || !strings.Contains(out, "Participants: @ada") || !strings.Contains(out, "You: Hello @ada") {
		t.Fatalf("group history: exit %d, stdout %q, stderr %q", status, out, stderr)
	}
}
