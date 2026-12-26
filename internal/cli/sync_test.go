package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSyncReviewChoices(t *testing.T) {
	t.Setenv("ASSISTANTS_PASSWORD", "pw")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, tc := range []struct{ key, choices, want string }{
		{"state/schedules", `,"choices":["local","remote"]`, "Choices: local, remote"},
		{"memory/a", `,"choices":["remote"]`, "Choices: remote"},
		{"memory/a", `,"choices":[]`, "manual reconciliation"},
		{"state/vault", "", "Choices: local, remote"},
		{"upload/a/b", "", "manual reconciliation"},
		{"memory/a", "", "Choices: local, remote, edit"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"key":%q,"local":{"hash":"a"},"remote":{"hash":"b"}%s}`, tc.key, tc.choices)
		}))
		t.Setenv("ASSISTANTS_URL", srv.URL)
		var out strings.Builder
		err := syncCommand("sync", []string{"review", strings.Repeat("a", 64)}, nil, &out)
		srv.Close()
		if err != nil || !strings.Contains(out.String(), tc.want+"\n") ||
			strings.Contains(out.String(), "Draft for review") != strings.Contains(tc.want, "edit") {
			t.Errorf("%s%s: %q, %v", tc.key, tc.choices, out.String(), err)
		}
	}
}
