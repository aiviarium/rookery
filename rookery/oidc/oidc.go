// Package oidc signs a person in at an OpenID provider from the CLI:
// authorization code with PKCE through a loopback redirect (RFC 8252), or
// the device authorization grant (RFC 8628) for SSH sessions and scripts
// with no browser. Tokens are kept in the user's config directory, mode
// 0600, and refreshed when they run out.
package oidc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// SignInTimeout bounds a sign-in: the person has this long to finish it.
const SignInTimeout = 2 * time.Minute

// Provider is an issuer's endpoints, from its discovery document.
type Provider struct {
	Issuer                      string `json:"issuer"`
	AuthorizationEndpoint       string `json:"authorization_endpoint"`
	TokenEndpoint               string `json:"token_endpoint"`
	DeviceAuthorizationEndpoint string `json:"device_authorization_endpoint"`
	EndSessionEndpoint          string `json:"end_session_endpoint"`
}

// Tokens are what the token endpoint answers, with when they run out.
type Tokens struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	IDToken      string    `json:"id_token,omitempty"`
	TokenType    string    `json:"token_type"`
	ExpiresIn    int       `json:"expires_in,omitempty"`
	Expiry       time.Time `json:"expiry"`
}

// Valid reports whether the access token has at least a minute left.
func (t *Tokens) Valid() bool {
	return t != nil && t.AccessToken != "" && time.Until(t.Expiry) > time.Minute
}

// Client signs in at one issuer as one client.
type Client struct {
	Issuer   string
	ClientID string
	Scopes   []string
	HTTP     *http.Client
	// RedirectPort is the loopback port of the PKCE redirect, registered
	// at the provider.
	RedirectPort int
	// Out is where a person is told what to do (the URL to open, the
	// code to enter).
	Out io.Writer
	// OpenBrowser opens the URL; nil runs xdg-open or open, and a failure
	// leaves the printed URL.
	OpenBrowser func(url string) error

	once sync.Once
	p    *Provider
	perr error
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 15 * time.Second}
}

// Discover reads the issuer's discovery document, once.
func (c *Client) Discover(ctx context.Context) (*Provider, error) {
	c.once.Do(func() {
		u := strings.TrimRight(c.Issuer, "/") + "/.well-known/openid-configuration"
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		resp, err := c.http().Do(req)
		if err != nil {
			c.perr = fmt.Errorf("cannot reach the identity provider at %s: %w", c.Issuer, err)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			c.perr = fmt.Errorf("the identity provider at %s answered %s for its discovery document", c.Issuer, resp.Status)
			return
		}
		var p Provider
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&p); err != nil {
			c.perr = fmt.Errorf("the discovery document of %s: %w", c.Issuer, err)
			return
		}
		if p.TokenEndpoint == "" || p.AuthorizationEndpoint == "" {
			c.perr = fmt.Errorf("the discovery document of %s lacks endpoints", c.Issuer)
			return
		}
		c.p = &p
	})
	return c.p, c.perr
}

func (c *Client) scopes() string {
	if len(c.Scopes) == 0 {
		return "openid profile email offline_access"
	}
	return strings.Join(c.Scopes, " ")
}

func randomString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// RedirectURI is the loopback redirect for a port.
func RedirectURI(port int) string { return fmt.Sprintf("http://127.0.0.1:%d/callback", port) }

