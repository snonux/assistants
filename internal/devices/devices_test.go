package devices

import (
	"os"
	"testing"
	"time"
)

func TestExpiry(t *testing.T) {
	s := Open(t.TempDir())
	code, err := s.Code()
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-6 * time.Minute)
	if err := os.Chtimes(s.file("code-", code), old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pair(code); err == nil {
		t.Fatal("expired code accepted")
	}
}
