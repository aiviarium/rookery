package release

import (
	"encoding/json"
	"testing"

	"github.com/aiviarium/sparrow/go/compat"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/platform/api/plugindef"
)

func TestManifest(t *testing.T) {
	commit := "4f1c9ab04f1c9ab04f1c9ab04f1c9ab04f1c9ab0"
	m := Manifest("v0.3.0", commit, []*interfaces.Def{interfaces.Hosts})
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	// What the release publishes reads back as a valid manifest.
	got, err := compat.ParseManifest(b)
	if err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	if got.Component != "rookery" || got.Version != "0.3.0" || got.Commit != commit {
		t.Fatalf("identity: %+v", got)
	}
	for _, d := range interfaces.All() {
		if got.Provides[d.Name] != d.Version {
			t.Errorf("provides %s = %q, want %s", d.Name, got.Provides[d.Name], d.Version)
		}
	}
	for _, d := range interfaces.Internal() {
		if _, ok := got.Provides[d.Name]; ok {
			t.Errorf("provides the internal interface %s", d.Name)
		}
	}
	if got.Provides["sparrow.protocol"] != "2.0.0" || got.Provides[PluginAPIContract] != plugindef.APIVersion ||
		got.Provides[CapabilityContract+"plugin-sources"] != "1.0.0" {
		t.Fatalf("provides: %v", got.Provides)
	}
	want := map[string]string{"sparrow.protocol": "^2.0.0", "rookery.hosts": "^" + interfaces.Hosts.Version}
	if len(got.Requires) != len(want) || got.Requires["sparrow.protocol"] != want["sparrow.protocol"] || got.Requires["rookery.hosts"] != want["rookery.hosts"] {
		t.Fatalf("requires: %v", got.Requires)
	}
}

func TestManifestOfADevelopmentBuild(t *testing.T) {
	for in, want := range map[string]string{"dev": "0.0.0-dev", "": "0.0.0-dev", "0.0.0-dev+1a2b3c4": "0.0.0-dev+1a2b3c4", "0.8.0-rc.1": "0.8.0-rc.1"} {
		m := Manifest(in, "not a commit", nil)
		if m.Version != want {
			t.Errorf("%q: version %q, want %q", in, m.Version, want)
		}
		if err := m.Validate(); err != nil {
			t.Errorf("%q: %v", in, err)
		}
	}
}
