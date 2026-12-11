// Package testenv runs a hub, `rookery serve` on a the real SQLite state, and
// clients in one process, linked by Sparrow's in-memory binding: no
// network, no containers, no Postgres. Most of Rookery's behaviour is
// tested on it.
package testenv

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/bridge/host"
	"github.com/aiviarium/sparrow/go/bridge/httphost"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/names"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/transport/webtransport"
	"github.com/aiviarium/sparrow/go/web"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hostassets"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
	"github.com/aiviarium/rookery/rookery/platform/facets"
	"github.com/aiviarium/rookery/rookery/platform/parts"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/store"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

// The test environment's credentials.
const (
	BootstrapCredential = "bootstrap-credential"
	BootstrapPrincipal  = "user:bootstrap"
	// Issuer is the identity provider the test people sign in through.
	Issuer = "login.example.test"
	// AdminToken signs in as AdminPrincipal in the admin group,
	// MemberToken as MemberPrincipal in the member group, NobodyToken as
	// NobodyPrincipal in no group.
	AdminToken  = "ada-token"
	MemberToken = "mo-token"
	NobodyToken = "nobody-token"
)

// The test people's principals and groups.
var (
	AdminPrincipal  = names.PersonPrincipal(Issuer, "ada")
	MemberPrincipal = names.PersonPrincipal(Issuer, "mo")
	NobodyPrincipal = names.PersonPrincipal(Issuer, "nobody")
	AdminGroup      = names.IssuerGroup(Issuer, "admin")
	MemberGroup     = names.IssuerGroup(Issuer, "member")
)

// Env is one environment.
type Env struct {
	T     testing.TB
	Hub   *hub.Hub
	State *store.Store
	Ctx   context.Context
	Log   *slog.Logger
	// HubDir is the hub's state folder.
	HubDir string
	// tickets sign in the sessions of the hub's bridges (Bridge).
	tickets *web.Tickets
}

