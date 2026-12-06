//go:build linux

package hostd_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/pipe"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// echoInterface is the interface a test plugin brings for its feature's
// service: who calls, whether the service reaches the host, and a way to
// make it exit.
func echoInterface() *schema.Interface {
	return &schema.Interface{Name: "demo.echo", Version: "1.0.0", Services: []schema.Service{{
		ID: 0, Name: "Echo", Methods: []schema.Method{
			{ID: 0, Name: "who", Input: schema.Named(schema.TypeUnit), Output: schema.Named(schema.TypeString)},
			{ID: 1, Name: "host", Input: schema.Named(schema.TypeUnit), Output: schema.Named(schema.TypeString)},
			{ID: 2, Name: "exit", Input: schema.Named(schema.TypeUnit), Output: schema.Named(schema.TypeUnit)},
			{ID: 3, Name: "config", Input: schema.Named(schema.TypeUnit), Output: schema.Named(schema.TypeString)},
			{ID: 4, Name: "has", Input: schema.Named(schema.TypeUnit), Output: schema.Named(schema.TypeString)},
			{ID: 5, Name: "store", Input: schema.Named(schema.TypeString), Output: schema.Named(schema.TypeString)},
			{ID: 6, Name: "watch", Input: schema.Named(schema.TypeUnit), Output: schema.Named(schema.TypeString)},
			{ID: 7, Name: "fail", Input: schema.Named(schema.TypeUnit), Output: schema.Named(schema.TypeUnit)},
		},
	}}}
}

// storeInterface is the made-up hub interface a service may use: a unary
// call, a stream and one that fails.
func storeInterface() *schema.Interface {
	return &schema.Interface{Name: "example.store", Version: "1.2.0", Services: []schema.Service{{
		ID: 0, Name: "Store", Methods: []schema.Method{
			{ID: 0, Name: "get", Input: schema.Named(schema.TypeString), Output: schema.Named(schema.TypeString)},
			{ID: 1, Name: "watch", Input: schema.Named(schema.TypeUnit), Output: schema.Stream(schema.Named(schema.TypeString)), Flags: schema.MethodOutputEnd},
			{ID: 2, Name: "fail", Input: schema.Named(schema.TypeUnit), Output: schema.Named(schema.TypeUnit)},
		},
	}}}
}

