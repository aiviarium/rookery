package serverfacet_test

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/logring"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serverfacet"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

func TestProblemsAreTheLoggedWarningsForAdmins(t *testing.T) {
	e := testenv.New(t)
	ring := logring.New(10)
	log := slog.New(ring.Handler(slog.NewTextHandler(io.Discard, nil)))
	log.Info("started")
	log.Warn("a host did not answer", "host", "studio", "token", "made-up-token")
	log.Error("the hub link dropped", "err", "connection reset")
	var who testenv.Actor
	f, err := serverfacet.Build(facet.Deps{State: storetest.New(t), Caller: who.Get, Problems: ring})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)

	who.Set(rk.Actor{Principal: testenv.MemberPrincipal, Groups: []string{testenv.MemberGroup}})
	if _, err := c.Call(e.Ctx, serverfacet.Name, "Server.problems", nil); code(err) != status.PermissionDenied {
		t.Fatalf("a member: %v", err)
	}
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}})
	res, err := c.Call(e.Ctx, serverfacet.Name, "Server.problems", nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := testenv.Types(c, serverfacet.Name)
	list := res.([]any)
	if len(list) != 2 {
		t.Fatalf("problems = %v", list)
	}
	first, _ := ts.Fields("ServerProblem", list[0])
	second, _ := ts.Fields("ServerProblem", list[1])
	if first["level"] != "error" || first["message"] != "the hub link dropped" || second["message"] != "a host did not answer" {
		t.Fatalf("problems = %v, %v", first, second)
	}
	attrs := fmt.Sprint(second["attrs"])
	if !strings.Contains(attrs, "studio") || !strings.Contains(attrs, "[redacted]") || strings.Contains(attrs, "made-up-token") {
		t.Fatalf("attrs = %v", attrs)
	}
}

func TestHealthListsWhatIsWrongForAdmins(t *testing.T) {
	e := testenv.New(t)
	st := storetest.New(t)
	ring := logring.New(10)
	log := slog.New(ring.Handler(slog.NewTextHandler(io.Discard, nil)))
	log.Warn("a host did not answer", "host", "studio")
	log.Error("the hub link dropped", "err", "connection reset")
	// A host that was linked once and is not on the hub now.
	seen := time.Now().Add(-time.Hour)
	h, err := st.Hosts().Create(e.Ctx, rk.Host{Name: "studio", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Hosts().Seen(e.Ctx, map[[16]byte]time.Time{h.ID: seen}); err != nil {
		t.Fatal(err)
	}
	var who testenv.Actor
	f, err := serverfacet.Build(facet.Deps{State: st, Caller: who.Get, Problems: ring, Nodes: offline{hosts.NodeID(h.ID)}})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)

	who.Set(rk.Actor{Principal: testenv.MemberPrincipal, Groups: []string{testenv.MemberGroup}})
	if _, err := c.Call(e.Ctx, serverfacet.Name, "Server.health", nil); code(err) != status.PermissionDenied {
		t.Fatalf("a member: %v", err)
	}
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}})
	res, err := c.Call(e.Ctx, serverfacet.Name, "Server.health", nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := testenv.Types(c, serverfacet.Name)
	got, err := ts.Fields("ServerHealth", res)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, x := range got["findings"].([]any) {
		f, _ := ts.Fields("HealthFinding", x)
		lines = append(lines, ts.EnumName(f["level"])+" "+f["subject"].(string)+": "+f["message"].(string))
	}
	// The log's warning is not a finding, its error is.
	want := []string{"error host studio: its rookeryd is offline", "error host studio: quarantined facet host.studio.f2.demo.thing: its interface changed", "error server log: the hub link dropped"}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings = %q, want %q", lines, want)
	}
}

// offline is a hub that holds one host as not linked, with a facet it quarantines.
type offline struct{ id string }

func (o offline) Node(id string) (string, time.Time, bool) {
	return "offline", time.Time{}, id == o.id
}

func (o offline) Quarantined(id string) []hubctl.QuarantinedFacet {
	if id != o.id {
		return nil
	}
	return []hubctl.QuarantinedFacet{{Facet: "host.studio.f2.demo.thing", Reason: "its interface changed"}}
}
