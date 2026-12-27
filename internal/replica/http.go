package replica

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"git.buetow.org/assistants/internal/sessions"
)

// Both endpoints verify a dedicated CA and the opposite leaf's DNS identity.
// No user login, agent ticket or public HTTP router participates.
func TLS(certFile, keyFile, caFile, other string) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if other == "" || !pool.AppendCertsFromPEM(data) {
		return nil, ErrInvalid
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair},
		RootCAs: pool, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert,
		ServerName: other, VerifyConnection: func(c tls.ConnectionState) error {
			if len(c.VerifiedChains) == 0 || len(c.PeerCertificates) == 0 {
				return ErrInvalid
			}
			return c.PeerCertificates[0].VerifyHostname(other)
		},
	}, nil
}

const wireLimit = 48 << 20

type remote struct {
	base, origin string
	http         *http.Client
}

func Connect(base, origin string, config *tls.Config) (*remote, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" || config == nil {
		return nil, ErrInvalid
	}
	c := &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{TLSClientConfig: config, DisableCompression: true, IdleConnTimeout: 90 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &remote{"https://" + u.Host + "/replica/v1/", origin, c}, nil
}

func (r *remote) call(ctx context.Context, op string, w Write, out any) error {
	data, err := json.Marshal(w)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", r.base+op, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("X-Replica-Origin", r.origin)
	req.Header.Set("Content-Type", "application/json")
	res, err := r.http.Do(req)
	if err != nil {
		return ErrOffline
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 409:
		return ErrChanged
	case 422:
		return ErrInvalid
	}
	if res.StatusCode != 200 {
		return ErrOffline
	}
	dec := json.NewDecoder(io.LimitReader(res.Body, wireLimit+1))
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	return nil
}
func (r *remote) List(ctx context.Context) (Manifest, error) {
	var m Manifest
	err := r.call(ctx, "list", Write{}, &m)
	if err == nil && (!sessions.ValidID(m.Origin) || m.Items == nil || len(m.Items)+len(m.Deferred) > maxItems) {
		err = ErrInvalid
	}
	return m, err
}
func (r *remote) Fetch(ctx context.Context, k string, h Head) ([]byte, error) {
	var data []byte
	err := r.call(ctx, "fetch", Write{Key: k, Old: h}, &data)
	if err == nil && (len(data) > MaxObject || Hash(data) != h.Hash) {
		err = ErrInvalid
	}
	return data, err
}
func (r *remote) Apply(ctx context.Context, w Write) error {
	var ok bool
	if err := r.call(ctx, "apply", w, &ok); err != nil {
		return err
	}
	if !ok {
		return ErrInvalid
	}
	return nil
}

func (n *Node) Handler(ready func() bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.Method != "POST" {
			w.WriteHeader(403)
			return
		}
		if !ready() {
			w.WriteHeader(503)
			return
		}
		id := r.Header.Get("X-Replica-Origin")
		if !sessions.ValidID(id) || n.pair(id) != nil {
			w.WriteHeader(403)
			return
		}
		var in Write
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, wireLimit))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
			w.WriteHeader(400)
			return
		}
		n.dispatch(w, r, id, in)
	})
}

func (n *Node) dispatch(w http.ResponseWriter, r *http.Request, id string, in Write) {
	var out any
	var err error
	switch r.URL.Path {
	case "/replica/v1/schedules/poll":
		out, err = n.Schedules.poll(r.Context())
	case "/replica/v1/schedules/reply":
		out, err = n.Schedules.reply(in)
	case "/replica/v1/mail/poll":
		out, err = n.Mail.poll(r.Context())
	case "/replica/v1/mail/reply":
		out, err = n.Mail.reply(in)
	case "/replica/v1/notice":
		count, parseErr := strconv.Atoi(in.Key)
		if parseErr != nil {
			w.WriteHeader(400)
			return
		}
		out, err = true, n.notify(r.Context(), count)
	case "/replica/v1/activity":
		var batch exchange
		if json.Unmarshal(in.Data, &batch) != nil {
			w.WriteHeader(400)
			return
		}
		out, err = n.activity(r.Context(), id, batch)
	case "/replica/v1/list":
		out, err = n.List(r.Context())
	case "/replica/v1/fetch":
		out, err = n.Fetch(r.Context(), in.Key, in.Old)
	case "/replica/v1/apply":
		if !valid(in.Next, id, n.j.Origin) {
			w.WriteHeader(400)
			return
		}
		out, err = true, n.Apply(r.Context(), in)
	default:
		w.WriteHeader(404)
		return
	}
	if errors.Is(err, ErrChanged) {
		w.WriteHeader(409)
		return
	}
	if err != nil {
		w.WriteHeader(failure(r.URL.Path))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

// failure is the status of an operation that failed. One object that this
// side refuses (its bot was deleted here, its text is not valid) says
// nothing about the others: 503 would tell the coordinator that the peer
// is away, and it would end every pass at that object.
func failure(path string) int {
	if path == "/replica/v1/fetch" || path == "/replica/v1/apply" {
		return 422
	}
	return 503
}
