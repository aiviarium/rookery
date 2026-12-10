package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machines/store"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

// TestAPreLifecycleFailureReadsAsFailed: a machine stored before the
// lifecycle existed, as running with a host and the problem of a failed
// host join, is read as failed and retryable, and stays so on every read.
func TestAPreLifecycleFailureReadsAsFailed(t *testing.T) {
	ctx := context.Background()
	p := storetest.New(t)
	s := store.Store{P: p}
	host := [16]byte{1}
	old := store.Machine{ID: store.NewID(), Name: "old-failed", Provisioner: "host.01.prov.docker.container",
		Host: &host, State: machine.StateRunning, CreatedAt: time.Now().UTC().Truncate(time.Millisecond),
		Problem: &store.Problem{Status: 13, Message: "rookery host join exited 1"}}
	if err := s.Put(ctx, old); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := s.Get(ctx, old.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Lifecycle != store.Failed || got.FailedWork != store.Create {
			t.Fatalf("an old failed machine reads as %q/%q", got.Lifecycle, got.FailedWork)
		}
		if st, pr := store.Standing(ctx, p, got); st != store.Failed || pr == nil || pr.Message != old.Problem.Message {
			t.Fatalf("it stands as %q with %+v", st, pr)
		}
		if store.RetryWork(got) != store.CreateKind {
			t.Fatalf("its retry is %q", store.RetryWork(got))
		}
	}
	all, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Lifecycle != store.Failed {
		t.Fatalf("a list reads it as %+v", all)
	}
}

// TestALaterFailureIsNotBackfilled: a power or other failure since the
// lifecycle carries a fix and a retryable flag, and is not read as failed
// when the machine still runs.
func TestALaterFailureIsNotBackfilled(t *testing.T) {
	ctx := context.Background()
	s := store.Store{P: storetest.New(t)}
	host := [16]byte{2}
	later := store.Machine{ID: store.NewID(), Name: "running", Provisioner: "host.02.prov.docker.container",
		Host: &host, State: machine.StateRunning, CreatedAt: time.Now().UTC().Truncate(time.Millisecond),
		Problem: &store.Problem{Status: 14, Reason: "machine.power_failed", Message: "could not stop", Fix: "try again", Retryable: true}}
	if err := s.Put(ctx, later); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, later.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Lifecycle != "" || got.FailedWork != "" {
		t.Fatalf("a later failure reads as %q/%q", got.Lifecycle, got.FailedWork)
	}
	if st, _ := store.Standing(ctx, s.P, got); st != machine.StateRunning {
		t.Fatalf("it stands as %q", st)
	}
}
