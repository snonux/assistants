//go:build e2e

package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

type capture struct{ record []byte }

func (c *capture) Do(r *http.Request) (*http.Response, error) {
	var err error
	c.record, err = io.ReadAll(r.Body)
	return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader(""))}, err
}

func main() {
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(http.ListenAndServe(os.Args[1], fixtureHandler(priv, pub)))
}

func fixtureHandler(priv, pub string) http.Handler {
	var mu sync.Mutex
	var device webpush.Subscription
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") })
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"api": 7, "browser": true, "ready": true, "name": "Approval test"})
	})
	mux.HandleFunc("GET /api/confirmation-push", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"enabled": true, "vapid": pub})
	})
	mux.HandleFunc("PUT /api/confirmation-push/{id}", func(w http.ResponseWriter, r *http.Request) {
		var input struct{ Endpoint, P256dh, Auth string }
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			http.Error(w, "bad keys", 400)
			return
		}
		mu.Lock()
		device = webpush.Subscription{Endpoint: input.Endpoint, Keys: webpush.Keys{P256dh: input.P256dh, Auth: input.Auth}}
		mu.Unlock()
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/confirmations", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"confirmations":[{"id":"test","kind":"submit","bot_id":"bot","chat_id":"chat","requests":[{"origin":"https://example.test"}]}]}`)
	})
	mux.HandleFunc("GET /test/record/{seconds}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sub := device
		mu.Unlock()
		if sub.Endpoint == "" {
			http.Error(w, "no device", 409)
			return
		}
		ttl, err := strconv.Atoi(r.PathValue("seconds"))
		if err != nil {
			http.Error(w, "bad ttl", 400)
			return
		}
		c := &capture{}
		payload := strconv.FormatInt(time.Now().Add(time.Duration(ttl)*time.Second).Unix(), 10)
		_, err = webpush.SendNotification([]byte(payload), &sub, &webpush.Options{HTTPClient: c, VAPIDPublicKey: pub, VAPIDPrivateKey: priv, Subscriber: "https://relay.example.test", TTL: ttl, RecordSize: 1024})
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		fmt.Fprint(w, base64.StdEncoding.EncodeToString(c.record))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"bots":[],"chats":[],"models":[],"settings":{}}`)
	})
	return mux
}
