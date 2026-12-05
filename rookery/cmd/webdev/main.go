// Command webdev runs a Rookery to develop and test clients against, in one
// process on loopback: a hub with the Web Profile, `rookery serve` on the
// in-memory platform with the mesh and a folder of plugins as a source, a
// rookeryd in single mode as host web-1, and a node forge-1 whose
// provisioners are the Incus and Docker fakes. Rookery has no UI; a client's
// end-to-end tests run against this, with the client's web build as
// -frontend.
//
// web-1 has a scripted coding agent with a terminal screen, fake-agent, and the terminal profile that
// reads it (agentfixture), for trying a client against a terminal and the agent states of its profile.
// With -service, web-1 also runs a program as the service of a feature, as rookeryd runs one after an
// apply (service.go).
//
// With -plugin DIR (repeatable), webdev evaluates local plugin folders in
// the extension-host sandbox, installs them as dev plugins, and puts their
// features in the catalogue; fake hosts record applies with fakeansible.
//
// With -postgres, it also seeds a project, Launch Pad (LP), with issues to try,
// and runs a demo plugin whose action on change requests answers its runs.
//
// Tokens are made at start and printed, with the hub's address and the
// configuration a desktop page would get (Info), as one line of JSON on
// stdout. Nothing is kept: the state is a temporary directory, removed on
// exit.
package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/aiviarium/rookery/platform/api"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/web"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/rookery/platform/exthost"
	prt "github.com/aiviarium/rookery/platform/parts"
	"github.com/aiviarium/rookery/platform/plugins"
	"github.com/aiviarium/rookery/platform/runtime"
	"github.com/aiviarium/rookery/platform/seal"
	pgstore "github.com/aiviarium/rookery/platform/store"
	"github.com/aiviarium/rookery/rookery/cmd/internal/wiring"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/dockerhost/dockerfake"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/agentfixture"
	"github.com/aiviarium/rookery/rookery/internal/platformshim"
	"github.com/aiviarium/rookery/rookery/internal/pluginfake"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/state"
	"github.com/aiviarium/rookery/rookery/term/holder"
)

// Info is the line webdev prints when it is ready.
type Info struct {
	URL     string `json:"url"`     // the hub, which serves -frontend at /
	Owner   string `json:"owner"`   // the owner's bearer token: user:ada in group:admin
	Member  string `json:"member"`  // a member's: user:mo in group:member
	RootKey string `json:"rootKey"` // the web root's public key, hex
	Host    string `json:"host"`    // web-1's id, 32 hex digits
	Root    string `json:"root"`    // web-1's files root
	Plugins string `json:"plugins"` // the folder source, which holds the plugin caddy
	// FakeAgent is the path of fake-agent on web-1, a scripted coding agent with a terminal screen that web-1's
	// terminal profiles read: run it with Terminals.run to try a client against a terminal and its agent states.
	FakeAgent string `json:"fakeAgent"`
	// Config is what a desktop app's Go side would give its page
	// (window.sparrowHost.HubConfig): this hub, signed in as the owner,
	// with the web root to trust.
	Config map[string]any `json:"config"`
}

