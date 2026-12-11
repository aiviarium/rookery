package hostd_test

import (
	"bytes"
	"testing"

	"github.com/aiviarium/sparrow/go/assets"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/hostassets"
)

// A host's facet names the assets it brings by their manifest, and the hub
// serves each of them, checked against its hash
// (rookery.hosts.host_clients.assets_served).
func TestHostBringsItsAssets(t *testing.T) {
	h := start(t)
	def := h.ada.Session().PeerFacet(h.name)
	if def == nil {
		t.Fatal("the hub lists no host facet")
	}
	raw, ok := def.Annotations[assets.Annotation]
	if !ok {
		t.Fatalf("the host facet has no %s annotation", assets.Annotation)
	}
	ref, err := cbor.NewDecoder(raw).Bytes()
	if err != nil || !assets.IsHash(ref) {
		t.Fatalf("%s is not a manifest hash: %v", assets.Annotation, err)
	}
	reader := h.e.Hub.Assets()
	m, valid, found := reader.Manifest(h.e.Ctx, ref)
	if !found || !valid {
		t.Fatalf("the hub does not serve the host's manifest: found %v, valid %v", found, valid)
	}
	want := map[string]bool{hostassets.DesktopAsset: false, hostassets.TerminalAsset: false}
	for _, c := range viewsiface.CodeAssets(m) {
		if _, ok := want[c.Name]; !ok {
			t.Errorf("the host brings the unexpected asset %q", c.Name)
		}
		want[c.Name] = true
		b, ok := reader.Open(h.e.Ctx, c.Hash)
		if !ok || len(b) == 0 || !bytes.Equal(assets.Hash(b), c.Hash) {
			t.Errorf("the hub does not serve the asset %q", c.Name)
		}
	}
	for name, served := range want {
		if !served {
			t.Errorf("the host's manifest has no asset %q", name)
		}
	}
}
