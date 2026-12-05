package hubserver_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	oidc "github.com/aiviarium/sparrow/go/client"
	"github.com/aiviarium/sparrow/go/keyauth"
	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

// issuer is an OpenID provider in the shape of Zitadel's: Ed25519-signed
// access tokens for the project p1, with the project's roles in
// urn:zitadel:iam:org:project:p1:roles, the device grant and refresh.
type issuer struct {
	*httptest.Server
	key ed25519.PrivateKey

	mu    sync.Mutex
	user  string // whom the next device sign-in is for
	roles map[string][]string
	life  time.Duration // of an access token
}

func newIssuer(t *testing.T) *issuer {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	is := &issuer{key: key, roles: map[string][]string{}, life: time.Hour}
	mux := http.NewServeMux()
	is.Server = httptest.NewTLSServer(mux)
	t.Cleanup(is.Close)
	write := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"issuer": is.URL, "jwks_uri": is.URL + "/jwks", "token_endpoint": is.URL + "/token", "authorization_endpoint": is.URL + "/authorize",
			"device_authorization_endpoint": is.URL + "/device"})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"keys": []any{map[string]any{"kty": "OKP", "crv": "Ed25519", "use": "sig", "kid": "k1",
			"x": base64.RawURLEncoding.EncodeToString(pub)}}})
	})
	mux.HandleFunc("/device", func(w http.ResponseWriter, r *http.Request) {
		is.mu.Lock()
		defer is.mu.Unlock()
		write(w, map[string]any{"device_code": "d-" + is.user, "user_code": "ABCD", "verification_uri": is.URL + "/activate", "interval": 1})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		var user string
		switch r.Form.Get("grant_type") {
		case "urn:ietf:params:oauth:grant-type:device_code":
			user, _ = strings.CutPrefix(r.Form.Get("device_code"), "d-")
		case "refresh_token":
			user, _ = strings.CutPrefix(r.Form.Get("refresh_token"), "r-")
		}
		if user == "" || r.Form.Get("client_id") != "cli" {
			w.WriteHeader(http.StatusBadRequest)
			write(w, map[string]any{"error": "invalid_grant"})
			return
		}
		is.mu.Lock()
		life := is.life
		is.mu.Unlock()
		write(w, map[string]any{"access_token": is.token(t, user, life), "refresh_token": "r-" + user,
			"token_type": "Bearer", "expires_in": int(life / time.Second)})
	})
	return is
}

// token signs an access token for user, with the user's roles now.
func (is *issuer) token(t *testing.T, user string, life time.Duration) string {
	is.mu.Lock()
	roles := map[string]any{}
	for _, r := range is.roles[user] {
		roles[r] = map[string]any{"org1": "example"}
	}
	is.mu.Unlock()
	enc := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Error(err)
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}
	now := time.Now()
	in := enc(map[string]any{"alg": "EdDSA", "typ": "JWT", "kid": "k1"}) + "." + enc(map[string]any{
		"iss": is.URL, "sub": user, "aud": []string{"p1", "cli"}, "azp": "cli", "sid": "s-" + user,
		"iat": now.Unix(), "exp": now.Add(life).Unix(), "urn:zitadel:iam:org:project:p1:roles": roles})
	return in + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(is.key, []byte(in)))
}

