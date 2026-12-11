package serverfacet_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serverfacet"
	"github.com/aiviarium/rookery/rookery/store/storetest"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// fakeRestorer stands in for the upgrade unit, recording what rookery
// serve asks it to restore.
type fakeRestorer struct {
	asked upgrade.Request
}

func (f *fakeRestorer) Installed() bool { return true }

func (f *fakeRestorer) Ask(r upgrade.Request) error {
	f.asked = r
	return nil
}

func (f *fakeRestorer) State() (*upgrade.State, error) {
	return &upgrade.State{ID: f.asked.ID, State: upgrade.Done, To: "backup " + f.asked.Backup}, nil
}

func (f *fakeRestorer) Lines(int64) ([]upgrade.Line, int64, error) { return nil, 0, nil }

func (f *fakeRestorer) Withdraw() {}

// fakeRun is a job run that keeps nothing.
type fakeRun struct{ job rk.Job }

func (r fakeRun) Job() rk.Job                                 { return r.job }
func (r fakeRun) Log(context.Context, ...rk.LogLine) error    { return nil }
func (r fakeRun) Progress(context.Context, rk.Progress) error { return nil }
func (r fakeRun) Step(context.Context, rk.Step) error         { return nil }

// The restore here a move uses keeps this machine's address, where a
// plain restore does not, and restore_backup asks for either, forced or
// not.
func TestRestoresPassKeepAddressAndForce(t *testing.T) {
	e := testenv.New(t)
	st := storetest.New(t)
	dir := t.TempDir()
	const name = "rookery-backup-20260101T000000Z.tar.gz"
	put(t, filepath.Join(dir, "backups", name), "archive")
	l := upgrade.Layout{Dir: filepath.Join(dir, "upgrade"), RequestDir: filepath.Join(dir, "upgrade", "request"), UnitDir: filepath.Join(dir, "units")}
	put(t, filepath.Join(l.UnitDir, install.UpgradePath), "")
	var who testenv.Actor
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}})
	fake := &fakeRestorer{}
	d := facet.Deps{State: st, Caller: who.Get, Backup: &facet.Backup{BackupsDir: filepath.Join(dir, "backups")},
		Upgrade: &upgrade.Channel{L: l}, Restore: fake}
	f, err := serverfacet.Build(d)
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)
	ty := testenv.Types(c, serverfacet.Name)
	var handler rk.JobHandler
	for _, j := range serverfacet.Jobs(d) {
		if j.Kind == serverfacet.RestoreKind {
			handler = j.Handler
		}
	}
	if handler == nil {
		t.Fatal("the restore job is not registered")
	}
	input := func(keep, force bool) any {
		in, err := ty.Struct("RestoreBackup", map[string]any{"name": name, "keepAddress": keep, "force": force})
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	for _, tc := range []struct {
		method      string
		in          any
		keep, force bool
	}{{"Server.restoreBackup", input(false, false), false, false}, {"Server.restoreBackup", input(true, false), true, false}, {"Server.restoreBackup", input(true, true), true, true}} {
		res, err := c.Call(e.Ctx, serverfacet.Name, tc.method, tc.in)
		if err != nil {
			t.Fatalf("%s: %v", tc.method, err)
		}
		ref, err := ty.Fields("JobRef", res)
		if err != nil {
			t.Fatal(err)
		}
		id, ok := ref["id"].(value.UUID)
		if !ok {
			t.Fatalf("%s answered no job id", tc.method)
		}
		job, err := st.Jobs().Get(e.Ctx, [16]byte(id))
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := job.Params["keepAddress"].(bool); got != tc.keep {
			t.Fatalf("%s enqueued keepAddress %v", tc.method, got)
		}
		fake.asked = upgrade.Request{}
		if _, err := handler.Run(e.Ctx, fakeRun{job: job}); err != nil {
			t.Fatalf("%s job: %v", tc.method, err)
		}
		if fake.asked.Action != upgrade.ActionRestore || fake.asked.Backup != name || fake.asked.KeepAddress != tc.keep || fake.asked.Force != tc.force {
			t.Fatalf("%s asked for %+v", tc.method, fake.asked)
		}
	}
}
