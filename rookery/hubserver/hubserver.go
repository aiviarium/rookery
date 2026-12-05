// Package hubserver runs `rookery hub`: Sparrow's hub package behind
// WebTransport and WebSocket listeners, with the Web Profile's
// /sparrow/connect for people who sign in through OIDC. It is a process
// of its own, so Rookery can restart while the hub keeps routing.
//
// Its configuration is server.json's hub section (config.Hub); its
// directory holds its state, its certificate's key, endpoints.json and
// the web modules it serves at /sparrow/mods/.
package hubserver

import (
	"context"
	"crypto/ecdsa"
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
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/gateway"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/keyauth"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/websocket"
	"github.com/aiviarium/sparrow/go/transport/webtransport"
	"github.com/aiviarium/sparrow/go/web"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
	"github.com/aiviarium/rookery/rookery/webbuild"
)

// AnonymousPrincipal is who a client with no credential is.
const AnonymousPrincipal = "user:anonymous"

// Options turn the configuration into the hub's options, for Run and
// for tests that run a hub in memory.
func Options(c *config.Hub, store *admin.Store, log *slog.Logger) (hub.Options, error) {
	cred, err := config.ReadSecret(c.Bootstrap.CredentialFile)
	if err != nil {
		return hub.Options{}, fmt.Errorf("the bootstrap credential: %w", err)
	}
	o := hub.Options{
		Store:      store,
		SchemaName: "rookery-hub",
		Web:        c.OIDC != nil,
		Logger:     log,
		Bootstrap:  []hub.Credential{{Principal: c.Bootstrap.Principal, Token: cred}},
		Keys:       true,
	}
	// Validated by config.Load; the hub rejects anything else.
	o.ClassicalKeys = c.ClassicalKeys
	if c.OIDC != nil {
		id, err := c.OIDC.IssuerID()
		if err != nil {
			return hub.Options{}, err
		}
		o.TrustedIssuers = []string{id}
	}
	for _, k := range c.Bootstrap.Keys {
		p := k
		if keyauth.FingerprintOf(k) == "" {
			p = keyauth.Principal(k)
		}
		o.Bootstrap = append(o.Bootstrap, hub.Credential{Principal: p})
	}
	if c.Enroll {
		o.Enroll = &hub.EnrollOptions{OnRequest: func(r hub.EnrollRequest) {
			log.Info("a program asks to become a node", "node", r.NodeID, "fingerprint", r.Fingerprint, "description", r.Description)
		}}
	}
	return o, nil
}

func on(b *bool, def bool) bool {
	if b == nil {
		return def
	}
	return *b
}

// ModulesDir is the directory of the web modules the hub in dir serves
// (plugins' client halves and the console's, which rookery serve writes
// there, named by their hash).
func ModulesDir(dir string) string { return filepath.Join(dir, "modules") }

// WebBuildsDir is the directory of the web builds the hub in dir serves
// when Hub.WebDir is not set: rookery serve keeps them there (webbuild),
// and the hub serves the one its current link names.
func WebBuildsDir(dir string) string { return filepath.Join(dir, "web") }

const selfSignedKeyFile = config.HubKeyFile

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

// caCert is the certificate in file when it is for key and current.
func caCert(file string, key *ecdsa.PrivateKey, log *slog.Logger) (tls.Certificate, bool) {
	if file == "" {
		return tls.Certificate{}, false
	}
	b, err := os.ReadFile(file)
	if err == nil {
		blk, _ := pem.Decode(b)
		if blk == nil {
			err = errors.New("no PEM block")
		} else if leaf, perr := x509.ParseCertificate(blk.Bytes); perr != nil {
			err = perr
		} else if pk, ok := leaf.PublicKey.(*ecdsa.PublicKey); !ok || !pk.Equal(&key.PublicKey) {
			err = errors.New("it is not for the hub's key")
		} else if now := time.Now(); now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
			err = errors.New("it is not valid now")
		} else {
			return tls.Certificate{Certificate: [][]byte{leaf.Raw}, PrivateKey: key, Leaf: leaf}, true
		}
	}
	log.Warn("the hub's certificate is not used; the hub signs its own", "file", file, "err", err)
	return tls.Certificate{}, false
}

