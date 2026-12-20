package vault

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func init() { kdfIterations = 1000 }

func ptr[T any](v T) *T { return &v }

func open(t *testing.T, dir, key string) *Store {
	t.Helper()
	n := 0
	s, err := Open(filepath.Join(dir, "vault"), key, filepath.Join(dir, "vault.key"), func() string {
		n++
		return fmt.Sprintf("id-%d-%d", len(key), n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func gazette() Change {
	return Change{Label: ptr("Gazette"), Origins: ptr([]string{"https://Example.org:443/login"}),
		Username: ptr("ada"), Password: ptr("lovelace-1815"), Notes: ptr("members' area")}
}

// The file on disk holds nothing readable, opens again with the key and
// with no other, and notices a change.
func TestEncryptedAtRest(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, "a-key-of-the-operator")
	in, err := s.Create(gazette())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "vault", "vault.enc")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, plain := range []string{"lovelace-1815", "ada", "Gazette", "example.org"} {
		if bytes.Contains(raw, []byte(plain)) {
			t.Errorf("the vault file holds %q in the clear", plain)
		}
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Errorf("vault file mode %v", st.Mode().Perm())
	}
	if st, _ := os.Stat(filepath.Dir(file)); st.Mode().Perm() != 0o700 {
		t.Errorf("vault directory mode %v", st.Mode().Perm())
	}
	again := open(t, dir, "a-key-of-the-operator")
	if pw, err := again.Secret(in.ID); err != nil || pw != "lovelace-1815" {
		t.Fatalf("reopened: %q %v", pw, err)
	}
	if _, err := Open(filepath.Join(dir, "vault"), "another key", "", nil); err == nil {
		t.Error("the vault opened with a wrong key")
	}
	raw[len(raw)-10] ^= 1
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(filepath.Join(dir, "vault"), "a-key-of-the-operator", "", nil); err == nil {
		t.Error("a changed vault file opened")
	}
}

// Without a key from the environment one is made, kept 0600, and used
// again at the next start.
func TestLocalKey(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, "")
	in, err := s.Create(gazette())
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, "vault.key"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", st, err)
	}
	if pw, err := open(t, dir, "").Secret(in.ID); err != nil || pw != "lovelace-1815" {
		t.Fatalf("second start: %q %v", pw, err)
	}
}

