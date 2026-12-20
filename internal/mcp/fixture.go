package mcp

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// StartFixture keeps the unauthenticated HTTP endpoint inside the daemon
// container so bot calls still go through their ticket and skill checks.
func StartFixture() (*Client, func(), error) {
	dir, err := os.MkdirTemp("", "assistants-mcp-")
	if err != nil {
		return nil, nil, err
	}
	socket := filepath.Join(dir, "fixture.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, nil, err
	}
	server := &http.Server{Handler: http.HandlerFunc(Fixture), ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	dialer := &net.Dialer{}
	client := NewClient("http://mcp-fixture/mcp")
	client.http.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "unix", socket)
	}}
	return client, func() {
		client.http.CloseIdleConnections()
		_ = server.Close()
		_ = os.RemoveAll(dir)
	}, nil
}

// Fixture implements the JSON response path for two stateless MCP methods.
func Fixture(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Origin") != "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if typ != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMessage))
	var msg request
	if err != nil || json.Unmarshal(body, &msg) != nil || msg.JSONRPC != "2.0" || msg.ID == 0 || !validHeaders(r, msg) {
		fixtureReply(w, http.StatusBadRequest, msg.ID, nil, &rpcError{-32600, "invalid request"})
		return
	}
	switch msg.Method {
	case "tools/list":
		fixtureReply(w, http.StatusOK, msg.ID, map[string]any{"tools": []Tool{catalog()}}, nil)
	case "tools/call":
		callCatalog(w, msg)
	default:
		fixtureReply(w, http.StatusNotFound, msg.ID, nil, &rpcError{-32601, "unknown method"})
	}
}

func validHeaders(r *http.Request, msg request) bool {
	return r.Header.Get("MCP-Protocol-Version") == Version && msg.Params.Meta[versionKey] == Version &&
		r.Header.Get("Mcp-Method") == msg.Method && r.Header.Get("Mcp-Name") == msg.Params.Name
}

func catalog() Tool {
	tool := Tool{Name: CatalogTool, Description: "Look up an entry in a synthetic library catalog. Topics: paper or garden.", InputSchema: json.RawMessage(`{"type":"object","properties":{"topic":{"type":"string"}},"required":["topic"],"additionalProperties":false}`)}
	tool.Annotations.ReadOnly = true
	return tool
}

func callCatalog(w http.ResponseWriter, msg request) {
	topic, ok := msg.Params.Arguments["topic"].(string)
	if msg.Params.Name != CatalogTool || !ok || len(msg.Params.Arguments) != 1 {
		fixtureReply(w, http.StatusBadRequest, msg.ID, nil, &rpcError{-32602, "invalid tool arguments"})
		return
	}
	text := "No catalog entry. Try paper or garden."
	switch strings.ToLower(strings.TrimSpace(topic)) {
	case "paper":
		text = "Paper Atlas — synthetic library record C-101."
	case "garden":
		text = "Pocket Garden — synthetic library record C-102."
	}
	fixtureReply(w, http.StatusOK, msg.ID, Result{Content: []Text{{Type: "text", Text: text}}}, nil)
}

func fixtureReply(w http.ResponseWriter, status, id int, value any, fault *rpcError) {
	var result json.RawMessage
	if fault == nil {
		result, _ = json.Marshal(value)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response{JSONRPC: "2.0", ID: id, Result: result, Error: fault,
		Meta: map[string]any{"io.modelcontextprotocol/serverInfo": map[string]string{"name": "Assistants Catalog Fixture", "version": "1"}},
	})
}
