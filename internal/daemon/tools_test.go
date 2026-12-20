package daemon

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/vault"
)

func TestSavedFetchGatewayRequiresWebAndVaultAssignment(t *testing.T) {
	const botID = "7fcfc571-ed7e-44ba-9de9-4bb15cd06171"
	const origin = "https://example.org"
	config := t.TempDir()
	store, err := bots.NewStore(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	book, err := vault.Open(filepath.Join(config, "vault"), "fixture-key", "", bots.NewID)
	if err != nil {
		t.Fatal(err)
	}
	label, username, password := "Gazette", "reader", "fixture-password"
	origins := []string{origin}
	login, err := book.Create(vault.Change{Label: &label, Username: &username, Password: &password, Origins: &origins})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(config, "bots", botID)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	gateway := &tools{srv: &api.Server{Bots: store, Vault: book}}
	for _, tt := range []struct {
		name        string
		web         bool
		assignments []string
		want        bool
	}{
		{name: "assigned with web enabled", web: true, assignments: []string{login.ID}, want: true},
		{name: "assigned with web disabled", assignments: []string{login.ID}},
		{name: "web enabled without assignment", web: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data, err := json.Marshal(bots.Bot{Web: tt.web, Vault: tt.assignments})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "bot.json"), data, 0o600); err != nil {
				t.Fatal(err)
			}
			user, secret, err := gateway.savedFetchLogin(botID, label, origin)
			if tt.want {
				if err != nil || user != username || secret != password {
					t.Fatal("configured bot did not receive its assigned login")
				}
			} else if err == nil || user != "" || secret != "" {
				t.Fatal("gateway returned a login without the required bot configuration")
			}
		})
	}
}

// The kernel's table names the user at the other end of a loopback
// connection: here both ends are this test.
func TestCallerUID(t *testing.T) {
	if got, err := procAddr("127.0.0.1:8081"); err != nil || got != "0100007F:1F91" {
		t.Fatalf("procAddr: %q %v", got, err)
	}
	if got, err := procAddr("[::1]:8081"); err != nil || got != "00000000000000000000000001000000:1F91" {
		t.Errorf("procAddr IPv6: %q %v", got, err)
	}
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc/net/tcp")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if uid, err := callerUID(conn.LocalAddr().String(), ln.Addr().String()); err != nil || uid != os.Getuid() {
		t.Errorf("caller: uid %d, %v; want %d", uid, err, os.Getuid())
	}
	// Another listener's port: this socket is not a call to it.
	if _, err := callerUID(conn.LocalAddr().String(), "127.0.0.1:1"); err == nil {
		t.Error("a socket to another port was taken for a caller")
	}
	if ln6, err := net.Listen("tcp6", "[::1]:0"); err == nil {
		defer ln6.Close()
		conn6, err := net.Dial("tcp6", ln6.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn6.Close()
		if uid, err := callerUID(conn6.LocalAddr().String(), ln6.Addr().String()); err != nil || uid != os.Getuid() {
			t.Errorf("IPv6 caller: uid %d, %v; want %d", uid, err, os.Getuid())
		}
	}
}

func testTools(botUsers, usersKnown bool, uid int, ticketKnown, uidKnown bool, next http.Handler) *tools {
	return &tools{
		srv:        &api.Server{BotUsers: func() (bool, bool) { return botUsers, usersKnown }},
		ticketUser: func(string) (int, bool, bool) { return uid, ticketKnown, uidKnown },
		next:       next,
		listen:     "127.0.0.1:1",
	}
}

func serveTools(t *tools, remote string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8081/tools/test", nil)
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()
	t.ServeHTTP(rec, req)
	return rec
}

func loopConn(t *testing.T) (remote, listen string) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	conn, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn.LocalAddr().String(), ln.Addr().String()
}

func TestToolCallerChecks(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("next")) })
	remote, listen := loopConn(t)

	ok := testTools(true, true, os.Getuid(), true, true, next)
	ok.listen = listen
	if rec := serveTools(ok, remote); rec.Code != 200 || rec.Body.String() != "next" {
		t.Errorf("the right user: %d %q", rec.Code, rec.Body)
	}

	// A ticket in another bot user's hands.
	wrong := testTools(true, true, os.Getuid()+1, true, true, next)
	wrong.listen = listen
	if rec := serveTools(wrong, remote); rec.Code != http.StatusUnauthorized {
		t.Errorf("another user: %d, want 401", rec.Code)
	}

	// The kernel cannot name the caller: refuse, never let it through.
	unknown := testTools(true, true, os.Getuid(), true, true, next)
	unknown.listen = "127.0.0.1:1"
	if rec := serveTools(unknown, remote); rec.Code != http.StatusUnauthorized {
		t.Errorf("unknown caller: %d, want 401", rec.Code)
	}

	// The runner has not named the user yet, or does not know the
	// ticket at all.
	for name, tt := range map[string]*tools{
		"uid not known":  testTools(true, true, 0, true, false, next),
		"runner unknown": testTools(false, false, 0, true, true, next),
		"unknown ticket": testTools(true, true, 0, false, false, next),
	} {
		if rec := serveTools(tt, remote); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", name, rec.Code)
		}
	}

	// ASSISTANTS_BOT_USERS=off: all bots are one user, so the ticket is
	// the only possible check, and it still has to be known.
	off := testTools(false, true, 0, true, false, next)
	if rec := serveTools(off, remote); rec.Code != 200 {
		t.Errorf("one user for all bots: %d, want 200", rec.Code)
	}
}