// What the clients get never holds the password, and an update without
// one keeps it.
func TestInfoHasNoPassword(t *testing.T) {
	s := open(t, t.TempDir(), "k")
	in, err := s.Create(gazette())
	if err != nil {
		t.Fatal(err)
	}
	if in.Origins[0] != "https://example.org" || in.Username != "ada" {
		t.Fatalf("created: %+v", in)
	}
	up, err := s.Update(in.ID, Change{Label: ptr("  Rila   Gazette "), Password: ptr("")})
	if err != nil || up.Label != "Rila Gazette" {
		t.Fatalf("update: %+v %v", up, err)
	}
	if pw, _ := s.Secret(in.ID); pw != "lovelace-1815" {
		t.Errorf("an update without a password changed it to %q", pw)
	}
	for _, v := range []any{in, up, s.List()} {
		if strings.Contains(fmt.Sprintf("%+v", v), "lovelace") {
			t.Errorf("a view of the vault holds the password: %+v", v)
		}
	}
	if err := s.Delete(in.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Secret(in.ID); err != ErrNotFound {
		t.Errorf("after delete: %v", err)
	}
}

func TestCreateNeedsItsParts(t *testing.T) {
	s := open(t, t.TempDir(), "k")
	for name, c := range map[string]Change{
		"no password": {Label: ptr("x"), Origins: ptr([]string{"https://a.test"})},
		"no site":     {Label: ptr("x"), Password: ptr("p")},
		"no label":    {Origins: ptr([]string{"https://a.test"}), Password: ptr("p")},
		"ftp":         {Label: ptr("x"), Origins: ptr([]string{"ftp://a.test"}), Password: ptr("p")},
		"newline":     {Label: ptr("x"), Origins: ptr([]string{"https://a.test"}), Password: ptr("p\nq")},
	} {
		if _, err := s.Create(c); err == nil {
			t.Errorf("%s: created", name)
		}
	}
	if len(s.List()) != 0 {
		t.Errorf("a refused entry was stored: %+v", s.List())
	}
}

func TestOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://Example.org/login?x=1": "https://example.org",
		"example.org":                   "https://example.org",
		"https://example.org:443":       "https://example.org",
		"http://example.org:80/":        "http://example.org",
		"https://example.org:8443":      "https://example.org:8443",
		"http://127.0.0.1:8701/login":   "http://127.0.0.1:8701",
		"https://[::1]:8443/":           "https://[::1]:8443",
	} {
		if got, err := Origin(in); err != nil || got != want {
			t.Errorf("Origin(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "https://user:pw@example.org", "https://", "https://*.example.org"} {
		if got, err := Origin(bad); err == nil {
			t.Errorf("Origin(%q) = %q, want an error", bad, got)
		}
	}
}

// The match is exact: look-alikes, subdomains, other ports and the
// plain-http twin are other sites.
func TestOriginsAreNotLookAlikes(t *testing.T) {
	want, _ := Origin("https://example.org")
	for _, other := range []string{"http://example.org", "https://example.org:8443", "https://www.example.org",
		"https://example.org.evil.test", "https://evil.test/https://example.org", "https://example.org@evil.test",
		"https://examp1e.org", "https://example.org.", "https://xn--exmple-cua.org"} {
		if got, err := Origin(other); err == nil && got == want {
			t.Errorf("%q counts as %q", other, want)
		}
	}
}

func TestPick(t *testing.T) {
	s := open(t, t.TempDir(), "k")
	a, _ := s.Create(gazette())
	b, _ := s.Create(Change{Label: ptr("Bank"), Origins: ptr([]string{"https://bank.test"}), Password: ptr("not-a-real-password")})
	c, _ := s.Create(Change{Label: ptr("Other"), Origins: ptr([]string{"https://other.test"}), Password: ptr("not-a-real-password")})
	allowed := []string{a.ID, b.ID}
	for name, want := range map[string]string{"gazette": a.ID, "Bank": b.ID, "example.org": a.ID, "https://bank.test/x": b.ID, a.ID: a.ID} {
		if got, err := s.Pick(allowed, name, ""); err != nil || got.ID != want {
			t.Errorf("Pick(%q) = %+v, %v", name, got, err)
		}
	}
	if got, err := s.Pick(allowed, "", "https://bank.test"); err != nil || got.ID != b.ID {
		t.Errorf("by the page: %+v %v", got, err)
	}
	// Not allowed for this bot: as if it did not exist, and never named.
	for _, name := range []string{"Other", c.ID, "other.test"} {
		_, err := s.Pick(allowed, name, "")
		if err == nil || strings.Contains(err.Error(), "(https://other.test)") {
			t.Errorf("Pick(%q) for a bot that may not use it: %v", name, err)
		}
	}
	if _, err := s.Pick(nil, "Gazette", ""); err == nil {
		t.Error("a bot without logins picked one")
	}
	if _, err := s.Pick(allowed, "", "https://nowhere.test"); err == nil || !strings.Contains(err.Error(), `"Bank"`) {
		t.Errorf("no login for the page: %v", err)
	}
}

func TestBasicAuthRequiresAssignmentAndExactOrigin(t *testing.T) {
	s := open(t, t.TempDir(), "k")
	in, err := s.Create(gazette())
	if err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{"https://example.org", "https://example.org:8443", "https://www.example.org"} {
		_, password, err := s.BasicAuth([]string{in.ID}, in.Label, origin)
		want := origin == "https://example.org"
		if want != (err == nil && password != "") {
			t.Errorf("%s: selected login = %t, want %t", origin, err == nil && password != "", want)
		}
	}
	if _, password, err := s.BasicAuth(nil, in.Label, "https://example.org"); err == nil || password != "" {
		t.Error("the unassigned bot received a login")
	}
}

// The vault keeps no password under MinPassword characters: so short a
// string cannot be blotted out of what the browser shows (see MinPassword),
// and a password that reaches the model is what the vault exists to prevent.
func TestShortPasswordsAreNotKept(t *testing.T) {
	s := open(t, t.TempDir(), "k")
	for _, pw := range []string{"a", "ab", "abc", "xyz"} {
		if _, err := s.Create(Change{Label: ptr("x"), Origins: ptr([]string{"https://a.test"}), Password: ptr(pw)}); !errors.Is(err, ErrShortPassword) {
			t.Errorf("a password of %d characters was kept (%v)", len(pw), err)
		}
	}
	if len(s.List()) != 0 {
		t.Errorf("a refused entry was stored: %+v", s.List())
	}
	// Four characters are kept, and are kept when a replacement is too short.
	const good = "abcd"
	e, err := s.Create(Change{Label: ptr("x"), Origins: ptr([]string{"https://a.test"}), Password: ptr(good)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(e.ID, Change{Password: ptr("abc")}); !errors.Is(err, ErrShortPassword) {
		t.Errorf("a replacement of three characters was taken (%v)", err)
	}
	if pw, _ := s.Secret(e.ID); pw != good {
		t.Errorf("the refused replacement changed the password: %q", pw)
	}
	// An edit that leaves the password alone needs none: the stored one counts.
	if _, err := s.Update(e.ID, Change{Label: ptr("y")}); err != nil {
		t.Errorf("an edit without a password: %v", err)
	}
}
