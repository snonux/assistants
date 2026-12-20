// Package confirmpush sends generic approval alerts through the owner's ntfy relay.
package confirmpush

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

var (
	ErrInvalid = errors.New("Choose a UnifiedPush distributor using this server's configured ntfy relay.")
	ErrFull    = errors.New("Too many devices have registered for browser approval alerts.")
	installID  = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
	topic      = regexp.MustCompile(`^/up[A-Za-z0-9_-]{12,62}$`)
)

type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

type state struct {
	Public, Private string
	Devices         map[string]Subscription
}

type Relay struct {
	origin *url.URL
	dir    string
	client *http.Client
	mu     sync.Mutex
	state  state
	slots  chan struct{}
}

func Open(origin, dir string) (*Relay, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("the approval push relay must be an HTTPS origin")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	r := &Relay{origin: u, dir: dir, slots: make(chan struct{}, 4), client: &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	data, err := os.ReadFile(filepath.Join(dir, "devices.json"))
	if errors.Is(err, os.ErrNotExist) {
		r.state.Private, r.state.Public, err = webpush.GenerateVAPIDKeys()
		if err != nil {
			return nil, err
		}
		r.state.Devices = make(map[string]Subscription)
		return r, r.save()
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &r.state); err != nil {
		return nil, err
	}
	if r.state.Public == "" || r.state.Private == "" || r.state.Devices == nil {
		return nil, errors.New("invalid approval push registry")
	}
	return r, nil
}

func (r *Relay) PublicKey() string { return r.state.Public }

func (r *Relay) save() error {
	data, err := json.Marshal(r.state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(r.dir, ".devices-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(r.dir, "devices.json"))
}

func (r *Relay) valid(s Subscription) bool {
	u, err := url.Parse(s.Endpoint)
	if err != nil || !strings.EqualFold(u.Host, r.origin.Host) || u.Scheme != "https" || u.User != nil ||
		u.ForceQuery || (u.RawQuery != "" && u.RawQuery != "up=1") || u.Fragment != "" || u.RawPath != "" || !topic.MatchString(u.Path) {
		return false
	}
	key, err := base64.RawURLEncoding.DecodeString(s.P256dh)
	if err != nil {
		return false
	}
	if _, err := ecdh.P256().NewPublicKey(key); err != nil {
		return false
	}
	secret, err := base64.RawURLEncoding.DecodeString(s.Auth)
	return err == nil && len(secret) == 16
}

func (r *Relay) Put(id string, sub Subscription) error {
	if !installID.MatchString(id) || !r.valid(sub) {
		return ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	previous, existed := r.state.Devices[id]
	if !existed && len(r.state.Devices) >= 8 {
		return ErrFull
	}
	if existed && previous == sub {
		return nil
	}
	r.state.Devices[id] = sub
	if err := r.save(); err != nil {
		if existed {
			r.state.Devices[id] = previous
		} else {
			delete(r.state.Devices, id)
		}
		return err
	}
	return nil
}

func (r *Relay) Delete(id string) error { return r.remove(id, nil) }

func (r *Relay) remove(id string, expected *Subscription) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	sub, ok := r.state.Devices[id]
	if !ok || (expected != nil && *expected != sub) {
		return nil
	}
	delete(r.state.Devices, id)
	if err := r.save(); err != nil {
		r.state.Devices[id] = sub
		return err
	}
	return nil
}

// Notify never holds up a confirmation. Bound bursts of tool prompts and
// let an occupied relay drop alerts that would otherwise arrive too late.
func (r *Relay) Notify(expires time.Time) {
	if time.Until(expires) < time.Second {
		return
	}
	select {
	case r.slots <- struct{}{}:
		go func() { defer func() { <-r.slots }(); r.send(expires) }()
	default:
	}
}

func (r *Relay) send(expires time.Time) {
	r.mu.Lock()
	devices := make(map[string]Subscription, len(r.state.Devices))
	for id, sub := range r.state.Devices {
		devices[id] = sub
	}
	r.mu.Unlock()
	for id, sub := range devices {
		ttl := int(time.Until(expires).Seconds())
		if ttl < 1 {
			return
		}
		if r.valid(sub) {
			r.sendTo(id, sub, expires, ttl)
		}
	}
}

func (r *Relay) sendTo(id string, sub Subscription, expires time.Time, ttl int) {
	ctx, cancel := context.WithDeadline(context.Background(), expires)
	defer cancel()
	payload := []byte(strconv.FormatInt(expires.Unix(), 10))
	endpoint, _ := url.Parse(sub.Endpoint) // Validated before dispatch.
	// ntfy uses up=1 to retain binary data and route to the distributor.
	// An offline approval can expire, so the relay should not replay it.
	endpoint.RawQuery = "up=1&cache=no"
	resp, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{
		Endpoint: endpoint.String(), Keys: webpush.Keys{P256dh: sub.P256dh, Auth: sub.Auth},
	}, &webpush.Options{
		HTTPClient: r.client, Subscriber: r.origin.String(), VAPIDPublicKey: r.state.Public, VAPIDPrivateKey: r.state.Private,
		RecordSize: 1024, TTL: ttl, Urgency: webpush.UrgencyHigh, Topic: "browser-approval",
	})
	if err != nil {
		return
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		_ = r.remove(id, &sub)
	}
}
