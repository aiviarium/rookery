package oidc

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// provider is a fake OpenID provider with PKCE, device and refresh grants.
type provider struct {
	*httptest.Server
	mu        sync.Mutex
	challenge string
	polls     int
}

func newProvider(t *testing.T) *provider {
	p := &provider{}
	mux := http.NewServeMux()
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Provider{Issuer: p.URL, AuthorizationEndpoint: p.URL + "/authorize",
			TokenEndpoint: p.URL + "/token", DeviceAuthorizationEndpoint: p.URL + "/device"})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "cli" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		p.mu.Lock()
		p.challenge = q.Get("code_challenge")
		p.mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {"c1"}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("/device", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"device_code": "d1", "user_code": "ABCD", "verification_uri": p.URL + "/activate", "interval": 1})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		fail := func(code string) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(TokenError{Code: code})
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			p.mu.Lock()
			ok := base64.RawURLEncoding.EncodeToString(sum[:]) == p.challenge && r.Form.Get("code") == "c1"
			p.mu.Unlock()
			if !ok {
				fail("invalid_grant")
				return
			}
			_ = json.NewEncoder(w).Encode(Tokens{AccessToken: "a1", RefreshToken: "r1", ExpiresIn: 3600})
		case "urn:ietf:params:oauth:grant-type:device_code":
			p.mu.Lock()
			p.polls++
			n := p.polls
			p.mu.Unlock()
			if n < 2 {
				fail("authorization_pending")
				return
			}
			_ = json.NewEncoder(w).Encode(Tokens{AccessToken: "a2", ExpiresIn: 60})
		case "refresh_token":
			if r.Form.Get("refresh_token") != "r1" {
				fail("invalid_grant")
				return
			}
			_ = json.NewEncoder(w).Encode(Tokens{AccessToken: "a3", ExpiresIn: 60})
		default:
			fail("unsupported_grant_type")
		}
	})
	return p
}

func TestAuthCode(t *testing.T) {
	p := newProvider(t)
	c := &Client{Issuer: p.URL, ClientID: "cli", Out: io.Discard, OpenBrowser: func(u string) error {
		go func() {
			resp, err := http.Get(u) // follows the redirect to the loopback listener
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}}
	tok, err := c.AuthCode(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "a1" || !tok.Valid() {
		t.Fatalf("tokens %+v", tok)
	}
	n, err := c.Refresh(context.Background(), tok)
	if err != nil {
		t.Fatal(err)
	}
	if n.AccessToken != "a3" || n.RefreshToken != "r1" {
		t.Fatalf("refreshed %+v", n)
	}
}

func TestDevice(t *testing.T) {
	p := newProvider(t)
	var out strings.Builder
	c := &Client{Issuer: p.URL, ClientID: "cli", Out: &out}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tok, err := c.Device(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "a2" || !strings.Contains(out.String(), "ABCD") {
		t.Fatalf("tokens %+v, printed %q", tok, out.String())
	}
}

func TestCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rookery", "tokens.json")
	c := &Cache{Path: path}
	if c.Get("i", "c") != nil {
		t.Fatal("empty cache has tokens")
	}
	if err := c.Put("i", "c", &Tokens{AccessToken: "x", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if got := c.Get("i", "c"); got == nil || got.AccessToken != "x" {
		t.Fatalf("got %+v", got)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v", fi.Mode(), err)
	}
	if err := c.Put("i", "c", nil); err != nil || c.Get("i", "c") != nil {
		t.Fatal("not removed")
	}
}
