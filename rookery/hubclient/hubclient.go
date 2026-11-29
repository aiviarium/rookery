// Package hubclient connects the CLI to a hub as a person: it learns the
// hub's identity provider from GET /sparrow/auth, signs in there (package
// oidc), trades the access token for a ticket at /sparrow/connect (Web
// Profile 9.1), and opens a session with the ticket over WebSocket. The
// hub's certificate is checked by its pin; the provider's by the CA the
// install wrote.
package hubclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/transport/websocket"
	"github.com/aiviarium/sparrow/go/transport/webtransport"
	"github.com/aiviarium/sparrow/go/web"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
	"github.com/aiviarium/rookery/rookery/oidc"
)

// Timeout bounds every request and the handshake.
const Timeout = 15 * time.Second

// Net is a network the hub and the identity provider are reached over
// instead of the system's: the mesh in user space (package meshnet).
type Net interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
	DialQUIC(ctx context.Context, addr string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error)
}

// TryTimeout bounds the WebTransport try before the WebSocket one.
const TryTimeout = 5 * time.Second

// Hub is one hub as the CLI reaches it.
type Hub struct {
	Config config.Client
	// Net, if set, carries every connection (the mesh in user space).
	Net Net
	// Tokens is where tokens are cached.
	Tokens *oidc.Cache
	// Out is where sign-in tells the person what to do.
	Out io.Writer
	// OpenBrowser, if set, replaces opening a browser (tests).
	OpenBrowser func(string) error
	Version     string
}

// New makes a Hub from a client config, with the token cache in the
// user's config directory.
func New(c config.Client) (*Hub, error) {
	d, err := config.UserDir()
	if err != nil {
		return nil, err
	}
	return &Hub{Config: c, Tokens: &oidc.Cache{Path: filepath.Join(d, "tokens.json")}, Out: os.Stderr}, nil
}

func (h *Hub) hubHTTP() (*http.Client, error) {
	pin, err := tlspin.Parse(h.Config.Pin)
	if err != nil {
		return nil, fmt.Errorf("the hub's pin %q: %w", h.Config.Pin, err)
	}
	return &http.Client{Timeout: Timeout, Transport: h.transport(tlspin.Config(pin))}, nil
}

func (h *Hub) transport(tc *tls.Config) *http.Transport {
	t := &http.Transport{TLSClientConfig: tc, TLSHandshakeTimeout: 10 * time.Second}
	if h.Net != nil {
		t.DialContext = h.Net.DialContext
	}
	return t
}

func (h *Hub) providerHTTP() (*http.Client, error) {
	tc := &tls.Config{}
	if h.Config.CAFile != "" {
		b, err := os.ReadFile(h.Config.CAFile)
		if err != nil {
			return nil, fmt.Errorf("the identity provider's CA: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(b) {
			return nil, fmt.Errorf("%s holds no certificate", h.Config.CAFile)
		}
		tc.RootCAs = pool
	}
	return &http.Client{Timeout: Timeout, Transport: h.transport(tc)}, nil
}

// HTTP is a client for the identity provider (its CA trusted), over Net.
func (h *Hub) HTTP() (*http.Client, error) { return h.providerHTTP() }

// Auth is what GET /sparrow/auth says.
func (h *Hub) Auth(ctx context.Context) (*web.AuthDiscovery, error) {
	hc, err := h.hubHTTP()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(h.Config.Hub, "/")+"/sparrow/auth", nil)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach the hub at %s: %w; is it running (`rookery server status` on the server)?", h.Config.Hub, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the hub at %s answered %s for /sparrow/auth; does it have sign-in configured?", h.Config.Hub, resp.Status)
	}
	var a web.AuthDiscovery
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&a); err != nil {
		return nil, err
	}
	if a.OIDC == nil || a.OIDC.Issuer == "" {
		return nil, fmt.Errorf("the hub at %s offers no OpenID sign-in", h.Config.Hub)
	}
	return &a, nil
}

// OIDC returns the sign-in client for the hub's provider.
func (h *Hub) OIDC(ctx context.Context) (*oidc.Client, error) {
	a, err := h.Auth(ctx)
	if err != nil {
		return nil, err
	}
	hc, err := h.providerHTTP()
	if err != nil {
		return nil, err
	}
	port := h.Config.RedirectPort
	if port == 0 {
		port = config.DefaultRedirectPort
	}
	return &oidc.Client{Issuer: a.OIDC.Issuer, ClientID: a.OIDC.ClientID, Scopes: a.OIDC.Scopes, HTTP: hc,
		RedirectPort: port, Out: h.Out, OpenBrowser: h.OpenBrowser}, nil
}

