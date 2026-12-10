package serverfacet_test

import (
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/migrateidentity"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serverfacet"
	"github.com/aiviarium/rookery/rookery/store/storetest"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// unit stands in for the upgrade unit: it takes a request and ends in the
// state it is given.
type unit struct {
	fakeRestorer
	end, msg string
	// stale makes its state another request's.
	stale bool
}

func (u *unit) State() (*upgrade.State, error) {
	id := u.asked.ID
	if u.stale {
		id = "another"
	}
	return &upgrade.State{ID: id, State: u.end, Message: u.msg}, nil
}

// mover is the part of the move that serve does.
type mover struct {
	by    string
	calls int
	res   rk.Values
	err   error
}

// kept answers the invites a move kept, as MigrationResult does.
func kept() (rk.Values, error) {
	return rk.Values{"invites": []any{}, "imported": int64(2), "file": "/kept.json"}, nil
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
	d := facet.Deps{State: storetest.New(t), Caller: who.Get, Upgrade: &upgrade.Channel{L: l}, Restore: u, IdentityStack: stack, MigrationResult: kept}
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

// failCode is the status code a job's failure carries.
func failCode(err error) uint64 {
	var fe *rk.FailureError
	if errors.As(err, &fe) {
		return fe.Failure.Code
	}
	return 0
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
	u := &unit{end: upgrade.Done}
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
	if u.asked.Action != upgrade.ActionMigrateIdentity || u.asked.By != testenv.AdminPrincipal ||
		u.asked.ID != hex.EncodeToString(job.ID[:]) || u.asked.Job != u.asked.ID {
		t.Fatalf("the unit was asked %+v", u.asked)
	}
	values, ok := res.(rk.Values)
	if !ok || values["imported"] != int64(2) || values["state"] != upgrade.Done {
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
// unit's own message as its cause, and no other attempt takes it up.
func TestMigrateIdentityUnitFails(t *testing.T) {
	for end, want := range map[string]string{upgrade.RolledBack: "migration.rolled_back", upgrade.Failed: "migration.failed"} {
		t.Run(end, func(t *testing.T) {
			u := &unit{end: end, msg: "the unit says so"}
			r := newRig(t, u, &mover{res: rk.Values{}}, true)
			job, err := r.migrate(false)
			if err != nil {
				t.Fatal(err)
			}
			_, err = r.handler.Run(r.e.Ctx, fakeRun{job: job})
			if reason(err) != want || err.Error() != "the unit says so" || failCode(err) != uint64(status.FailedPrecondition) {
				t.Fatalf("the failure: %v (reason %q)", err, reason(err))
			}
		})
	}
}

// The restart of the switch cuts the first attempt off, which is no end of
// the job: the unit is still working when the server stops.
func TestMigrateIdentityRestartLeavesTheJobRunning(t *testing.T) {
	u := &unit{end: upgrade.Restarting}
	r := newRig(t, u, &mover{res: rk.Values{}}, true)
	job, err := r.migrate(false)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(r.e.Ctx, 100*time.Millisecond)
	defer cancel()
	_, err = r.handler.Run(ctx, fakeRun{job: job})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the first attempt ended with %v", err)
	}
}

// The attempt after the restart finishes the job with how the switch came
// out: the invites the move kept when it held, the rollback and its cause
// when it did not.
func TestMigrateIdentityResumesAfterTheRestart(t *testing.T) {
	for name, c := range map[string]struct {
		end, reason string
	}{
		"held":        {upgrade.Done, ""},
		"rolled back": {upgrade.RolledBack, "migration.rolled_back"},
		"failed":      {upgrade.Failed, "migration.failed"},
	} {
		t.Run(name, func(t *testing.T) {
			u := &unit{end: c.end, msg: "the cause"}
			mv := &mover{}
			r := newRig(t, u, mv, true)
			job, err := r.migrate(false)
			if err != nil {
				t.Fatal(err)
			}
			// What the first attempt asked, under the job's id.
			u.asked = upgrade.Request{ID: hex.EncodeToString(job.ID[:])}
			job.Attempt = 2
			res, err := r.handler.Run(r.e.Ctx, fakeRun{job: job})
			if mv.calls != 0 {
				t.Fatalf("the people were imported again: %d calls", mv.calls)
			}
			if c.reason != "" {
				if reason(err) != c.reason || err.Error() != "the cause" {
					t.Fatalf("the failure: %v (reason %q)", err, reason(err))
				}
				return
			}
			values, ok := res.(rk.Values)
			if err != nil || !ok || values["imported"] != int64(2) || values["state"] != upgrade.Done {
				t.Fatalf("the result: %#v, %v", res, err)
			}
		})
	}
}

// A unit that does not take the request ends the first attempt for good: a
// failure the job's other attempts would not take up.
func TestMigrateIdentityUnitNeverStarts(t *testing.T) {
	old := serverfacet.UnitStartTimeout
	serverfacet.UnitStartTimeout = 10 * time.Millisecond
	t.Cleanup(func() { serverfacet.UnitStartTimeout = old })
	u := &unit{end: upgrade.Done}
	r := newRig(t, u, &mover{res: rk.Values{}}, true)
	job, err := r.migrate(false)
	if err != nil {
		t.Fatal(err)
	}
	// The first attempt's request is not the unit's state.
	u.stale = true
	job.Attempt = 1
	_, err = r.handler.Run(r.e.Ctx, fakeRun{job: job})
	if reason(err) != "server.migrate_unit" || failCode(err) != uint64(status.FailedPrecondition) {
		t.Fatalf("the failure: %v (reason %q, code %d)", err, reason(err), failCode(err))
	}
}

// A restart that came before the unit took the request leaves the people
// imported and nothing else, and says so.
func TestMigrateIdentityResumeWithoutTheUnit(t *testing.T) {
	old := serverfacet.UnitStartTimeout
	serverfacet.UnitStartTimeout = 10 * time.Millisecond
	t.Cleanup(func() { serverfacet.UnitStartTimeout = old })
	u := &unit{end: upgrade.Done}
	r := newRig(t, u, &mover{}, true)
	job, err := r.migrate(false)
	if err != nil {
		t.Fatal(err)
	}
	// The unit's state is of another request.
	u.asked = upgrade.Request{ID: "another"}
	job.Attempt = 2
	_, err = r.handler.Run(r.e.Ctx, fakeRun{job: job})
	if reason(err) != "migration.interrupted" || failCode(err) != uint64(status.FailedPrecondition) {
		t.Fatalf("the failure: %v (reason %q)", err, reason(err))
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
