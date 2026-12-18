// Package auth guards the API.
//
// The server authenticates every request itself, also behind a reverse
// proxy that already asks for a password: the bots' bash runs in the
// same pod network and can reach this port directly, past the proxy.
// Without the app token it gets a 401.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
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

// Authenticated reports whether the request carries the token or a
// valid session cookie.
func (a *Auth) Authenticated(r *http.Request) bool {
	if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && a.TokenOK(t) {
		return true
	}
	if a.TokenOK(r.Header.Get(TokenHeader)) {
		return true
	}
	c, err := r.Cookie(CookieName)
	return err == nil && a.cookieOK(c.Value)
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

// Login sets the session cookie if the token is right. The cookie is
// HttpOnly (page scripts cannot read it) and SameSite=Strict (other
// sites cannot send it).
func (a *Auth) Login(w http.ResponseWriter, r *http.Request, token string) bool {
	if !a.TokenOK(token) {
		time.Sleep(500 * time.Millisecond) // slows guessing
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
			refuse(w, http.StatusUnauthorized, "Sign in: the app token is missing or wrong.")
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
