// Package oura reads the Oura Ring API v2 for the owner's bots.
//
// The rule it serves is the server's: the OAuth client secret and the
// access and refresh tokens stay on the server's side of the pod. The
// store is a directory of the config volume only the server's account
// can enter (0700, files 0600, like the vault), and the bots reach the
// data through the tool routes, which answer with the readings and
// never with a token.
//
// Oura deprecated personal access tokens in December 2025: OAuth 2.0
// is the only way in. The owner registers a personal app in the Oura
// Developer Portal, the server keeps its credentials, and a one-time
// authorization code (copied from the browser after the consent click)
// is exchanged here for the token pair. Oura rotates the refresh token
// on every refresh, so every write of the tokens is atomic: an
// interrupted write would lose the new refresh token and force the
// owner to authorize again.
package oura

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"git.buetow.org/assistants/internal/version"
)

const (
	userAgent       = "assistants/" + version.Version
	defaultTokenURL = "https://api.ouraring.com/oauth/token"
	defaultAPIBase  = "https://api.ouraring.com/v2/usercollection/"
	// scopes is what the read-only summary asks for: the six scopes
	// the daily endpoints need. A token refresh cannot add scopes, so
	// anyone who wants more re-authorizes with them added.
	scopes = "personal daily spo2 heart_health stress workout"
	// refreshBuffer refreshes this long before the token expires, so a
	// batch of calls never trips over a token dying mid-flight.
	refreshBuffer = 120 * time.Second
	// httpTimeout bounds every call, like a cron job that must not hang.
	httpTimeout = 20 * time.Second
	MaxDays     = 14
)

// summaryEndpoints are the ten reads a summary makes, in the order
// the answer lists them. The first takes no dates.
var summaryEndpoints = []string{
	"personal_info", "daily_readiness", "daily_sleep", "daily_activity",
	"daily_stress", "daily_spo2", "daily_cardiovascular_age", "vO2_max", "sleep", "workout",
}

// Config is the owner's personal OAuth app, as registered in the Oura
// Developer Portal. The redirect URI must match the portal byte for
// byte; nothing here needs to be a live listener, because the one-time
// code is copied from the browser's address bar.
type Config struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RedirectURI  string `json:"redirect_uri"`
}

// Upstream errors can echo credentials. Only the status is safe.
type responseError int

func (e responseError) Error() string { return fmt.Sprintf("oura: HTTP %d", int(e)) }

// ErrNotConfigured says the owner has not put the OAuth app's
// credentials on the server yet.
var ErrNotConfigured = errors.New("oura: not configured: put the app's client id, secret and redirect uri on the server first")

// ErrNotAuthorized says the one-time authorization has not run (or its
// tokens are gone): the owner must open the authorize URL and send the
// code back.
var ErrNotAuthorized = errors.New("oura: not authorized: open the authorize URL, accept, and send the code from the browser's address bar back to the server")

// Client talks to Oura with the tokens in its directory.
type Client struct {
	dir      string
	state    string
	deadline time.Time
	// TokenURL and APIBase are the constants above; tests point them
	// at a local server.
	TokenURL string
	APIBase  string

	mu  sync.Mutex // around a refresh: Oura rotates the refresh token, so two at once would lose one
	hc  *http.Client
	now func() time.Time
}

// Open defers creating the private directory until first use.
func Open(dir string) *Client {
	return &Client{dir: dir, TokenURL: defaultTokenURL, APIBase: defaultAPIBase,
		hc: &http.Client{Timeout: httpTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, now: time.Now}
}

// Configured says the owner has put the OAuth app's credentials on the
// server. Authorized says the one-time code was exchanged.
func (c *Client) Configured() bool {
	cfg, err := c.readConfig()
	return err == nil && cfg.ClientID != "" && cfg.ClientSecret != "" && cfg.RedirectURI != ""
}

func (c *Client) Authorized() bool {
	_, err := c.readTokens()
	return err == nil
}

// SetConfig stores the OAuth app's credentials (0600, atomically).
func (c *Client) SetConfig(cfg Config) error {
	if cfg.ClientID == "" || cfg.ClientSecret == "" || cfg.RedirectURI == "" {
		return errors.New("oura: the config needs a client id, a client secret and a redirect uri")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, err := c.readConfig(); err != nil || old != cfg {
		c.state = ""
		if err := os.Remove(filepath.Join(c.dir, "tokens.json")); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return c.writeJSON("config.json", cfg)
}

// AuthorizeURL is where the owner goes once to consent: the browser
// then lands on the redirect URI with ?code=…, which is exchanged with
// Exchange. Nothing listens on that URI; the code is copied from the
// address bar.
func (c *Client) AuthorizeURL() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cfg, err := c.readConfig()
	if err != nil {
		return "", ErrNotConfigured
	}
	c.state = rand.Text()
	c.deadline = c.now().Add(10 * time.Minute)
	q := url.Values{
		"state":         {c.state},
		"response_type": {"code"},
		"client_id":     {cfg.ClientID},
		"redirect_uri":  {cfg.RedirectURI},
		"scope":         {scopes},
	}
	return "https://cloud.ouraring.com/oauth/authorize?" + q.Encode(), nil
}

// Exchange spends the one-time authorization code for the token pair.
// The code is short-lived and single-use: exchange it at once.
func (c *Client) Exchange(ctx context.Context, code, state string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cfg, err := c.readConfig()
	if err != nil {
		return ErrNotConfigured
	}
	if state == "" || state != c.state || !c.now().Before(c.deadline) {
		return errors.New("invalid or expired state")
	}
	c.state = ""
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {cfg.RedirectURI}, "client_id": {cfg.ClientID}, "client_secret": {cfg.ClientSecret},
	}
	return c.tokenRequest(ctx, form)
}

// A 401 can arrive after another request already rotated the pair.
// Only refresh if the rejected token is still current or the new one expired.
func (c *Client) token(ctx context.Context, rejected string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tok, err := c.readTokens()
	if err != nil {
		return "", ErrNotAuthorized
	}
	if tok.AccessToken == rejected || c.now().Unix() >= tok.ExpiresAt {
		if err := c.refreshLocked(ctx, tok.RefreshToken); err != nil {
			return "", err
		}
		tok, err = c.readTokens()
		if err != nil {
			return "", ErrNotAuthorized
		}
	}
	return tok.AccessToken, nil
}

// tokens is what tokens.json holds.
type tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	// ExpiresAt is when the access token dies, minus refreshBuffer:
	// the check above refreshes before Oura would reject it.
	ExpiresAt  int64 `json:"expires_at"`
	ObtainedAt int64 `json:"obtained_at"`
}

