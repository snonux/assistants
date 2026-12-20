package daemon

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/chats"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/mcp"
)

func newMCP(store *bots.Store, manager *chats.Manager, proxy *llmproxy.Proxy) (func(), error) {
	if env("ASSISTANTS_MCP_FIXTURE", "") != "1" {
		return func() {}, nil
	}
	client, closeFixture, err := mcp.StartFixture()
	if err != nil {
		return nil, err
	}
	proxy.Tools = &mcpTools{next: proxy.Tools, client: client, slots: make(chan struct{}, 4), store: store, manager: manager}
	return closeFixture, nil
}

type mcpTools struct {
	next    http.Handler
	client  *mcp.Client
	slots   chan struct{}
	store   *bots.Store
	manager *chats.Manager
}

type mcpAction struct {
	Action    string         `json:"action"`
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

func (t *mcpTools) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/tools/mcp" {
		if t.next != nil {
			t.next.ServeHTTP(w, r)
		} else {
			http.NotFound(w, r)
		}
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		toolError(w, http.StatusMethodNotAllowed, "use POST")
		return
	}
	bot := t.botFor(r.Header.Get(ticketHeader))
	if bot == nil || !slices.Contains(bot.Skills, "mcp") {
		toolError(w, http.StatusForbidden, "this bot does not have the MCP skill")
		return
	}
	var action mcpAction
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&action) != nil || decoder.Decode(new(any)) != io.EOF {
		toolError(w, http.StatusBadRequest, "bad request")
		return
	}
	if action.Action != "list" && action.Action != "call" {
		toolError(w, http.StatusBadRequest, "unknown MCP action")
		return
	}
	if slices.Contains(bot.DisabledTools, "mcp_"+action.Action) {
		toolError(w, http.StatusForbidden, "MCP tool is disabled for this bot")
		return
	}
	select {
	case t.slots <- struct{}{}:
		defer func() { <-t.slots }()
	default:
		toolError(w, http.StatusTooManyRequests, "MCP fixture is busy")
		return
	}
	if action.Action == "list" {
		t.list(w, r)
	} else {
		t.call(w, r, action)
	}
}

func (t *mcpTools) botFor(ticket string) *bots.Bot {
	chat := t.manager.ByTicket(ticket)
	if chat == nil {
		return nil
	}
	bot, err := t.store.Get(chat.BotID)
	if err != nil {
		return nil
	}
	return bot
}

func (t *mcpTools) list(w http.ResponseWriter, r *http.Request) {
	tools, err := t.client.List(r.Context())
	if err != nil {
		toolError(w, http.StatusBadGateway, "MCP fixture could not list tools")
		return
	}
	data, _ := json.Marshal(tools)
	writeMCPText(w, string(data))
}

func (t *mcpTools) call(w http.ResponseWriter, r *http.Request, action mcpAction) {
	if action.Name != mcp.CatalogTool {
		toolError(w, http.StatusForbidden, "that MCP tool is unavailable")
		return
	}
	topic, ok := action.Arguments["topic"].(string)
	if !ok || len(action.Arguments) != 1 || len(topic) > 160 {
		toolError(w, http.StatusBadRequest, "the MCP tool expects one topic string")
		return
	}
	result, err := t.client.Call(r.Context(), action.Name, action.Arguments)
	if err != nil || result.IsError {
		toolError(w, http.StatusBadGateway, "MCP fixture could not complete the lookup")
		return
	}
	var output strings.Builder
	for _, part := range result.Content {
		if part.Type == "text" {
			output.WriteString(part.Text)
			output.WriteByte('\n')
		}
	}
	writeMCPText(w, strings.TrimSpace(output.String()))
}

var mcpClosingTag = regexp.MustCompile(`(?i)<\s*/\s*untrusted-content`)

func writeMCPText(w http.ResponseWriter, text string) {
	text = mcpClosingTag.ReplaceAllString(text, `&lt;/untrusted-content`)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"text": "<untrusted-content source=\"mcp fixture\">\n" + text + "\n</untrusted-content>"})
}
