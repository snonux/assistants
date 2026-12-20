package vault

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"
	"time"
)

// A one-time-code secret is RFC 6238 TOTP: base32, SHA-1, six digits,
// a 30-second step. The site is told the seed once; after that only a
// code derived from it is typed into its own page. The seed itself is
// never listed, logged, or handed to the browser.
const (
	totpStep   = 30 * time.Second
	totpDigits = 6
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// normalizeTOTP accepts the seed as an authenticator shows it (spaces
// and lower case allowed) and stores it without padding.
func normalizeTOTP(secret string) (string, error) {
	secret = strings.ToUpper(strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, strings.TrimSpace(secret)))
	if secret == "" {
		return "", nil
	}
	key, err := b32.DecodeString(strings.TrimRight(secret, "="))
	if err != nil || len(key) < 10 {
		return "", errors.New("the one-time-code secret is the base32 key an authenticator shows, at least 10 bytes of key")
	}
	// Go's no-padding decoder accepts truncated final quanta. Canonical
	// round-tripping rejects those, which would silently drop seed bits.
	if b32.EncodeToString(key) != secret {
		return "", errors.New("the one-time-code secret is not a complete base32 key")
	}
	return b32.EncodeToString(key), nil
}

// TOTPAt derives the current six-digit code from a stored seed. The
// caller passes its clock, so tests do not sleep and the code is the
// same wherever it is derived.
func TOTPAt(secret string, now time.Time) (string, error) {
	key, err := b32.DecodeString(secret)
	if err != nil || len(key) == 0 {
		return "", errors.New("the one-time-code secret cannot be read")
	}
	counter := now.Unix() / int64(totpStep/time.Second)
	var msg [8]byte
	for i := len(msg) - 1; i >= 0; i-- {
		msg[i] = byte(counter)
		counter >>= 8
	}
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset])&0x7f)<<24 | uint32(sum[offset+1])<<16 | uint32(sum[offset+2])<<8 | uint32(sum[offset+3])
	return fmt.Sprintf("%0*d", totpDigits, code%1_000_000), nil
}

// TOTP returns the code for an entry at the store's clock. Its one
// caller is the browser forwarder; no API route returns it.
func (s *Store) TOTP(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.indexLocked(id); i >= 0 {
		if s.entries[i].TOTPSecret == "" {
			return "", nil
		}
		return TOTPAt(s.entries[i].TOTPSecret, s.now())
	}
	return "", ErrNotFound
}
