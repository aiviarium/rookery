// Package hubserver runs `rookery hub`: Sparrow's hub package behind
// WebTransport and WebSocket listeners, with the Web Profile's
// /sparrow/connect for people who sign in through OIDC. It is a process
// of its own, so Rookery can restart while the hub keeps routing (plan
// section 3).
//
// The static file (Config) holds only what cannot come through
// sparrow.hub.admin: listen addresses, the self-signed certificate's
// names, the data directory, OIDC and the bootstrap administrator.
// Everything else is the document Rookery commits.
package hubserver

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/webtransport"
	"github.com/aiviarium/sparrow/go/web"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/internal/tlspin"
)

// Config is the hub's static file.
type Config struct {
	// DataDir holds the hub's state (hub-admin 2.4), the key of its
	// self-signed certificate, and endpoints.json.
	DataDir string `json:"dataDir"`
	// Listen are the addresses the hub listens on, each as host:port on
	// TCP (WebSocket over TLS, and the Web Profile) and UDP
	// (WebTransport). Phase 1 listens on loopback and the server's own
	// address; the mesh puts its overlay address here.
	Listen []string `json:"listen"`
	// Names are the certificate's names and addresses. The first is the
	// one the hub advertises, such as hub.mesh.internal once the mesh is
	// there.
	Names []string `json:"names"`
	// Bootstrap is the administrator who can always reach
	// sparrow.hub.admin (hub-admin section 1).
	Bootstrap Bootstrap `json:"bootstrap"`
	// OIDC is how people sign in; nil turns sign-in off.
	OIDC *OIDC `json:"oidc,omitempty"`
	// Advertise names the hub in the URLs of every listen address that is
	// not loopback, such as hub.mesh.internal for the overlay address. The
	// first such address is the one the hub advertises.
	Advertise string `json:"advertise,omitempty"`
	// Anonymous lets a client with no credential in: it is user:anonymous,
	// which the grants let only join the mesh (rookery.mesh Join.join).
	// The hub listens only on loopback and the overlay, where the invite's
	// certificate is what got the machine this far.
	Anonymous bool `json:"anonymous,omitempty"`
	// Log is debug, info, warn or error.
	Log string `json:"log,omitempty"`
	// ModulesDir holds the web modules the hub serves at /sparrow/mods/
	// (plugins' client halves, which rookery serve writes there, named by
	// their hash). Default: modules in DataDir.
	ModulesDir string `json:"modulesDir,omitempty"`
}

// Modules is the directory of the web modules the hub serves.
func (c *Config) Modules() string {
	if c.ModulesDir != "" {
		return c.ModulesDir
	}
	return filepath.Join(c.DataDir, "modules")
}

// AnonymousPrincipal is who a client with no credential is.
const AnonymousPrincipal = "user:anonymous"

// Bootstrap is the bootstrap administrator.
type Bootstrap struct {
	Principal string `json:"principal"`
	// CredentialFile holds the bearer credential. Only the rookery
	// account may read it.
	CredentialFile string `json:"credentialFile"`
}

// OIDC configures sign-in through an OpenID provider.
type OIDC struct {
	Issuer   string `json:"issuer"`
	ClientID string `json:"clientId"`
	// Audience is what access tokens must carry; for Zitadel the
	// project's ID.
	Audience string   `json:"audience,omitempty"`
	Scopes   []string `json:"scopes,omitempty"`
	// Introspection checks opaque tokens (personal access tokens).
	IntrospectionURL              string `json:"introspectionUrl,omitempty"`
	IntrospectionClientID         string `json:"introspectionClientId,omitempty"`
	IntrospectionClientSecretFile string `json:"introspectionClientSecretFile,omitempty"`
	// CAFile is the CA that signs the provider's certificate, when it is
	// not in the system's trust store.
	CAFile string `json:"caFile,omitempty"`
}

// Endpoints is what the hub writes to endpoints.json once it listens, for
// Rookery and the CLI: where to reach it and the pin of its certificate.
type Endpoints struct {
	WebSocket    []string `json:"websocket"`
	WebTransport []string `json:"webtransport"`
	// Web is the base URL of /sparrow/connect and /sparrow/auth.
	Web []string `json:"web"`
	// Pin is the hex SHA-256 of the certificate's SubjectPublicKeyInfo. It
	// stays the same across restarts.
	Pin string `json:"pin"`
}

