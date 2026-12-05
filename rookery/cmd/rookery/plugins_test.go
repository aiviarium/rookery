package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/web"
	"github.com/aiviarium/sparrow/go/websign"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/cmd/internal/wiring"
	"github.com/aiviarium/rookery/rookery/exthost"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	prt "github.com/aiviarium/rookery/rookery/pluginruntime"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/seal"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/state"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

// pluginEnv is a hub with the Web Profile on, `rookery serve` on a fake
// state with the extension host running the fixture plugin, and the
// hub's web server over the modules directory, all in this process.
type pluginEnv struct {
	t       *testing.T
	ctx     context.Context
	hub     *hub.Hub
	p       *state.Store
	rt      *prt.Runtime
	modules string
	srv     *serve.Server
}

// startPlugins starts the environment on the fake platform.
func startPlugins(t *testing.T) *pluginEnv {
	t.Helper()
	bun, err := exthost.FindBun()
	if err != nil {
		t.Skip(err)
	}
	if err := exthost.CheckCheckout(repoRoot()); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	t.Cleanup(cancel)
	store, err := admin.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := testenv.Logger(t)
	h, err := hub.New(hub.Options{
		Store:     store,
		Web:       true,
		Bootstrap: []hub.Credential{{Token: testenv.BootstrapCredential, Principal: testenv.BootstrapPrincipal}},
		Tokens: []hub.Credential{
			{Token: testenv.AdminToken, Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}},
			{Token: testenv.MemberToken, Principal: testenv.MemberPrincipal, Groups: []string{testenv.MemberGroup}},
		},
		ConnectTimeout: 2 * time.Second,
		Logger:         log,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(2 * time.Second) })
	e := &pluginEnv{t: t, ctx: ctx, hub: h, modules: t.TempDir()}
	key, err := seal.ParseKey(seal.Generate())
	if err != nil {
		t.Fatal(err)
	}
	e.p = statetest.New(t)
	nodes := &wiring.Nodes{}
	e.rt, err = prt.New(ctx, prt.Options{
		Platform: e.p,
		PlatformFacets: func(caller func(context.Context, *session.ServerCall) rk.Actor) ([]*node.Facet, error) {
			return wiring.PipeFacets(e.p, log, caller, nodes)
		},
		SealKey:       key,
		Bun:           bun,
		HostCommand:   exthost.SourceCommand(bun, filepath.Join(repoRoot(), "host", "src", "main.ts")),
		ModulesDir:    e.modules,
		WebKeys:       true,
		ServerRuntime: true,
		Builtin:       []string{filepath.Join(repoRoot(), "rookery", "pluginmanager", "testdata", "fixture")},
		Caller:        func(ctx context.Context, call *session.ServerCall) rk.Actor { return e.srv.Caller(ctx, call) },
		Log:           log,
	})
	if err != nil {
		t.Fatal(err)
	}
	o := serve.Options{
		State:               e.p,
		Dial:                e.dial,
		BootstrapCredential: testenv.BootstrapCredential,
		Hub: hubctl.Options{IssuerID: testenv.Issuer, ConfirmWithin: 2 * time.Second, MinInterval: 50 * time.Millisecond, Resync: time.Second,
			Timeout: 3 * time.Second, Dynamic: e.rt},
		Background: []func(context.Context) error{e.rt.Run},
		Version:    "test",
		Log:        log,
	}
	e.srv = serve.New(nodes.Capture(wiring.ServeOptions(o)))
	sctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = e.srv.Run(sctx)
	}()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("rookery serve did not stop within 10 s")
		}
	})
	select {
	case <-e.srv.Ready():
	case <-time.After(15 * time.Second):
		t.Fatal("rookery serve did not lead and reconcile within 15 s")
	}
	return e
}

func (e *pluginEnv) dial(context.Context) (transport.Conn, error) {
	c, s := mem.Pipe(mem.Options{})
	go e.hub.ServeConn(e.ctx, s)
	return c, nil
}

