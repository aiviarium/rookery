// Package hubclient is how everything reaches a hub (Dial, DialEndpoints,
// Local: rookery serve, rookeryd, the CLI), and how the CLI connects to
// it as a person: it learns the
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
	"sort"
	"strings"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/aiviarium/sparrow/go/cbor"
	oidc "github.com/aiviarium/sparrow/go/client"
	"github.com/aiviarium/sparrow/go/compat"
	"github.com/aiviarium/sparrow/go/keyauth"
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
)

// Timeout bounds every request and the handshake.
const Timeout = 15 * time.Second

// Net is a network the hub and the identity provider are reached over
// instead of the system's: the mesh in user space (package meshnet).
type Net interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
	DialQUIC(ctx context.Context, addr string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error)
}

// TryTimeout bounds one try of one endpoint.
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
func (h *Hub) OIDC(ctx context.Context) (*oidc.OIDC, error) {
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
	return &oidc.OIDC{Issuer: a.OIDC.Issuer, ClientID: a.OIDC.ClientID, Scopes: a.OIDC.Scopes, HTTP: hc, Command: "rookery login",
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

// Dial opens a connection to the hub at base (https://host:port), over n
// if it is set: WebTransport first, then WebSocket.
func Dial(ctx context.Context, base string, pin []byte, n Net) (transport.Conn, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	return dial(ctx, []string{"https://" + u.Host + "/sparrow/wt"}, []string{"wss://" + u.Host + "/sparrow/ws"}, pin, n)
}

// DialEndpoints dials what a hub's addrs.json lists: loopback first,
// WebTransport before WebSocket.
func DialEndpoints(ctx context.Context, e *config.Endpoints, n Net) (transport.Conn, error) {
	pin, err := tlspin.Parse(e.Pin)
	if err != nil {
		return nil, fmt.Errorf("the hub's pin: %w", err)
	}
	return dial(ctx, loopbackFirst(e.WebTransport), loopbackFirst(e.WebSocket), pin, n)
}

// Local dials the hub on the same machine, by the endpoints read at each
// dial so a hub restarted on other ports is found. It is how rookery serve
// reaches its hub.
func Local(read func() (*config.Endpoints, error)) func(ctx context.Context) (transport.Conn, error) {
	return func(ctx context.Context) (transport.Conn, error) {
		e, err := read()
		if err != nil {
			return nil, fmt.Errorf("the hub's endpoints: %w; is the hub running?", err)
		}
		return DialEndpoints(ctx, e, nil)
	}
}

// dial tries each WebTransport URL, then each WebSocket one. Each try
// gets TryTimeout, or its share of what is left of ctx, so a blocked UDP
// path leaves time for the WebSocket.
func dial(ctx context.Context, wts, wss []string, pin []byte, n Net) (transport.Conn, error) {
	type try struct {
		url  string
		dial func(ctx context.Context, u string) (transport.Conn, error)
	}
	var tries []try
	for _, u := range wts {
		tries = append(tries, try{u, func(ctx context.Context, u string) (transport.Conn, error) {
			o := &webtransport.DialOptions{TLSConfig: tlspin.Config(pin)}
			if n != nil {
				o.DialAddr = n.DialQUIC
			}
			return webtransport.Dial(ctx, u, o)
		}})
	}
	for _, u := range wss {
		tries = append(tries, try{u, func(ctx context.Context, u string) (transport.Conn, error) {
			t := &http.Transport{TLSClientConfig: tlspin.Config(pin), TLSHandshakeTimeout: TryTimeout}
			if n != nil {
				t.DialContext = n.DialContext
			}
			// The WebSocket library takes its deadline from ctx and
			// refuses a client with a Timeout of its own.
			return websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: &http.Client{Transport: t}})
		}})
	}
	var errs []error
	for i, t := range tries {
		d := TryTimeout
		if dl, ok := ctx.Deadline(); ok {
			if share := time.Until(dl) / time.Duration(len(tries)-i); share < d {
				d = share
			}
		}
		tctx, cancel := context.WithTimeout(ctx, d)
		c, err := t.dial(tctx, t.url)
		cancel()
		if err == nil {
			return c, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", t.url, err))
		if ctx.Err() != nil {
			break
		}
	}
	return nil, fmt.Errorf("cannot reach the hub: %w", errors.Join(errs...))
}

// loopbackFirst puts loopback URLs first, keeping the rest in order.
func loopbackFirst(urls []string) []string {
	out := append([]string(nil), urls...)
	sort.SliceStable(out, func(i, j int) bool { return loopback(out[i]) && !loopback(out[j]) })
	return out
}

func loopback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Connect opens a session at the hub as the signed-in person, or, for a
// client with a key (a single machine's), as the key's holder.
func (h *Hub) Connect(ctx context.Context) (*node.Node, error) {
	if h.Config.Key != "" {
		return h.connectKey(ctx)
	}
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
	// Named, a hub of another protocol version is refused in words that say
	// which side to change.
	self := compat.Self{Name: "rookery", Version: strings.TrimPrefix(h.Version, "v")}
	n := node.New(node.Options{Auth: &wire.Auth{Scheme: "bearer", Credentials: cbor.AppendText(nil, cr.Ticket)},
		Session: func(c *session.Config) { bulk.Configure(c); c.Client = self }})
	if err := n.Connect(ctx, conn, false); err != nil {
		_ = conn.Close(status.Cancelled, "handshake failed")
		if session.Code(err) == status.Unauthenticated {
			return nil, fmt.Errorf("the hub refused the session (%v); run `rookery login`", err)
		}
		return nil, fmt.Errorf("the session handshake: %w", err)
	}
	return n, nil
}

// connectKey opens a session signed in with the key the client names.
func (h *Hub) connectKey(ctx context.Context) (*node.Node, error) {
	k, err := keyauth.Load(h.Config.Key)
	if err != nil {
		return nil, fmt.Errorf("the hub administrator's key: %w", err)
	}
	pin, err := tlspin.Parse(h.Config.Pin)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	conn, err := Dial(ctx, h.Config.Hub, pin, h.Net)
	if err != nil {
		return nil, err
	}
	self := compat.Self{Name: "rookery", Version: strings.TrimPrefix(h.Version, "v")}
	n := node.New(node.Options{Auth: k.Auth(keyauth.Audience(h.Config.Hub), time.Now()),
		Session: func(c *session.Config) { bulk.Configure(c); c.Client = self }})
	if err := n.Connect(ctx, conn, false); err != nil {
		_ = conn.Close(status.Cancelled, "handshake failed")
		return nil, fmt.Errorf("the hub refused the key %s: %w", h.Config.Key, err)
	}
	return n, nil
}

// QUICTimeout is how long a host link waits for QUIC before it tries
// WebSocket on TCP port 443 (rookery.network.links.quic_first).
const QUICTimeout = 5 * time.Second

// Transports a link runs over.
const (
	TransportQUIC      = "quic"
	TransportWebSocket = "websocket"
)

// LinkOptions tune DialLink.
type LinkOptions struct {
	// QUICTimeout replaces QUICTimeout (tests).
	QUICTimeout time.Duration
	// WebSocketPort is the TCP port the WebSocket fallback dials under the
	// hub's name; "" is 443.
	WebSocketPort string
	// Net, if set, carries every connection.
	Net Net
}

// Linked is a link DialLink opened, and how.
type Linked struct {
	Conn transport.Conn
	// URL is the endpoint it reached.
	URL string
	// Transport is TransportQUIC or TransportWebSocket.
	Transport string
	// Group is the TLS key exchange group it settled on, such as
	// X25519MLKEM768.
	Group string
}

// Hybrid reports whether the link settled on a post-quantum hybrid key
// exchange.
func (l *Linked) Hybrid() bool { return strings.Contains(l.Group, "MLKEM") }

// DialLink opens a host's link to the hub at base (https://name:port), as
// rookery.network.links says: QUIC on the hub port first, and WebSocket
// over TLS on TCP port 443 under the hub's name when QUIC has not
// connected within QUICTimeout. When base names a port other than 443,
// WebSocket on that port is tried last, for an address whose port 443
// carries no hub, such as loopback or a mesh address. The hub's
// certificate is checked by its pin on every try, before anything is
// sent.
func DialLink(ctx context.Context, base string, pin []byte, o LinkOptions) (*Linked, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%q is not a hub URL", base)
	}
	qt := o.QUICTimeout
	if qt <= 0 {
		qt = QUICTimeout
	}
	wsPort := o.WebSocketPort
	if wsPort == "" {
		wsPort = "443"
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	host := u.Hostname()
	var errs []error
	wt := "https://" + net.JoinHostPort(host, port) + "/sparrow/wt"
	qctx, cancel := context.WithTimeout(ctx, qt)
	opts := &webtransport.DialOptions{TLSConfig: tlspin.Config(pin)}
	if o.Net != nil {
		opts.DialAddr = o.Net.DialQUIC
	}
	c, err := webtransport.Dial(qctx, wt, opts)
	cancel()
	if err == nil {
		return linked(c, wt, TransportQUIC), nil
	}
	errs = append(errs, fmt.Errorf("%s: %w", wt, err))
	wss := []string{"wss://" + net.JoinHostPort(host, wsPort) + "/sparrow/ws"}
	if port != wsPort {
		wss = append(wss, "wss://"+net.JoinHostPort(host, port)+"/sparrow/ws")
	}
	for i, w := range wss {
		if ctx.Err() != nil {
			break
		}
		d := TryTimeout
		if dl, ok := ctx.Deadline(); ok {
			if share := time.Until(dl) / time.Duration(len(wss)-i); share < d {
				d = share
			}
		}
		t := &http.Transport{TLSClientConfig: tlspin.Config(pin), TLSHandshakeTimeout: d}
		if o.Net != nil {
			t.DialContext = o.Net.DialContext
		}
		wctx, cancel := context.WithTimeout(ctx, d)
		c, err := websocket.Dial(wctx, w, &websocket.DialOptions{HTTPClient: &http.Client{Transport: t}})
		cancel()
		if err == nil {
			return linked(c, w, TransportWebSocket), nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", w, err))
	}
	return nil, fmt.Errorf("cannot reach the hub at %s: %w", base, errors.Join(errs...))
}

func linked(c transport.Conn, u, tr string) *Linked {
	l := &Linked{Conn: c, URL: u, Transport: tr}
	if st := transport.TLSState(c); st != nil {
		l.Group = st.CurveID.String()
	}
	return l
}
