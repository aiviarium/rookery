package plugindef_test

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/plugindef"
)

func iface(t *testing.T, name, version string) []byte {
	t.Helper()
	i := &schema.Interface{Name: name, Version: version, Services: []schema.Service{{
		ID: 0, Name: "Echo", Methods: []schema.Method{
			{ID: 0, Name: "say", Input: schema.Named(schema.TypeString), Output: schema.Named(schema.TypeString)},
		},
	}}}
	enc, err := i.CanonicalBytes()
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

func withService(s *plugindef.Service) *plugindef.Definition {
	return &plugindef.Definition{Features: []plugindef.Feature{{ID: "agents", Label: "Agents", HostTypes: []string{"workstation"},
		Facet: plugindef.FeatureFacet("demo.agents", "1.0.0"), Service: s}}}
}

func TestServices(t *testing.T) {
	d := withService(&plugindef.Service{Command: []string{"demo-agents", "serve", "--stdio"}, Account: "agent", Facets: []string{"agents"},
		Uses: []string{"example.store", "example.data@2"}})
	b, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := plugindef.DecodeDefinition(b)
	if err != nil {
		t.Fatal(err)
	}
	s := got.Features[0].Service
	if s == nil || strings.Join(s.Command, " ") != "demo-agents serve --stdio" || s.Account != "agent" || s.Facets[0] != "agents" ||
		strings.Join(s.Uses, " ") != "example.store example.data@2" {
		t.Fatalf("the service came back as %+v", s)
	}

	seventeen := make([]string, plugindef.MaxUses+1)
	for i := range seventeen {
		seventeen[i] = fmt.Sprintf("example.i%d", i)
	}
	for name, bad := range map[string]*plugindef.Service{
		"no program":           {Facets: []string{"a"}},
		"relative path":        {Command: []string{"bin/agents"}, Facets: []string{"a"}},
		"another account":      {Command: []string{"agents"}, Account: "operator", Facets: []string{"a"}},
		"no facet":             {Command: []string{"agents"}},
		"a bad facet name":     {Command: []string{"agents"}, Facets: []string{"Agents.x"}},
		"a facet twice":        {Command: []string{"agents"}, Facets: []string{"a", "a"}},
		"a reserved interface": {Command: []string{"agents"}, Facets: []string{"a"}, Uses: []string{"rookery.host"}},
		"too many interfaces":  {Command: []string{"agents"}, Facets: []string{"a"}, Uses: seventeen},
		"a bad interface name": {Command: []string{"agents"}, Facets: []string{"a"}, Uses: []string{"Example.store"}},
		"a bad major version":  {Command: []string{"agents"}, Facets: []string{"a"}, Uses: []string{"example.store@two"}},
		"an interface twice":   {Command: []string{"agents"}, Facets: []string{"a"}, Uses: []string{"example.store", "example.store"}},
	} {
		if bad.Account == "" {
			bad.Account = "agent"
		}
		b, err := withService(bad).Encode()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := plugindef.DecodeDefinition(b); err == nil {
			t.Errorf("%s: the definition was taken", name)
		}
	}
}

func TestServiceUsesVcs(t *testing.T) {
	for _, u := range []string{"rookery.vcs", "rookery.vcs@1"} {
		s := &plugindef.Service{Command: []string{"agents"}, Account: "agent", Facets: []string{"a"}, Uses: []string{u}}
		b, err := withService(s).Encode()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := plugindef.DecodeDefinition(b); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"rookery.hosts", "rookery.hosts@1"} {
		s := &plugindef.Service{Command: []string{"agents"}, Account: "agent", Facets: []string{"a"}, Uses: []string{u}}
		b, err := withService(s).Encode()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := plugindef.DecodeDefinition(b); err == nil {
			t.Errorf("%s: the definition was taken", u)
		}
	}
}

func TestInterfaces(t *testing.T) {
	doc := iface(t, "demo.agents", "1.2.0")
	d := &plugindef.Definition{Interfaces: []plugindef.InterfaceDoc{{File: "interfaces/agents.cbor", Document: doc}}}
	b, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := plugindef.DecodeDefinition(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Interfaces) != 1 || got.Interfaces[0].Interface.Name != "demo.agents" || string(got.Interfaces[0].Document) != string(doc) {
		t.Fatalf("the interfaces came back as %+v", got.Interfaces)
	}

	for name, docs := range map[string][]plugindef.InterfaceDoc{
		"rookery's own":         {{File: "a.cbor", Document: iface(t, "rookery.hosts", "1.0.0")}},
		"sparrow's":             {{File: "a.cbor", Document: iface(t, "sparrow.thing", "1.0.0")}},
		"not a document":        {{File: "a.cbor", Document: []byte{0x01, 0x02}}},
		"outside the folder":    {{File: "../a.cbor", Document: doc}},
		"not read":              {{File: "a.cbor"}},
		"one version twice":     {{File: "a.cbor", Document: doc}, {File: "b.cbor", Document: doc}},
		"too large a document":  {{File: "a.cbor", Document: make([]byte, plugindef.MaxInterfaceBytes+1)}},
		"an absolute file name": {{File: "/srv/a.cbor", Document: doc}},
	} {
		b, err := (&plugindef.Definition{Interfaces: docs}).Encode()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := plugindef.DecodeDefinition(b); err == nil {
			t.Errorf("%s: the definition was taken", name)
		}
	}
}

func TestReadInterfaces(t *testing.T) {
	doc := iface(t, "demo.agents", "1.0.0")
	tt, c := plugindef.SandboxTypes()
	// What the sandbox answers: the files, which plugin.ts may not read.
	evaluated := func(files ...string) any {
		docs := []any{}
		for _, f := range files {
			docs = append(docs, tt.MustStruct("InterfaceDocument", map[string]any{"file": f}))
		}
		return tt.MustStruct("PluginDefinition", map[string]any{"features": []any{}, "migrates": false, "interfaces": docs})
	}
	folder := fstest.MapFS{"interfaces/agents.cbor": {Data: doc}, "notes.txt": {Data: []byte("not a document")}}
	v, err := plugindef.ReadInterfaces(tt, evaluated("interfaces/agents.cbor"), folder)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Encode(plugindef.TypeOf(tt, "PluginDefinition"), v)
	if err != nil {
		t.Fatal(err)
	}
	d, err := plugindef.DecodeDefinition(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Interfaces) != 1 || string(d.Interfaces[0].Document) != string(doc) {
		t.Fatalf("read %+v", d.Interfaces)
	}
	for _, f := range []string{"interfaces/missing.cbor", "notes.txt", "../agents.cbor"} {
		if _, err := plugindef.ReadInterfaces(tt, evaluated(f), folder); err == nil {
			t.Errorf("%s was read as an interface document", f)
		}
	}
}
