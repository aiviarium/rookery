package hubctl_test

import (
	"slices"
	"testing"

	"github.com/aiviarium/rookery/rookery/hubctl"
)

func docList(docs ...string) [][]byte {
	var out [][]byte
	for _, d := range docs {
		out = append(out, []byte(d))
	}
	return out
}

func TestMergeInterfaces(t *testing.T) {
	for _, c := range []struct {
		name       string
		base, more [][]byte
		want       []string
	}{
		{"both", docList("a", "b"), docList("b", "c"), []string{"a", "b", "c"}},
		{"no plugin documents", docList("a"), nil, []string{"a"}},
		{"no documents of rookery's", nil, docList("c", "c"), []string{"c"}},
	} {
		var got []string
		for _, b := range hubctl.MergeInterfaces(c.base, c.more) {
			got = append(got, string(b))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: merged into %q, not %q", c.name, got, c.want)
		}
	}
}
