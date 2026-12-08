package pluginmanager_test

import (
	"bytes"
	"testing"

	"github.com/aiviarium/sparrow/go/web"

	"github.com/aiviarium/rookery/rookery/pluginmanager"
)

// A client half is a lazily loaded web module in the plugin's namespace,
// in the facet's asset manifest, both named by the hash of their contents.
func TestNewModule(t *testing.T) {
	file := []byte("export default 1")
	m, err := pluginmanager.NewModule("fixture", "1.2.0", file)
	if err != nil {
		t.Fatal(err)
	}
	man, err := web.DecodeManifest(m.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	es, rejected := web.ModulesOf("rookery.p.fixture", man)
	if len(rejected) != 0 || len(es) != 1 {
		t.Fatalf("the modules: %v %v", es, rejected)
	}
	if e := es[0]; e.ID != "rookery.p.fixture.client" || e.Version != "1.2.0" || e.Load != "lazy" || e.HostAPI != pluginmanager.HostAPI {
		t.Fatalf("the module: %+v", e)
	}
	if !bytes.Equal(es[0].Hash, web.AssetHash(file)) || !bytes.Equal(m.ManifestHash, web.AssetHash(m.Manifest)) {
		t.Fatalf("the hashes: %x %x", es[0].Hash, m.ManifestHash)
	}
	dir := t.TempDir()
	if err := pluginmanager.WriteModule(dir, m); err != nil {
		t.Fatal(err)
	}
	src := &web.AssetDir{Dir: dir}
	for _, want := range [][]byte{file, m.Manifest} {
		if got, ok := src.Open(t.Context(), web.AssetHash(want)); !ok || !bytes.Equal(got, want) {
			t.Fatalf("the hub's asset directory has %q, %v", got, ok)
		}
	}
}
