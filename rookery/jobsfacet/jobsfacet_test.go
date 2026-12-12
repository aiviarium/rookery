package jobsfacet_test

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/jobsfacet"
	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

func TestImplementsInterface(t *testing.T) {
	f, err := jobsfacet.Build(facet.Deps{State: storetest.New(t),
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

// A job's steps come with get and watch, after the first state and as they
// change, and not with list; a log line names its step.
func TestJobStepsSeen(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	reported, more, moreDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	o.State.Jobs().Handle("test.steps", rk.JobHandlerFunc(func(ctx context.Context, run rk.JobRun) (rk.Value, error) {
		at := time.Now().UTC()
		_ = run.Step(ctx, rk.Step{ID: "connect", Name: "Connect", State: rk.StepRunning, StartedAt: &at})
		_ = run.Log(ctx, rk.LogLine{Text: "in connect", Step: "connect"})
		_ = run.Step(ctx, rk.Step{ID: "connect", Name: "Connect", State: rk.StepSucceeded, StartedAt: &at, EndedAt: &at})
		_ = run.Log(ctx, rk.LogLine{Text: "still in connect", Step: "connect"})
		close(reported)
		<-more
		_ = run.Step(ctx, rk.Step{ID: "play:a", Name: "a", State: rk.StepRunning})
		close(moreDone)
		<-ctx.Done()
		return nil, ctx.Err()
	}), rk.HandlerOptions{MaxAttempts: 1})
	e.Serve(o, true)
	p := o.State
	ctx := e.Ctx
	j, err := p.Jobs().Enqueue(ctx, rk.NewJob{Kind: "test.steps", CreatedBy: testenv.AdminPrincipal})
	if err != nil {
		t.Fatal(err)
	}
	<-reported
	ada := e.Client(testenv.AdminToken)
	e.Eventually("an admin sees rookery.jobs", func() bool { return testenv.Sees(ada, "rookery.jobs") })
	jt := testenv.Types(ada, "rookery.jobs")
	cc, err := ada.Open(ctx, "rookery.jobs", "Jobs.watch", jt.MustStruct("WatchJob", map[string]any{"id": value.UUID(j.ID), "log": true}), nil)
	if err != nil {
		t.Fatal(err)
	}
	// The first state, then every step the attempt has.
	ev, err := cc.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	variant, v := jt.Variant("JobEvent", ev)
	jf, _ := jt.Fields("Job", v)
	if variant != "state" || len(sval.List(jf, "steps")) != 1 {
		t.Fatalf("the first event: %s %v", variant, jf)
	}
	ev, err = cc.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if variant, v = jt.Variant("JobEvent", ev); variant != "step" {
		t.Fatalf("after the state: %s", variant)
	}
	if sf, _ := jt.Fields("Step", v); sval.String(sf, "id") != "connect" || jt.EnumName(sf["state"]) != "succeeded" {
		t.Fatalf("the step: %v", sf)
	}
	// The log line that belongs to it.
	ev, err = cc.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if variant, v = jt.Variant("JobEvent", ev); variant != "log" {
		t.Fatalf("after the step: %s", variant)
	}
	if lf, _ := jt.Fields("LogItem", v); sval.String(lf, "text") != "in connect" || sval.String(lf, "step") != "connect" {
		t.Fatalf("the log line: %v", lf)
	}
	// Another line does not send the step again: it did not change.
	ev, err = cc.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if variant, v = jt.Variant("JobEvent", ev); variant != "log" {
		t.Fatalf("after the first log line: %s", variant)
	}
	if lf, _ := jt.Fields("LogItem", v); sval.String(lf, "text") != "still in connect" {
		t.Fatalf("the second log line: %v", lf)
	}
	// A step set later is sent as it changes.
	close(more)
	for {
		ev, err = cc.Recv(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if variant, v = jt.Variant("JobEvent", ev); variant == "step" {
			if sf, _ := jt.Fields("Step", v); sval.String(sf, "id") == "play:a" {
				break
			}
		}
	}
	<-moreDone
	if _, err := e.Call(ada, "rookery.jobs", "Jobs.cancel", func(*sval.Types) any { return value.UUID(j.ID) }); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := cc.Recv(ctx); err != nil {
			break
		}
	}
	got, err := p.Jobs().Get(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Steps) != 2 || got.Steps[0].ID != "connect" || got.Steps[1].ID != "play:a" {
		t.Fatalf("get's steps: %+v", got.Steps)
	}
	// List leaves them out.
	out, err := e.Call(ada, "rookery.jobs", "Jobs.list", func(ty *sval.Types) any {
		return ty.MustStruct("JobQuery", map[string]any{"kinds": []any{}, "states": []any{}, "limit": uint64(100)})
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err := jt.Fields("JobPage", out)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range sval.List(page, "jobs") {
		lf, _ := jt.Fields("Job", x)
		if lf["id"] == value.UUID(j.ID) && len(sval.List(lf, "steps")) != 0 {
			t.Fatalf("list's steps: %v", lf["steps"])
		}
	}
}

// Leases are fenced locks in the caller's namespace: another's name is
// refused, a held lease isn't taken, and only its holder renews or
// releases it (rookery.platform.jobs.rookery_jobs_leases_methods).
func TestLeases(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	e.Serve(e.ServeOptions(), true)
	ada, mo := e.Client(testenv.AdminToken), e.Client(testenv.MemberToken)
	e.Eventually("a member sees rookery.jobs", func() bool { return testenv.Sees(mo, "rookery.jobs") })
	name := api.UserNamespace(testenv.MemberPrincipal) + ".lock"
	req := func(name, holder string) func(t *sval.Types) any {
		return func(t *sval.Types) any {
			return t.MustStruct("LeaseRequest", map[string]any{"name": name, "holder": holder, "ttlMs": uint64(5000)})
		}
	}
	out, err := e.Call(mo, "rookery.jobs", "Leases.acquire", req(name, "a"))
	if err != nil {
		t.Fatal(err)
	}
	lease, err := testenv.Types(mo, "rookery.jobs").Fields("Lease", out)
	if err != nil {
		t.Fatal(err)
	}
	fence := lease["fence"]
	if _, err := e.Call(mo, "rookery.jobs", "Leases.acquire", req("host.0a.lock", "a")); code(err) != status.PermissionDenied {
		t.Fatalf("a lease in another's namespace: %v", err)
	}
	if _, err := e.Call(ada, "rookery.jobs", "Leases.acquire", req(name, "b")); code(err) != status.Aborted {
		t.Fatalf("a held lease: %v", err)
	}
	renew := func(t *sval.Types) any {
		return t.MustStruct("LeaseRenew", map[string]any{"name": name, "fence": fence, "ttlMs": uint64(5000)})
	}
	if _, err := e.Call(ada, "rookery.jobs", "Leases.renew", renew); code(err) != status.Aborted {
		t.Fatalf("renewing another's lease: %v", err)
	}
	if _, err := e.Call(mo, "rookery.jobs", "Leases.renew", renew); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Call(mo, "rookery.jobs", "Leases.release", func(t *sval.Types) any {
		return t.MustStruct("LeaseRelease", map[string]any{"name": name, "fence": fence})
	}); err != nil {
		t.Fatal(err)
	}
	st, err := e.Call(mo, "rookery.jobs", "Leases.inspect", func(*sval.Types) any { return name })
	if err != nil {
		t.Fatal(err)
	}
	if m, err := testenv.Types(mo, "rookery.jobs").Fields("LeaseState", st); err != nil || m["lease"] != nil {
		t.Fatalf("a released lease is held: %v %v", m, err)
	}
}

// A project is one queue, restricted before paging. The links say which
// resources to include, and the grants say which jobs a person may see.
func TestProjectJobs(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	e.WithPlatform(&o)
	e.Serve(o, true)
	ctx := e.Ctx
	mo, ada := e.Client(testenv.MemberToken), e.Client(testenv.AdminToken)
	e.Eventually("spaces and jobs", func() bool {
		return testenv.Sees(mo, "rookery.spaces") && testenv.Sees(ada, "rookery.spaces") && testenv.Sees(mo, jobsfacet.Name)
	})
	space := func(n *node.Node, name string) value.UUID {
		t.Helper()
		out, err := e.Call(n, "rookery.spaces", "Spaces.create", func(ty *sval.Types) any {
			return ty.MustStruct("CreateSpace", map[string]any{"kind": "project", "name": name})
		})
		if err != nil {
			t.Fatal(err)
		}
		s, _ := testenv.Types(n, "rookery.spaces").Fields("SpaceInfo", out)
		return s["id"].(value.UUID)
	}
	hidden := space(ada, "Private") // the first person is an administrator
	lab, empty := space(mo, "Lab"), space(mo, "Empty")
	const viewed, other = "host://oak", "machine://birch"
	for _, uri := range []string{viewed, other} {
		if _, err := e.Call(mo, "rookery.spaces", "Spaces.link", func(ty *sval.Types) any {
			return ty.MustStruct("LinkSpace", map[string]any{"space": lab, "uri": uri})
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := o.State.Access().Grant(ctx, rk.ResourceGrant{Resource: viewed, Principal: testenv.MemberPrincipal, Level: rk.LevelView}); err != nil {
		t.Fatal(err)
	}
	add := func(subject, by string) value.UUID {
		t.Helper()
		j, err := o.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: "demo.work", Subject: subject, CreatedBy: by})
		if err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	project := add("space://"+hex.EncodeToString(lab[:]), testenv.MemberPrincipal)
	linked := add(viewed, testenv.AdminPrincipal)
	add(other, testenv.AdminPrincipal)         // linked, but no access to the job
	add("host://ash", testenv.MemberPrincipal) // own, but outside the space
	add("", testenv.MemberPrincipal)
	types := testenv.Types(mo, jobsfacet.Name)
	list := func(space value.UUID, after any) ([]any, any, error) {
		t.Helper()
		out, err := e.Call(mo, jobsfacet.Name, "Jobs.list", func(ty *sval.Types) any {
			return ty.MustStruct("JobQuery", map[string]any{"space": space, "limit": uint64(1), "after": after, "kinds": []any{}, "states": []any{}})
		})
		if err != nil {
			return nil, nil, err
		}
		page, _ := types.Fields("JobPage", out)
		return sval.List(page, "jobs"), page["next"], nil
	}
	page := func(after any, id value.UUID, control bool) any {
		t.Helper()
		jobs, next, err := list(lab, after)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("jobs of lab: %v, %v", jobs, err)
		}
		f, _ := types.Fields("Job", jobs[0])
		if f["id"] != id || f["canControl"] != control {
			t.Fatalf("got %v, want %v with control %v", f, id, control)
		}
		return next
	}
	if n := page(nil, linked, false); n == nil || page(n, project, true) != nil {
		t.Fatal("expected exactly two visible pages")
	}
	if _, err := e.Call(mo, "rookery.spaces", "Spaces.unlink", func(ty *sval.Types) any {
		return ty.MustStruct("UnlinkSpace", map[string]any{"space": lab, "uri": viewed})
	}); err != nil {
		t.Fatal(err)
	}
	if page(nil, project, true) != nil {
		t.Fatal("the unlinked resource is still in the queue")
	}
	if jobs, next, err := list(empty, nil); err != nil || len(jobs) != 0 || next != nil {
		t.Fatalf("jobs of an empty space: %v, %v, %v", jobs, next, err)
	}
	for _, id := range []value.UUID{hidden, {1}} {
		if _, _, err := list(id, nil); code(err) != status.NotFound {
			t.Fatalf("jobs of a hidden or missing space: %v", err)
		}
	}
}

// A watch resumes after the last line. Neither detaching it nor losing
// access may stop the work, or let another line through.
func TestWatchAfterAndRevocation(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	ready := make(chan struct{})
	o.State.Jobs().Handle("test.lines", rk.JobHandlerFunc(func(ctx context.Context, run rk.JobRun) (rk.Value, error) {
		for _, line := range []string{"packing", "checking"} {
			if err := run.Log(ctx, rk.LogLine{Text: line}); err != nil {
				return nil, err
			}
		}
		close(ready)
		<-ctx.Done()
		return nil, ctx.Err()
	}), rk.HandlerOptions{MaxAttempts: 1})
	e.Serve(o, true)
	ctx, cancel := context.WithTimeout(e.Ctx, 15*time.Second)
	defer cancel()
	const subject = "host://oak"
	if _, err := o.State.Access().Grant(ctx, rk.ResourceGrant{Resource: subject, Principal: testenv.MemberPrincipal, Level: rk.LevelView}); err != nil {
		t.Fatal(err)
	}
	j, err := o.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: "test.lines", Subject: subject, CreatedBy: testenv.AdminPrincipal})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	mo := e.Client(testenv.MemberToken)
	e.Eventually("jobs", func() bool { return testenv.Sees(mo, jobsfacet.Name) })
	jt := testenv.Types(mo, jobsfacet.Name)
	watch := func(after uint64) *session.ClientCall {
		t.Helper()
		cc, err := mo.Open(ctx, jobsfacet.Name, "Jobs.watch", jt.MustStruct("WatchJob", map[string]any{"id": value.UUID(j.ID), "log": true, "after": after}), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"state", "log"} {
			ev, err := cc.Recv(ctx)
			if err != nil {
				t.Fatal(err)
			}
			variant, v := jt.Variant("JobEvent", ev)
			if variant != name {
				t.Fatalf("got %s, want %s", variant, name)
			}
			if name == "log" {
				line, _ := jt.Fields("LogItem", v)
				if line["seq"] != after+1 {
					t.Fatalf("after %d: %v", after, line)
				}
			}
		}
		return cc
	}
	_ = watch(0).Cancel(status.Cancelled)
	cc := watch(1)
	if err := o.State.Access().Revoke(ctx, subject, testenv.MemberPrincipal); err != nil {
		t.Fatal(err)
	}
	// Even a quiet job must lose a reader whose grant was revoked.
	if ev, err := cc.Recv(ctx); code(err) != status.NotFound {
		t.Fatalf("after revocation: %v, %v", ev, err)
	}
	if got, err := o.State.Jobs().Get(ctx, j.ID); err != nil || got.CancelRequested || got.State != rk.JobRunning {
		t.Fatalf("the watch changed the work: %v, %v", got.State, err)
	}
}
