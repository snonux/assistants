//go:build e2e

package main

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webpush "github.com/SherClockHolmes/webpush-go"
)

func TestApprovalFixture(t *testing.T) {
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	handler := fixtureHandler(priv, pub)
	call := func(method, path, body string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s %s: got status %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w.Body.String()
	}

	call(http.MethodGet, "/healthz", "", http.StatusOK)
	call(http.MethodGet, "/api/info", "", http.StatusOK)
	config := call(http.MethodGet, "/api/confirmation-push", "", http.StatusOK)
	var settings struct {
		Enabled bool
		VAPID   string
	}
	if err := json.Unmarshal([]byte(config), &settings); err != nil || !settings.Enabled || settings.VAPID != pub {
		t.Fatalf("invalid fixture settings: %s", config)
	}
	call(http.MethodGet, "/api/confirmations", "", http.StatusOK)
	call(http.MethodGet, "/api/bots", "", http.StatusOK)
	call(http.MethodGet, "/test/record/90", "", http.StatusConflict)
	const registration = "/api/confirmation-push/test"
	call(http.MethodPut, registration, "{", http.StatusBadRequest)

	device, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const endpoint = "https://relay.example.test/upABCDEFGHIJKL"
	call(http.MethodPut, registration, `{"endpoint":"`+endpoint+`"}`, http.StatusNoContent)
	call(http.MethodGet, "/test/record/90", "", http.StatusInternalServerError)
	subscription := map[string]string{
		"endpoint": endpoint,
		"p256dh":   base64.RawURLEncoding.EncodeToString(device.PublicKey().Bytes()),
		"auth":     base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
	}
	request, err := json.Marshal(subscription)
	if err != nil {
		t.Fatal(err)
	}
	call(http.MethodPut, registration, string(request), http.StatusNoContent)
	call(http.MethodGet, "/test/record/invalid", "", http.StatusBadRequest)
	for _, path := range []string{"/test/record/-10", "/test/record/90"} {
		encoded := call(http.MethodGet, path, "", http.StatusOK)
		record, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(record) == 0 {
			t.Fatalf("%s returned an invalid push record: %v", path, err)
		}
	}
}
