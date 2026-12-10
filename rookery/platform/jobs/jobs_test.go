package jobs

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
)

// scriptedQueue is a Queue with one job, enough for Work: its Recover
// requeues a running claim unless the worker that holds it is under the
// keep prefix, as the backends do.
type scriptedQueue struct {
	Queue

	mu        sync.Mutex
	recovers  atomic.Int32
	state     string
	claimedBy string
	fence     uint64
	job       api.Job
	queued    bool

	claimedOnce   sync.Once
	claimedCh     chan struct{}
	recoveredOnce sync.Once
	recoveredCh   chan struct{}

	never chan struct{}
}

func newScriptedQueue() *scriptedQueue {
	return &scriptedQueue{
		state:       "queued",
		job:         api.Job{ID: [16]byte{1}, Kind: "t.once", MaxAttempts: 1},
		claimedCh:   make(chan struct{}),
		recoveredCh: make(chan struct{}),
		never:       make(chan struct{}),
	}
}

func (q *scriptedQueue) Recover(_ context.Context, _, _ []string, keep string, _ api.Failure) ([]api.Job, error) {
	// The second Work loop recovers only once the first has claimed, the
	// order that made it take a live claim for a stopped server's.
	if q.recovers.Add(1) == 1 {
		return nil, nil
	}
	<-q.claimedCh
	q.mu.Lock()
	if q.state == "running" && !strings.HasPrefix(q.claimedBy, keep) {
		q.state, q.claimedBy, q.queued = "queued", "", true
	}
	q.mu.Unlock()
	q.recoveredOnce.Do(func() { close(q.recoveredCh) })
	return nil, nil
}

func (q *scriptedQueue) Reclaim(context.Context, []string, [][16]byte, api.Failure) ([]api.Job, error) {
	return nil, nil
}

func (q *scriptedQueue) Queued(context.Context) <-chan struct{} { return q.never }

func (q *scriptedQueue) Claim(_ context.Context, _ []string, worker string, lease time.Duration) (*api.Claimed, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.state != "queued" {
		return nil, nil
	}
	q.state, q.claimedBy = "running", worker
	q.fence++
	q.job.State, q.job.Attempt = api.JobRunning, q.job.Attempt+1
	q.claimedOnce.Do(func() { close(q.claimedCh) })
	return &api.Claimed{Job: q.job, Fence: q.fence, LeaseUntil: time.Now().Add(lease)}, nil
}

func (q *scriptedQueue) NextReady(context.Context, []string) (time.Time, bool, error) {
	return time.Time{}, false, nil
}

func (q *scriptedQueue) Changed(context.Context, [16]byte) <-chan struct{} { return q.never }

func (q *scriptedQueue) Heartbeat(_ context.Context, _ [16]byte, fence uint64, lease time.Duration) (api.Reported, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if fence != q.fence {
		return api.Reported{}, fmt.Errorf("lost: %w", api.ErrConflict)
	}
	return api.Reported{LeaseUntil: time.Now().Add(lease)}, nil
}

func (q *scriptedQueue) Finish(_ context.Context, _ [16]byte, fence uint64, _ api.Value, _ *api.Failure, _ time.Duration) (api.Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if fence != q.fence {
		return api.Job{}, fmt.Errorf("lost: %w", api.ErrConflict)
	}
	q.state, q.job.State = "succeeded", api.JobSucceeded
	return q.job, nil
}

// TestWorkRecoversStoppedServersOnly checks that a second Work loop of
// one server, starting while the first runs a job, does not recover the
// first's live claim and so start the job twice.
func TestWorkRecoversStoppedServersOnly(t *testing.T) {
	q := newScriptedQueue()
	j := New(q, Options{Concurrency: 2, Lease: 5 * time.Second})
	var starts atomic.Int32
	release := make(chan struct{})
	j.Handle("t.once", api.JobHandlerFunc(func(context.Context, api.JobRun) (api.Value, error) {
		starts.Add(1)
		<-release
		return nil, nil
	}), api.HandlerOptions{MaxAttempts: 1})

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = j.Work(ctx) }()
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			close(release)
			cancel()
			wg.Wait()
		})
	}
	defer stop()

	select {
	case <-q.claimedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("the job was not claimed")
	}
	select {
	case <-q.recoveredCh:
	case <-time.After(5 * time.Second):
		t.Fatal("the second Work loop did not recover")
	}
	q.mu.Lock()
	requeued := q.queued
	q.mu.Unlock()
	if requeued {
		t.Fatal("a Work loop recovered the live claim of a sibling")
	}
	stop()
	if n := starts.Load(); n != 1 {
		t.Fatalf("the job started %d times", n)
	}
}
