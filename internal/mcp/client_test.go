package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUnauthenticatedFixture(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(Fixture))
	defer server.Close()
	client := NewClient(server.URL + "/mcp")
	list, err := client.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != CatalogTool || !list[0].Annotations.ReadOnly {
		t.Fatalf("unexpected tools: %+v", list)
	}
	result, err := client.Call(t.Context(), CatalogTool, map[string]any{"topic": "paper"})
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError || len(result.Content) != 1 || !strings.Contains(result.Content[0].Text, "Paper Atlas") {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestFixtureHTTPContract(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, mediaType string
		status                        int
	}{
		{"unknown path", http.MethodPost, "/other", "application/json", http.StatusNotFound},
		{"unsupported method", http.MethodGet, "/mcp", "", http.StatusMethodNotAllowed},
		{"unsupported content type", http.MethodPost, "/mcp", "text/plain", http.StatusUnsupportedMediaType},
		{"missing protocol headers", http.MethodPost, "/mcp", "application/json", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			req.Header.Set("Content-Type", tc.mediaType)
			rec := httptest.NewRecorder()
			Fixture(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d", rec.Code, tc.status)
			}
			if tc.status == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != http.MethodPost {
				t.Fatalf("Allow header %q, want POST", rec.Header().Get("Allow"))
			}
		})
	}
}

func TestFixtureRejectsUnauthorisedToolWithoutCallingServer(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		Fixture(w, r)
	}))
	defer server.Close()
	if _, err := NewClient(server.URL).Call(context.Background(), "set_catalog", nil); err == nil {
		t.Fatal("an unregistered tool was accepted")
	}
	if called {
		t.Fatal("unregistered tool reached the fixture")
	}
}
