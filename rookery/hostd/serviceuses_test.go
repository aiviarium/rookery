//go:build linux

package hostd

import (
	"testing"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/compat"
	"github.com/aiviarium/sparrow/go/schema"
)

// A service is offered each hub facet that implements an interface it
// declares, by name and by major version, and no other.
func TestUsesWant(t *testing.T) {
	hash := []byte{1, 2, 3, 4}
	b := cbor.AppendMapHead(nil, 1)
	b = cbor.AppendBytes(b, hash)
	b = cbor.AppendArrayHead(b, 2)
	b = cbor.AppendText(b, "demo.store")
	b = cbor.AppendText(b, "1.4.0")
	sc := &schema.Schema{
		Facets: []schema.Facet{
			{Name: "store.b", Implements: hash},
			{Name: "store.a", Implements: hash},
			{Name: "other", Implements: []byte{9}},
		},
		Annotations: schema.Annotations{compat.InterfacesAnnotation: b},
	}
	got := usesWantFrom(sc, []string{"demo.store"})
	if len(got) != 2 || got["store.a"] == nil || got["store.b"] == nil {
		t.Fatalf("usesWant = %v, want both store facets", got)
	}
	if got := usesWantFrom(sc, []string{"demo.store@1"}); len(got) != 2 {
		t.Fatalf("usesWant at major 1 = %v", got)
	}
	if got := usesWantFrom(sc, []string{"demo.store@2"}); len(got) != 0 {
		t.Fatalf("usesWant at major 2 = %v, want none", got)
	}
}
