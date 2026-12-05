package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/names"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/transport/pipe"
	"github.com/aiviarium/sparrow/go/transport/websocket"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/interfaces/idl"
	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/rookery/platform/exthost"
	"github.com/aiviarium/rookery/rookery/internal/platformshim"
	"github.com/aiviarium/rookery/rookery/internal/pluginfake"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "feature-service" {
		runTestService()
		return
	}
	os.Exit(m.Run())
}

func echoInterface() *schema.Interface {
	b := idl.New("demo.echo", "1.0.0")
	b.Service(0, "Echo", "A test feature service.").
		Method(0, "who", idl.Unit, idl.String, "The caller principal.").
		Method(1, "config", idl.Unit, idl.String, "ROOKERY_CONFIG as seen by the service.")
	i, err := b.Build()
	if err != nil {
		panic(err)
	}
	return i
}

func echoInterfaceBytes(t *testing.T) []byte {
	t.Helper()
	b, err := echoInterface().CanonicalBytes()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func runTestService() {
	i := echoInterface()
	hash, err := i.Hash()
	if err != nil {
		panic(err)
	}
	def := (&schema.Facet{Name: "echo", Version: i.Version, Types: i.Types, Services: i.Services, Sigils: i.Sigils,
		Implements: hash, Annotations: schema.Annotations{}}).Canonical()
	ids := map[string]uint64{}
	for _, s := range def.Services {
		for _, m := range s.Methods {
			ids[s.Name+"."+m.Name] = m.ID
		}
	}
	n := node.New(node.Options{SchemaName: "echo-service", Version: "1"})
	b := node.NewFacet("echo", def.Version)
	svc := b.Service("echo")
	svc.RawMethod("Echo.who", idl.Unit, idl.Unit, session.HandlerFunc(func(_ context.Context, call *session.ServerCall) (any, error) {
		p, _ := n.Principal(call)
		return p, nil
	}), node.MethodID(ids["Echo.who"]))
	svc.RawMethod("Echo.config", idl.Unit, idl.Unit, session.HandlerFunc(func(context.Context, *session.ServerCall) (any, error) {
		return os.Getenv("ROOKERY_CONFIG"), nil
	}), node.MethodID(ids["Echo.config"]))
	f, err := b.Build()
	if err != nil {
		panic(err)
	}
	f.Def = *def
	ctx := context.Background()
	if _, err := n.Add(ctx, f); err != nil {
		panic(err)
	}
	if err := n.Connect(ctx, pipe.Stdio(nil), true); err != nil {
		panic(err)
	}
	<-n.Session().Done()
}

type webdevClient struct {
	t       *testing.T
	node    *node.Node
	sess    *session.Session
	updated chan struct{}
}

func startTestWebdev(t *testing.T, ctx context.Context, opts options) Info {
	t.Helper()
	ready := make(chan Info, 1)
	errCh := make(chan error, 1)
	opts.listen = "127.0.0.1:0"
	opts.ready = func(info Info) { ready <- info }
	go func() {
		errCh <- run(ctx, opts)
	}()
	select {
	case info := <-ready:
		t.Cleanup(func() {
			select {
			case err := <-errCh:
				if err != nil && !errors.Is(err, context.Canceled) {
					t.Errorf("webdev exited with error: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Errorf("webdev did not exit within 10 s")
			}
		})
		return info
	case err := <-errCh:
		t.Fatalf("webdev exited before ready: %v", err)
	case <-ctx.Done():
		t.Fatalf("timed out waiting for webdev: %v", ctx.Err())
	}
	return Info{}
}

func connectWebdev(t *testing.T, ctx context.Context, info Info) *webdevClient {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(info.URL, "/")+"/sparrow/connect", bytes.NewReader([]byte("{}")))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+info.Owner)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /sparrow/connect: %d %s", resp.StatusCode, string(body))
	}
	var cr struct {
		Ticket    string `json:"ticket"`
		Endpoints struct {
			WebSocket string `json:"websocket"`
		} `json:"endpoints"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
		t.Fatal(err)
	}
	conn, err := websocket.Dial(ctx, cr.Endpoints.WebSocket, nil)
	if err != nil {
		t.Fatal(err)
	}
	updated := make(chan struct{}, 16)
	n := node.New(node.Options{
		Auth: &wire.Auth{Scheme: "bearer", Credentials: cbor.AppendText(nil, cr.Ticket)},
		Session: func(c *session.Config) {
			prev := c.OnPeerSchemaUpdate
			c.OnPeerSchemaUpdate = func(ctx context.Context, ss *session.Session, u *session.PeerSchemaUpdate) error {
				if prev != nil {
					if err := prev(ctx, ss, u); err != nil {
						return err
					}
				}
				select {
				case updated <- struct{}{}:
				default:
				}
				return nil
			}
		},
	})
	if err := n.Connect(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)
	return &webdevClient{t: t, node: n, sess: n.Session(), updated: updated}
}

func (c *webdevClient) waitFacet(ctx context.Context, name string) *schema.Facet {
	c.t.Helper()
	for {
		if f := c.sess.PeerFacet(name); f != nil {
			return f
		}
		select {
		case <-c.updated:
		case <-ctx.Done():
			c.t.Fatalf("timed out waiting for facet %s: %v", name, ctx.Err())
		}
	}
}

func (c *webdevClient) call(ctx context.Context, facet, method string, in any) (any, error) {
	c.t.Helper()
	c.waitFacet(ctx, facet)
	return c.node.Call(ctx, facet, method, in)
}

func (c *webdevClient) mustCall(ctx context.Context, facet, method string, in any) any {
	c.t.Helper()
	out, err := c.call(ctx, facet, method, in)
	if err != nil {
		c.t.Fatalf("%s.%s: %v", facet, method, err)
	}
	return out
}

func (c *webdevClient) watchJob(ctx context.Context, ref value.Struct) (state string, logs []string, progress []string) {
	c.t.Helper()
	jt := sval.New(c.waitFacet(ctx, "rookery.jobs"))
	jf, err := jt.Fields("JobRef", ref)
	if err != nil {
		c.t.Fatal(err)
	}
	cc, err := c.node.Open(ctx, "rookery.jobs", "Jobs.watch", jt.MustStruct("WatchJob", map[string]any{"id": jf["id"], "log": true}), nil)
	if err != nil {
		c.t.Fatalf("Jobs.watch: %v", err)
	}
	for {
		ev, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			c.t.Fatalf("Jobs.watch recv: %v", err)
		}
		variant, v := jt.Variant("JobEvent", ev)
		switch variant {
		case "log":
			if lf, err := jt.Fields("LogItem", v); err == nil {
				logs = append(logs, sval.String(lf, "text"))
			}
		case "progress":
			if pf, err := jt.Fields("Progress", v); err == nil {
				if note := sval.String(pf, "note"); note != "" {
					progress = append(progress, note)
				}
			}
		case "state":
			if jf, err := jt.Fields("Job", v); err == nil {
				state = jt.EnumName(jf["state"])
			}
		}
	}
	if err := cc.Wait(ctx); err != nil {
		c.t.Fatalf("Jobs.watch wait: %v", err)
	}
	return state, logs, progress
}

func hostUUID(t *testing.T, hexID string) value.UUID {
	t.Helper()
	var u value.UUID
	for i := 0; i < 16; i++ {
		var b byte
		for j := 0; j < 2; j++ {
			ch := hexID[i*2+j]
			b <<= 4
			switch {
			case ch >= '0' && ch <= '9':
				b |= ch - '0'
			case ch >= 'a' && ch <= 'f':
				b |= ch - 'a' + 10
			default:
				t.Fatalf("bad hex in host id %q", hexID)
			}
		}
		u[i] = b
	}
	return u
}

func TestLoadDevPluginsValidation(t *testing.T) {
	ctx := context.Background()
	p := platformshim.New(statetest.New(t))
	recs := pluginfake.NewPluginRecords()
	rt := pluginfake.NewPluginRuntime(recs)

	if _, err := loadDevPlugins(ctx, p, recs, rt, t.TempDir(), []string{""}); err == nil {
		t.Fatal("expected error for empty -plugin path")
	}

	bun, err := exthost.FindBun()
	if err != nil {
		t.Skip(err)
	}
	_ = bun

	if _, err := loadDevPlugins(ctx, p, recs, rt, t.TempDir(), []string{filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Fatal("expected error for missing -plugin directory")
	}

	f := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadDevPlugins(ctx, p, recs, rt, t.TempDir(), []string{f}); err == nil {
		t.Fatal("expected error for file passed to -plugin")
	}

	emptyDir := t.TempDir()
	if _, err := loadDevPlugins(ctx, p, recs, rt, t.TempDir(), []string{emptyDir}); err == nil {
		t.Fatal("expected error for directory without plugin.json")
	}

	greeterDir := filepath.Join("testdata", "greeter")
	if _, err := loadDevPlugins(ctx, p, recs, rt, t.TempDir(), []string{greeterDir, greeterDir}); err == nil || !strings.Contains(err.Error(), "already loaded") {
		t.Fatalf("expected duplicate plugin error, got %v", err)
	}
}

// TestWebdevFakeApplyPreservesService verifies that applying a profile on web-1
// succeeds with fakeansible and keeps a -service process and its facet alive.
func TestWebdevFakeApplyPreservesService(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(exe, " ") {
		t.Skip("executable path contains spaces, which -service splits on")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	info := startTestWebdev(t, ctx, options{
		service: &devService{
			command:    []string{exe, "feature-service"},
			facets:     []string{"echo"},
			config:     map[string]any{"enabled": true, "greeting": "hey"},
			interfaces: [][]byte{echoInterfaceBytes(t)},
		},
	})
	c := connectWebdev(t, ctx, info)
	svcFacet := "host." + info.Host + ".svc.webdev.service.echo"
	if got := c.mustCall(ctx, svcFacet, "Echo.config", nil); got != `{"enabled":true,"greeting":"hey"}` {
		t.Fatalf("Echo.config before apply = %v", got)
	}

	pt := sval.New(c.waitFacet(ctx, "rookery.profiles"))
	hid := hostUUID(t, info.Host)
	prof := pt.MustStruct("ProfileDraft", map[string]any{
		"type":     pt.Enum("HostType.workstation"),
		"features": []any{pt.MustStruct("FeatureUse", map[string]any{"feature": "docker/engine", "config": sval.ValuesOut(pt, map[string]any{})})},
		"settings": sval.ValuesOut(pt, map[string]any{}),
	})
	c.mustCall(ctx, "rookery.profiles", "Profiles.put", pt.MustStruct("PutProfile", map[string]any{
		"host":    hid,
		"base":    uint64(1),
		"profile": prof,
	}))

	ht := sval.New(c.waitFacet(ctx, "rookery.hosts"))
	jobRef := c.mustCall(ctx, "rookery.hosts", "Actions.apply", ht.MustStruct("ApplyRequest", map[string]any{"host": hid, "check": false, "tags": []any{}})).(value.Struct)
	state, logs, progress := c.watchJob(ctx, jobRef)
	if state != "succeeded" {
		t.Fatalf("apply ended %s: logs=%v progress=%v", state, logs, progress)
	}
	if len(progress) == 0 {
		t.Fatal("apply emitted no progress events")
	}

	featFacet := "host." + info.Host + ".f2.docker.engine"
	ft := sval.New(c.waitFacet(ctx, featFacet))
	st := c.mustCall(ctx, featFacet, "Feature.state", nil)
	sf, err := ft.Fields("FeatureState", st)
	if err != nil || sval.String(sf, "plugin") != "docker" {
		t.Fatalf("Feature.state = %v (%v)", st, err)
	}
	if got := c.mustCall(ctx, svcFacet, "Echo.config", nil); got != `{"enabled":true,"greeting":"hey"}` {
		t.Fatalf("Echo.config after apply = %v", got)
	}
}

// TestIntegrationDevPlugin exercises -plugin end to end against webdev:
// sandbox evaluation, dev source markers, catalogue config schemas, fake apply
// with task progress events, feature state, -service survival, and a plugin's
// own feature service.
func TestIntegrationDevPlugin(t *testing.T) {
	if _, err := exthost.FindBun(); err != nil {
		t.Skip(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(exe, " ") {
		t.Skip("executable path contains spaces, which -service splits on")
	}

	// Second plugin passed via repeatable -plugin, declaring its own feature service and interface.
	beaconDir := t.TempDir()
	ifaceBytes := echoInterfaceBytes(t)
	if err := os.WriteFile(filepath.Join(beaconDir, "echo.cbor"), ifaceBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	beaconManifest := `{"id":"beacon","name":"Beacon","version":"0.2.0","description":"A second dev plugin.","entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}`
	if err := os.WriteFile(filepath.Join(beaconDir, "plugin.json"), []byte(beaconManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	cmdJSON, _ := json.Marshal([]string{exe, "feature-service"})
	beaconTS := `import { definePlugin, feature, t, ui } from "@rookery/sdk"
export default definePlugin({
  interfaces: ["echo.cbor"],
  features: [
    feature("ping", {
      label: "Beacon ping",
      hostTypes: ["nest", "workstation"],
      config: t.struct({
        label: ui(t.string, { label: "Label", default: "default" }),
      }),
      service: {
        command: ` + string(cmdJSON) + `,
        facets: ["echo"],
      },
    }),
  ],
})
`
	if err := os.WriteFile(filepath.Join(beaconDir, "plugin.ts"), []byte(beaconTS), 0o644); err != nil {
		t.Fatal(err)
	}

	greeterAbs, err := filepath.Abs(filepath.Join("testdata", "greeter"))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	info := startTestWebdev(t, ctx, options{
		plugins: []string{filepath.Join("testdata", "greeter"), beaconDir},
		service: &devService{
			command:    []string{exe, "feature-service"},
			facets:     []string{"echo"},
			config:     map[string]any{"enabled": true, "greeting": "hola"},
			interfaces: [][]byte{ifaceBytes},
		},
	})
	c := connectWebdev(t, ctx, info)

	// 1. Sources.list marks both plugins' sources as dev.
	pt := sval.New(c.waitFacet(ctx, "rookery.plugins"))
	srcsRaw := c.mustCall(ctx, "rookery.plugins", "Sources.list", nil).([]any)
	devSources := map[string]map[string]any{}
	for _, x := range srcsRaw {
		sf, err := pt.Fields("PluginSource", x)
		if err != nil {
			t.Fatal(err)
		}
		if pt.EnumName(sf["kind"]) == "dev" {
			devSources[sval.String(sf, "location")] = sf
		}
	}
	if len(devSources) != 2 {
		t.Fatalf("dev sources = %v; want 2", devSources)
	}
	gSrc := devSources[greeterAbs]
	if gSrc == nil || sval.String(gSrc, "commit") != "dev" || !reflect.DeepEqual(sval.List(gSrc, "plugins"), []any{"greeter"}) {
		t.Fatalf("greeter source = %v", gSrc)
	}
	if bSrc := devSources[beaconDir]; bSrc == nil || sval.String(bSrc, "commit") != "dev" {
		t.Fatalf("beacon source = %v", bSrc)
	}

	// Dev sources skip signing, review/install, and fetching by commit.
	if _, err := c.call(ctx, "rookery.plugins", "Sources.trust", pt.MustStruct("TrustKeys", map[string]any{"source": gSrc["id"], "keys": []any{}})); err == nil {
		t.Fatal("expected Sources.trust on dev source to fail")
	}
	if _, err := c.call(ctx, "rookery.plugins", "Plugins.install", pt.MustStruct("InstallPlugins", map[string]any{
		"source": gSrc["id"], "plugins": []any{pt.MustStruct("AcceptedPlugin", map[string]any{"plugin": "greeter", "digest": []byte{1}})},
	})); err == nil {
		t.Fatal("expected Plugins.install on dev source to fail")
	}

	// 2. Plugins.list and Plugins.get show greeter as active with commit "dev" and its source UUID.
	gotPlugin := c.mustCall(ctx, "rookery.plugins", "Plugins.get", "greeter")
	pf, err := pt.Fields("PluginInfo", gotPlugin)
	if err != nil {
		t.Fatal(err)
	}
	if pt.EnumName(pf["state"]) != "active" || sval.String(pf, "commit") != "dev" || pf["source"] != gSrc["id"] || sval.String(pf, "version") != "0.1.0" {
		t.Fatalf("Plugins.get(greeter) = %v", pf)
	}
	def, err := plugindef.DefinitionOf(pf["definition"])
	if err != nil || len(def.Features) != 1 || def.Features[0].ID != "banner" {
		t.Fatalf("greeter definition = %+v (%v)", def, err)
	}

	// 3. Profiles.catalogue includes greeter/banner with bool and string config fields.
	prt := sval.New(c.waitFacet(ctx, "rookery.profiles"))
	catRaw := c.mustCall(ctx, "rookery.profiles", "Profiles.catalogue", nil)
	catFields, err := prt.Fields("Catalogue", catRaw)
	if err != nil {
		t.Fatal(err)
	}
	var bannerFeature map[string]any
	for _, x := range sval.List(catFields, "features") {
		ff, err := prt.Fields("FeatureInfo", x)
		if err != nil {
			t.Fatal(err)
		}
		if sval.String(ff, "feature") == "greeter/banner" {
			bannerFeature = ff
			break
		}
	}
	if bannerFeature == nil {
		t.Fatal("greeter/banner missing from Profiles.catalogue")
	}
	fc, err := schema.DecodeFacet(bannerFeature["facet"].([]byte))
	if err != nil {
		t.Fatal(err)
	}
	cfgType := plugindef.ConfigType(fc)
	if cfgType == nil || len(cfgType.Fields) != 2 {
		t.Fatalf("greeter/banner Config = %+v", cfgType)
	}
	fieldKinds := map[string]uint64{}
	for _, fd := range cfgType.Fields {
		fieldKinds[fd.Name] = fd.Type.ID
	}
	if fieldKinds["enabled"] != schema.TypeBool || fieldKinds["greeting"] != schema.TypeString {
		t.Fatalf("greeter/banner config fields = %v", fieldKinds)
	}

	// 4. Add greeter/banner and beacon/ping to web-1's profile and apply.
	hid := hostUUID(t, info.Host)
	prof := prt.MustStruct("ProfileDraft", map[string]any{
		"type": prt.Enum("HostType.workstation"),
		"features": []any{
			prt.MustStruct("FeatureUse", map[string]any{
				"feature": "greeter/banner",
				"config":  sval.ValuesOut(prt, map[string]any{"enabled": false, "greeting": "Ahoy"}),
			}),
			prt.MustStruct("FeatureUse", map[string]any{
				"feature": "beacon/ping",
				"config":  sval.ValuesOut(prt, map[string]any{"label": "test"}),
			}),
		},
		"settings": sval.ValuesOut(prt, map[string]any{}),
	})
	c.mustCall(ctx, "rookery.profiles", "Profiles.put", prt.MustStruct("PutProfile", map[string]any{
		"host":    hid,
		"base":    uint64(1),
		"profile": prof,
	}))

	ht := sval.New(c.waitFacet(ctx, "rookery.hosts"))
	jobRef := c.mustCall(ctx, "rookery.hosts", "Actions.apply", ht.MustStruct("ApplyRequest", map[string]any{"host": hid, "check": false, "tags": []any{}})).(value.Struct)
	state, logs, progress := c.watchJob(ctx, jobRef)
	if state != "succeeded" {
		t.Fatalf("apply ended %s: logs=%v progress=%v", state, logs, progress)
	}
	allLogs := strings.Join(logs, "\n")
	if !strings.Contains(allLogs, "Run the feature's tasks greeter/banner") || !strings.Contains(allLogs, "Run the feature's tasks beacon/ping") {
		t.Fatalf("apply job logs missing feature tasks: %v", logs)
	}
	if len(progress) == 0 {
		t.Fatal("apply emitted no progress events")
	}

	// 5. Applied feature facet exposes the applied config.
	bannerFacet := "host." + info.Host + ".f2.greeter.banner"
	bt := sval.New(c.waitFacet(ctx, bannerFacet))
	fs := c.mustCall(ctx, bannerFacet, "Feature.state", nil)
	fsFields, err := bt.Fields("FeatureState", fs)
	if err != nil {
		t.Fatal(err)
	}
	gotCfg, err := sval.ValuesIn(bt, fsFields["config"])
	if err != nil || !reflect.DeepEqual(gotCfg, map[string]any{"enabled": false, "greeting": "Ahoy"}) {
		t.Fatalf("Feature.state config = %v (%v)", gotCfg, err)
	}

	// 6. -service facet remains reachable after applying the plugin feature on web-1.
	devSvcFacet := "host." + info.Host + ".svc.webdev.service.echo"
	if got := c.mustCall(ctx, devSvcFacet, "Echo.config", nil); got != `{"enabled":true,"greeting":"hola"}` {
		t.Fatalf("-service Echo.config after apply = %v", got)
	}
	if who := c.mustCall(ctx, devSvcFacet, "Echo.who", nil); who != names.PersonPrincipal(devIssuer, "ada") {
		t.Fatalf("-service Echo.who = %v", who)
	}

	// 7. The plugin's own feature service is also started and reachable under host.<id>.svc.<plugin>.<feature>.<facet>.
	pluginSvcFacet := "host." + info.Host + ".svc.beacon.ping.echo"
	if got := c.mustCall(ctx, pluginSvcFacet, "Echo.config", nil); got != `{"label":"test"}` {
		t.Fatalf("beacon Echo.config = %v", got)
	}
}
