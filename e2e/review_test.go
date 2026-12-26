//go:build e2e

package e2e

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"git.buetow.org/assistants/internal/replica"
)

// Send only synthetic text when explicitly requested. Test a real draft
// separately from the isolated two-server test, which has no internet.
func TestLiveReview(t *testing.T) {
	model := os.Getenv("E2E_REVIEW_MODEL")
	if model == "" {
		t.Skip("set E2E_REVIEW_MODEL to exercise the provider")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	draft, err := replica.Reviewer(os.Getenv("OPENROUTER_API_KEY"), model)(ctx, "memory/example", []byte("Shopping list"), []byte("Shopping list: plums"), []byte("Shopping list: apples"))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{"plums", "apples"} {
		if !strings.Contains(strings.ToLower(draft), item) {
			t.Fatal("draft omitted a supplied item")
		}
	}
}