// AuthCode signs in with PKCE: it listens on the loopback redirect, opens
// the provider's page (and prints its URL), and trades the code for
// tokens. It fails after SignInTimeout.
func (c *Client) AuthCode(ctx context.Context) (*Tokens, error) {
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, SignInTimeout)
	defer cancel()
	p, err := c.Discover(ctx)
	if err != nil {
		return nil, err
	}
	verifier := randomString(32)
	sum := sha256.Sum256([]byte(verifier))
	state := randomString(16)
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", c.RedirectPort))
	if err != nil {
		return nil, fmt.Errorf("cannot listen for the sign-in redirect on 127.0.0.1:%d: %w; is another `rookery login` running? Or use --device", c.RedirectPort, err)
	}
	redirect := RedirectURI(ln.Addr().(*net.TCPAddr).Port)
	got := make(chan url.Values, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("error") != "" {
			fmt.Fprintf(w, "Sign-in failed: %s. You can close this window.\n", q.Get("error_description"))
		} else {
			fmt.Fprintln(w, "Signed in to Rookery. You can close this window.")
		}
		select {
		case got <- q:
		default:
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	auth := p.AuthorizationEndpoint + "?" + url.Values{
		"client_id": {c.ClientID}, "redirect_uri": {redirect}, "response_type": {"code"}, "scope": {c.scopes()},
		"state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}.Encode()
	out := c.Out
	if out == nil {
		out = os.Stderr
	}
	fmt.Fprintf(out, "Opening the sign-in page. If no browser opens, open this URL:\n\n  %s\n\n", auth)
	open := c.OpenBrowser
	if open == nil {
		open = openBrowser
	}
	_ = open(auth)
	var q url.Values
	select {
	case q = <-got:
	case <-ctx.Done():
		if parent.Err() != nil {
			return nil, errors.New("sign-in cancelled")
		}
		return nil, fmt.Errorf("sign-in did not finish within %v; run `rookery login` again, or `rookery login --device` without a browser", SignInTimeout)
	}
	if e := q.Get("error"); e != "" {
		return nil, fmt.Errorf("the identity provider refused the sign-in: %s %s", e, q.Get("error_description"))
	}
	if q.Get("state") != state {
		return nil, errors.New("the sign-in redirect carried the wrong state; run `rookery login` again")
	}
	return c.token(ctx, p, url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")},
		"redirect_uri": {redirect}, "client_id": {c.ClientID}, "code_verifier": {verifier}})
}

// Device signs in with the device authorization grant: it prints a URL
// and a code for the person to enter on any device, then polls.
func (c *Client) Device(ctx context.Context) (*Tokens, error) {
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, SignInTimeout)
	defer cancel()
	p, err := c.Discover(ctx)
	if err != nil {
		return nil, err
	}
	if p.DeviceAuthorizationEndpoint == "" {
		return nil, fmt.Errorf("the identity provider at %s offers no device sign-in; use `rookery login` in a browser", c.Issuer)
	}
	var da struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		Interval                int    `json:"interval"`
	}
	if err := c.post(ctx, p.DeviceAuthorizationEndpoint, url.Values{"client_id": {c.ClientID}, "scope": {c.scopes()}}, &da); err != nil {
		return nil, fmt.Errorf("device sign-in: %w", err)
	}
	out := c.Out
	if out == nil {
		out = os.Stderr
	}
	u := da.VerificationURIComplete
	if u == "" {
		u = da.VerificationURI
	}
	fmt.Fprintf(out, "To sign in, open this URL on any device and enter the code %s:\n\n  %s\n\nWaiting up to %v...\n", da.UserCode, u, SignInTimeout)
	interval := time.Duration(da.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	for {
		select {
		case <-ctx.Done():
			if parent.Err() != nil {
				return nil, errors.New("sign-in cancelled")
			}
			return nil, fmt.Errorf("the device sign-in was not finished within %v; run `rookery login --device` again", SignInTimeout)
		case <-time.After(interval):
		}
		t, err := c.token(ctx, p, url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"},
			"device_code": {da.DeviceCode}, "client_id": {c.ClientID}})
		var te *TokenError
		switch {
		case err == nil:
			return t, nil
		case errors.As(err, &te) && te.Code == "authorization_pending":
		case errors.As(err, &te) && te.Code == "slow_down":
			interval += 5 * time.Second
		default:
			return nil, err
		}
	}
}

// Refresh trades a refresh token for new tokens.
func (c *Client) Refresh(ctx context.Context, t *Tokens) (*Tokens, error) {
	if t == nil || t.RefreshToken == "" {
		return nil, errors.New("no refresh token; run `rookery login`")
	}
	p, err := c.Discover(ctx)
	if err != nil {
		return nil, err
	}
	n, err := c.token(ctx, p, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.RefreshToken}, "client_id": {c.ClientID}})
	if err != nil {
		return nil, err
	}
	if n.RefreshToken == "" {
		n.RefreshToken = t.RefreshToken
	}
	return n, nil
}

// TokenError is an OAuth error answer (RFC 6749 5.2).
type TokenError struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

func (e *TokenError) Error() string {
	if e.Description != "" {
		return e.Code + ": " + e.Description
	}
	return e.Code
}

func (c *Client) token(ctx context.Context, p *Provider, form url.Values) (*Tokens, error) {
	var t Tokens
	if err := c.post(ctx, p.TokenEndpoint, form, &t); err != nil {
		return nil, err
	}
	if t.AccessToken == "" {
		return nil, errors.New("the token endpoint answered no access token")
	}
	t.Expiry = time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)
	if t.ExpiresIn == 0 {
		t.Expiry = time.Now().Add(time.Hour)
	}
	return &t, nil
}

func (c *Client) post(ctx context.Context, u string, form url.Values, out any) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach %s: %w", u, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		var te TokenError
		if json.Unmarshal(b, &te) == nil && te.Code != "" {
			return &te
		}
		return fmt.Errorf("%s answered %s: %s", u, resp.Status, strings.TrimSpace(string(b)))
	}
	return json.Unmarshal(b, out)
}

func openBrowser(u string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no display")
		}
		cmd = exec.Command("xdg-open", u)
	}
	cmd.Stdout, cmd.Stderr = nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// Cache keeps tokens per issuer and client in a file of the user's own.
type Cache struct {
	Path string
}

type cacheFile struct {
	Tokens map[string]*Tokens `json:"tokens"`
}

func cacheKey(issuer, client string) string {
	sum := sha256.Sum256([]byte(issuer + "\x00" + client))
	return hex.EncodeToString(sum[:8])
}

func (c *Cache) read() cacheFile {
	f := cacheFile{Tokens: map[string]*Tokens{}}
	b, err := os.ReadFile(c.Path)
	if err == nil {
		_ = json.Unmarshal(b, &f)
	}
	if f.Tokens == nil {
		f.Tokens = map[string]*Tokens{}
	}
	return f
}

// Get returns the cached tokens, or nil.
func (c *Cache) Get(issuer, client string) *Tokens { return c.read().Tokens[cacheKey(issuer, client)] }

// Put stores tokens; nil removes them.
func (c *Cache) Put(issuer, client string, t *Tokens) error {
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o700); err != nil {
		return err
	}
	f := c.read()
	if t == nil {
		delete(f.Tokens, cacheKey(issuer, client))
	} else {
		f.Tokens[cacheKey(issuer, client)] = t
	}
	b, _ := json.MarshalIndent(f, "", "  ")
	tmp := c.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.Path)
}
