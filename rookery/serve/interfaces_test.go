package serve_test

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/provisioners"
	"github.com/aiviarium/rookery/rookery/rk"
)

// A host built from an earlier release brings the interface documents of its
// facets in its node, so the hub admits its claims without holding any
// document: an earlier rookery.host@1 and an earlier rookery.provisioner@1
// both link and are counted, beside a host at the current release. A claim
// to a document nobody brings is quarantined. The hub's document holds no
// interface documents throughout.
func TestOlderHostBringsItsInterfaceDocuments(t *testing.T) {
	oldHost := testenv.OlderInterface(t, interfaces.Host, "1.0.0", "Host.updateRookeryd")
	oldProv := testenv.OlderInterface(t, interfaces.Provisioner, "1.0.0", "Provisioner.exec")

	e := testenv.New(t)
	p := e.State
	link := func(name string) (string, []byte) {
		h, err := p.Hosts().Create(e.Ctx, rk.Host{Name: name, Type: rk.HostManaged})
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
	newID, newCred := link("new")
	badID, badCred := link("bad")
	e.Serve(e.ServeOptions(), true)

	// An older rookeryd: both of its facets claim documents of its own release.
	oldNode, err := e.DialIn(oldID, oldCred, testenv.OlderFacet(t, oldID, oldHost), testenv.OlderFacet(t, oldID+".prov", oldProv))
	if err != nil {
		t.Fatalf("a host with earlier documents is refused: %v", err)
	}
	if q := oldNode.Quarantined(); len(q) != 0 {
		t.Fatalf("the hub quarantined an older host's facets: %v", q)
	}
	// A current one, built with conform, brings the current documents.
	newFacet, err := conform.Bind(interfaces.Host, newID, map[string]session.Handler{})
	if err != nil {
		t.Fatal(err)
	}
	newNode, err := e.DialIn(newID, newCred, newFacet)
	if err != nil {
		t.Fatal(err)
	}
	if q := newNode.Quarantined(); len(q) != 0 {
		t.Fatalf("the hub quarantined a current host's facets: %v", q)
	}

	ada := e.Client(testenv.AdminToken)
	e.Eventually("ada sees both hosts", func() bool { return testenv.Sees(ada, oldID) && testenv.Sees(ada, newID) })
	e.Eventually("Rookery counts the older provisioner", func() bool {
		return strings.Contains(strings.Join(provisioners.Facets(ada), ","), oldID+".prov")
	})

	unknown := sha256.Sum256([]byte("no release had this"))
	bad := testenv.OlderFacet(t, badID, oldHost)
	bad.Def.Implements = append([]byte{0x01}, unknown[:]...)
	bad.Interface = nil // nothing brings its document
	badNode, err := e.DialIn(badID, badCred, bad)
	if err != nil {
		t.Fatalf("a host with a quarantined claim was refused: %v", err)
	}
	if q := badNode.Quarantined()[badID]; !strings.Contains(q, "neither this hub nor the node has an interface document") {
		t.Fatalf("a claim to a document nobody brings: %q", q)
	}
	if testenv.Sees(ada, badID) {
		t.Fatal("the hub exposed a facet claiming an unknown document")
	}

	// The hub's document names nodes, grants and extensions, and no interface
	// document, so it stays small however many releases link.
	snap, err := e.Admin().Get(e.Ctx)
	if err != nil {
		t.Fatal(err)
	}
	if size := len(admin.EncodeValidateRequest(0, snap.Config)); size > wire.DefaultMaxMessageSize/32 {
		t.Fatalf("the hub's document is %d bytes; it holds interface documents", size)
	}
	for k := range snap.Config.Extensions {
		if strings.Contains(k, "interfaces") {
			t.Fatalf("the hub's document has the extension %s", k)
		}
	}
}
