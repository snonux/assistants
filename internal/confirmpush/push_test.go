package confirmpush

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestApprovalPush(t *testing.T) {
	sent := make(chan [3]string, 2)
	relay := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent <- [3]string{r.URL.RequestURI(), r.Header.Get("TTL"), r.Header.Get("Content-Encoding")}
		w.WriteHeader(http.StatusCreated)
	}))
	defer relay.Close()
	board, err := Open(relay.URL, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for path, perm := range map[string]os.FileMode{board.dir: 0o700, filepath.Join(board.dir, "devices.json"): 0o600} {
		stat, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if stat.Mode().Perm() != perm {
			t.Fatalf("registry permissions: %o", stat.Mode().Perm())
		}
	}
	board.client = relay.Client()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	subscription := Subscription{Endpoint: relay.URL + "/upABCDEFGHIJKL?up=1", P256dh: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), Auth: base64.RawURLEncoding.EncodeToString(make([]byte, 16))}
	id := "de305d54-75b4-431b-adb2-eb6b9e546014"
	for _, wrong := range []string{"https://example.test/upABCDEFGHIJKL", relay.URL + "/admin", relay.URL + "/upABCDEFGHIJKL?extra=1"} {
		invalid := subscription
		invalid.Endpoint = wrong
		if board.Put(id, invalid) == nil {
			t.Fatalf("accepted %s", wrong)
		}
	}
	if err := board.Put(id, subscription); err != nil {
		t.Fatal(err)
	}
	board, err = Open(relay.URL, board.dir)
	if err != nil {
		t.Fatal(err)
	}
	board.client = relay.Client()
	board.Notify(time.Now().Add(-time.Second))
	board.Notify(time.Now().Add(25 * time.Second))
	select {
	case request := <-sent:
		ttl, err := strconv.Atoi(request[1])
		if request[0] != "/upABCDEFGHIJKL?up=1&cache=no" || err != nil || ttl <= 0 || ttl > 25 || request[2] != "aes128gcm" {
			t.Fatalf("unexpected push: %v", request)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no live approval was shipped")
	}
	if err := board.Delete(id); err != nil {
		t.Fatal(err)
	}
	board.Notify(time.Now().Add(time.Minute))
	select {
	case request := <-sent:
		t.Fatalf("unexpected push: %v", request)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestRelayMustBeAnHTTPSOrigin(t *testing.T) {
	for _, host := range []string{"http://example.test", "https://example.test/private", "https://user@example.test", "https://example.test?x=1"} {
		if _, err := Open(host, t.TempDir()); err == nil {
			t.Fatalf("accepted %s", host)
		}
	}
	u, _ := url.Parse("https://example.test")
	_, err := Open(strings.TrimSuffix(u.String(), "/")+"/", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
}

func TestOpenRejectsInvalidRegistry(t *testing.T) {
	const origin = "https://relay.example.test"
	for name, contents := range map[string]string{
		"malformed JSON":       "{",
		"missing public key":   `{"Private":"private","Devices":{}}`,
		"missing private key":  `{"Public":"public","Devices":{}}`,
		"missing device table": `{"Public":"public","Private":"private"}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "devices.json")
			if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			if relay, err := Open(origin, dir); relay != nil || err == nil {
				t.Fatal("opened an invalid approval registry")
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != contents {
				t.Fatalf("opening an invalid registry modified it: %q, %v", got, err)
			}
		})
	}
}

func TestOpenRejectsInvalidRegistryPaths(t *testing.T) {
	const origin = "https://relay.example.test"
	dir := t.TempDir()
	path := filepath.Join(dir, "devices.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if relay, err := Open(origin, dir); relay != nil || err == nil {
		t.Fatal("opened a directory as the approval registry")
	}
	path = filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if relay, err := Open(origin, path); relay != nil || err == nil {
		t.Fatal("opened an approval registry under a regular file")
	}
}
