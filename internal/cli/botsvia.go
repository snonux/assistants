package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/client"
	"github.com/snonux/assistants/internal/sessions"
)

// via reads the other bots for a bot's shell through the server's tool
// route on loopback. Every bot runs as a Linux user of its own and
// cannot open another bot's files; the server can, and does it for a
// bot whose profile has the bots skill. The call carries the chat's
// ticket from pi's environment: no token, the agent container has none.
// The list of the bots is still read from the profiles on the config
// mount, which every bot may read.
type via struct {
	config, proxy, ticket string
}

// viaServer returns the source for a bot's shell, or nil where there is
// no ticket (a pi of an older server, a person's shell).
func viaServer(config string) source {
	ticket, proxy := os.Getenv("ASSISTANTS_TICKET"), os.Getenv("ASSISTANTS_PROXY")
	if ticket == "" || proxy == "" {
		return nil
	}
	return &via{config: config, proxy: proxy, ticket: ticket}
}

func (v *via) Bots() ([]bots.Bot, error) {
	store, err := bots.NewStore(v.config, nil)
	if err != nil {
		return nil, err
	}
	return store.List()
}

// ask posts one question about a bot and decodes the answer into out.
func (v *via) ask(out any, action, botID, chatID, query string) error {
	body, _ := json.Marshal(map[string]string{"action": action, "bot": botID, "chat": chatID, "query": query})
	req, err := http.NewRequest(http.MethodPost, v.proxy+"/tools/bots", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Assistants-Ticket", v.ticket)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error string }
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			e.Error = resp.Status
		}
		return errors.New("the server did not give this bot the other bot's files: " + e.Error)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("the server's answer: %w", err)
	}
	return nil
}

func (v *via) Memory(botID string) ([]client.MemoryFile, error) {
	var a struct{ Files []client.MemoryFile }
	return a.Files, v.ask(&a, "memory", botID, "", "")
}

func (v *via) Search(botID, query string) ([]sessions.Hit, error) {
	var a struct{ Hits []sessions.Hit }
	return a.Hits, v.ask(&a, "search", botID, "", query)
}

func (v *via) Chats(botID string) ([]sessions.Info, error) {
	var a struct{ Chats []sessions.Info }
	return a.Chats, v.ask(&a, "chats", botID, "", "")
}

func (v *via) Messages(botID, chatID string) (*sessions.Session, error) {
	var a struct{ Session *sessions.Session }
	return a.Session, v.ask(&a, "messages", botID, chatID, "")
}
