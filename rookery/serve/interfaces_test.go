package serve_test

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
)

// oldHostFacet is a host facet as an older rookeryd publishes it: an
// earlier document of rookery.host@1, claimed by its own hash.
func oldHostFacet(t *testing.T, name string, iface *schema.Interface, claim []byte) *node.Facet {
	t.Helper()
	f, err := node.NewFacet(name, iface.Version).Build()
	if err != nil {
		t.Fatal(err)
	}
	f.Def = *(&schema.Facet{Name: name, Version: iface.Version, Types: iface.Types, Services: iface.Services, Sigils: iface.Sigils,
		Implements: claim, Retired: []schema.Retired{}, Annotations: schema.Annotations{}}).Canonical()
	return f
}

// A host whose rookeryd claims an earlier, compatible document of
// rookery.host@1 still links, and Rookery counts it as a host; a claim to
// a document no release had is refused.
func TestOlderHostInterfaceLinks(t *testing.T) {
	var old *schema.Interface
	prev, err := interfaces.Previous()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range prev {
		if p.Name == interfaces.Host.Name {
			old = p
		}
	}
	if old == nil {
		t.Fatal("vectors/previous.cbor holds no earlier rookery.host@1")
	}
	oldHash, err := old.Hash()
	if err != nil {
		t.Fatal(err)
	}
	if !interfaces.Host.Claims(oldHash) {
		t.Fatal("rookery.host@1 does not count its earlier document as its own")
	}

	e := testenv.New(t)
	p := e.Backend.Open()
	link := func(name string) (string, []byte) {
		h, err := p.Hosts().Create(e.Ctx, api.Host{Name: name, Type: api.HostManaged})
		if err != nil {
			t.Fatal(err)
		}
		id := hosts.NodeID(h.ID)
		l, err := hubctl.EnsureLink(e.Ctx, p, id)
		if err != nil {
			t.Fatal(err)
		}
		return id, l.Credential
	}
	oldID, oldCred := link("old")
	badID, badCred := link("bad")
	e.Serve(e.ServeOptions(), true)

	if _, err := e.DialIn(oldID, oldCred, oldHostFacet(t, oldID, old, oldHash)); err != nil {
		t.Fatalf("a host with an earlier rookery.host@1 is refused: %v", err)
	}
	ada := e.Client(testenv.AdminToken)
	e.Eventually("ada sees the older host", func() bool { return testenv.Sees(ada, oldID) })

	unknown := sha256.Sum256([]byte("no release had this"))
	claim := append([]byte{0x01}, unknown[:]...)
	badNode, err := e.DialIn(badID, badCred, oldHostFacet(t, badID, old, claim))
	if err != nil {
		t.Fatalf("a host with a quarantined claim was refused: %v", err)
	}
	if q := badNode.Quarantined()[badID]; !strings.Contains(q, "no interface document") {
		t.Fatalf("a claim to an unknown document: %q", q)
	}
	if testenv.Sees(ada, badID) {
		t.Fatal("the hub exposed a facet claiming an unknown document")
	}
}