// EndpointsFile is the name of the endpoints file in the data directory.
const EndpointsFile = "endpoints.json"

// LoadConfig reads and checks a static file.
func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	if c.DataDir == "" {
		return nil, fmt.Errorf("%s: dataDir is required", path)
	}
	if len(c.Listen) == 0 {
		return nil, fmt.Errorf("%s: listen needs at least one address", path)
	}
	if c.Bootstrap.Principal == "" || c.Bootstrap.CredentialFile == "" {
		return nil, fmt.Errorf("%s: bootstrap needs a principal and a credentialFile", path)
	}
	return &c, nil
}

// ReadSecretFile reads a credential file, trimmed.
func ReadSecretFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return v, nil
}

// Options turn the static file into the hub's options, for Run and for
// tests that run a hub in memory.
func Options(c *Config, store *admin.Store, log *slog.Logger) (hub.Options, error) {
	cred, err := ReadSecretFile(c.Bootstrap.CredentialFile)
	if err != nil {
		return hub.Options{}, fmt.Errorf("the bootstrap credential: %w", err)
	}
	return hub.Options{
		Store:      store,
		SchemaName: "rookery-hub",
		Web:        c.OIDC != nil,
		Logger:     log,
		Bootstrap:  []hub.Credential{{Principal: c.Bootstrap.Principal, Token: cred}},
	}, nil
}

const selfSignedKeyFile = "selfsigned.key"

// certKey keeps the certificate's key in the data directory: the
// certificate is made anew at every start, its pin stays.
func certKey(store *admin.Store) (*ecdsa.PrivateKey, error) {
	b, err := store.Read(selfSignedKeyFile)
	if err == nil {
		if blk, _ := pem.Decode(b); blk != nil {
			return x509.ParseECPrivateKey(blk.Bytes)
		}
		return nil, fmt.Errorf("%s: no PEM block", selfSignedKeyFile)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	return key, store.Write(selfSignedKeyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
}

func newLogger(level string) *slog.Logger {
	l := slog.LevelInfo
	switch strings.ToLower(level) {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: l}))
}