func main() {
	// Started as fake-agent (see agentfixture.Install), it is the scripted agent.
	agentfixture.Main()
	listen := flag.String("listen", "127.0.0.1:0", "address of the page and the hub (loopback only)")
	frontend := flag.String("frontend", "", "a directory to serve at the hub's root, such as a client's web build; none by default")
	verbose := flag.Bool("v", false, "log to stderr")
	pg := flag.String("postgres", "", "a Postgres server, such as the one make pg-up prints: the platform runs on a fresh database there (removed on exit), with settings, spaces and people, and the project Launch Pad with a few issues; without it, on the in-memory platform")
	settingsFile := flag.String("settings", "", `with -postgres, a JSON file of settings the deployment sets, as server.json's settings: {"defaults": {...}, "fixed": {...}}`)
	var svc devServiceFlags
	var pluginDirs fileList
	agentDir := flag.String("agent-dir", "", "the folder to link fake-agent in, so its path (DIR/fake-agent) is known before start, such as for -service-config or a -service command; by default a folder of web-1's state")
	flag.Var(&pluginDirs, "plugin", "a local plugin folder holding plugin.json and its definition entry (for example plugin.ts), evaluated in the sandbox and installed for development; may repeat")
	flag.StringVar(&svc.command, "service", "", "a program to run on web-1 as the service of a feature, as rookeryd runs one. The command is split at spaces, with no quoting, so no path in it may hold a space. It speaks Sparrow on its standard input and output and gets ROOKERY_FEATURE, ROOKERY_NODE and ROOKERY_CONFIG. For trying a client's own service on a real host")
	flag.StringVar(&svc.facets, "service-facets", "", "with -service, the names of the facets it publishes, separated by commas")
	flag.StringVar(&svc.config, "service-config", "", `with -service, the feature's config as a JSON object of strings, booleans and lists of strings; the service reads it from ROOKERY_CONFIG`)
	flag.Var(&svc.interfaces, "interface", "with -service, an interface document the hub holds for the service's facets to implement, as a plugin brings one; may repeat")
	flag.Parse()
	service, err := svc.parse()
	if err != nil {
		fmt.Fprintln(os.Stderr, "webdev:", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = run(ctx, options{
		listen:       *listen,
		frontend:     *frontend,
		postgres:     *pg,
		settingsFile: *settingsFile,
		verbose:      *verbose,
		service:      service,
		agentDir:     *agentDir,
		plugins:      pluginDirs,
		ready: func(info Info) {
			line, _ := json.Marshal(info)
			fmt.Println(string(line))
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "webdev:", err)
		os.Exit(1)
	}
}

func token() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// frontend is the directory to serve at /, or nil for none.
func frontend(dir string) (fs.FS, error) {
	if dir == "" {
		return nil, nil
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		return nil, fmt.Errorf("no index.html in %s: %w", dir, err)
	}
	return os.DirFS(dir), nil
}

type options struct {
	listen       string
	frontend     string
	postgres     string
	settingsFile string
	verbose      bool
	service      *devService
	agentDir     string
	plugins      []string
	ready        func(Info)
}

func run(ctx context.Context, opts options) error {
	dist, err := frontend(opts.frontend)
	if err != nil {
		return err
	}
	log := slog.New(slog.DiscardHandler)
	if opts.verbose {
		log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	}
	host, _, err := net.SplitHostPort(opts.listen)
	if err != nil {
		return err
	}
	if ip, err := netip.ParseAddr(host); err != nil || !ip.IsLoopback() {
		return errors.New("webdev listens on loopback only: it prints its tokens")
	}
	dir, err := os.MkdirTemp("", "rookery-webdev-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	ln, err := net.Listen("tcp", opts.listen)
	if err != nil {
		return err
	}
	defer ln.Close()
	origin := "http://" + ln.Addr().String()
	wsURL := "ws://" + ln.Addr().String() + "/sparrow/ws"

	owner, member, bootstrap := token(), token(), token()
	_, tk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	tickets := &web.Tickets{Key: tk, Audience: wsURL}
	store, err := admin.OpenStore(filepath.Join(dir, "hub"))
	if err != nil {
		return err
	}
	h, err := hub.New(hub.Options{
		Store:          store,
		Bootstrap:      []hub.Credential{{Token: bootstrap, Principal: "user:bootstrap"}},
		Authenticate:   ticketAuth(tickets),
		Web:            true,
		ConnectTimeout: 3 * time.Second,
		Logger:         log,
	})
	if err != nil {
		return err
	}
	defer h.Close(2 * time.Second)
	// The hub serves a connection for as long as webdev runs, not as long
	// as the dial's context.
	dial := func(context.Context) (transport.Conn, error) {
		c, s := mem.Pipe(mem.Options{})
		go h.ServeConn(ctx, s)
		return c, nil
	}

	// The web root, which a page trusts for the plugins' client halves, as
	// with `rookery serve`.
	key, err := seal.ParseKey(seal.Generate())
	if err != nil {
		return err
	}
	signer, err := plugins.NewSigner(ctx, plugins.NewMemoryStore(), key)
	if err != nil {
		return err
	}
	mods := filepath.Join(dir, "modules")
	if err := os.MkdirAll(mods, 0o755); err != nil {
		return err
	}

	st0, err := state.Open(ctx, state.Options{Path: filepath.Join(dir, "state.db"), Key: key, Log: log})
	if err != nil {
		return err
	}
	defer st0.Close()
	var p api.Platform = platformshim.New(st0)
	var parts *prt.Parts
	if opts.postgres != "" {
		st, ps, closeDB, err := postgresPlatform(ctx, opts.postgres, opts.settingsFile, key, filepath.Join(dir, "parts"), log)
		if err != nil {
			return err
		}
		defer closeDB()
		p, parts = st, ps
	}
	// Plugins are evaluated by a fake runtime: caddy is what its plugin.ts
	// would evaluate to. Local -plugin folders are evaluated in the real
	// sandbox and installed into recs/rt before rookery serve starts.
	recs := pluginfake.NewPluginRecords()
	rt := pluginfake.NewPluginRuntime(recs)
	rt.Define("caddy", "1.0.0", &plugindef.Definition{Features: []plugindef.Feature{{ID: "server", Label: "Caddy", HostTypes: []string{"nest", "workstation"},
		Packages: []string{"caddy"}, Facet: plugindef.FeatureFacet("caddy.server", "1.0.0")}}})
	pluginIfaces, err := loadDevPlugins(ctx, p, recs, rt, dir, opts.plugins)
	if err != nil {
		return err
	}
	mesh, err := meshOptions(dir)
	if err != nil {
		return err
	}
	sock := filepath.Join(dir, "rookery.sock")
	so := wiring.ServeOptions(serve.Options{
		State:               p,
		Dial:                dial,
		BootstrapCredential: bootstrap,
		Hub:                 hubctl.Options{ConfirmWithin: 2 * time.Second, MinInterval: 50 * time.Millisecond, Resync: time.Second, Timeout: 3 * time.Second},
		Mesh:                mesh,
		SocketPath:          sock,
		LocalUIDs:           []uint32{uint32(os.Getuid())},
		PluginRuntime:       rt,
		PluginRecords:       recs,
		StateDir:            filepath.Join(dir, "serve"),
		Version:             "webdev",
		Log:                 log,
		Background:          leaders(parts),
	}, p, parts)
	if docs := collectInterfaceDocs(opts.service, pluginIfaces); len(docs) > 0 {
		so.Hub.Dynamic = interfaceDocs(docs)
	}
	if parts != nil {
		nodes := &wiring.Nodes{}
		so = nodes.Capture(so)
		hostRun, err := documentsHost(ctx, p, parts, filepath.Join(dir, "exthost"), nodes, log)
		if err != nil {
			return err
		}
		if hostRun != nil {
			so.Background = append(so.Background, hostRun)
		}
	}
	s := serve.New(so)
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	served, servedDone := make(chan error, 1), make(chan struct{})
	go func() {
		served <- s.Run(sctx)
		close(servedDone)
	}()
	select {
	case <-s.Ready():
	case err := <-served:
		return fmt.Errorf("rookery serve: %w", err)
	case <-time.After(20 * time.Second):
		return errors.New("rookery serve did not lead within 20 s")
	}

	pluginsDir, err := addPluginSource(sctx, sock, dir)
	if err != nil {
		return err
	}
	if err := seedIssues(sctx, parts); err != nil {
		return err
	}
	if parts != nil {
		if err := startDemo(sctx, parts.Sources, log); err != nil {
			return err
		}
	}
	hostID, root, fakeAgent, hostDone, err := startHost(sctx, p, dir, dial, log, opts.service, opts.agentDir)
	if err != nil {
		return err
	}
	nodeDone, err := startNode(sctx, p, dir, dial, log)
	if err != nil {
		return err
	}
	// Everything stops before the state directory goes.
	defer func() {
		cancel()
		for _, c := range []<-chan struct{}{servedDone, hostDone, nodeDone} {
			select {
			case <-c:
			case <-time.After(5 * time.Second):
			}
		}
	}()
	// Ready once web-1 is online, so the page starts with it there.
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if st, _, ok := s.Node("host." + hostID); ok && st == "connected" {
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(end) {
			return errors.New("web-1's rookeryd did not connect within 15 s")
		}
	}

	ws, err := web.NewServer(web.ServerOptions{Tickets: tickets, Host: h, Logger: log,
		Endpoints: web.Endpoints{WebSocket: wsURL},
		Auth: &web.StaticTokens{Tokens: []web.StaticToken{
			{Token: owner, Principal: "user:ada", Groups: []string{"group:admin"}},
			{Token: member, Principal: "user:mo", Groups: []string{"group:member"}},
		}},
		Modules: &web.ModuleDir{Dir: mods}})
	if err != nil {
		return err
	}
	cfg := desktopConfig(origin, owner, hex.EncodeToString(signer.RootPublic()))
	mux := http.NewServeMux()
	mux.Handle("/sparrow/ws", h.WebSocketHandler(func(*http.Request) bool { return true }))
	ws.Mount(mux)
	if dist != nil {
		mux.Handle("/", static(dist))
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		c, done := context.WithTimeout(context.Background(), 2*time.Second)
		defer done()
		_ = srv.Shutdown(c)
	}()

	info := Info{URL: origin + "/", Owner: owner, Member: member,
		RootKey: hex.EncodeToString(signer.RootPublic()), Host: hostID, Root: root, Plugins: pluginsDir, FakeAgent: fakeAgent, Config: cfg}
	if opts.ready != nil {
		opts.ready(info)
	}
	select {
	case <-ctx.Done():
	case err := <-served:
		if err != nil && !errors.Is(err, context.Canceled) {
			return fmt.Errorf("rookery serve: %w", err)
		}
	}
	return nil
}

// ticketAuth accepts a Web Profile ticket in Hello as ["bearer", ticket],
// as the hub of `rookery server` does with OIDC.
func ticketAuth(t *web.Tickets) func(context.Context, *wire.Hello) (hub.Actor, error) {
	return func(_ context.Context, h *wire.Hello) (hub.Actor, error) {
		if h.Auth == nil || h.Auth.Scheme != "bearer" {
			return hub.Actor{}, &session.Error{Code: status.Unauthenticated, Message: "sign in first"}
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

// addPluginSource writes a folder with the plugin caddy and adds it as a
// source through rookery.plugins on the local socket, as an administrator
// would.
func addPluginSource(ctx context.Context, sock, dir string) (string, error) {
	src := filepath.Join(dir, "plugins")
	if err := os.MkdirAll(filepath.Join(src, "caddy"), 0o755); err != nil {
		return "", err
	}
	manifest := `{"id":"caddy","version":"1.0.0","name":"Caddy","description":"A web server, for trying out sources.",` +
		`"entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}` + "\n"
	if err := os.WriteFile(filepath.Join(src, "caddy", "plugin.json"), []byte(manifest), 0o644); err != nil {
		return "", err
	}
	definition := `import { definePlugin, feature } from "@rookery/sdk"
export default definePlugin({ features: [feature("server", { label: "Caddy", hostTypes: ["nest", "workstation"], packages: ["caddy"] })] })
`
	if err := os.WriteFile(filepath.Join(src, "caddy", "plugin.ts"), []byte(definition), 0o644); err != nil {
		return "", err
	}
	n, err := localsock.Dial(ctx, sock)
	if err != nil {
		return "", err
	}
	defer n.Close()
	f := n.Session().PeerFacet("rookery.plugins")
	if f == nil {
		return "", errors.New("the local socket has no rookery.plugins")
	}
	t := sval.New(f)
	in, err := t.Struct("AddSource", map[string]any{"kind": t.Enum("SourceKind.folder"), "location": src})
	if err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := n.Call(cctx, "rookery.plugins", "Sources.add", in); err != nil {
		return "", fmt.Errorf("adding the plugin source: %w", err)
	}
	return src, nil
}

// meshOptions are a mesh with fresh CAs. Nothing runs Nebula: the
// authority signs and revokes, which is what the console shows.
func meshOptions(dir string) (*serve.MeshOptions, error) {
	network := netip.MustParsePrefix("10.42.0.0/16")
	online, err := pki.NewCA("rookery-online", nebcfg.OnlineGroups, []netip.Prefix{network}, 24*time.Hour)
	if err != nil {
		return nil, err
	}
	offline, err := pki.NewCA("rookery-offline", nebcfg.OfflineGroups, []netip.Prefix{network}, 24*time.Hour)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{"online.crt": online.CertPEM(), "online.key": online.KeyPEM(), "offline.crt": offline.CertPEM()}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			return nil, err
		}
	}
	return &serve.MeshOptions{
		Config: authority.Config{Network: network, HubPort: 7443,
			Lighthouses: []nebcfg.Lighthouse{{Overlay: "10.42.0.1", Public: []string{"127.0.0.1:4242"}}},
			Hub: func() (authority.HubAccess, error) {
				return authority.HubAccess{URL: "https://hub.mesh.internal:7443/sparrow/wt", Pin: make([]byte, 32)}, nil
			},
			TLSCA:    []byte("webdev"),
			Identity: &authority.Identity{Issuer: "https://id.invalid", ClientID: "rookery"},
			Import: authority.ImportFiles{OnlineCert: filepath.Join(dir, "online.crt"), OnlineKey: filepath.Join(dir, "online.key"),
				OfflineCert: filepath.Join(dir, "offline.crt")}},
		BlocklistFile: filepath.Join(dir, "blocklist"),
		Poll:          time.Second,
	}, nil
}

// startHost adds web-1 and runs its rookeryd in single mode, as the user
// running webdev, with a files root in the state directory.
func startHost(ctx context.Context, p api.Platform, dir string, dial func(context.Context) (transport.Conn, error), log *slog.Logger, service *devService, agentDir string) (id, root, fakeAgent string, done <-chan struct{}, err error) {
	x, err := p.Hosts().Create(ctx, rk.Host{Name: "web-1", Type: rk.HostManaged, Labels: map[string]string{"env": "dev"}})
	if err != nil {
		return "", "", "", nil, err
	}
	nodeID := authority.HostNode(x.ID)
	link, err := hubctl.EnsureLink(ctx, p, nodeID)
	if err != nil {
		return "", "", "", nil, err
	}
	hdir := filepath.Join(dir, "web-1")
	l := hostd.SingleLayout(hdir)
	// The agent's home is where the file methods go.
	root = l.Home
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", "", "", nil, err
	}
	if err := os.WriteFile(filepath.Join(root, "README.txt"), []byte("Files on web-1, a host of rookery webdev.\n"), 0o644); err != nil {
		return "", "", "", nil, err
	}
	// A folder to drill into.
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o755); err != nil {
		return "", "", "", nil, err
	}
	if err := os.WriteFile(filepath.Join(root, "notes", "todo.txt"), []byte("Water the plants.\n"), 0o644); err != nil {
		return "", "", "", nil, err
	}
	if err := sampleFiles(root); err != nil {
		return "", "", "", nil, err
	}
	// A Go project with a type error, for the editor's language server, and the gopls on this machine's PATH (or
	// $GOPATH/bin) declared as the host's, since the host's home here is not where gopls was installed.
	proj := filepath.Join(root, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		return "", "", "", nil, err
	}
	for name, body := range map[string]string{
		"go.mod":  "module example.com/proj\n\ngo 1.21\n",
		"main.go": "package main\n\nfunc main() {\n\tvar n int = \"not a number\"\n\t_ = n\n}\n",
	} {
		if err := os.WriteFile(filepath.Join(proj, name), []byte(body), 0o644); err != nil {
			return "", "", "", nil, err
		}
	}
	lspDir := filepath.Join(hdir, "lsp.d")
	if gopls := findGopls(); gopls != "" {
		if err := os.MkdirAll(lspDir, 0o755); err != nil {
			return "", "", "", nil, err
		}
		decl := fmt.Sprintf(`{"name": "gopls", "languages": ["go", "gomod"], "extensions": [".go"], "rootMarkers": ["go.work", "go.mod"], "command": [%q]}`, gopls)
		if err := os.WriteFile(filepath.Join(lspDir, "gopls.json"), []byte(decl), 0o644); err != nil {
			return "", "", "", nil, err
		}
	}
	id = strings.TrimPrefix(nodeID, "host.")
	// docker/engine as if applied, on a fake engine, so the console's
	// services have a host to run on without Docker on this machine.
	if _, err := (profiles.Store{P: p}).Put(ctx, x, 0, provision.Profile{Type: provision.TypeManaged,
		Features: []provision.FeatureUse{{Feature: "docker/engine"}}}, "webdev"); err != nil {
		return "", "", "", nil, err
	}
	// A mesh address on record, for the services' mesh ports.
	if _, err := p.Mesh().Allocate(ctx, rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: id},
		rk.MeshRange{First: netip.MustParseAddr("10.42.1.10"), Last: netip.MustParseAddr("10.42.1.10")}); err != nil {
		return "", "", "", nil, err
	}
	if err := hostd.WriteAppliedRecord(l, provision.TypeManaged, "docker/engine"); err != nil {
		return "", "", "", nil, err
	}
	var extraApplied []hostd.FeatureRecord
	if service != nil {
		rec, err := service.record()
		if err != nil {
			return "", "", "", nil, err
		}
		if err := service.addTo(l); err != nil {
			return "", "", "", nil, err
		}
		extraApplied = append(extraApplied, rec)
	}
	// A scripted coding agent and the profile that reads it, in the folders a host keeps its profiles in.
	exe, err := os.Executable()
	if err != nil {
		return "", "", "", nil, err
	}
	profileDir := filepath.Join(hdir, "tui.d")
	if agentDir == "" {
		agentDir = filepath.Join(hdir, "bin")
	} else if agentDir, err = filepath.Abs(agentDir); err != nil {
		return "", "", "", nil, err
	}
	if fakeAgent, err = agentfixture.Install(profileDir, agentDir, exe); err != nil {
		return "", "", "", nil, err
	}
	d, err := hostd.New(hostd.Options{Layout: l, Version: "webdev", Log: log, Dial: dial, Credential: link.Credential,
		Identity: &hostd.Identity{ID: id, Name: "web-1"}, Ansible: &fakeansible.Ansible{}, ExtraApplied: extraApplied,
		Docker: dockerfake.New(filepath.Join(hdir, "dockerd")), LspDir: lspDir, ProfileDir: profileDir,
		Holder: holders(ctx, log)})
	if err != nil {
		return "", "", "", nil, err
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = d.Run(ctx)
	}()
	return id, root, fakeAgent, stopped, nil
}

// holders serves web-1's terminal holders in webdev's process, which
// is not the rookery program: its terminals outlive rookeryd, as on a
// host, and end with webdev.
func holders(ctx context.Context, log *slog.Logger) func(role, dir, build string) error {
	return func(role, dir, build string) error {
		s, err := holder.Listen(holder.Options{Dir: dir, Version: "webdev", Build: build, Log: log})
		if err != nil {
			return err
		}
		go func() { _ = s.Serve(ctx) }()
		return nil
	}
}

// documentsHost is the real extension host, so documents have their live
// replica, as `rookery serve` runs it (cmd/rookery/parts.go). Plugins stay
// with the fake runtime: the host keeps no plugins and serves no client
// halves. Without Bun it returns nil and says why on stderr, since a page
// without live documents is otherwise a puzzle.
func documentsHost(ctx context.Context, p api.Platform, parts *prt.Parts, dir string, nodes *wiring.Nodes, log *slog.Logger) (func(context.Context) error, error) {
	bun, err := exthost.FindBun()
	if err != nil {
		fmt.Fprintln(os.Stderr, "webdev: live documents are off: "+err.Error())
		return nil, nil
	}
	rt, err := runtime.New(ctx, runtime.Options{
		Platform: p,
		PlatformFacets: func(caller func(context.Context, *session.ServerCall) rk.Actor) ([]*node.Facet, error) {
			return wiring.PipeFacets(p, parts, log, caller, nodes)
		},
		ServeFacets: func() ([]*node.Facet, error) {
			f, err := parts.Documents.TableFacet()
			if err != nil {
				return nil, err
			}
			return []*node.Facet{f}, nil
		},
		Bun:      bun,
		StateDir: dir,
		Caller: func(_ context.Context, call *session.ServerCall) rk.Actor {
			pr, _ := call.Principal()
			return rk.Actor{Principal: pr}
		},
		Log: log,
	})
	if err != nil {
		return nil, fmt.Errorf("the extension host: %w", err)
	}
	parts.Documents.SetLink(rt.Link())
	return rt.Run, nil
}

func leaders(parts *prt.Parts) []func(context.Context) error {
	if parts == nil {
		return nil
	}
	return parts.Background()
}

// postgresPlatform is the platform on a fresh database of a Postgres
// server, with its parts (data, settings, entities, documents and the
// others); closing it drops the database.
func postgresPlatform(ctx context.Context, server, settingsFile string, key *seal.Key, dir string, log *slog.Logger) (*pgstore.Store, *prt.Parts, func(), error) {
	var fixed config.ServerSettings
	if settingsFile != "" {
		if err := config.Read(settingsFile, &fixed); err != nil {
			return nil, nil, nil, err
		}
	}
	u, err := url.Parse(server)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("the Postgres address: %w", err)
	}
	conn, err := pgx.Connect(ctx, server)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("cannot reach Postgres at %s (is make pg-up running?): %w", u.Redacted(), err)
	}
	name := "rookery_webdev_" + token()[:12]
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		conn.Close(ctx)
		return nil, nil, nil, err
	}
	drop := func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = conn.Exec(c, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		conn.Close(c)
	}
	db := *u
	db.Path = "/" + name
	st, err := pgstore.Open(ctx, pgstore.Options{URL: db.String(), Key: key, Logger: log})
	if err != nil {
		drop()
		return nil, nil, nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		st.Close()
		drop()
		return nil, nil, nil, err
	}
	parts, err := prt.Open(ctx, prt.Options{Pool: st.Pool(), Platform: st, Key: key, Signals: st, DataDir: dir,
		SettingsDefaults: fixed.Defaults, SettingsFixed: fixed.Fixed, Log: log})
	if err != nil {
		st.Close()
		drop()
		return nil, nil, nil, err
	}
	return st, parts, func() {
		st.Close()
		drop()
	}, nil
}

