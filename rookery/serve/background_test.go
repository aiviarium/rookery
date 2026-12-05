package serve_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// A server that has not linked to the hub answers hub_unlinked from
// HubNode.
func TestHubNodeBeforeTheLink(t *testing.T) {
	e := testenv.New(t)
	s := serve.New(e.ServeOptions())
	_, err := s.Deps().HubNode()
	var fe *rk.FailureError
	if !errors.As(err, &fe) || fe.Failure.Reason != "rookery.hub_unlinked" || fe.Failure.Code != 14 {
		t.Fatalf("HubNode before the link: %v", err)
	}
}

// Jobs run and the background functions start with no lock to take, and
// the hub link comes up beside them.
func TestJobsAndBackgroundRunWithoutALock(t *testing.T) {
	e := testenv.New(t)
	ran := make(chan struct{})
	started := make(chan struct{})
	o := e.ServeOptions()
	o.State.Jobs().Handle("test.once", rk.JobHandlerFunc(func(context.Context, rk.JobRun) (rk.Value, error) {
		close(ran)
		return nil, nil
	}), rk.HandlerOptions{})
	o.Background = []func(context.Context) error{func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return nil
	}}
	if _, err := o.State.Jobs().Enqueue(e.Ctx, rk.NewJob{Kind: "test.once"}); err != nil {
		t.Fatal(err)
	}
	s, _ := e.Serve(o, true)
	for what, ch := range map[string]chan struct{}{"the job": ran, "the background function": started} {
		select {
		case <-ch:
		case <-time.After(30 * time.Second):
			t.Fatalf("%s did not run", what)
		}
	}
	if st := s.Status(); !st.Linked || !st.Leader || st.Since.IsZero() {
		t.Fatalf("status: %+v", st)
	}
	if _, err := s.Deps().HubNode(); err != nil {
		t.Fatalf("HubNode after the link: %v", err)
	}
}
