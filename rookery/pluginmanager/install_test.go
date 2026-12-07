package pluginmanager_test

import (
	"context"
	"testing"

	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
)

func TestManagerInstallRefusesIncompatibleRookery(t *testing.T) {
	ctx := context.Background()
	st := pluginmanager.NewMemoryStore()
	m := pluginmanager.New(pluginmanager.Options{Store: st})
	raw := []byte(`{"id":"future","name":"Future","version":"1.0.0","requires":{"rookery":">=2.0.0","capabilities":["plugin-v2"]},"entry":{"definition":"plugin.heron"}}`)
	man, err := plugindef.ParseManifestSyntax(raw)
	if err != nil {
		t.Fatal(err)
	}
	def := &plugindef.Definition{}
	if _, err := def.Encode(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Install(ctx, pluginmanager.Install{Manifest: man, Definition: def}); err == nil {
		t.Fatal("expected Manager.Install to refuse incompatible manifest")
	}
	if recs, err := st.List(ctx); err != nil || len(recs) != 0 {
		t.Fatalf("refused install wrote record: %+v %v", recs, err)
	}
}