// Logger logs to the test when ROOKERY_TEST_LOG is set.
func Logger(t testing.TB) *slog.Logger {
	if os.Getenv("ROOKERY_TEST_LOG") == "" {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// New starts a hub with its data in a temporary directory. It lives longer
// than Eventually's 60 s, so a wait on a loaded machine can use its whole
// deadline before the environment's context ends.
func New(t testing.TB) *Env {
	t.Helper()
	return NewFor(t, 2*time.Minute)
}

// NewFor is New for an environment that lives longer than a unit test's,
// such as one that real machines join (the machines e2e).
func NewFor(t testing.TB, life time.Duration) *Env {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), life)
	t.Cleanup(cancel)
	dir := hubDir(t)
	store, err := admin.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	log := Logger(t)
	tickets := &web.Tickets{Secret: make([]byte, 32), Audience: "rookery-test"}
	_, _ = rand.Read(tickets.Secret)
	h, err := hub.New(hub.Options{
		Store:     store,
		Bootstrap: []hub.Credential{{Token: BootstrapCredential, Principal: BootstrapPrincipal}},
		Tokens: []hub.Credential{
			{Token: AdminToken, Principal: AdminPrincipal, Groups: []string{AdminGroup}},
			{Token: MemberToken, Principal: MemberPrincipal, Groups: []string{MemberGroup}},
			{Token: NobodyToken, Principal: NobodyPrincipal},
		},
		// A client with no credential is anon:public, as the real hub
		// makes it with server.json's hub.anonymous.
		Authenticate: func(ctx context.Context, h *wire.Hello) (hub.Actor, error) {
			if h.Auth == nil {
				return hub.Actor{Principal: hub.AnonymousPrincipal}, nil
			}
			// The sessions of the hub's bridges present tickets.
			return hub.TicketAuth(tickets)(ctx, h)
		},
		ConnectTimeout: 2 * time.Second,
		Logger:         log,
		// Hosts enrol with a key and a token Rookery mints for its slice,
		// as the real hub's hub.enroll lets them.
		Keys:   true,
		Enroll: &hub.EnrollOptions{},
		// The hub document Rookery commits lists the hosted protocols,
		// which a hub that serves the Web Profile accepts.
		Web: true,
		// The code assets hosts bring, which the real hub serves from the
		// assets folder rookery hub-config fills.
		Assets: hostassets.Source(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(2 * time.Second) })
	return &Env{T: t, Hub: h, State: storetest.New(t), Ctx: ctx, Log: log, HubDir: dir, tickets: tickets}
}

// Dial connects to the hub in memory.
func (e *Env) Dial(ctx context.Context) (transport.Conn, error) {
	c, s := mem.Pipe(mem.Options{})
	go e.Hub.ServeConn(e.Ctx, s)
	return c, nil
}

// ServeOptions are the options of a `rookery serve` in this environment,
// with short intervals for tests.
func (e *Env) ServeOptions() serve.Options {
	return serve.Options{
		State:               e.State,
		Modules:             serve.Modules(),
		Dial:                e.Dial,
		BootstrapCredential: BootstrapCredential,
		Hub: hubctl.Options{
			IssuerID:      Issuer,
			ConfirmWithin: 2 * time.Second,
			MinInterval:   50 * time.Millisecond,
			Resync:        time.Second,
			Timeout:       3 * time.Second,
			EnrolledSecret: func(name string) ([]byte, bool) {
				b, err := os.ReadFile(filepath.Join(e.HubDir, "slices", hubctl.SliceID, "secrets", name))
				return b, err == nil
			},
		},
		Version: "test",
		Log:     e.Log,
	}
}

// WithPlatform adds the platform's facets, spaces among them, to the options of
// a serve, as `rookery serve` publishes them beside its own.
func (e *Env) WithPlatform(o *serve.Options) {
	e.T.Helper()
	p, err := e.State.Parts(e.Ctx, parts.Options{DataDir: e.T.TempDir()})
	if err != nil {
		e.T.Fatal(err)
	}
	o.Platform = func(d facet.Deps) ([]*node.Facet, error) {
		return facets.Build(p.Deps(facets.Deps{Platform: e.State.Platform(), Caller: d.Caller, AdminGroups: []string{AdminGroup}, IssuerID: Issuer, Log: e.Log}))
	}
	o.Spaces = p.Data
	o.Background = append(o.Background, p.Background()...)
}

// Serve starts a `rookery serve` and waits until it has linked and
// reconciled, unless wait is false. It stops when the test ends or stop
// is called.
func (e *Env) Serve(o serve.Options, wait bool) (s *serve.Server, stop func()) {
	e.T.Helper()
	s = serve.New(o)
	ctx, cancel := context.WithCancel(e.Ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.Run(ctx)
	}()
	stop = func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			e.T.Error("rookery serve did not stop within 5 s")
		}
	}
	e.T.Cleanup(stop)
	if wait {
		select {
		case <-s.Ready():
		// Under -race on a loaded machine, with every package's tests
		// running at once, linking can take well over 30 s.
		case <-time.After(60 * time.Second):
			e.T.Fatal("rookery serve did not link and reconcile within 60 s")
		}
	}
	return s, stop
}

// Client connects a client with a static token.
func (e *Env) Client(token string) *node.Node {
	e.T.Helper()
	n := node.New(node.Options{Auth: &wire.Auth{Scheme: "bearer", Credentials: cbor.AppendText(nil, token)}, Logger: e.Log})
	conn, _ := e.Dial(e.Ctx)
	if err := n.Connect(e.Ctx, conn, false); err != nil {
		e.T.Fatal(err)
	}
	e.T.Cleanup(n.Close)
	return n
}

// Bridge serves the hub's HTTP bridge, as `sparrow hub` hosts it, to the
// test people's tokens, until the test ends.
func (e *Env) Bridge() *httptest.Server {
	e.T.Helper()
	auth := &web.StaticTokens{Tokens: []web.StaticToken{
		{Token: AdminToken, Principal: AdminPrincipal, Groups: []string{AdminGroup}},
		{Token: MemberToken, Principal: MemberPrincipal, Groups: []string{MemberGroup}},
		{Token: NobodyToken, Principal: NobodyPrincipal},
	}}
	hosted := host.New(host.Options{Hub: e.Hub, Auth: auth, Tickets: e.tickets, Logger: e.Log})
	mux := http.NewServeMux()
	httphost.New(hosted).Mount(mux)
	srv := httptest.NewTLSServer(mux)
	e.T.Cleanup(func() { srv.Close(); hosted.Close() })
	return srv
}