// Run serves the hub whose directory is dir until ctx ends, then shuts
// down: GoAway to every session, then the listeners close. ready, if set,
// is called once it listens.
func Run(ctx context.Context, dir string, c *config.Hub, log *slog.Logger, ready func(config.Endpoints)) error {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	store, err := admin.OpenStore(dir)
	if err != nil {
		return fmt.Errorf("the hub's directory %s: %w", dir, err)
	}
	names := c.Names
	if len(names) == 0 {
		names = []string{"127.0.0.1", "localhost"}
	}
	key, err := certKey(store)
	if err != nil {
		return err
	}
	cert, signed := caCert(c.CertFile, key, log)
	if !signed {
		if cert, _, err = webtransport.SelfSignedWithKey(key, names...); err != nil {
			return err
		}
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return err
	}
	// Browsers take a certificate's hash only for one that lasts at most
	// two weeks, the self-signed one; a CA's they verify.
	var certHashes [][]byte
	if !signed {
		h := sha256.Sum256(cert.Certificate[0])
		certHashes = [][]byte{h[:]}
	}
	eps := config.Endpoints{Pin: hex.EncodeToString(tlspin.Of(leaf))}

	type listener struct {
		pc   net.PacketConn
		ln   net.Listener
		edge bool
	}
	var ls []listener
	closeAll := func() {
		for _, l := range ls {
			l.pc.Close()
			l.ln.Close()
		}
	}
	listen := func(a string, edge bool) error {
		ln, err := net.Listen("tcp", a)
		if err != nil {
			return fmt.Errorf("listen on TCP %s: %w (is another hub running? see `rookery server status`)", a, err)
		}
		// WebTransport takes the same port, also when the port is 0, so
		// that a client that reached the hub at host:port can dial both.
		ua := ln.Addr().String()
		pc, err := net.ListenPacket("udp", ua)
		if err != nil {
			ln.Close()
			return fmt.Errorf("listen on UDP %s: %w (is another hub running? see `rookery server status`)", ua, err)
		}
		ls = append(ls, listener{pc: pc, ln: ln, edge: edge})
		hp := advertised(hostPort(ln.Addr(), names), c.Names)
		wtp := advertised(hostPort(pc.LocalAddr(), names), c.Names)
		if edge {
			hp, wtp = edgeHostPort(ln.Addr(), c.Edge.Name), edgeHostPort(pc.LocalAddr(), c.Edge.Name)
		}
		eps.WebSocket = append(eps.WebSocket, "wss://"+hp+"/sparrow/ws")
		eps.WebTransport = append(eps.WebTransport, "https://"+wtp+"/sparrow/wt")
		eps.Web = append(eps.Web, "https://"+hp)
		return nil
	}
	for _, a := range c.Listen {
		if err := listen(a, false); err != nil {
			closeAll()
			return err
		}
	}
	// The advertised endpoint is the first that is not on loopback, else
	// the first. Hosts and joining machines get it, so it stays on the
	// mesh; the Web Profile advertises the edge's, when there is one.
	primary := 0
	for i, a := range c.Listen {
		if h, _, _ := net.SplitHostPort(a); !isLoopback(h) {
			primary = i
			break
		}
	}
	webIdx := primary
	var edgeCert *edgeCertificate
	if c.Edge != nil {
		webIdx = len(eps.Web)
		for _, a := range c.Edge.Listen {
			if err := listen(a, true); err != nil {
				closeAll()
				return err
			}
		}
		if len(c.Edge.Listen) == 0 {
			// Relays forward to the overlay listener: the edge's URLs
			// have its port.
			p := ls[primary].ln.Addr()
			hp, wtp := edgeHostPort(p, c.Edge.Name), edgeHostPort(ls[primary].pc.LocalAddr(), c.Edge.Name)
			eps.WebSocket = append(eps.WebSocket, "wss://"+hp+"/sparrow/ws")
			eps.WebTransport = append(eps.WebTransport, "https://"+wtp+"/sparrow/wt")
			eps.Web = append(eps.Web, "https://"+hp)
		}
		eps.Edge = eps.Web[webIdx]
		if c.Edge.CertFile != "" {
			edgeCert = &edgeCertificate{file: c.Edge.CertFile, key: key, log: log}
			edgeCert.load()
		}
		// The edge's certificate is one a client verifies (Let's Encrypt's
		// or Rookery's CA's), never the short self-signed one.
		certHashes = nil
	}

	o, err := Options(c, store, log)
	if err != nil {
		closeAll()
		return err
	}
	for _, l := range [][]string{eps.Web, eps.WebTransport} {
		for _, u := range l {
			if a := keyauth.Audience(u); !slices.Contains(o.KeyAudiences, a) {
				o.KeyAudiences = append(o.KeyAudiences, a)
			}
		}
	}
	var tickets *web.Tickets
	if c.OIDC != nil {
		// Tickets live for under a minute, so a new secret at each start
		// costs nothing.
		seed := make([]byte, 32)
		if _, err := rand.Read(seed); err != nil {
			closeAll()
			return err
		}
		tickets = &web.Tickets{Secret: web.TicketSecret(seed), Audience: eps.WebTransport[webIdx]}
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
	var gw *gateway.Gateway
	var authInfo *web.AuthDiscovery
	if c.OIDC != nil {
		auth, info, err := oidcAuth(c.OIDC)
		authInfo = info
		if err != nil {
			h.Close(time.Second)
			closeAll()
			return err
		}
		webSrv, err = web.NewServer(web.ServerOptions{Tickets: tickets, Host: h, Logger: log,
			Endpoints:  web.Endpoints{WebTransport: eps.WebTransport[webIdx], WebSocket: eps.WebSocket[webIdx]},
			CertHashes: certHashes, Auth: auth, AuthInfo: info, Modules: &web.ModuleDir{Dir: ModulesDir(dir)}})
		if err != nil {
			h.Close(time.Second)
			closeAll()
			return err
		}
		if on(c.Gateway, true) {
			// The bootstrap administrator may call with its credential too.
			boot := &web.StaticTokens{SessionLifetime: time.Hour,
				Tokens: []web.StaticToken{{Token: o.Bootstrap[0].Token, Principal: o.Bootstrap[0].Principal}}}
			gw = gateway.New(gateway.Options{Hub: h, Auth: web.MultiAuthenticator{boot, auth}, Tickets: tickets, Logger: log})
			defer gw.Close()
		}
	}
	tlsConf := &tls.Config{Certificates: []tls.Certificate{cert}}
	if edgeCert != nil {
		name := c.Edge.Name
		tlsConf = &tls.Config{GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if strings.EqualFold(hello.ServerName, name) {
				if ec := edgeCert.get(); ec != nil {
					return ec, nil
				}
			}
			return &cert, nil
		}}
	}
	// Sessions get a context that says which side they came in on, so
	// that an edge's client is never anonymous.
	base, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()
	edgeCtx := context.WithValue(base, edgeKey{}, true)
	var relays []netip.Addr
	if c.Edge != nil {
		for _, r := range c.Edge.Relays {
			if a, err := netip.ParseAddr(r); err == nil {
				relays = append(relays, a.Unmap())
			}
		}
	}
	// A session is the edge's when it came in on the edge's listener, or
	// through a relay, which forwards clients from its public address.
	sessCtx := func(edge bool, r *http.Request) context.Context {
		if !edge && len(relays) > 0 {
			if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil && slices.Contains(relays, ap.Addr().Unmap()) {
				edge = true
			}
		}
		if edge {
			return edgeCtx
		}
		return base
	}
	errc := make(chan error, 2*len(ls))
	var closers []func()
	for _, l := range ls {
		srv := webtransport.NewServer(webtransport.ServerOptions{TLSConfig: tlsConf, CheckOrigin: sameOrigin})
		mux := http.NewServeMux()
		edge := l.edge
		mux.Handle("/sparrow/wt", srv.Handler(func(c *webtransport.Conn, r *http.Request) { h.ServeConn(sessCtx(edge, r), c) }))
		if webSrv != nil {
			webSrv.Mount(mux)
		}
		srv.WT.H3.Handler = withPublisher(mux, authInfo, c.WebRootFile)
		go func(pc net.PacketConn) { errc <- srv.Serve(pc) }(l.pc)
		closers = append(closers, func() { _ = srv.Close() })
	}
	httpMux := func(edge bool) http.Handler {
		mux := http.NewServeMux()
		mux.HandleFunc("/sparrow/ws", func(w http.ResponseWriter, r *http.Request) {
			c, err := websocket.Accept(w, r, &websocket.AcceptOptions{CheckOrigin: sameOrigin})
			if err != nil {
				return
			}
			h.ServeConn(sessCtx(edge, r), c)
		})
		mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok\n")) })
		if webSrv != nil {
			webSrv.Mount(mux)
			mux.Handle("/", webDir(webServeDir(c, dir)))
		}
		if gw != nil {
			mux.Handle(gateway.Path, gw)
		}
		return withPublisher(mux, authInfo, c.WebRootFile)
	}
	for _, edge := range []bool{false, true} {
		hs := &http.Server{Handler: httpMux(edge), ReadHeaderTimeout: 10 * time.Second, TLSConfig: tlsConf.Clone()}
		n := 0
		for _, l := range ls {
			if l.edge == edge {
				n++
				go func(ln net.Listener) { errc <- hs.ServeTLS(ln, "", "") }(l.ln)
			}
		}
		if n > 0 {
			closers = append(closers, func() {
				sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = hs.Shutdown(sctx)
			})
		}
	}
	if err := writeEndpoints(dir, eps, primary); err != nil {
		log.Warn("cannot write the endpoints file", "err", err)
	}
	log.Info("ready", "websocket", eps.WebSocket, "webtransport", eps.WebTransport, "edge", eps.Edge, "pin", eps.Pin)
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

// edgeKey marks the context of a session that came in on the edge.
type edgeKey struct{}

func onEdge(ctx context.Context) bool { v, _ := ctx.Value(edgeKey{}).(bool); return v }

// edgeHostPort is name with the port of a listen address.
func edgeHostPort(a net.Addr, name string) string {
	_, port, _ := net.SplitHostPort(a.String())
	return net.JoinHostPort(name, port)
}

// edgeCertCheck is how often the edge's certificate file is looked at for
// a renewal.
const edgeCertCheck = time.Minute

// edgeCertificate is the edge's certificate from a file another process
// renews (the proxy, from Let's Encrypt), for the hub's own key. It is
// read again when the file changes, at most once a minute; until a good
// one is there, the edge serves the hub's other certificate.
type edgeCertificate struct {
	file string
	key  *ecdsa.PrivateKey
	log  *slog.Logger
	now  func() time.Time

	mu      sync.Mutex
	cert    *tls.Certificate
	mod     time.Time
	checked time.Time
}

func (e *edgeCertificate) clock() time.Time {
	if e.now != nil {
		return e.now()
	}
	return time.Now()
}

func (e *edgeCertificate) get() *tls.Certificate {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.clock().Sub(e.checked) >= edgeCertCheck {
		e.loadLocked()
	}
	if e.cert != nil && e.clock().After(e.cert.Leaf.NotAfter) {
		return nil
	}
	return e.cert
}

func (e *edgeCertificate) load() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
}

