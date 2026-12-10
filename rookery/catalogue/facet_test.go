package catalogue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func TestImplementsCatalogueInterface(t *testing.T) {
	f, err := Build(facet.Deps{State: statetest.New(t)})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Catalogue)
}

type fakeNodes map[string]string

func (n fakeNodes) Node(id string) (string, time.Time, bool) {
	state, ok := n[id]
	return state, time.Time{}, ok
}

func (n fakeNodes) Quarantined(string) []hubctl.QuarantinedFacet { return nil }

type fakeHost struct {
	host   string
	source string
	text   string
	items  []hostPackage
	err    error
}

func (h *fakeHost) Search(_ context.Context, host rk.Host, source, text string) ([]hostPackage, error) {
	h.host, h.source, h.text = host.Name, source, text
	return h.items, h.err
}

func testFacet(t *testing.T, p rk.State, nodes facet.NodeStates, caller hostCaller) *catalogueFacet {
	t.Helper()
	return &catalogueFacet{d: facet.Deps{State: p, Nodes: nodes}, t: sval.New(conform.Facet(interfaces.Catalogue, Name)), caller: caller}
}

func TestListFiltersAndPages(t *testing.T) {
	f := testFacet(t, statetest.New(t), nil, nil)
	page, err := f.list(context.Background(), listInput{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 56 || len(page.Items) != 2 || page.Next != "2" {
		t.Fatalf("the first page is %+v", page)
	}
	next, err := f.list(context.Background(), listInput{Limit: 2, Cursor: page.Next})
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Items) != 2 || next.Items[0].ID == page.Items[0].ID {
		t.Fatalf("the second page is %+v", next)
	}

	cli, err := f.list(context.Background(), listInput{Group: "cli", Sources: []string{"apt"}, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if cli.Total != 20 || len(cli.Items) != 20 || cli.Items[0].Group != "cli" || !cli.Items[0].Curated {
		t.Fatalf("the cli group is %+v", cli)
	}

	one, err := f.list(context.Background(), listInput{Text: "gimp"})
	if err != nil {
		t.Fatal(err)
	}
	if one.Total != 1 || one.Items[0].ID != "apt:gimp" || one.Items[0].Size == 0 {
		t.Fatalf("the gimp search is %+v", one)
	}

	if _, err := f.list(context.Background(), listInput{Cursor: "x"}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a bad cursor gave %v", err)
	}
}

func TestSearchWithoutHost(t *testing.T) {
	f := testFacet(t, statetest.New(t), fakeNodes{}, nil)
	res, err := f.search(context.Background(), searchInput{Text: "gimp", Source: "apt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != "apt:gimp" || !res.Items[0].Curated || res.Items[0].Installed != nil {
		t.Fatalf("the catalogue's matches are %+v", res.Items)
	}
	if res.Note != noHost || res.Host != "" {
		t.Fatalf("search without a host answered host %q, note %q", res.Host, res.Note)
	}
}

func TestSearchMergesTheHost(t *testing.T) {
	p := statetest.New(t)
	h, err := p.Hosts().Create(context.Background(), rk.Host{Name: "studio", Type: rk.HostWorkstation})
	if err != nil {
		t.Fatal(err)
	}
	caller := &fakeHost{items: []hostPackage{
		{ID: "apt:gimp", Name: "gimp", Description: "The GNU Image Manipulation Program", Size: 12, Installed: true},
		{ID: "apt:gimp-help", Name: "gimp-help", Description: "Documentation for GIMP", Installed: false},
	}}
	f := testFacet(t, p, fakeNodes{hosts.NodeID(h.ID): "connected"}, caller)
	res, err := f.search(context.Background(), searchInput{Text: "gimp", Source: "apt"})
	if err != nil {
		t.Fatal(err)
	}
	if caller.host != "studio" || caller.source != "apt" || caller.text != "gimp" {
		t.Fatalf("the host was searched as %q, %q, %q", caller.host, caller.source, caller.text)
	}
	if res.Host != "studio" || res.Note != "" {
		t.Fatalf("search answered host %q, note %q", res.Host, res.Note)
	}
	if len(res.Items) != 2 {
		t.Fatalf("search found %+v", res.Items)
	}
	if res.Items[0].ID != "apt:gimp" || !res.Items[0].Curated || res.Items[0].Installed == nil || !*res.Items[0].Installed {
		t.Fatalf("the curated entry is %+v", res.Items[0])
	}
	if res.Items[1].ID != "apt:gimp-help" || res.Items[1].Curated || res.Items[1].Installed == nil || *res.Items[1].Installed {
		t.Fatalf("the host's own entry is %+v", res.Items[1])
	}
}

func TestSearchHostFailure(t *testing.T) {
	p := statetest.New(t)
	if _, err := p.Hosts().Create(context.Background(), rk.Host{Name: "studio", Type: rk.HostWorkstation}); err != nil {
		t.Fatal(err)
	}
	f := testFacet(t, p, fakeNodes{}, &fakeHost{err: errors.New("apt-cache is broken")})
	res, err := f.search(context.Background(), searchInput{Text: "gimp", Source: "apt", Host: "studio"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != "apt:gimp" {
		t.Fatalf("the matches are %+v", res.Items)
	}
	if res.Host != "studio" || res.Note != "apt-cache is broken" {
		t.Fatalf("search answered host %q, note %q", res.Host, res.Note)
	}
}

func TestSearchUnknownHost(t *testing.T) {
	f := testFacet(t, statetest.New(t), fakeNodes{}, &fakeHost{})
	if _, err := f.search(context.Background(), searchInput{Text: "gimp", Source: "apt", Host: "nobody"}); session.Code(err) != status.NotFound {
		t.Fatalf("an unknown host gave %v", err)
	}
}

// TestPluginEntries: the catalogue lists the entries the installed
// plugins' definitions add, and a plugin's entry wins over the core's on
// the same id.
func TestPluginEntries(t *testing.T) {
	core := Core()
	f := testFacet(t, statetest.New(t), nil, nil)
	f.source = func() []Entry {
		return []Entry{
			{ID: "apt:zebra", Label: "Zebra", Description: "A package no core entry has.", Group: "cli"},
			{ID: core[0].ID, Label: core[0].Label + " (a plugin's)", Description: core[0].Description, Group: core[0].Group},
		}
	}
	page, err := f.list(context.Background(), listInput{Text: "zebra"})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Items[0].ID != "apt:zebra" || !page.Items[0].Curated {
		t.Fatalf("a plugin's entry: %+v", page.Items)
	}
	page, err = f.list(context.Background(), listInput{Text: core[0].ID, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Items[0].Label != core[0].Label+" (a plugin's)" {
		t.Fatalf("an entry a plugin redefines: %+v", page.Items)
	}
}
