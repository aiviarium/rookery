package hubctl_test

import (
	"slices"
	"testing"

	"github.com/aiviarium/sparrow/go/cbor"

	"github.com/aiviarium/rookery/rookery/hubctl"
)

func docList(docs ...string) []byte {
	b := cbor.AppendArrayHead(nil, len(docs))
	for _, d := range docs {
		b = cbor.AppendBytes(b, []byte(d))
	}
	return b
}

func readList(t *testing.T, b []byte) []string {
	t.Helper()
	d := cbor.NewDecoder(b)
	n, err := d.ArrayHead()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for range n {
		x, err := d.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(x))
	}
	return out
}

func TestMergeInterfaces(t *testing.T) {
	for _, c := range []struct {
		name       string
		base, more []byte
		want       []string
	}{
		{"both", docList("a", "b"), docList("b", "c"), []string{"a", "b", "c"}},
		{"no plugin documents", docList("a"), nil, []string{"a"}},
		{"no documents of rookery's", nil, docList("c", "c"), []string{"c"}},
	} {
		got, err := hubctl.MergeInterfaces(c.base, c.more)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if l := readList(t, got); !slices.Equal(l, c.want) {
			t.Errorf("%s: merged into %q, not %q", c.name, l, c.want)
		}
	}
	if _, err := hubctl.MergeInterfaces(docList("a"), []byte{0x01}); err == nil {
		t.Error("a list that is not one was merged")
	}
}
