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

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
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
	return hub.Options{
		Store:      store,
		SchemaName: "rookery-hub",
		Web:        c.OIDC != nil,
		Logger:     log,
		Bootstrap:  []hub.Credential{{Principal: c.Bootstrap.Principal, Token: cred}},
	}, nil
}

// ModulesDir is the directory of the web modules the hub in dir serves
// (plugins' client halves and the console's, which rookery serve writes
// there, named by their hash).
func ModulesDir(dir string) string { return filepath.Join(dir, "modules") }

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
		ln, err := net.Listen("tcp", a)
		if err != nil {
			closeAll()
			return fmt.Errorf("listen on TCP %s: %w (is another hub running? see `rookery server status`)", a, err)
		}
		lns = append(lns, ln)
		// WebTransport takes the same port, also when the port is 0, so
		// that a client that reached the hub at host:port can dial both.
		ua := ln.Addr().String()
		pc, err := net.ListenPacket("udp", ua)
		if err != nil {
			closeAll()
			return fmt.Errorf("listen on UDP %s: %w (is another hub running? see `rookery server status`)", ua, err)
		}
		pcs = append(pcs, pc)
		hp := advertised(hostPort(ln.Addr(), names), c.Names)
		eps.WebSocket = append(eps.WebSocket, "wss://"+hp+"/sparrow/ws")
		eps.WebTransport = append(eps.WebTransport, "https://"+advertised(hostPort(pc.LocalAddr(), names), c.Names)+"/sparrow/wt")
		eps.Web = append(eps.Web, "https://"+hp)
	}
	// The advertised endpoint is the first that is not on loopback, else
	// the first.
	primary := 0
	for i, a := range c.Listen {
		if h, _, _ := net.SplitHostPort(a); !isLoopback(h) {
			primary = i
			break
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
			CertHashes: certHashes, Auth: auth, AuthInfo: info, Modules: &web.ModuleDir{Dir: ModulesDir(dir)}})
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
	if err := writeEndpoints(dir, eps, primary); err != nil {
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
	opts := web.OIDCOptions{Issuer: o.Issuer, ClientID: o.ClientID, Audience: o.Audience, Scopes: o.Scopes,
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