func echoDocument(t *testing.T) []byte {
	b, err := echoInterface().CanonicalBytes()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// featureService is the test binary as a feature's service: it serves
// facet echo, implementing demo.echo, on its standard input and output.
func featureService() {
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
	method := func(name string, h session.HandlerFunc) {
		svc.RawMethod(name, schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit), h, node.MethodID(ids[name]))
	}
	method("Echo.who", func(_ context.Context, call *session.ServerCall) (any, error) {
		p, _ := n.Principal(call)
		return p, nil
	})
	method("Echo.host", func(ctx context.Context, _ *session.ServerCall) (any, error) {
		if _, err := n.Call(ctx, os.Getenv("ROOKERY_NODE"), "Host.status", nil); err != nil {
			return nil, err
		}
		return "reached " + os.Getenv("ROOKERY_FEATURE"), nil
	})
	method("Echo.config", func(context.Context, *session.ServerCall) (any, error) {
		return os.Getenv("ROOKERY_CONFIG"), nil
	})
	method("Echo.exit", func(context.Context, *session.ServerCall) (any, error) {
		os.Exit(3)
		return nil, nil
	})
	// A service finds the hub's facet by the interface it implements, not
	// by its name, as a client does.
	storeHash, err := storeInterface().Hash()
	if err != nil {
		panic(err)
	}
	storeFacet := func() string {
		ss := n.Session()
		if ss == nil {
			return ""
		}
		ps := ss.PeerSchema()
		if ps == nil {
			return ""
		}
		for _, f := range ps.Schema().Facets {
			if string(f.Implements) == string(storeHash) {
				return f.Name
			}
		}
		return ""
	}
	method("Echo.has", func(context.Context, *session.ServerCall) (any, error) {
		if storeFacet() == "" {
			return "no", nil
		}
		return "yes", nil
	})
	method("Echo.store", func(ctx context.Context, call *session.ServerCall) (any, error) {
		in, err := call.Input()
		if err != nil {
			return nil, err
		}
		return n.Call(ctx, storeFacet(), "Store.get", in)
	})
	method("Echo.watch", func(ctx context.Context, _ *session.ServerCall) (any, error) {
		cc, err := n.Open(ctx, storeFacet(), "Store.watch", nil, nil)
		if err != nil {
			return nil, err
		}
		var got []string
		for {
			v, err := cc.Recv(ctx)
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			got = append(got, v.(string))
		}
		if err := cc.Wait(ctx); err != nil {
			return nil, err
		}
		return strings.Join(got, ","), nil
	})
	method("Echo.fail", func(ctx context.Context, _ *session.ServerCall) (any, error) {
		_, err := n.Call(ctx, storeFacet(), "Store.fail", nil)
		return nil, err
	})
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

// servicePlugin is a plugin whose feature echo runs this test binary as
// its service.
func servicePlugin(t *testing.T, fields ...schema.Field) *provision.Plugin {
	t.Helper()
	return servicePluginUses(t, nil, fields...)
}

// servicePluginUses is servicePlugin with the hub interfaces its service
// declares.
func servicePluginUses(t *testing.T, uses []string, fields ...schema.Field) *provision.Plugin {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m, err := plugindef.ParseManifest([]byte(`{"id":"svcdemo","version":"1.0.0","name":"Service demo","entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}`))
	if err != nil {
		t.Fatal(err)
	}
	d := &plugindef.Definition{Interfaces: []plugindef.InterfaceDoc{{File: "echo.cbor", Document: echoDocument(t)}}, Features: []plugindef.Feature{{ID: "echo", Label: "Echo", HostTypes: []string{"nest", "workstation"},
		Facet:   plugindef.FeatureFacet("svcdemo.echo", "1.0.0", fields...),
		Service: &plugindef.Service{Command: []string{exe, "feature-service"}, Account: "agent", Facets: []string{"echo"}, Uses: uses}}}}
	if _, err := d.Encode(); err != nil {
		t.Fatal(err)
	}
	p, err := provision.NewPlugin(m, d, fstest.MapFS{"plugin.json": {Data: m.Raw}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func serviceBundle(t *testing.T, features []provision.FeatureUse, rev uint64, fields ...schema.Field) *provision.Bundle {
	t.Helper()
	return serviceBundleUses(t, features, rev, nil, fields...)
}

// serviceBundleUses is serviceBundle with the hub interfaces the service
// declares.
func serviceBundleUses(t *testing.T, features []provision.FeatureUse, rev uint64, uses []string, fields ...schema.Field) *provision.Bundle {
	t.Helper()
	plugins, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	plugins["svcdemo"] = servicePluginUses(t, uses, fields...)
	b, err := provision.Build(provision.Profile{Type: provision.TypeNest, Features: features}, rev, plugins)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFeatureServices(t *testing.T) {
	h := startServing(t, func(*serve.Options) {},
		func(_ *host, o *hostd.Options) { o.Ansible = &fakeansible.Ansible{} })
	b := serviceBundle(t, []provision.FeatureUse{{Feature: "svcdemo/echo"}}, 2)
	if res, err := h.applyBundle(t, b, b.Data, 2, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	name := hostd.ServiceFacet(h.name, "svcdemo/echo", "echo")
	if want := h.name + ".svc.svcdemo.echo.echo"; name != want {
		t.Fatalf("the facet is named %s, not %s", name, want)
	}
	h.e.Eventually("ada sees "+name, func() bool { return testenv.Sees(h.ada, name) })

	// The hub took the service's claim: the interface document came
	// with the document's extensions.
	hash, _ := echoInterface().Hash()
	if pf := h.ada.Session().PeerFacet(name); pf == nil || string(pf.Implements) != string(hash) {
		t.Fatal("the service's facet does not claim demo.echo")
	}

	call := func(method string) (any, error) {
		ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
		defer cancel()
		return h.ada.Call(ctx, name, method, nil)
	}
	who, err := call("Echo.who")
	if err != nil || who != testenv.AdminPrincipal {
		t.Fatalf("the service saw %v (%v), not user:ada", who, err)
	}
	// On its session the service calls the host's own facet, as its account.
	if out, err := call("Echo.host"); err != nil || out != "reached svcdemo/echo" {
		t.Fatalf("Echo.host: %v %v", out, err)
	}

	// A service that ends is withdrawn, and comes back.
	_, _ = call("Echo.exit")
	h.e.Eventually("the service comes back", func() bool {
		who, err := call("Echo.who")
		return err == nil && who == testenv.AdminPrincipal
	})

	// rookeryd stops its services when it stops, and starts them again
	// from the record of the last good apply.
	h.restart()
	h.back(t)
	h.e.Eventually("the service runs again after rookeryd's restart", func() bool {
		who, err := call("Echo.who")
		return err == nil && who == testenv.AdminPrincipal
	})

	// A profile without the feature stops the service and withdraws its facet.
	b = serviceBundle(t, nil, 3)
	if res, err := h.applyBundle(t, b, b.Data, 3, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	h.e.Eventually("the facet is withdrawn", func() bool { return !testenv.Sees(h.ada, name) })
}

// storeHost is another host in the test environment: its link lets the
// test publish example.store as a facet of that host.
type storeHost struct {
	id   string
	cred []byte
}

// makeStoreHost creates a second host and a link, and grants every caller
// use of its facets, so the first host's node sees example.store.
func makeStoreHost(t *testing.T, p rk.State) storeHost {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h, err := p.Hosts().Create(ctx, rk.Host{Name: "store-1", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	nodeID := authority.HostNode(h.ID)
	link, err := hubctl.EnsureLink(ctx, p, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Access().Grant(ctx, rk.ResourceGrant{Resource: "host://" + strings.TrimPrefix(nodeID, "host."), Principal: "*", Level: rk.LevelUse}); err != nil {
		t.Fatal(err)
	}
	return storeHost{id: nodeID, cred: link.Credential}
}

// startStore publishes example.store on the hub as the second host's
// facet: a unary call, a stream and one that fails.
func startStore(t *testing.T, h *host, sh storeHost) *node.Node {
	t.Helper()
	iface := storeInterface()
	hash, err := iface.Hash()
	if err != nil {
		t.Fatal(err)
	}
	name := sh.id + ".store"
	def := (&schema.Facet{Name: name, Version: iface.Version, Types: iface.Types, Services: iface.Services, Sigils: iface.Sigils,
		Implements: hash, Annotations: schema.Annotations{}}).Canonical()
	ids := map[string]uint64{}
	for _, s := range def.Services {
		for _, m := range s.Methods {
			ids[s.Name+"."+m.Name] = m.ID
		}
	}
	n := node.New(node.Options{ID: sh.id, Auth: &wire.Auth{Scheme: "link", Credentials: cbor.AppendText(nil, string(sh.cred))},
		Interfaces: []*schema.Interface{iface}, Logger: h.e.Log})
	b := node.NewFacet(def.Name, def.Version)
	svc := b.Service("Store")
	method := func(name string, h session.HandlerFunc) {
		svc.RawMethod(name, schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit), h, node.MethodID(ids[name]))
	}
	method("Store.get", func(_ context.Context, call *session.ServerCall) (any, error) {
		in, err := call.Input()
		if err != nil {
			return nil, err
		}
		return "store:" + in.(string), nil
	})
	method("Store.watch", func(ctx context.Context, call *session.ServerCall) (any, error) {
		for _, v := range []string{"one", "two"} {
			if err := call.Send(ctx, v); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	method("Store.fail", func(context.Context, *session.ServerCall) (any, error) {
		return nil, session.Errorf(status.PermissionDenied, "the store says no")
	})
	f, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	f.Def = *def
	if _, err := n.Add(h.e.Ctx, f); err != nil {
		t.Fatal(err)
	}
	conn, err := h.e.Dial(h.e.Ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Connect(h.e.Ctx, conn, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)
	return n
}

func TestFeatureServiceUses(t *testing.T) {
	var sh storeHost
	h := startServing(t, func(o *serve.Options) { sh = makeStoreHost(t, o.State) },
		func(_ *host, o *hostd.Options) { o.Ansible = &fakeansible.Ansible{} })
	b := serviceBundleUses(t, []provision.FeatureUse{{Feature: "svcdemo/echo"}}, 2, []string{"example.store"})
	if res, err := h.applyBundle(t, b, b.Data, 2, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	name := hostd.ServiceFacet(h.name, "svcdemo/echo", "echo")
	h.e.Eventually("ada sees "+name, func() bool { return testenv.Sees(h.ada, name) })
	call := func(method string, in any) (any, error) {
		ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
		defer cancel()
		return h.ada.Call(ctx, name, method, in)
	}

	// The store is not on the hub yet: the service sees no facet.
	h.e.Eventually("the service sees no store facet", func() bool {
		out, err := call("Echo.has", nil)
		return err == nil && out == "no"
	})
	if _, err := call("Echo.store", "key"); session.Code(err) != status.Unimplemented {
		t.Fatalf("a call without the hub facet got %v", err)
	}

	// A facet that appears later becomes callable, unary and streamed.
	store := startStore(t, h, sh)
	h.e.Eventually("the service sees the store facet", func() bool {
		out, err := call("Echo.has", nil)
		return err == nil && out == "yes"
	})
	if out, err := call("Echo.store", "key"); err != nil || out != "store:key" {
		t.Fatalf("Echo.store: %v %v", out, err)
	}
	if out, err := call("Echo.watch", nil); err != nil || out != "one,two" {
		t.Fatalf("Echo.watch: %v %v", out, err)
	}
	if _, err := call("Echo.fail", nil); session.Code(err) != status.PermissionDenied {
		t.Fatalf("the hub's error reached the caller as %v", err)
	}

	// The facet's removal withdraws it from the service.
	if err := store.Remove(h.e.Ctx, sh.id+".store"); err != nil {
		t.Fatal(err)
	}
	h.e.Eventually("the service loses the store facet", func() bool {
		out, err := call("Echo.has", nil)
		return err == nil && out == "no"
	})
	if _, err := call("Echo.store", "key"); session.Code(err) != status.Unimplemented {
		t.Fatalf("a call after the withdrawal got %v", err)
	}
}

func TestFeatureServiceWithoutUses(t *testing.T) {
	var sh storeHost
	h := startServing(t, func(o *serve.Options) { sh = makeStoreHost(t, o.State) },
		func(_ *host, o *hostd.Options) { o.Ansible = &fakeansible.Ansible{} })
	startStore(t, h, sh)
	h.e.Eventually("ada sees the store facet", func() bool { return testenv.Sees(h.ada, sh.id+".store") })
	b := serviceBundle(t, []provision.FeatureUse{{Feature: "svcdemo/echo"}}, 2)
	if res, err := h.applyBundle(t, b, b.Data, 2, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	name := hostd.ServiceFacet(h.name, "svcdemo/echo", "echo")
	h.e.Eventually("ada sees "+name, func() bool { return testenv.Sees(h.ada, name) })
	h.e.Eventually("the service sees no store facet", func() bool {
		ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
		defer cancel()
		out, err := h.ada.Call(ctx, name, "Echo.has", nil)
		return err == nil && out == "no"
	})
}

func TestFeatureServiceWithoutItsInterface(t *testing.T) {
	// The plugin declares no document for demo.echo: nobody brings it, so
	// the hub quarantines the service facet while admitting the host and
	// its other facets; rookeryd and rookery.hosts report the quarantined
	// facet and why.
	h := startWith(t, func(o *hostd.Options) { o.Ansible = &fakeansible.Ansible{} })
	plugins, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	pl := servicePlugin(t)
	pl.Definition.Interfaces = nil
	plugins["svcdemo"] = pl
	b, err := provision.Build(provision.Profile{Type: provision.TypeNest, Features: []provision.FeatureUse{{Feature: "svcdemo/echo"}}}, 2, plugins)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := h.applyBundle(t, b, b.Data, 2, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	feature := hostd.FeatureFacet(h.name, "svcdemo/echo")
	svc := hostd.ServiceFacet(h.name, "svcdemo/echo", "echo")
	h.e.Eventually("ada sees "+feature, func() bool { return testenv.Sees(h.ada, feature) })
	h.e.Eventually("rookeryd reads quarantine report for "+svc, func() bool {
		return strings.Contains(h.d.Quarantined()[svc], "has an interface document")
	})
	if testenv.Sees(h.ada, svc) {
		t.Fatal("the hub exposed a quarantined facet claiming an unknown interface")
	}
	if _, err := h.call("Host.status", nil); err != nil {
		t.Fatalf("rookeryd stopped answering: %v", err)
	}
	ht := sval.New(conform.Facet(interfaces.Hosts, "rookery.hosts"))
	checkQuarantined := func(res any) bool {
		info, _ := ht.Fields("HostInfo", res)
		if ht.EnumName(info["state"]) != "online" {
			return false
		}
		qs := sval.List(info, "quarantined")
		if len(qs) != 1 {
			return false
		}
		qf, _ := ht.Fields("QuarantinedFacet", qs[0])
		return qf["facet"] == svc && strings.Contains(sval.String(qf, "reason"), "has an interface document")
	}
	var hostID any
	h.e.Eventually("rookery.hosts reports quarantined facet with link state online", func() bool {
		res, err := h.ada.Call(h.e.Ctx, "rookery.hosts", "Hosts.getByName", "web-1")
		if err != nil || !checkQuarantined(res) {
			return false
		}
		info, _ := ht.Fields("HostInfo", res)
		hostID = info["id"]
		return true
	})
	got, err := h.ada.Call(h.e.Ctx, "rookery.hosts", "Hosts.get", hostID)
	if err != nil || !checkQuarantined(got) {
		t.Fatalf("Hosts.get quarantined: err=%v res=%v", err, got)
	}
	listed, err := h.ada.Call(h.e.Ctx, "rookery.hosts", "Hosts.list", ht.MustStruct("HostQuery", map[string]any{
		"text":   "web-1",
		"types":  []any{},
		"states": []any{},
		"labels": map[string]any{},
	}))
	if err != nil {
		t.Fatalf("Hosts.list: %v", err)
	}
	page, _ := ht.Fields("HostPage", listed)
	items := sval.List(page, "hosts")
	if len(items) != 1 || !checkQuarantined(items[0]) {
		t.Fatalf("Hosts.list quarantined: %v", items)
	}
}

func TestFeatureServiceConfig(t *testing.T) {
	h := startServing(t, func(*serve.Options) {},
		func(_ *host, o *hostd.Options) { o.Ansible = &fakeansible.Ansible{} })
	str := schema.Named(schema.TypeString)
	token := plugindef.ConfigField("token", schema.Optional(str), "Token", nil)
	token.Annotations["rookery.ui.secret"] = cbor.AppendBool(nil, true)
	fields := func() []schema.Field {
		return []schema.Field{
			plugindef.ConfigField("greeting", str, "Greeting", "hello"),
			plugindef.ConfigField("names", schema.Optional(schema.List(str)), "Names", nil),
			token,
		}
	}
	apply := func(rev uint64, cfg map[string]any) {
		t.Helper()
		b := serviceBundle(t, []provision.FeatureUse{{Feature: "svcdemo/echo", Config: cfg}}, rev, fields()...)
		if res, err := h.applyBundle(t, b, b.Data, rev, false); err != nil || res.result["ok"] != true {
			t.Fatalf("apply %d: %v %v", rev, res, err)
		}
	}
	name := hostd.ServiceFacet(h.name, "svcdemo/echo", "echo")
	config := func() (map[string]any, error) {
		ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
		defer cancel()
		out, err := h.ada.Call(ctx, name, "Echo.config", nil)
		if err != nil {
			return nil, err
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(out.(string)), &got); err != nil {
			return nil, err
		}
		return got, nil
	}
	await := func(what string, want map[string]any) {
		t.Helper()
		var last map[string]any
		h.e.Eventually(what, func() bool {
			got, err := config()
			last = got
			return err == nil && reflect.DeepEqual(got, want)
		})
		_ = last
	}

	// The service gets the config the profile gave, and the defaults of the
	// fields it left out, and never a secret.
	apply(2, map[string]any{"greeting": "hi", "names": []any{"ada", "grace"}, "token": "made-up-secret"})
	h.e.Eventually("ada sees "+name, func() bool { return testenv.Sees(h.ada, name) })
	await("the service has the profile's config", map[string]any{"greeting": "hi", "names": []any{"ada", "grace"}})

	// A config that changes starts the service again with the new one.
	apply(3, map[string]any{"greeting": "bye"})
	await("the service has the new config", map[string]any{"greeting": "bye"})
}

// A service's facets are admitted because rookeryd's node brings the
// interface document its plugin declared, which the host recorded with the
// feature: after a restart, with the plugin upgraded or gone on the server,
// the hub still admits the service's claim and the service answers.
func TestServiceFacetsKeepTheirDocumentsAcrossARestart(t *testing.T) {
	h := startServing(t, func(*serve.Options) {},
		func(_ *host, o *hostd.Options) { o.Ansible = &fakeansible.Ansible{} })
	b := serviceBundle(t, []provision.FeatureUse{{Feature: "svcdemo/echo"}}, 2)
	if res, err := h.applyBundle(t, b, b.Data, 2, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	svc := hostd.ServiceFacet(h.name, "svcdemo/echo", "echo")
	h.e.Eventually("ada sees "+svc, func() bool { return testenv.Sees(h.ada, svc) })

	h.restart()
	h.back(t)
	h.e.Eventually("the service claiming its plugin's document is admitted again", func() bool {
		ctx, cancel := context.WithTimeout(h.e.Ctx, 2*time.Second)
		defer cancel()
		who, err := h.ada.Call(ctx, svc, "Echo.who", nil)
		return err == nil && who == testenv.AdminPrincipal
	})
}
