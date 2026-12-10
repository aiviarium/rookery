package serverfacet_test

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/facet"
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
