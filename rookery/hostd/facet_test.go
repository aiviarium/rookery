//go:build linux

package hostd

import (
	"testing"

	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
)

// rookeryd serves every method of rookery.host@1.
func TestImplementsHostInterface(t *testing.T) {
	d, err := New(Options{Layout: SingleLayout(t.TempDir()), Identity: &Identity{ID: "0123456789abcdef0123456789abcdef"}})
	if err != nil {
		t.Fatal(err)
	}
	f, err := d.facet(func(*session.ServerCall) (*caller, error) { return &caller{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Host)
}
