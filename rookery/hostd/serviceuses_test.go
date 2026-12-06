//go:build linux

package hostd

import (
	"testing"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/compat"
	"github.com/aiviarium/sparrow/go/schema"
)

// A service may call rookery.vcs, but only the facet its own host publishes:
// another host's facet with the same interface is not offered to it.
func TestUsesWantOwnVcsFacet(t *testing.T) {
	hash := []byte{1, 2, 3, 4}
	b := cbor.AppendMapHead(nil, 1)
	b = cbor.AppendBytes(b, hash)
	b = cbor.AppendArrayHead(b, 2)
	b = cbor.AppendText(b, "rookery.vcs")
	b = cbor.AppendText(b, "1.4.0")
	sc := &schema.Schema{
		Facets: []schema.Facet{
			{Name: "host.b.vcs", Implements: hash},
			{Name: "host.a.vcs", Implements: hash},
		},
		Annotations: schema.Annotations{compat.InterfacesAnnotation: b},
	}
	got := usesWantFrom(sc, []string{"rookery.vcs"}, "host.a")
	if len(got) != 1 || got["host.a.vcs"] == nil {
		t.Fatalf("usesWant = %v, want only host.a.vcs", got)
	}
	if got := usesWantFrom(sc, []string{"rookery.vcs@1"}, "host.b"); len(got) != 1 || got["host.b.vcs"] == nil {
		t.Fatalf("usesWant for the other host = %v", got)
	}
}