// TestSignInThroughOIDC signs people in at the provider with the device
// grant, as `rookery login --device` does, and connects them through
// /sparrow/connect: an admin of the project reaches rookery serve's
// facets, someone with no role does not, and a token that ran out is
// renewed with the refresh token.
func TestSignInThroughOIDC(t *testing.T) {
	is := newIssuer(t)
	is.roles["alice"] = []string{"admin"}

	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: is.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	cred := filepath.Join(dir, "bootstrap")
	if err := os.WriteFile(cred, []byte("bootstrap-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hubDir := filepath.Join(dir, "hub")
	if err := os.MkdirAll(hubDir, 0o700); err != nil {
		t.Fatal(err)
	}
	admKey, err := keyauth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	// A client's web build for the hub to serve at its root.
	web := t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<!doctype html><html><title>client</title></html>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Hub{Listen: []string{"127.0.0.1:0"},
		Bootstrap: config.Bootstrap{Principal: "user:bootstrap", CredentialFile: cred, Keys: []string{admKey.Fingerprint()}},
		OIDC:      &config.OIDC{ID: testenv.Issuer, Issuer: is.URL, ClientID: "cli", Audience: "p1", CAFile: ca},
		WebDir:    web}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ready := make(chan config.Endpoints, 1)
	hubDone := make(chan error, 1)
	go func() {
		hubDone <- hubserver.Run(ctx, hubDir, cfg, testenv.Logger(t), func(e config.Endpoints) { ready <- e })
	}()
	var eps config.Endpoints
	select {
	case eps = <-ready:
	case err := <-hubDone:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("hub not ready")
	}
	s := serve.New(serve.Options{State: statetest.New(t), Modules: serve.Modules(), Dial: hubclient.Local(hubDir),
		BootstrapCredential: "bootstrap-secret", Log: testenv.Logger(t),
		Hub: hubctl.Options{IssuerID: testenv.Issuer, ConfirmWithin: 3 * time.Second, MinInterval: 50 * time.Millisecond, Timeout: 5 * time.Second}})
	sctx, scancel := context.WithCancel(ctx)
	serveDone := make(chan error, 1)
	go func() { serveDone <- s.Run(sctx) }()
	defer func() {
		scancel()
		<-serveDone
		cancel()
		if err := <-hubDone; err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-s.Ready():
	case err := <-serveDone:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("rookery serve did not link to the hub")
	}

	person := func(user string) *hubclient.Hub {
		return &hubclient.Hub{Config: config.Client{Hub: eps.Web[0], Pin: eps.Pin, CAFile: ca},
			Tokens: &oidc.Cache{Path: filepath.Join(dir, user, "tokens.json")}, Out: io.Discard}
	}
	login := func(user string) *hubclient.Hub {
		h := person(user)
		is.mu.Lock()
		is.user = user
		is.mu.Unlock()
		if _, err := h.Login(ctx, true); err != nil {
			t.Fatalf("%s: login: %v", user, err)
		}
		return h
	}

	// The access token runs out within the minute Valid keeps in hand,
	// so Connect has to renew it first.
	is.mu.Lock()
	is.life = 30 * time.Second
	is.mu.Unlock()
	alice := login("alice")
	first := alice.Tokens.Get(is.URL, "cli").AccessToken
	is.mu.Lock()
	is.life = time.Hour
	is.mu.Unlock()

	// The hub applies the grants for the project's roles once rookery
	// serve has published them, so wait for the facet to show.
	deadline := time.Now().Add(15 * time.Second)
	for {
		n, err := alice.Connect(ctx)
		if err != nil {
			t.Fatalf("alice: connect: %v", err)
		}
		if f := n.Session().PeerFacet("rookery.hosts"); f != nil {
			ty := sval.New(f)
			in, err := ty.Struct("HostQuery", map[string]any{"types": []any{}, "states": []any{}, "labels": map[string]any{}})
			if err != nil {
				t.Fatal(err)
			}
			cctx, ccancel := context.WithTimeout(ctx, 10*time.Second)
			_, err = n.Call(cctx, "rookery.hosts", "Hosts.list", in)
			ccancel()
			n.Close()
			if err != nil {
				t.Fatalf("alice: Hosts.list: %v", err)
			}
			break
		}
		n.Close()
		if time.Now().After(deadline) {
			t.Fatal("alice, an admin, sees no rookery.hosts")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got := alice.Tokens.Get(is.URL, "cli"); got == nil || got.AccessToken == first || !got.Valid() {
		t.Fatalf("the token that ran out was not renewed: %+v", got)
	}

	bob := login("bob")
	n, err := bob.Connect(ctx)
	if err != nil {
		t.Fatalf("bob: connect: %v", err)
	}
	defer n.Close()
	if f := n.Session().PeerFacet("rookery.hosts"); f != nil {
		t.Fatal("bob, with no role, sees rookery.hosts")
	}

	// A token the provider did not issue is refused at /sparrow/connect.
	wrong := person("mallory")
	if err := wrong.Tokens.Put(is.URL, "cli", &oidc.Tokens{AccessToken: "not-a-jwt", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := wrong.Connect(ctx); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("a bad token: %v", err)
	}

	// The hub serves the web build of WebDir at its root, and the gateway takes
	// the same bearer token as /sparrow/connect.
	pin, err := tlspin.Parse(eps.Pin)
	if err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: tlspin.Config(pin)}}
	resp, err := hc.Get(eps.Web[0] + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), "<html") {
		t.Fatalf("GET /: %s %.200s", resp.Status, page)
	}
	tok, err := alice.AccessToken(ctx)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, eps.Web[0]+"/sparrow/call/rookery.hosts/Hosts.list",
		strings.NewReader(`{"types": [], "states": [], "labels": {}}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err = hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("gateway Hosts.list: %s %s", resp.Status, body)
	}

	// An administrator named by key reaches the hub's admin facet.
	conn, err := hubclient.Dial(ctx, eps.Web[0], pin, nil)
	if err != nil {
		t.Fatal(err)
	}
	auth := admKey.Auth(keyauth.Audience(eps.WebTransport[0]), time.Now())
	kn := node.New(node.Options{Auth: auth})
	if err := kn.Connect(ctx, conn, false); err != nil {
		t.Fatalf("key sign-in: %v", err)
	}
	defer kn.Close()
	if kn.Session().PeerFacet("sparrow.hub.admin") == nil {
		t.Fatal("the bootstrap key does not reach sparrow.hub.admin")
	}
}