// Login signs in, with the device grant if device is set, and caches the
// tokens.
func (h *Hub) Login(ctx context.Context, device bool) (*oidc.Tokens, error) {
	c, err := h.OIDC(ctx)
	if err != nil {
		return nil, err
	}
	var t *oidc.Tokens
	if device {
		t, err = c.Device(ctx)
	} else {
		t, err = c.AuthCode(ctx)
	}
	if err != nil {
		return nil, err
	}
	if err := h.Tokens.Put(c.Issuer, c.ClientID, t); err != nil {
		return nil, fmt.Errorf("cannot keep the tokens in %s: %w", h.Tokens.Path, err)
	}
	return t, nil
}

// Logout forgets the cached tokens.
func (h *Hub) Logout(ctx context.Context) error {
	c, err := h.OIDC(ctx)
	if err != nil {
		return err
	}
	return h.Tokens.Put(c.Issuer, c.ClientID, nil)
}

// ErrNotSignedIn means there is no token to use.
var ErrNotSignedIn = errors.New("not signed in; run `rookery login`")

// AccessToken returns a valid access token, refreshing it when it ran out.
func (h *Hub) AccessToken(ctx context.Context) (string, error) {
	c, err := h.OIDC(ctx)
	if err != nil {
		return "", err
	}
	t := h.Tokens.Get(c.Issuer, c.ClientID)
	if t == nil {
		return "", ErrNotSignedIn
	}
	if !t.Valid() {
		n, err := c.Refresh(ctx, t)
		if err != nil {
			return "", fmt.Errorf("the sign-in ran out and could not be renewed (%v); run `rookery login`", err)
		}
		if err := h.Tokens.Put(c.Issuer, c.ClientID, n); err != nil {
			return "", err
		}
		t = n
	}
	return t.AccessToken, nil
}

// Dial opens a connection to the hub at base (https://host:port):
// WebTransport first, then WebSocket, over n if it is set.
func Dial(ctx context.Context, base string, pin []byte, n Net) (transport.Conn, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	wt := "https://" + u.Host + "/sparrow/wt"
	o := &webtransport.DialOptions{TLSConfig: tlspin.Config(pin)}
	if n != nil {
		o.DialAddr = n.DialQUIC
	}
	tctx, cancel := context.WithTimeout(ctx, TryTimeout)
	conn, wtErr := webtransport.Dial(tctx, wt, o)
	cancel()
	if wtErr == nil {
		return conn, nil
	}
	ws := "wss://" + u.Host + "/sparrow/ws"
	t := &http.Transport{TLSClientConfig: tlspin.Config(pin), TLSHandshakeTimeout: 10 * time.Second}
	if n != nil {
		t.DialContext = n.DialContext
	}
	// The WebSocket library takes its deadline from ctx and refuses a
	// client with a Timeout of its own.
	wsc, err := websocket.Dial(ctx, ws, &websocket.DialOptions{HTTPClient: &http.Client{Transport: t}})
	if err != nil {
		return nil, fmt.Errorf("cannot open a session at %s (%v) or %s: %w", wt, wtErr, ws, err)
	}
	return wsc, nil
}

// Connect opens a session at the hub as the signed-in person.
func (h *Hub) Connect(ctx context.Context) (*node.Node, error) {
	tok, err := h.AccessToken(ctx)
	if err != nil {
		return nil, err
	}
	hc, err := h.hubHTTP()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	wc := &web.Client{Base: h.Config.Hub, HTTP: hc, Authorize: func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }}
	cr, err := wc.Connect(ctx, web.ClientInfo{Name: "rookery-cli", Version: h.Version}, nil)
	if err != nil {
		var he *web.HTTPError
		if errors.As(err, &he) && he.Status == http.StatusUnauthorized {
			return nil, fmt.Errorf("the hub refused the sign-in (%v); run `rookery login`", err)
		}
		return nil, fmt.Errorf("the hub's /sparrow/connect: %w", err)
	}
	// Dial where the hub was reached, which a client knows works, rather
	// than the endpoint it advertises.
	pin, err := tlspin.Parse(h.Config.Pin)
	if err != nil {
		return nil, err
	}
	conn, err := Dial(ctx, h.Config.Hub, pin, h.Net)
	if err != nil {
		return nil, err
	}
	n := node.New(node.Options{Auth: &wire.Auth{Scheme: "bearer", Credentials: cbor.AppendText(nil, cr.Ticket)}, Session: bulk.Configure})
	if err := n.Connect(ctx, conn, false); err != nil {
		_ = conn.Close(status.Cancelled, "handshake failed")
		if session.Code(err) == status.Unauthenticated {
			return nil, fmt.Errorf("the hub refused the session (%v); run `rookery login`", err)
		}
		return nil, fmt.Errorf("the session handshake: %w", err)
	}
	return n, nil
}