// Run serves until ctx ends, then shuts down: GoAway to every session,
// then the listeners close. ready, if set, is called once it listens.
func Run(ctx context.Context, c *Config, log *slog.Logger, ready func(Endpoints)) error {
	if log == nil {
		log = newLogger(c.Log)
	}
	store, err := admin.OpenStore(c.DataDir)
	if err != nil {
		return fmt.Errorf("the data directory %s: %w", c.DataDir, err)
	}
	names := c.Names
	if len(names) == 0 {
		names = []string{"127.0.0.1", "localhost"}
	}
	key, err := certKey(store)
	if err != nil {
		return err
	}
	cert, _, err := webtransport.SelfSignedWithKey(key, names...)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return err
	}
	certHash := sha256.Sum256(cert.Certificate[0])
	eps := Endpoints{Pin: hex.EncodeToString(tlspin.Of(leaf))}

	var pcs []net.PacketConn
	var lns []net.Listener
	closeAll := func() {
		for _, p := range pcs {
			p.Close()
		}
		for _, l := range lns {
			l.Close()
		}
	}
	for _, a := range c.Listen {
		pc, err := net.ListenPacket("udp", a)
		if err != nil {
			closeAll()
			return fmt.Errorf("listen on UDP %s: %w (is another hub running? see `rookery server status`)", a, err)
		}
		pcs = append(pcs, pc)
		ln, err := net.Listen("tcp", a)
		if err != nil {
			closeAll()
			return fmt.Errorf("listen on TCP %s: %w (is another hub running? see `rookery server status`)", a, err)
		}
		lns = append(lns, ln)
		hp := c.advertised(hostPort(ln.Addr(), names))
		eps.WebSocket = append(eps.WebSocket, "wss://"+hp+"/sparrow/ws")
		eps.WebTransport = append(eps.WebTransport, "https://"+c.advertised(hostPort(pc.LocalAddr(), names))+"/sparrow/wt")
		eps.Web = append(eps.Web, "https://"+hp)
	}
	// The advertised endpoint is the one on the first name, else the first.
	primary := 0
	for i, a := range c.Listen {
		if h, _, _ := net.SplitHostPort(a); h == names[0] {
			primary = i
			break
		}
	}
	if c.Advertise != "" {
		for i, a := range c.Listen {
			if h, _, _ := net.SplitHostPort(a); !isLoopback(h) {
				primary = i
				break
			}
		}
	}

	o, err := Options(c, store, log)
	if err != nil {
		closeAll()
		return err
	}
	var tickets *web.Tickets
	if c.OIDC != nil {
		// Tickets live for under a minute, so a new key at each start
		// costs nothing.
		_, tk, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			closeAll()
			return err
		}
		tickets = &web.Tickets{Key: tk, Audience: eps.WebTransport[primary]}
		o.Authenticate = ticketAuthenticator(tickets)
	}
	if c.Anonymous {
		o.Authenticate = anonymous(o.Authenticate)
	}
	h, err := hub.New(o)
	if err != nil {
		closeAll()
		return err
	}
	var webSrv *web.Server
	if c.OIDC != nil {
		auth, info, err := oidcAuth(c.OIDC)
		if err != nil {
			h.Close(time.Second)
			closeAll()
			return err
		}
		webSrv, err = web.NewServer(web.ServerOptions{Tickets: tickets, Host: h, Logger: log,
			Endpoints:  web.Endpoints{WebTransport: eps.WebTransport[primary], WebSocket: eps.WebSocket[primary]},
			CertHashes: [][]byte{certHash[:]}, Auth: auth, AuthInfo: info, Modules: &web.ModuleDir{Dir: c.Modules()}})
		if err != nil {
			h.Close(time.Second)
			closeAll()
			return err
		}
	}
	tlsConf := &tls.Config{Certificates: []tls.Certificate{cert}}
	errc := make(chan error, len(pcs)+len(lns))
	var closers []func()
	for _, pc := range pcs {
		srv := webtransport.NewServer(webtransport.ServerOptions{TLSConfig: tlsConf, CheckOrigin: sameOrigin})
		mux := http.NewServeMux()
		mux.Handle("/sparrow/wt", h.WebTransportHandler(srv))
		if webSrv != nil {
			webSrv.Mount(mux)
		}
		srv.WT.H3.Handler = mux
		go func(pc net.PacketConn) { errc <- srv.Serve(pc) }(pc)
		closers = append(closers, func() { _ = srv.Close() })
	}
	mux := http.NewServeMux()
	mux.Handle("/sparrow/ws", h.WebSocketHandler(sameOrigin))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	if webSrv != nil {
		webSrv.Mount(mux)
	}
	hs := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, TLSConfig: tlsConf.Clone()}
	for _, ln := range lns {
		go func(ln net.Listener) { errc <- hs.ServeTLS(ln, "", "") }(ln)
	}
	closers = append(closers, func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	})
	if err := writeEndpoints(c.DataDir, eps, primary); err != nil {
		log.Warn("cannot write the endpoints file", "err", err)
	}
	log.Info("ready", "websocket", eps.WebSocket, "webtransport", eps.WebTransport, "pin", eps.Pin)
	if ready != nil {
		ready(eps)
	}
	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errc:
	}
	log.Info("shutting down")
	h.Close(5 * time.Second)
	for _, f := range closers {
		f()
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) && !errors.Is(serveErr, net.ErrClosed) {
		return serveErr
	}
	return nil
}

// writeEndpoints writes endpoints.json, readable by everyone (it holds no
// secret), with the advertised endpoint first.
func writeEndpoints(dir string, e Endpoints, primary int) error {
	if primary > 0 {
		for _, l := range [][]string{e.WebSocket, e.WebTransport, e.Web} {
			l[0], l[primary] = l[primary], l[0]
		}
	}
	b, _ := json.MarshalIndent(e, "", "  ")
	p := filepath.Join(dir, EndpointsFile)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// ReadEndpoints reads the endpoints file of a hub's data directory.
func ReadEndpoints(dataDir string) (*Endpoints, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, EndpointsFile))
	if err != nil {
		return nil, err
	}
	var e Endpoints
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, fmt.Errorf("%s: %w", EndpointsFile, err)
	}
	if len(e.WebSocket) == 0 || e.Pin == "" {
		return nil, fmt.Errorf("%s lists no endpoint", EndpointsFile)
	}
	return &e, nil
}

