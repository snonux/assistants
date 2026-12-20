// Package mcp implements the stateless, read-only MCP fixture connection.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"
)

const (
	Version     = "2026-07-28"
	CatalogTool = "lookup_catalog"
	maxMessage  = 32 << 10
	versionKey  = "io.modelcontextprotocol/protocolVersion"
)

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations struct {
		ReadOnly bool `json:"readOnlyHint"`
	} `json:"annotations"`
}

type Text struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type Result struct {
	Content []Text `json:"content"`
	IsError bool   `json:"isError"`
}

type params struct {
	Name      string         `json:"name,omitempty"`
	Arguments map[string]any `json:"arguments,omitempty"`
	Meta      map[string]any `json:"_meta"`
}

type request struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  params `json:"params"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
	Meta    map[string]any  `json:"_meta,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type Client struct {
	endpoint string
	http     *http.Client
}

// NewClient uses a server-owned endpoint. It never follows redirects or
// takes a destination from tool arguments.
func NewClient(endpoint string) *Client {
	return &Client{endpoint: endpoint, http: &http.Client{Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *Client) List(ctx context.Context) ([]Tool, error) {
	var result struct {
		Tools []Tool `json:"tools"`
	}
	if err := c.call(ctx, "tools/list", params{}, &result); err != nil {
		return nil, err
	}
	var allowed []Tool
	for _, tool := range result.Tools {
		if tool.Name == CatalogTool && tool.Annotations.ReadOnly {
			allowed = append(allowed, tool)
		}
	}
	return allowed, nil
}

func (c *Client) Call(ctx context.Context, name string, args map[string]any) (Result, error) {
	var result Result
	if name != CatalogTool {
		return result, errors.New("that MCP tool is unavailable")
	}
	err := c.call(ctx, "tools/call", params{Name: name, Arguments: args}, &result)
	return result, err
}

func (c *Client) call(ctx context.Context, method string, p params, result any) error {
	p.Meta = map[string]any{versionKey: Version, "io.modelcontextprotocol/clientInfo": map[string]string{"name": "Assistants", "version": "1"}}
	data, err := json.Marshal(request{JSONRPC: "2.0", ID: 1, Method: method, Params: p})
	if err != nil || len(data) > maxMessage {
		return errors.New("invalid MCP arguments")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(data))
	if err != nil {
		return errors.New("invalid MCP endpoint")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", Version)
	req.Header.Set("Mcp-Method", method)
	if p.Name != "" {
		req.Header.Set("Mcp-Name", p.Name)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("could not reach the MCP fixture")
	}
	defer func() { _ = resp.Body.Close() }()
	typ, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || typ != "application/json" {
		return errors.New("unexpected MCP response")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMessage+1))
	var reply response
	if err != nil || len(body) > maxMessage || json.Unmarshal(body, &reply) != nil || reply.JSONRPC != "2.0" || reply.ID != 1 || reply.Error != nil || len(reply.Result) == 0 || json.Unmarshal(reply.Result, result) != nil {
		return errors.New("invalid MCP response")
	}
	return nil
}
