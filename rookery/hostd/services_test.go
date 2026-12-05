//go:build linux

package hostd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/transport/pipe"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/interfaces/idl"
	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/serve"
)

// echoInterface is the interface a test plugin brings for its feature's
// service: who calls, whether the service reaches the host, and a way to
// make it exit.
func echoInterface() *schema.Interface {
	b := idl.New("demo.echo", "1.0.0")
	b.Service(0, "Echo", "A feature's service in a test.").
		Method(0, "who", idl.Unit, idl.String, "The principal the call came with.").
		Method(1, "host", idl.Unit, idl.String, "The host's name, read from the host's own facet as the service's account.").
		Method(2, "exit", idl.Unit, idl.Unit, "Ends the service's process.").
		Method(3, "config", idl.Unit, idl.String, "The feature's config, as the service got it in ROOKERY_CONFIG.")
	i, err := b.Build()
	if err != nil {
		panic(err)
	}
	return i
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
		svc.RawMethod(name, idl.Unit, idl.Unit, h, node.MethodID(ids[name]))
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

// interfacesOf is a hubctl.Dynamic that adds interface documents, as the
// plugin runtime does for the enabled plugins.
type interfacesOf [][]byte

func (interfacesOf) Facets() []*node.Facet    { return nil }
func (interfacesOf) Changed() <-chan struct{} { return make(chan struct{}) }
func (d interfacesOf) Extensions(context.Context) (map[string][]byte, error) {
	l := cbor.AppendArrayHead(nil, len(d))
	for _, b := range d {
		l = cbor.AppendBytes(l, b)
	}
	return map[string][]byte{hub.InterfacesExtension: l}, nil
}

// servicePlugin is a plugin whose feature echo runs this test binary as
// its service.
func servicePlugin(t *testing.T, fields ...schema.Field) *provision.Plugin {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m, err := plugindef.ParseManifest([]byte(`{"id":"svcdemo","version":"1.0.0","name":"Service demo","entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}`))
	if err != nil {
		t.Fatal(err)
	}
	d := &plugindef.Definition{Features: []plugindef.Feature{{ID: "echo", Label: "Echo", HostTypes: []string{"nest", "workstation"},
		Facet:   plugindef.FeatureFacet("svcdemo.echo", "1.0.0", fields...),
		Service: &plugindef.Service{Command: []string{exe, "feature-service"}, Account: "agent", Facets: []string{"echo"}}}}}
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
	plugins, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	plugins["svcdemo"] = servicePlugin(t, fields...)
	b, err := provision.Build(provision.Profile{Type: provision.TypeNest, Features: features}, rev, plugins)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFeatureServices(t *testing.T) {
	doc := echoDocument(t)
	h := startServing(t, func(o *serve.Options) { o.Hub.Dynamic = interfacesOf{doc} },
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
	if err != nil || who != "user:ada" {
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
		return err == nil && who == "user:ada"
	})

	// rookeryd stops its services when it stops, and starts them again
	// from the record of the last good apply.
	h.restart()
	h.back(t)
	h.e.Eventually("the service runs again after rookeryd's restart", func() bool {
		who, err := call("Echo.who")
		return err == nil && who == "user:ada"
	})

	// A profile without the feature stops the service and withdraws its facet.
	b = serviceBundle(t, nil, 3)
	if res, err := h.applyBundle(t, b, b.Data, 3, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	h.e.Eventually("the facet is withdrawn", func() bool { return !testenv.Sees(h.ada, name) })
}

func TestFeatureServiceWithoutItsInterface(t *testing.T) {
	// No plugin brings demo.echo: the hub quarantines the service facet
	// while admitting the host and its other facets; rookeryd and
	// rookery.hosts report the quarantined facet and why.
	h := startWith(t, func(o *hostd.Options) { o.Ansible = &fakeansible.Ansible{} })
	b := serviceBundle(t, []provision.FeatureUse{{Feature: "svcdemo/echo"}}, 2)
	if res, err := h.applyBundle(t, b, b.Data, 2, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	feature := hostd.FeatureFacet(h.name, "svcdemo/echo")
	svc := hostd.ServiceFacet(h.name, "svcdemo/echo", "echo")
	h.e.Eventually("ada sees "+feature, func() bool { return testenv.Sees(h.ada, feature) })
	h.e.Eventually("rookeryd reads quarantine report for "+svc, func() bool {
		return strings.Contains(h.d.Quarantined()[svc], "holds no interface document")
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
		return qf["facet"] == svc && strings.Contains(sval.String(qf, "reason"), "holds no interface document")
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
	doc := echoDocument(t)
	h := startServing(t, func(o *serve.Options) { o.Hub.Dynamic = interfacesOf{doc} },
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

type dynamicInterfaces struct {
	mu      sync.Mutex
	docs    [][]byte
	changed chan struct{}
}

func newDynamicInterfaces(docs ...[]byte) *dynamicInterfaces {
	return &dynamicInterfaces{docs: docs, changed: make(chan struct{})}
}

func (*dynamicInterfaces) Facets() []*node.Facet { return nil }

func (d *dynamicInterfaces) Changed() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.changed
}

func (d *dynamicInterfaces) Extensions(context.Context) (map[string][]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.docs) == 0 {
		return nil, nil
	}
	l := cbor.AppendArrayHead(nil, len(d.docs))
	for _, doc := range d.docs {
		l = cbor.AppendBytes(l, doc)
	}
	return map[string][]byte{hub.InterfacesExtension: l}, nil
}

func (d *dynamicInterfaces) append(doc []byte) {
	d.mu.Lock()
	d.docs = append(d.docs, doc)
	close(d.changed)
	d.changed = make(chan struct{})
	d.mu.Unlock()
}

func TestPluginUpgradeDoesNotStrandOldService(t *testing.T) {
	docV1 := echoDocument(t)
	ifaces := newDynamicInterfaces(docV1)

	h := startServing(t, func(o *serve.Options) { o.Hub.Dynamic = ifaces },
		func(_ *host, o *hostd.Options) { o.Ansible = &fakeansible.Ansible{} })
	b := serviceBundle(t, []provision.FeatureUse{{Feature: "svcdemo/echo"}}, 2)
	if res, err := h.applyBundle(t, b, b.Data, 2, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	svc := hostd.ServiceFacet(h.name, "svcdemo/echo", "echo")
	h.e.Eventually("ada sees "+svc, func() bool { return testenv.Sees(h.ada, svc) })

	// Simulate an upgraded plugin adding demo.echo@2.0.0 alongside 1.0.0 in
	// the hub's interface history.
	b2 := idl.New("demo.echo", "2.0.0")
	b2.Service(0, "Echo", "Updated.").Method(0, "who", idl.Unit, idl.String, "Caller.")
	i2, err := b2.Build()
	if err != nil {
		t.Fatal(err)
	}
	docV2, err := i2.CanonicalBytes()
	if err != nil {
		t.Fatal(err)
	}
	ifaces.append(docV2)
	ac := h.e.Admin()
	h.e.Eventually("hub document carries upgraded docV2 alongside docV1", func() bool {
		snap, err := ac.Get(h.e.Ctx)
		if err != nil {
			return false
		}
		ext := snap.Config.Extensions[hub.InterfacesExtension]
		return bytes.Contains(ext, docV1) && bytes.Contains(ext, docV2)
	})

	// Without applying web-1, its existing service (and a reconnect from
	// its v1 apply record) stays valid on the hub and answers calls.
	h.restart()
	h.back(t)
	h.e.Eventually("service claiming old doc stays valid after plugin upgrade", func() bool {
		ctx, cancel := context.WithTimeout(h.e.Ctx, 2*time.Second)
		defer cancel()
		who, err := h.ada.Call(ctx, svc, "Echo.who", nil)
		return err == nil && who == "user:ada"
	})
}
