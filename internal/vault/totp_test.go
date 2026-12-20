package vault

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTOTPSecretIsStoredEncryptedAndNeverListed(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, "k")
	c := gazette()
	c.TOTP = ptr("gezd gnbv gy3t qojq gezd gnbv gy3t qojq")
	in, err := s.Create(c)
	if err != nil {
		t.Fatal(err)
	}
	if !in.TOTP {
		t.Error("the created entry does not say a code is configured")
	}
	s.now = func() time.Time { return time.Unix(59, 0) }
	code, err := s.TOTP(in.ID)
	if err != nil || code != "287082" {
		t.Fatalf("RFC 6238 vector: %q %v", code, err)
	}
	if got := s.List(); len(got) != 1 || !got[0].TOTP {
		t.Errorf("list: %+v", got)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "vault", "vault.enc"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"JBSWY3DPEHPK3PXP", "gezd gnbv gy3t qojq gezd gnbv gy3t qojq"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("the seed is in the vault file in the clear: %q", secret)
		}
	}
	if _, err := s.Update(in.ID, Change{TOTP: ptr("")}); err != nil {
		t.Fatal(err)
	}
	if code, err := s.TOTP(in.ID); err != nil || code != "" || s.List()[0].TOTP {
		t.Errorf("after clearing: %q %v %+v", code, err, s.List()[0])
	}
}

func TestTOTPValidation(t *testing.T) {
	s := open(t, t.TempDir(), "k")
	for _, bad := range []string{"not base32!", "short", "ABCDEFGHIJKLMNO"} {
		c := gazette()
		c.TOTP = ptr(bad)
		if _, err := s.Create(c); err == nil {
			t.Errorf("a bad TOTP seed was stored: %q", bad)
		}
	}
	if _, err := s.Create(gazette()); err != nil {
		t.Fatal(err)
	}
}
