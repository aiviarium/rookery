package jobsfacet_test

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/jobsfacet"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func TestImplementsInterface(t *testing.T) {
	f, err := jobsfacet.Build(facet.Deps{State: statetest.New(t),
		Caller: func(context.Context, *session.ServerCall) rk.Actor { return rk.System }})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Jobs)
}

func code(err error) status.Code {
	var se *session.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return status.OK
}

// Members see the jobs they made and those on hosts they may view, and no
// others; an administrator sees all.
func TestMembersSeeTheirOwnAndTheirHostsJobs(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	e.Serve(o, true)
	p := o.State
	ctx := e.Ctx
	viewed, err := p.Hosts().Create(ctx, rk.Host{Name: "web-1", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	other, err := p.Hosts().Create(ctx, rk.Host{Name: "web-2", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	vres, ores := facet.HostResource(viewed.ID), facet.HostResource(other.ID)
	if _, err := p.Access().Grant(ctx, rk.ResourceGrant{Resource: vres, Principal: testenv.MemberPrincipal, Level: rk.LevelView}); err != nil {
		t.Fatal(err)
	}
	enqueue := func(kind, subject, by string) rk.Job {
		t.Helper()
		j, err := p.Jobs().Enqueue(ctx, rk.NewJob{Kind: kind, Subject: subject, CreatedBy: by})
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	mine := enqueue("user.mo.mine", "", testenv.MemberPrincipal)
	onViewed := enqueue("demo.viewed", vres, testenv.AdminPrincipal)
	onOther := enqueue("demo.other", ores, testenv.AdminPrincipal)
	bare := enqueue("demo.bare", "", testenv.AdminPrincipal)

	mo, ada := e.Client(testenv.MemberToken), e.Client(testenv.AdminToken)
	e.Eventually("members see rookery.jobs", func() bool { return testenv.Sees(mo, "rookery.jobs") })
	seen := func(n *node.Node) map[[16]byte]bool {
		t.Helper()
		out, err := e.Call(n, "rookery.jobs", "Jobs.list", func(ty *sval.Types) any {
			return ty.MustStruct("JobQuery", map[string]any{"kinds": []any{}, "states": []any{}, "limit": uint64(100)})
		})
		if err != nil {
			t.Fatal(err)
		}
		page, err := testenv.Types(n, "rookery.jobs").Fields("JobPage", out)
		if err != nil {
			t.Fatal(err)
		}
		ids := map[[16]byte]bool{}
		for _, x := range sval.List(page, "jobs") {
			j, err := testenv.Types(n, "rookery.jobs").Fields("Job", x)
			if err != nil {
				t.Fatal(err)
			}
			ids[j["id"].(value.UUID)] = true
		}
		return ids
	}
	got := seen(mo)
	if !got[mine.ID] || !got[onViewed.ID] || got[onOther.ID] || got[bare.ID] {
		t.Fatalf("a member sees %v; want their own and the viewed host's only (%s, %s)", got, hex.EncodeToString(mine.ID[:]), hex.EncodeToString(onViewed.ID[:]))
	}
	all := seen(ada)
	for _, j := range []rk.Job{mine, onViewed, onOther, bare} {
		if !all[j.ID] {
			t.Fatalf("an administrator misses job %s", j.Kind)
		}
	}
	// A job the member may not see is not found, whatever it says.
	_, err = e.Call(mo, "rookery.jobs", "Jobs.get", func(*sval.Types) any { return value.UUID(onOther.ID) })
	if code(err) != status.NotFound {
		t.Fatalf("a job on another host: %v", err)
	}
	if _, err = e.Call(mo, "rookery.jobs", "Jobs.get", func(*sval.Types) any { return value.UUID(onViewed.ID) }); err != nil {
		t.Fatalf("a job on a viewed host: %v", err)
	}
	// Viewing is not managing: only the job's maker or an administrator cancels.
	_, err = e.Call(mo, "rookery.jobs", "Jobs.cancel", func(*sval.Types) any { return value.UUID(onViewed.ID) })
	if code(err) != status.PermissionDenied {
		t.Fatalf("cancel a job on a viewed host: %v", err)
	}
}

// Rookery keeps no leases: every method of the service says so.
func TestLeasesAreUnimplemented(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	e.Serve(e.ServeOptions(), true)
	ada := e.Client(testenv.AdminToken)
	e.Eventually("an admin sees rookery.jobs", func() bool { return testenv.Sees(ada, "rookery.jobs") })
	for _, c := range []struct {
		method string
		in     func(t *sval.Types) any
	}{
		{"Leases.acquire", func(t *sval.Types) any {
			return t.MustStruct("LeaseRequest", map[string]any{"name": "a.b", "holder": "me", "ttlMs": uint64(1000)})
		}},
		{"Leases.renew", func(t *sval.Types) any {
			return t.MustStruct("LeaseRenew", map[string]any{"name": "a.b", "fence": uint64(1), "ttlMs": uint64(1000)})
		}},
		{"Leases.release", func(t *sval.Types) any {
			return t.MustStruct("LeaseRelease", map[string]any{"name": "a.b", "fence": uint64(1)})
		}},
		{"Leases.inspect", func(*sval.Types) any { return "a.b" }},
	} {
		_, err := e.Call(ada, "rookery.jobs", c.method, c.in)
		if code(err) != status.Unimplemented {
			t.Errorf("%s: %v", c.method, err)
		}
	}
}
