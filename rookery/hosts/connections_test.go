package hosts_test

import (
	"testing"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/hostassets"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
)

// A mock host advertises both pages, without a terminal or a desktop
// process. Availability follows the live facet and this caller's grants
// (rookery.hosts.connection_views).
func TestHostConnections(t *testing.T) {
	e := testenv.New(t)
	h, err := e.State.Hosts().Create(e.Ctx, rk.Host{Name: "studio", Type: rk.HostWorkstation})
	if err != nil {
		t.Fatal(err)
	}
	id := hosts.NodeID(h.ID)
	link, err := hubctl.EnsureLink(e.Ctx, e.State, id)
	if err != nil {
		t.Fatal(err)
	}
	f, err := conform.Bind(interfaces.Host, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	hostassets.AnnotateHost(&f.Def)
	e.Serve(e.ServeOptions(), true)
	admin, member := e.Client(testenv.AdminToken), e.Client(testenv.MemberToken)
	info := func(n *node.Node) map[string]any {
		v, err := e.Call(n, hosts.Name, "Hosts.get", func(*sval.Types) any { return value.UUID(h.ID) })
		if err != nil {
			t.Fatal(err)
		}
		fields, err := testenv.Types(n, hosts.Name).Fields("HostInfo", v)
		if err != nil {
			t.Fatal(err)
		}
		return fields
	}
	ready := func(n *node.Node, want bool) bool {
		fields := info(n)
		return (fields["terminalReady"] == true) == want && (fields["desktopReady"] == true) == want
	}
	if !ready(admin, false) {
		t.Fatal("connections before the host was online")
	}
	online, err := e.DialIn(id, link.Credential)
	if err != nil {
		t.Fatal(err)
	}
	e.Eventually("one workspace problem while connected without the facet", func() bool {
		return info(admin)["problem"] != nil && ready(admin, false)
	})
	if _, err := online.Add(e.Ctx, f); err != nil {
		t.Fatal(err)
	}
	e.Eventually("an administrator can open both pages", func() bool {
		return ready(admin, true) && info(admin)["problem"] == nil
	})
	if !ready(member, false) {
		t.Fatal("connections offered without use on the host")
	}
	online.Close()
	e.Eventually("connections disappear when the host goes offline", func() bool { return ready(admin, false) })
}