// Anonymous connects a client with no credential.
func (e *Env) Anonymous() *node.Node {
	e.T.Helper()
	n := node.New(node.Options{Logger: e.Log})
	conn, _ := e.Dial(e.Ctx)
	if err := n.Connect(e.Ctx, conn, false); err != nil {
		e.T.Fatal(err)
	}
	e.T.Cleanup(n.Close)
	return n
}

// DialIn connects a node with a link credential, publishing facets, as a
// host's rookeryd does.
func (e *Env) DialIn(id string, credential []byte, facets ...*node.Facet) (*node.Node, error) {
	n := node.New(node.Options{ID: id, Auth: &wire.Auth{Scheme: "link", Credentials: cbor.AppendText(nil, string(credential))}, Logger: e.Log})
	for _, f := range facets {
		if _, err := n.Add(e.Ctx, f); err != nil {
			return nil, err
		}
	}
	conn, _ := e.Dial(e.Ctx)
	if err := n.Connect(e.Ctx, conn, true); err != nil {
		return nil, err
	}
	e.T.Cleanup(n.Close)
	return n, nil
}

// Admin opens a session as the bootstrap administrator, with a client of
// Rookery's slice.
func (e *Env) Admin() *admin.Client { return e.admin(hubctl.SliceFacet) }

// HubAdmin opens a session as the bootstrap administrator, with a client
// of the hub's document.
func (e *Env) HubAdmin() *admin.Client { return e.admin("") }

func (e *Env) admin(facet string) *admin.Client {
	e.T.Helper()
	n := e.Client(BootstrapCredential)
	ac, err := admin.NewClient(n.Session(), facet)
	if err != nil {
		e.T.Fatal(err)
	}
	return ac
}

// Eventually polls cond every 10 ms until it holds or 60 s pass.
func (e *Env) Eventually(what string, cond func() bool) {
	e.T.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			e.T.Fatalf("not within 60 s: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Sees reports whether a client session lists a facet.
func Sees(n *node.Node, facet string) bool {
	s := n.Session()
	return s != nil && s.PeerFacet(facet) != nil
}

// ServeOver serves the hub with a self-signed certificate on a TCP
// listener (WebSocket) and a UDP socket (WebTransport), and returns the
// certificate's pin.
func (e *Env) ServeOver(ln net.Listener, pc net.PacketConn, names ...string) []byte {
	e.T.Helper()
	cert, _, err := webtransport.SelfSigned(names...)
	if err != nil {
		e.T.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		e.T.Fatal(err)
	}
	tc := &tls.Config{Certificates: []tls.Certificate{cert}}
	srv := webtransport.NewServer(webtransport.ServerOptions{TLSConfig: tc})
	mux := http.NewServeMux()
	mux.Handle("/sparrow/wt", e.Hub.WebTransportHandler(srv))
	srv.WT.H3.Handler = mux
	go func() { _ = srv.Serve(pc) }()
	wmux := http.NewServeMux()
	wmux.Handle("/sparrow/ws", e.Hub.WebSocketHandler(nil))
	hs := &http.Server{Handler: wmux, ReadHeaderTimeout: 5 * time.Second, TLSConfig: tc.Clone()}
	go func() { _ = hs.ServeTLS(ln, "", "") }()
	e.T.Cleanup(func() { _ = srv.Close(); _ = hs.Close() })
	return tlspin.Of(leaf)
}

// hubDir is the hub's state folder. The hub can still write its node table
// for a moment after Close returns (a commit's handler that outlived
// Close's deadline), which makes t.TempDir's cleanup fail with "directory
// not empty". This folder is removed after the hub has closed, trying a
// few times.
func hubDir(t testing.TB) string {
	dir, err := os.MkdirTemp("", "rookery-hub-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var err error
		for range 20 {
			if err = os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Errorf("removing the hub's folder: %v", err)
	})
	return dir
}