func (e *pluginEnv) client(token string) *session.Session {
	e.t.Helper()
	n := node.New(node.Options{Auth: &wire.Auth{Scheme: "bearer", Credentials: cbor.AppendText(nil, token)}})
	conn, _ := e.dial(e.ctx)
	if err := n.Connect(e.ctx, conn, false); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(n.Close)
	return n.Session()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("not within 20 s: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// open starts a call by facet and method name: in holds the input
// struct's fields, a field of type Value as an api value.
func open(ctx context.Context, s *session.Session, facet, method string, in map[string]any) (*session.ClientCall, func(any) (rk.Value, error), error) {
	f := s.PeerFacet(facet)
	if f == nil {
		return nil, nil, session.Errorf(status.Unimplemented, "no facet %s", facet)
	}
	m, err := node.MethodByName(f, method)
	if err != nil {
		return nil, nil, err
	}
	t := sval.New(f)
	input, err := typedIn(t, m.Input, in)
	if err != nil {
		return nil, nil, err
	}
	out := m.Output
	if out.Kind == schema.RefStream {
		out = *out.Elem
	}
	cc, err := s.Call(ctx, f.ID, m.ID, input, &session.CallOptions{})
	return cc, func(v any) (rk.Value, error) { return typedOut(t, out, v) }, err
}

func unary(ctx context.Context, s *session.Session, facet, method string, in map[string]any) (rk.Value, error) {
	cc, decode, err := open(ctx, s, facet, method, in)
	if err != nil {
		return nil, err
	}
	out, err := cc.Response(ctx)
	if err != nil {
		return nil, err
	}
	return decode(out)
}

func isValue(r schema.TypeRef) bool { return r.Kind == schema.RefNamed && r.ID == 79 }

func typedIn(t *sval.Types, r schema.TypeRef, in map[string]any) (any, error) {
	td := t.Facet().Type(r.ID)
	if r.Kind != schema.RefNamed || td == nil {
		return nil, nil
	}
	fields := map[string]any{}
	for k, v := range in {
		for _, fd := range td.Fields {
			if fd.Name == k && isValue(fd.Type) {
				v = sval.ValueOut(t, v)
			}
		}
		fields[k] = v
	}
	return t.Struct(td.Name, fields)
}

// typedOut is a struct's fields as rk.Values, a Value as an api value,
// and anything else as it decoded.
func typedOut(t *sval.Types, r schema.TypeRef, v any) (rk.Value, error) {
	if isValue(r) {
		return sval.ValueIn(t, v)
	}
	td := t.Facet().Type(r.ID)
	if r.Kind != schema.RefNamed || td == nil || td.Kind != schema.KindStruct {
		return v, nil
	}
	m, err := t.Fields(td.Name, v)
	if err != nil {
		return nil, err
	}
	out := rk.Values{}
	for _, fd := range td.Fields {
		if x, ok := m[fd.Name]; ok {
			if out[fd.Name], err = typedOut(t, fd.Type, x); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// The fixture plugin, both halves, in one process: its host half runs in
// the extension host and answers through the hub as the caller; it calls
// back into rookery.hosts as the caller; its stream and job work; its
// admin method is the admins'; and its client half is a signed module
// that a client checks against Rookery's root key and fetches from the
// hub's web server by hash.
func TestFixturePluginThroughTheHub(t *testing.T) {
	e := startPlugins(t)
	ada := e.client(testenv.AdminToken)
	eventually(t, "the hub lists rookery.p.fixture", func() bool {
		return ada.PeerFacet("rookery.p.fixture") != nil && ada.PeerFacet("rookery.p.fixture.ticker") != nil
	})
	ctx, cancel := context.WithTimeout(e.ctx, 20*time.Second)
	defer cancel()

	start := time.Now()
	out, err := unary(ctx, ada, "rookery.p.fixture", "greet", map[string]any{"name": "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	if m := out.(rk.Values); m["greeting"] != "Hello, Ada" || m["as"] != strings.TrimPrefix(testenv.AdminPrincipal, "user:") || m["from"] != "fixture" {
		t.Fatalf("greet: %v", out)
	}
	t.Logf("a call through the hub to the host half and back: %v", time.Since(start))

	// The read-only rookery.hosts, through the SDK's hosts client, as
	// the person: the fixture asks for hosts:view.
	if _, err := e.p.Hosts().Create(ctx, rk.Host{Name: "web-1", Type: rk.HostManaged}); err != nil {
		t.Fatal(err)
	}
	if out, err := unary(ctx, ada, "rookery.p.fixture", "hosts", map[string]any{}); err != nil || fmt.Sprint(out.(rk.Values)["names"]) != "[web-1]" || out.(rk.Values)["first"] != "web-1" {
		t.Fatalf("hosts: %v, %v", out, err)
	}

	// A stream of a facet of its own name.
	cc, decode, err := open(ctx, ada, "rookery.p.fixture.ticker", "count", map[string]any{"to": int64(3)})
	if err != nil {
		t.Fatal(err)
	}
	var got []rk.Value
	for {
		item, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		v, _ := decode(item)
		got = append(got, v)
	}
	if len(got) != 3 || got[0] != int64(1) || got[2] != int64(3) {
		t.Fatalf("the stream: %v", got)
	}

	// Its admin method: a member is refused, an admin is not.
	mo := e.client(testenv.MemberToken)
	eventually(t, "a member sees the plugin", func() bool { return mo.PeerFacet("rookery.p.fixture") != nil })
	if _, err := unary(ctx, mo, "rookery.p.fixture", "wipe", map[string]any{}); session.Code(err) != status.PermissionDenied {
		t.Fatalf("a member's wipe: %v", err)
	}
	if out, err := unary(ctx, mo, "rookery.p.fixture", "greet", map[string]any{"name": "Mo"}); err != nil || out.(rk.Values)["as"] != strings.TrimPrefix(testenv.MemberPrincipal, "user:") {
		t.Fatalf("a member's greet: %v, %v", out, err)
	}
	if out, err := unary(ctx, ada, "rookery.p.fixture", "wipe", map[string]any{}); err != nil || out.(rk.Values)["wiped"] != true {
		t.Fatalf("an admin's wipe: %v, %v", out, err)
	}

	// A job of the plugin's kind runs in its host half.
	job, err := e.p.Jobs().Enqueue(ctx, rk.NewJob{Kind: "fixture.double", Params: rk.Values{"n": int64(21)}, CreatedBy: testenv.AdminPrincipal})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the job succeeds", func() bool {
		j, err := e.p.Jobs().Get(ctx, job.ID)
		if err == nil && j.State.Done() && j.State != rk.JobSucceeded {
			t.Fatalf("the job ended %s: %+v", j.State, j.Failure)
		}
		return err == nil && j.State == rk.JobSucceeded
	})
	j, _ := e.p.Jobs().Get(ctx, job.ID)
	if r, _ := j.Result.(rk.Values); r["doubled"] != int64(42) {
		t.Fatalf("the job's result: %v", j.Result)
	}
	if j.Progress == nil || j.Progress.Note != "doubled" {
		t.Errorf("the job's progress: %+v", j.Progress)
	}

	// The client half: a signed web module in the facet's web.modules,
	// in the plugin's namespace, certified by Rookery's root key.
	f := ada.PeerFacet("rookery.p.fixture")
	es, err := web.FacetEntries(f)
	if err != nil || len(es) != 1 {
		t.Fatalf("web.modules: %v, %v", es, err)
	}
	if es[0].ID() != "rookery.p.fixture.client" || es[0].Version() != "2.0.0" {
		t.Fatalf("the module: %s %s", es[0].ID(), es[0].Version())
	}
	var certs []*websign.Certificate
	eventually(t, "the schema carries web.keys", func() bool {
		raw, ok := ada.PeerSchema().Schema().Annotations[web.AnnKeys]
		if !ok {
			return false
		}
		certs = decodeCerts(t, raw)
		return len(certs) > 0
	})
	v := &websign.Verifier{Roots: [][]byte{e.rt.Signer.RootPublic()}, Certificates: certs, Now: time.Now().Unix()}
	if r := v.Verify(es[0].Module); r != websign.ReasonOK {
		t.Fatalf("the client half's signature: %s", r)
	}
	// A module outside the plugin's namespace would be refused.
	other := *es[0].Module
	other.ID = "rookery.p.other.client"
	if r := v.Verify(&other); r == websign.ReasonOK {
		t.Fatal("a certificate of fixture covers another plugin's module")
	}

	// The hub's web server serves the file by its hash.
	ws, err := web.NewServer(web.ServerOptions{
		Tickets: &web.Tickets{Audience: "https://hub.test"},
		Auth: web.AuthenticatorFunc(func(*http.Request) (*web.Login, error) {
			return &web.Login{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}}, nil
		}),
		Host:    e.hub,
		Modules: &web.ModuleDir{Dir: e.modules},
	})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(ws)
	defer hs.Close()
	resp, err := http.Get(hs.URL + web.FileName(es[0].Hash(), "js"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !es[0].Module.VerifyFile(body) {
		t.Fatalf("GET the module: %d, hash ok %v", resp.StatusCode, es[0].Module.VerifyFile(body))
	}
	t.Logf("client half: %d bytes", len(body))
}

func decodeCerts(t *testing.T, raw []byte) []*websign.Certificate {
	d := cbor.NewDecoder(raw)
	n, err := d.ArrayHead()
	if err != nil {
		t.Fatal(err)
	}
	var out []*websign.Certificate
	for i := 0; i < n; i++ {
		r, _ := d.Raw()
		c, err := websign.DecodeCertificate(r)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}