// advertised puts Advertise in place of a host:port's host unless it is
// loopback.
func (c *Config) advertised(hp string) string {
	if c.Advertise == "" {
		return hp
	}
	h, p, err := net.SplitHostPort(hp)
	if err != nil || isLoopback(h) {
		return hp
	}
	return net.JoinHostPort(c.Advertise, p)
}

func isLoopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// anonymous lets a Hello without a credential in as AnonymousPrincipal and
// passes every other to next.
func anonymous(next func(context.Context, *wire.Hello) (hub.Actor, error)) func(context.Context, *wire.Hello) (hub.Actor, error) {
	return func(ctx context.Context, h *wire.Hello) (hub.Actor, error) {
		if h.Auth == nil {
			return hub.Actor{Principal: AnonymousPrincipal}, nil
		}
		if next == nil {
			return hub.Actor{}, &session.Error{Code: status.Unauthenticated, Message: "credential rejected"}
		}
		return next(ctx, h)
	}
}

func hostPort(a net.Addr, names []string) string {
	host, port, _ := net.SplitHostPort(a.String())
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = names[0]
	}
	return net.JoinHostPort(host, port)
}

// sameOrigin allows requests without Origin (native clients) and the
// hub's own origin.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o == "" || strings.TrimPrefix(strings.TrimPrefix(o, "https://"), "http://") == r.Host
}

func oidcAuth(o *OIDC) (web.Authenticator, *web.AuthDiscovery, error) {
	hc := &http.Client{Timeout: 10 * time.Second}
	if o.CAFile != "" {
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, nil, fmt.Errorf("oidc.caFile: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, nil, fmt.Errorf("oidc.caFile %s holds no certificate", o.CAFile)
		}
		hc.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, TLSHandshakeTimeout: 10 * time.Second}
	}
	opts := web.OIDCOptions{Issuer: o.Issuer, ClientID: o.ClientID, Audience: o.Audience, Scopes: o.Scopes,
		IntrospectionURL: o.IntrospectionURL, IntrospectionClientID: o.IntrospectionClientID, HTTPClient: hc}
	if o.IntrospectionClientSecretFile != "" {
		v, err := ReadSecretFile(o.IntrospectionClientSecretFile)
		if err != nil {
			return nil, nil, fmt.Errorf("oidc.introspectionClientSecretFile: %w", err)
		}
		opts.IntrospectionClientSecret = v
	}
	a, err := web.NewOIDCAuthenticator(opts)
	if err != nil {
		return nil, nil, err
	}
	return a, &web.AuthDiscovery{Modes: []string{"oidc"}, OIDC: a.DiscoveryInfo()}, nil
}

// ticketAuthenticator accepts a Web Profile ticket in Hello and AuthRefresh
// as ["bearer", ticket] (9.2), once.
func ticketAuthenticator(t *web.Tickets) func(context.Context, *wire.Hello) (hub.Actor, error) {
	return func(ctx context.Context, h *wire.Hello) (hub.Actor, error) {
		if h.Auth == nil || h.Auth.Scheme != "bearer" {
			return hub.Actor{}, &session.Error{Code: status.Unauthenticated, Message: `sign in first: a ticket is presented as ["bearer", ticket]`}
		}
		tok, err := cbor.NewDecoder(h.Auth.Credentials).Text()
		if err != nil {
			return hub.Actor{}, &session.Error{Code: status.Unauthenticated, Message: "a ticket is a text string"}
		}
		c, err := t.Verify(tok)
		if err != nil {
			return hub.Actor{}, &session.Error{Code: status.Unauthenticated, Message: err.Error()}
		}
		return hub.Actor{Principal: c.Subject, Groups: c.Groups, LoginSession: c.LoginSession, Expires: c.SessionExpiresAt()}, nil
	}
}
