package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/web"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/cmd/internal/wiring"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/plugin"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

// pluginEnv is a hub with the Web Profile on, `rookery serve` on a fake
// state with the plugin manager, and the hub's web server over the
// modules directory, all in this process.
type pluginEnv struct {
	t       *testing.T
	ctx     context.Context
	hub     *hub.Hub
	plugins *pluginmanager.Manager
	modules string
}

// startPlugins starts the environment with the plugin in dir installed.
func startPlugins(t *testing.T, dir string) *pluginEnv {
	t.Helper()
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
		},
		ConnectTimeout: 2 * time.Second,
		Logger:         log,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(2 * time.Second) })
	e := &pluginEnv{t: t, ctx: ctx, hub: h, modules: t.TempDir()}
	p := statetest.New(t)
	e.plugins = pluginmanager.New(pluginmanager.Options{Store: pluginmanager.NewMemoryStore(), AssetsDir: e.modules, Log: log})
	if _, err := e.plugins.InstallDir(ctx, dir, "builtin", ""); err != nil {
		t.Fatal(err)
	}
	o := serve.Options{
		State:               p,
		Dial:                e.dial,
		BootstrapCredential: testenv.BootstrapCredential,
		Hub: hubctl.Options{IssuerID: testenv.Issuer, ConfirmWithin: 2 * time.Second, MinInterval: 50 * time.Millisecond, Resync: time.Second,
			Timeout: 3 * time.Second, Dynamic: e.plugins},
		Background: []func(context.Context) error{e.plugins.Run},
		Version:    "test",
		Log:        log,
	}
	srv := serve.New(wiring.ServeOptions(o))
	sctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Run(sctx)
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
	case <-srv.Ready():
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

// A plugin's client half, as its definition names it: node rookery
// names it in the asset manifest of rookery.p.<plugin>, in the plugin's
// namespace, and the hub serves the manifest and the file by their hash.
func TestClientHalfThroughTheHub(t *testing.T) {
	dir := t.TempDir()
	client := []byte("export default { activate() {} }\n")
	for name, data := range map[string][]byte{
		"plugin.heron": []byte(`import("` + plugin.Import + `")

/// A plugin with a client half.
fixture: plugin(name = "Fixture", version = "2.0.0", client = "client.js")
`),
		"client.js": client,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e := startPlugins(t, dir)
	ada := e.client(testenv.AdminToken)
	eventually(t, "the hub lists rookery.p.fixture", func() bool { return ada.PeerFacet("rookery.p.fixture") != nil })

	f := ada.PeerFacet("rookery.p.fixture")
	mh, ok, err := web.ManifestHash(f)
	if err != nil || !ok {
		t.Fatalf("sparrow.assets: %v %v", ok, err)
	}

	ws, err := web.NewServer(web.ServerOptions{
		Tickets: &web.Tickets{Audience: "https://hub.test"},
		Auth: web.AuthenticatorFunc(func(*http.Request) (*web.Login, error) {
			return &web.Login{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}}, nil
		}),
		Host:   e.hub,
		Assets: e.hub.AssetSource(&web.AssetDir{Dir: e.modules}),
	})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(ws)
	defer hs.Close()
	get := func(h []byte) []byte {
		t.Helper()
		resp, err := http.Get(hs.URL + web.AssetURL(h))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("GET %s: %d %q", web.AssetURL(h), resp.StatusCode, body)
		}
		return body
	}
	man, err := web.DecodeManifest(get(mh))
	if err != nil {
		t.Fatal(err)
	}
	es, rejected := web.ModulesOf("rookery.p.fixture", man)
	if len(rejected) != 0 || len(es) != 1 || es[0].ID != "rookery.p.fixture.client" || es[0].Version != "2.0.0" {
		t.Fatalf("the web modules: %v, %v", es, rejected)
	}
	if body := get(es[0].Hash); !bytes.Equal(body, client) {
		t.Fatalf("GET the module: %q", body)
	}

	// Disabled, it no longer publishes its client half.
	if _, err := e.plugins.SetEnabled(e.ctx, "fixture", false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the hub drops rookery.p.fixture", func() bool { return ada.PeerFacet("rookery.p.fixture") == nil })
}
