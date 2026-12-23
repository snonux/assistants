// Package auth guards the API.
//
// The server authenticates every request itself, also behind a reverse
// proxy that already asks for a password: the bots' bash runs in the
// same pod network and can reach this port directly, past the proxy.
// Without the password it gets a 401.
//
// There is one secret, the password (called the app token in the
// protocol's field and header names). Guessing it is throttled per
// source, see limiter.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CookieName is the browser session cookie.
const CookieName = "assistants_session"

// TokenHeader carries the app token for native clients. It exists next
// to "Authorization: Bearer" because a reverse proxy with basic auth
// needs the Authorization header for itself.
const TokenHeader = "X-Assistants-Token"

const cookieLife = 30 * 24 * time.Hour

// Auth checks the app token and the cookies derived from it.
type Auth struct {
	token []byte
	key   []byte // signs cookies; derived, so the cookie never holds the token
	now   func() time.Time
	limit limiter
	// TrustedProxy reports whether the request's peer is the TLS
	// ingress, whose X-Real-Ip names the client. nil trusts nobody.
	TrustedProxy func(*http.Request) bool
}

// New returns an Auth for the given app token.
func New(token string) *Auth {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("assistants cookie key"))
	return &Auth{token: []byte(token), key: mac.Sum(nil), now: time.Now}
}

// TokenOK compares a presented token in constant time.
func (a *Auth) TokenOK(token string) bool {
	return len(a.token) > 0 && subtle.ConstantTimeCompare([]byte(token), a.token) == 1
}

// Authenticated reports whether the request carries the password or a
// valid session cookie.
func (a *Auth) Authenticated(r *http.Request) bool {
	if c, err := r.Cookie(CookieName); err == nil && a.cookieOK(c.Value) {
		return true
	}
	presented := r.Header.Get(TokenHeader)
	if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && presented == "" {
		presented = t
	}
	return presented != "" && a.guess(r, presented)
}

// guess checks a presented password, unless its source has guessed
// wrong too often lately.
func (a *Auth) guess(r *http.Request, presented string) bool {
	src := source(r, a.TrustedProxy)
	if !a.limit.allowed(src, a.now()) {
		return false
	}
	if a.TokenOK(presented) {
		return true
	}
	a.limit.failed(src, a.now())
	return false
}

// source names who is guessing. It is the peer address, except behind
// a reverse proxy, where it is the address the proxy saw (the last
// entry of X-Forwarded-For: earlier ones are the client's own claim).
// When another relay stands before the ingress, that entry is the relay,
// one source for every client, so the trusted ingress is asked for its
// X-Real-Ip instead. It must overwrite the header, or take it only from
// that relay. From any other peer it is a claim like the rest.
// A peer on loopback is the bots' container, which shares the pod's
// network: it is one source whatever headers it sends, or it could
// take a fresh name for every guess.
func source(r *http.Request, trusted func(*http.Request) bool) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return "loopback"
	}
	if ip := net.ParseIP(r.Header.Get("X-Real-Ip")); ip != nil && trusted != nil && trusted(r) {
		return ip.String()
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	return host
}

// limiter slows password guessing: every source may be wrong burst
// times, and earns one more try every refill. While a source has none
// left its guesses are refused unchecked, the right one too, so that
// hammering gains nothing. At ten tries and one more every six seconds
// that is about 14 000 guesses a day against a password of at least
// twelve characters. It is not a lockout: other sources are not
// affected, and a browser that is signed in keeps its cookie.
type limiter struct {
	mu      sync.Mutex
	sources map[string]*bucket
	// Another allowance than the password's (see Rate); zero values
	// mean burst and refill.
	burst  float64
	refill time.Duration
}

// rates returns the limiter's allowance.
func (l *limiter) rates() (float64, time.Duration) {
	if l.burst > 0 && l.refill > 0 {
		return l.burst, l.refill
	}
	return burst, refill
}

type bucket struct {
	left float64
	at   time.Time
}

const (
	burst      = 10
	refill     = 6 * time.Second
	maxSources = 4096
)

func (l *limiter) bucketLocked(src string, now time.Time) *bucket {
	burst, refill := l.rates()
	if l.sources == nil {
		l.sources = map[string]*bucket{}
	}
	b := l.sources[src]
	if b == nil {
		if len(l.sources) >= maxSources {
			l.sources = map[string]*bucket{} // a flood of sources: start over rather than grow
		}
		b = &bucket{left: burst, at: now}
		l.sources[src] = b
	}
	b.left = min(burst, b.left+now.Sub(b.at).Seconds()/refill.Seconds())
	b.at = now
	return b
}

func (l *limiter) allowed(src string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.bucketLocked(src, now).left >= 1
}

func (l *limiter) failed(src string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.bucketLocked(src, now).left--
}

// Rate limits how often one source may ask, for the routes that need no
// password (the public share links): the same buckets as for password
// guesses, with an allowance of their own, and every request counts,
// not only a wrong one. Sources are named as for guesses, so the bots'
// container is one source here too.
type Rate struct {
	limit limiter
	now   func() time.Time
	// TrustedProxy is as in Auth.
	TrustedProxy func(*http.Request) bool
}

// NewRate allows each source burst requests at once and one more every
// refill.
func NewRate(burst int, refill time.Duration) *Rate {
	return &Rate{limit: limiter{burst: float64(burst), refill: refill}, now: time.Now}
}

// Allow counts a request and reports whether its source may make it.
func (r *Rate) Allow(req *http.Request) bool {
	src, now := source(req, r.TrustedProxy), r.now()
	if !r.limit.allowed(src, now) {
		return false
	}
	r.limit.failed(src, now) // "failed" takes one from the bucket
	return true
}

func (a *Auth) sign(expiry string) string {
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(expiry))
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *Auth) cookieOK(value string) bool {
	expiry, sig, ok := strings.Cut(value, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(a.sign(expiry))) {
		return false
	}
	unix, err := strconv.ParseInt(expiry, 10, 64)
	return err == nil && a.now().Unix() < unix
}

// Login sets the session cookie if the password is right. The cookie is
// HttpOnly (page scripts cannot read it) and SameSite=Strict (other
// sites cannot send it).
func (a *Auth) Login(w http.ResponseWriter, r *http.Request, token string) bool {
	if !a.guess(r, token) {
		return false
	}
	expiry := strconv.FormatInt(a.now().Add(cookieLife).Unix(), 10)
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: expiry + "." + a.sign(expiry), Path: "/",
		MaxAge: int(cookieLife.Seconds()), HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
	return true
}

// Logout clears the cookie.
func (a *Auth) Logout(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

// OriginOK is the CSRF guard for requests that change something and for
// websockets. A browser states the page's origin on those; it must be
// this server. Native clients send no Origin and pass.
func OriginOK(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

// Require wraps the API: 401 without credentials, 403 for a foreign
// origin on anything but a plain read.
func (a *Auth) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.Authenticated(r) {
			refuse(w, http.StatusUnauthorized, "Sign in: the password is missing or wrong.")
			return
		}
		upgrade := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
		if (upgrade || (r.Method != http.MethodGet && r.Method != http.MethodHead)) && !OriginOK(r) {
			refuse(w, http.StatusForbidden, "A request from another website was refused.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// refuse answers in the API's error shape. The JSON body is how a
// client tells this 401 (the app token) from a reverse proxy's 401
// (basic auth), which has none.
func refuse(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"error":"` + message + `","code":"auth"}` + "\n"))
}
