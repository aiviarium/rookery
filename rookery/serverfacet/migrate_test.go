package serverfacet_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/migrateidentity"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serverfacet"
	"github.com/aiviarium/rookery/rookery/state/statetest"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// unit stands in for the upgrade unit: it takes a request and ends in the
// state it is given.
type unit struct {
	fakeRestorer
	end, msg string
}

func (u *unit) State() (*upgrade.State, error) {
	return &upgrade.State{ID: u.asked.ID, State: u.end, Message: u.msg}, nil
}

// mover is the part of the move that serve does.
type mover struct {
	by    string
	calls int
	res   rk.Values
	err   error
}

func (m *mover) Migrate(_ context.Context, by string, _ func(level, text string)) (rk.Values, error) {
	m.by, m.calls = by, m.calls+1
	if m.err != nil {
		return nil, m.err
	}
	return m.res, nil
}

// rig is the server facet over an upgrade unit that is installed, with a
// fake unit and mover.
type rig struct {
	t       *testing.T
	e       *testenv.Env
	n       *node.Node
	d       facet.Deps
	handler rk.JobHandler
}

func newRig(t *testing.T, u facet.Restorer, mv facet.IdentityMover, stack bool) *rig {
	t.Helper()
	e := testenv.New(t)
	dir := t.TempDir()
	l := upgrade.Layout{Dir: filepath.Join(dir, "upgrade"), RequestDir: filepath.Join(dir, "upgrade", "request"), UnitDir: filepath.Join(dir, "units")}
	put(t, filepath.Join(l.UnitDir, install.UpgradePath), "")
	var who testenv.Actor
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}})
	d := facet.Deps{State: statetest.New(t), Caller: who.Get, Upgrade: &upgrade.Channel{L: l}, Restore: u, IdentityStack: stack}
	if mv != nil {
		d.IdentityMove = mv
	}
	f, err := serverfacet.Build(d)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, e: e, n: e.Direct(f), d: d}
	for _, j := range serverfacet.Jobs(d) {
		if j.Kind == serverfacet.MigrateIdentityKind {
			r.handler = j.Handler
		}
	}
	if r.handler == nil {
		t.Fatal("the migrate-identity job is not registered")
	}
	return r
}

// migrate calls Server.migrateIdentity and answers the job it enqueued.
func (r *rig) migrate(remove bool) (rk.Job, error) {
	r.t.Helper()
	ty := testenv.Types(r.n, serverfacet.Name)
	res, err := r.n.Call(r.e.Ctx, serverfacet.Name, "Server.migrateIdentity", ty.MustStruct("MigrateIdentity", map[string]any{"removeStack": remove}))
	if err != nil {
		return rk.Job{}, err
	}
	ref, err := ty.Fields("JobRef", res)
	if err != nil {
		r.t.Fatal(err)
	}
	id, ok := ref["id"].(value.UUID)
	if !ok {
		r.t.Fatal("the call answered no job id")
	}
	job, err := r.d.State.Jobs().Get(r.e.Ctx, [16]byte(id))
	if err != nil {
		r.t.Fatal(err)
	}
	if job.Kind != serverfacet.MigrateIdentityKind {
		r.t.Fatalf("the job is %s", job.Kind)
	}
	return job, nil
}

func reason(err error) string {
	var fe *rk.FailureError
	if errors.As(err, &fe) {
		return fe.Failure.Reason
	}
	return ""
}

// The move asks for a job only on a server that keeps a stack, or to remove
// one, and its job imports first and has the unit switch the server on the
// import's answer.
func TestMigrateIdentityJob(t *testing.T) {
	u := &unit{end: upgrade.Restarting}
	mv := &mover{res: rk.Values{"imported": int64(2)}}
	r := newRig(t, u, mv, true)
	job, err := r.migrate(false)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := job.Params["removeStack"].(bool); got {
		t.Fatal("the job removes the stack")
	}
	res, err := r.handler.Run(r.e.Ctx, fakeRun{job: job})
	if err != nil {
		t.Fatal(err)
	}
	if mv.by != testenv.AdminPrincipal || mv.calls != 1 {
		t.Fatalf("the mover was called %d times by %q", mv.calls, mv.by)
	}
	if u.asked.Action != upgrade.ActionMigrateIdentity || u.asked.By != testenv.AdminPrincipal {
		t.Fatalf("the unit was asked %+v", u.asked)
	}
	values, ok := res.(rk.Values)
	if !ok || values["imported"] != int64(2) || values["state"] != upgrade.Restarting {
		t.Fatalf("the result: %#v", res)
	}
}

// The stopped stack is removed on a second ask, which imports nothing.
func TestMigrateIdentityRemovesTheStack(t *testing.T) {
	u := &unit{end: upgrade.Done}
	mv := &mover{}
	r := newRig(t, u, mv, false)
	job, err := r.migrate(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.handler.Run(r.e.Ctx, fakeRun{job: job}); err != nil {
		t.Fatal(err)
	}
	if mv.calls != 0 || u.asked.Action != upgrade.ActionRemoveIdentityStack {
		t.Fatalf("the mover was called %d times; the unit was asked %+v", mv.calls, u.asked)
	}
}

// A server without a stack has nothing to move.
func TestMigrateIdentityWithoutAStack(t *testing.T) {
	r := newRig(t, &unit{end: upgrade.Done}, nil, false)
	if _, err := r.migrate(false); code(err) != status.FailedPrecondition {
		t.Fatalf("error: %v (code %d)", err, code(err))
	}
}

// What the import finds wrong is the job's failure, and the unit is not
// asked.
func TestMigrateIdentityFailures(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		reason string
	}{
		"problems":   {migrateidentity.Problems{{What: "the login is taken", Fix: "rename"}}, "server.migrate_preflight"},
		"the import": {errors.New("the store is gone"), "server.migrate_import"},
	} {
		t.Run(name, func(t *testing.T) {
			u := &unit{end: upgrade.Restarting}
			r := newRig(t, u, &mover{err: c.err}, true)
			job, err := r.migrate(false)
			if err != nil {
				t.Fatal(err)
			}
			_, err = r.handler.Run(r.e.Ctx, fakeRun{job: job})
			if got := reason(err); got != c.reason {
				t.Fatalf("the failure: %v (reason %q)", err, got)
			}
			if u.asked.ID != "" {
				t.Fatalf("the unit was asked %+v", u.asked)
			}
		})
	}
}

// A switch the unit rolls back or fails is the job's failure, with the
// unit's own message.
func TestMigrateIdentityUnitFails(t *testing.T) {
	for _, end := range []string{upgrade.RolledBack, upgrade.Failed} {
		t.Run(end, func(t *testing.T) {
			u := &unit{end: end, msg: "the unit says so"}
			r := newRig(t, u, &mover{res: rk.Values{}}, true)
			job, err := r.migrate(false)
			if err != nil {
				t.Fatal(err)
			}
			_, err = r.handler.Run(r.e.Ctx, fakeRun{job: job})
			if reason(err) != "server.migrate_"+end || err.Error() != "the unit says so" {
				t.Fatalf("the failure: %v (reason %q)", err, reason(err))
			}
		})
	}
}

// Server.status names a stack that is still kept.
func TestStatusNamesTheIdentityStack(t *testing.T) {
	for _, stack := range []bool{false, true} {
		r := newRig(t, &unit{end: upgrade.Done}, &mover{}, stack)
		info, err := call(t, r.e, r.n, "Server.status", nil)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := info["identityStack"].(bool)
		if got != stack {
			t.Fatalf("identityStack %v for a server that keeps one: %v", got, stack)
		}
	}
}