func (e *edgeCertificate) loadLocked() {
	e.checked = e.clock()
	fi, err := os.Stat(e.file)
	if err != nil {
		if e.cert == nil && !errors.Is(err, os.ErrNotExist) {
			e.log.Warn("the edge's certificate", "file", e.file, "err", err)
		}
		return
	}
	if e.cert != nil && fi.ModTime().Equal(e.mod) {
		return
	}
	c, err := readChain(e.file, e.key)
	if err != nil {
		e.log.Warn("the edge's certificate is not used", "file", e.file, "err", err)
		return
	}
	e.cert, e.mod = c, fi.ModTime()
	e.log.Info("the edge's certificate", "file", e.file, "names", c.Leaf.DNSNames, "until", c.Leaf.NotAfter)
}

// readChain reads a PEM chain whose first certificate is for key.
func readChain(file string, key *ecdsa.PrivateKey) (*tls.Certificate, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var chain [][]byte
	for {
		var blk *pem.Block
		blk, b = pem.Decode(b)
		if blk == nil {
			break
		}
		if blk.Type == "CERTIFICATE" {
			chain = append(chain, blk.Bytes)
		}
	}
	if len(chain) == 0 {
		return nil, errors.New("no certificate in it")
	}
	leaf, err := x509.ParseCertificate(chain[0])
	if err != nil {
		return nil, err
	}
	if pk, ok := leaf.PublicKey.(*ecdsa.PublicKey); !ok || !pk.Equal(&key.PublicKey) {
		return nil, errors.New("it is not for the hub's key, so the pin would change")
	}
	return &tls.Certificate{Certificate: chain, PrivateKey: key, Leaf: leaf}, nil
}