// findGopls is the gopls on the PATH, or in Go's bin folder, or "".
func findGopls() string {
	if p, err := exec.LookPath("gopls"); err == nil {
		return p
	}
	if out, err := exec.Command("go", "env", "GOPATH").Output(); err == nil {
		for _, dir := range filepath.SplitList(strings.TrimSpace(string(out))) {
			if p := filepath.Join(dir, "bin", "gopls"); fileExists(p) {
				return p
			}
		}
	}
	return ""
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// sampleFiles puts a few more kinds of file in the home, so the Files view has something of each to show: a hidden
// file, a log, a picture, an archive, a link and a script.
func sampleFiles(root string) error {
	var pngData bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 160, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 160; x++ {
			img.Set(x, y, color.RGBA{R: uint8(40 + x), G: uint8(120 + y), B: 200, A: 255})
		}
	}
	if err := png.Encode(&pngData, img); err != nil {
		return err
	}
	files := map[string][]byte{
		".profile":      []byte("export EDITOR=vi\n"),
		"server.log":    []byte(strings.Repeat("2026-12-01T06:00:00Z info the host is up and serving requests; this line goes on well past the width of a window so that it needs the wrap toggle to be read in full without scrolling sideways, and so it does, and so it does\n", 40)),
		"logo.png":      pngData.Bytes(),
		"backup.tar.gz": []byte("\x1f\x8b\x08\x00 not really an archive"),
		"deploy.sh":     []byte("#!/bin/sh\nset -e\necho deploying\n"),
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(root, name), body, 0o644); err != nil {
			return err
		}
	}
	if err := os.Chmod(filepath.Join(root, "deploy.sh"), 0o755); err != nil {
		return err
	}
	if err := os.Symlink("README.txt", filepath.Join(root, "latest")); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}
