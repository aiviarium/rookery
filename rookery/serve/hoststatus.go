package serve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hosts"
)

// HostStatusKind is the job that records when each host's node was last
// connected at the hub, so a host's lastSeenAt outlives a restart of
// Rookery and of the hub. The leader enqueues one per interval, keyed by
// the interval, so servers that overlap during a handover do not double
// it, and the run holds the lease of the same name.
const HostStatusKind = "hosts.status"

// DefaultHostStatusEvery is how often the job runs.
const DefaultHostStatusEvery = time.Minute

func (s *Server) statusEvery() time.Duration {
	if s.o.HostStatusEvery > 0 {
		return s.o.HostStatusEvery
	}
	return DefaultHostStatusEvery
}

// scheduleHostStatus enqueues the job at once and then every interval,
// while leading.
func (s *Server) scheduleHostStatus(ctx context.Context) {
	every := s.statusEvery()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		bucket := time.Now().UnixNano() / int64(every)
		_, err := s.o.Platform.Jobs().Enqueue(ctx, api.NewJob{Kind: HostStatusKind, CreatedBy: api.System.Principal,
			IdempotencyKey: HostStatusKind + "/" + strconv.FormatInt(bucket, 10), MaxAttempts: 3})
		if err != nil && ctx.Err() == nil {
			s.log.Warn("cannot enqueue the host status job", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// hostStatus is the job's handler.
func (s *Server) hostStatus(ctx context.Context, run api.JobRun) (api.Value, error) {
	c := s.controller()
	if c == nil {
		return nil, api.Fail(14, "rookery.not_leading", "this server does not hold the hub link")
	}
	holder := s.instance
	l, err := s.o.Platform.Leases().Acquire(ctx, HostStatusKind, holder, time.Minute)
	if errors.Is(err, api.ErrConflict) {
		_ = run.Log(ctx, api.LogLine{Level: api.LogInfo, Text: "another server records host status now"})
		return map[string]any{"skipped": true}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = s.o.Platform.Leases().Release(context.WithoutCancel(ctx), HostStatusKind, holder, l.Fence) }()

	now := time.Now().UTC()
	seen := map[[16]byte]time.Time{}
	total, connected := 0, 0
	q := api.HostQuery{Limit: 1000}
	for {
		page, err := s.o.Platform.Hosts().List(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, h := range page.Hosts {
			total++
			state, last, ok := c.Node(hosts.NodeID(h.ID))
			switch {
			case !ok:
			case state == "connected":
				connected++
				seen[h.ID] = now
			case !last.IsZero():
				seen[h.ID] = last.UTC()
			}
		}
		if page.Next == "" {
			break
		}
		q.After = page.Next
	}
	changed, err := s.o.Platform.Hosts().Seen(ctx, seen)
	if err != nil {
		return nil, err
	}
	_ = run.Log(ctx, api.LogLine{Level: api.LogInfo, Text: fmt.Sprintf("%d hosts, %d connected, %d last-seen times moved on", total, connected, changed)})
	return map[string]any{"hosts": int64(total), "connected": int64(connected), "updated": int64(changed)}, nil
}

func newInstance() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "serve-" + hex.EncodeToString(b[:])
}
