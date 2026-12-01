package console_test

import (
	"testing"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/web"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/console"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
)

func TestImplementsConsoleInterface(t *testing.T) {
	f, err := console.Build(facet.Deps{Platform: platformfake.New().Open()})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Console)
	if _, ok := f.Def.Annotations[web.AnnModules]; ok {
		t.Fatal("web.modules: Rookery ships no UI")
	}
}

// Through the hub, a client sees rookery.console and the overview of its
// hosts and jobs.
func TestConsoleThroughTheHub(t *testing.T) {
	e := testenv.New(t)
	p := e.Backend.Open()
	for _, name := range []string{"zeta", "alpha"} {
		if _, err := p.Hosts().Create(e.Ctx, api.Host{Name: name, Type: api.HostManaged}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Jobs().Enqueue(e.Ctx, api.NewJob{Kind: "test.waits"}); err != nil {
		t.Fatal(err)
	}
	o := e.ServeOptions()
	e.Serve(o, true)

	ada := e.Client(testenv.AdminToken)
	e.Eventually("an admin sees rookery.console", func() bool { return testenv.Sees(ada, console.Name) })

	ty := sval.New(conform.Facet(interfaces.Console, console.Name))
	out, err := ada.Call(e.Ctx, console.Name, "Console.overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	ov, err := ty.Fields("Overview", out)
	if err != nil {
		t.Fatal(err)
	}
	hosts := sval.List(ov, "hosts")
	if len(hosts) != 2 {
		t.Fatalf("hosts: %+v", ov)
	}
	first, _ := ty.Fields("HostSummary", hosts[0])
	if first["name"] != "alpha" || ty.EnumName(first["state"]) != "pending" {
		t.Fatalf("first host: %+v", first)
	}
	counts, _ := ov["hostCounts"].(cbor.Map)
	if len(counts) != 1 || counts[0].Key != "pending" || counts[0].Value != uint64(2) {
		t.Fatalf("counts: %+v", ov["hostCounts"])
	}
	if len(sval.List(ov, "running")) != 1 {
		t.Fatalf("running: %+v", ov["running"])
	}
	id, _ := first["id"].(value.UUID)
	page, err := ada.Call(e.Ctx, console.Name, "Console.hostPage", id)
	if err != nil {
		t.Fatal(err)
	}
	hp, _ := ty.Fields("HostPage", page)
	if ty.EnumName(hp["level"]) != "manage" {
		t.Fatalf("host page: %+v", hp)
	}
	if _, err := ada.Call(e.Ctx, console.Name, "Console.hostPage", value.UUID{1}); err == nil {
		t.Fatal("the page of a missing host")
	}

	// A member sees the facet (desired.go grants group:member use), and
	// only their own jobs.
	mo := e.Client(testenv.MemberToken)
	e.Eventually("a member sees rookery.console", func() bool { return testenv.Sees(mo, console.Name) })
	out, err = mo.Call(e.Ctx, console.Name, "Console.overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ov, _ := ty.Fields("Overview", out); len(sval.List(ov, "running")) != 0 {
		t.Fatalf("a member sees others' jobs: %+v", ov["running"])
	}
}