type tokenAnswer struct {
	TokenType    string `json:"token_type"`
	AccessToken  string `json:"access_token"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
}

// refreshLocked rotates the pair. Oura invalidates the old refresh
// token with the new one, so the write is atomic and holds the client's
// lock: two refreshes at once would spend one of them twice.
func (c *Client) refreshLocked(ctx context.Context, refreshToken string) error {
	cfg, err := c.readConfig()
	if err != nil {
		return ErrNotConfigured
	}
	form := url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refreshToken},
		"client_id": {cfg.ClientID}, "client_secret": {cfg.ClientSecret},
	}
	return c.tokenRequest(ctx, form)
}

// tokenRequest posts a form to the token endpoint and stores the pair
// it answers with.
func (c *Client) tokenRequest(ctx context.Context, form url.Values) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("oura: the token endpoint does not answer: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return responseError(resp.StatusCode)
	}
	var ans tokenAnswer
	if err := json.Unmarshal(body, &ans); err != nil || ans.AccessToken == "" || ans.RefreshToken == "" || ans.ExpiresIn <= 0 {
		return errors.New("oura: the token endpoint answered something odd")
	}
	now := c.now().Unix()
	exp := now + int64(ans.ExpiresIn) - int64(refreshBuffer/time.Second)
	return c.writeJSON("tokens.json", tokens{
		AccessToken: ans.AccessToken, RefreshToken: ans.RefreshToken, TokenType: ans.TokenType,
		ExpiresAt: exp, ObtainedAt: now,
	})
}

// Get reads one endpoint and answers with what Oura returned, raw.
// Retry a 401 once using a new token, sharing a concurrent refresh.
func (c *Client) Get(ctx context.Context, endpoint string, params url.Values) (json.RawMessage, error) {
	token, err := c.token(ctx, "")
	if err != nil {
		return nil, err
	}
	body, status, err := c.get(ctx, endpoint, params, token)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized {
		token, err = c.token(ctx, token)
		if err != nil {
			return nil, err
		}
		body, status, err = c.get(ctx, endpoint, params, token)
		if err != nil {
			return nil, err
		}
	}
	if status != http.StatusOK {
		return nil, responseError(status)
	}
	return json.RawMessage(body), nil
}

func (c *Client) get(ctx context.Context, endpoint string, params url.Values, tok string) ([]byte, int, error) {
	u, err := url.Parse(c.APIBase + endpoint)
	if err != nil {
		return nil, 0, fmt.Errorf("oura: bad endpoint %q", endpoint)
	}
	if len(params) > 0 {
		u.RawQuery = params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("oura: the API does not answer: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return body, resp.StatusCode, nil
}

func (c *Client) readConfig() (Config, error) {
	var cfg Config
	err := c.readJSON("config.json", &cfg)
	return cfg, err
}

func (c *Client) readTokens() (tokens, error) {
	var tok tokens
	err := c.readJSON("tokens.json", &tok)
	if err == nil && (tok.AccessToken == "" || tok.RefreshToken == "") {
		err = os.ErrNotExist
	}
	return tok, err
}

func (c *Client) readJSON(name string, into any) error {
	data, err := os.ReadFile(filepath.Join(c.dir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

// writeJSON stores one file atomically at 0600: the token pair is
// worthless if a half-written file loses the new refresh token.
func (c *Client) writeJSON(name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return err
	}
	if err := os.Chmod(c.dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(c.dir, ".oura-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(c.dir, name))
}