// writeEndpoints writes endpoints.json, readable by everyone (it holds no
// secret), with the advertised endpoint first.
func writeEndpoints(dir string, e config.Endpoints, primary int) error {
	if primary > 0 {
		for _, l := range [][]string{e.WebSocket, e.WebTransport, e.Web} {
			l[0], l[primary] = l[primary], l[0]
		}
	}
	b, _ := json.MarshalIndent(e, "", "  ")
	p := filepath.Join(dir, config.EndpointsFile)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// advertised puts the first of the names in place of a host:port's host
// unless it is loopback or there are no names.
func advertised(hp string, names []string) string {
	h, p, err := net.SplitHostPort(hp)
	if err != nil || len(names) == 0 || isLoopback(h) {
		return hp
	}
	return net.JoinHostPort(names[0], p)
}

func isLoopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// anonymous lets a Hello without a credential in as AnonymousPrincipal,
// except on the edge, and passes every other to next.
func anonymous(next func(context.Context, *wire.Hello) (hub.Actor, error)) func(context.Context, *wire.Hello) (hub.Actor, error) {
	return func(ctx context.Context, h *wire.Hello) (hub.Actor, error) {
		if h.Auth == nil && !onEdge(ctx) {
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

func oidcAuth(o *config.OIDC) (web.Authenticator, *web.AuthDiscovery, error) {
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
	id, err := o.IssuerID()
	if err != nil {
		return nil, nil, err
	}
	opts := web.OIDCOptions{IssuerID: id, Issuer: o.Issuer, ClientID: o.ClientID, Audience: o.Audience, Scopes: o.Scopes,
		IntrospectionURL: o.IntrospectionURL, IntrospectionClientID: o.IntrospectionClientID, HTTPClient: hc}
	if o.IntrospectionClientSecretFile != "" {
		v, err := config.ReadSecret(o.IntrospectionClientSecretFile)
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

// webServeDir is the folder the hub serves at its root: Hub.WebDir, or
// the build the web builds' current link names. The link is followed at
// every request, so switching builds needs no restart.
func webServeDir(c *config.Hub, dir string) string {
	if c.WebDir != "" {
		return c.WebDir
	}
	return filepath.Join(WebBuildsDir(dir), webbuild.CurrentLink)
}

// webDir serves a client's web build from a directory (Hub.WebDir):
// index.html is never cached, the rest is revalidated.
func webDir(dir string) http.Handler {
	files := http.FileServerFS(os.DirFS(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if p := path.Clean("/" + r.URL.Path); p == "/" || p == "/index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=300")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		files.ServeHTTP(w, r)
	})
}
