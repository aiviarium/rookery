// Package store keeps the machines provisioners made, each with the
// provisioner facet that holds it: what rookery.machines, rookery.hosts and
// rookery.provisioners read. It is all Rookery stores of provisioning.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"time"

	"github.com/aiviarium/rookery/rookery/internal/stored"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Namespace is where machines are stored.
const Namespace = "rookery.machines"

// Machine is a machine's record.
type Machine struct {
	ID   [16]byte `json:"id"`
	Name string   `json:"name"`
	// Provisioner is the facet that holds it.
	Provisioner string             `json:"provisioner"`
	Host        *[16]byte          `json:"host,omitempty"`
	ExternalID  string             `json:"externalId,omitempty"`
	State       string             `json:"state"`
	Address     string             `json:"address,omitempty"`
	Endpoints   []machine.Endpoint `json:"endpoints,omitempty"`
	Arguments   map[string]any     `json:"arguments"`
	CreatedAt   time.Time          `json:"createdAt"`
	CheckedAt   *time.Time         `json:"checkedAt,omitempty"`
	Problem     *Problem           `json:"problem,omitempty"`
	// Lifecycle is where Rookery's own work on it stands: Creating,
	// Removing or Failed, and "" once it is made.
	Lifecycle string `json:"lifecycle,omitempty"`
	// FailedWork is what a failed machine's failed job did: Create or
	// Destroy, which a retry repeats.
	FailedWork string `json:"failedWork,omitempty"`
}

// The lifecycle of a machine, and the work that failed.
const (
	Creating = "creating"
	Removing = "removing"
	Failed   = "failed"

	Create  = "create"
	Destroy = "destroy"
)

// Problem is what went wrong last, as Rookery's error detail.
type Problem struct {
	Status    uint64 `json:"status"`
	Reason    string `json:"reason,omitempty"`
	Message   string `json:"message"`
	Fix       string `json:"fix,omitempty"`
	Retryable bool   `json:"retryable,omitempty"`
}

// ProblemOf is a failure as a problem.
func ProblemOf(f *rk.Failure) *Problem {
	if f == nil {
		return nil
	}
	return &Problem{Status: f.Code, Reason: f.Reason, Message: f.Message, Fix: f.Fix, Retryable: f.Retryable}
}

// Failure is the problem as a failure.
func (p *Problem) Failure() *rk.Failure {
	if p == nil {
		return nil
	}
	return &rk.Failure{Code: p.Status, Reason: p.Reason, Message: p.Message, Fix: p.Fix, Retryable: p.Retryable}
}

// URI is a machine's name for grants.
func URI(id [16]byte) string { return "machine://" + hex.EncodeToString(id[:]) }

// Store keeps machines in the platform's storage.
type Store struct{ P rk.State }

func (s Store) records() stored.Records {
	return stored.Records{Storage: s.P.Storage(), Namespace: Namespace}
}

// opened is a machine as a reader after an upgrade sees it: a machine
// stored before the lifecycle existed, as running with a host and a
// problem that a failed host join left (#202), is failed, with the create
// to retry. A problem since the lifecycle carries a fix or a retryable
// flag, so a power or other later failure stays as it is. Nothing is
// written, so reading it again gives the same.
func opened(m Machine) Machine {
	if m.Lifecycle == "" && m.State == machine.StateRunning && m.Host != nil && m.Problem != nil &&
		m.Problem.Fix == "" && !m.Problem.Retryable {
		m.Lifecycle, m.FailedWork = Failed, Create
	}
	return m
}

// Get is one machine; rk.ErrNotFound when there is none.
func (s Store) Get(ctx context.Context, id [16]byte) (Machine, error) {
	var m Machine
	e, err := s.records().Get(ctx, hex.EncodeToString(id[:]), &m)
	if err == nil && e == nil {
		err = rk.ErrNotFound
	}
	m = opened(m)
	if m.Arguments == nil {
		m.Arguments = map[string]any{}
	}
	return m, err
}

// List is every machine, by name.
func (s Store) List(ctx context.Context) ([]Machine, error) {
	out, err := stored.List[Machine](ctx, s.records(), "")
	for i := range out {
		out[i] = opened(out[i])
		if out[i].Arguments == nil {
			out[i].Arguments = map[string]any{}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return hex.EncodeToString(out[i].ID[:]) < hex.EncodeToString(out[j].ID[:])
	})
	return out, err
}

// Put stores a machine.
func (s Store) Put(ctx context.Context, m Machine) error {
	if m.Arguments == nil {
		m.Arguments = map[string]any{}
	}
	return s.records().Put(ctx, hex.EncodeToString(m.ID[:]), m, nil)
}

// Delete forgets a machine.
func (s Store) Delete(ctx context.Context, id [16]byte) error {
	return s.records().Delete(ctx, hex.EncodeToString(id[:]))
}

// OfHost is the machine of a host, or nil.
func (s Store) OfHost(ctx context.Context, host [16]byte) (*Machine, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Host != nil && *all[i].Host == host {
			return &all[i], nil
		}
	}
	return nil, nil
}

// Held counts the machines of each provisioner facet.
func (s Store) Held(ctx context.Context) (map[string]int, error) {
	all, err := s.List(ctx)
	out := map[string]int{}
	for _, m := range all {
		out[m.Provisioner]++
	}
	return out, err
}

// NewID is a new UUIDv7.
func NewID() [16]byte {
	var u [16]byte
	_, _ = rand.Read(u[:])
	ms := uint64(time.Now().UnixMilli())
	for i := 0; i < 6; i++ {
		u[i] = byte(ms >> (40 - 8*i))
	}
	u[6] = u[6]&0x0f | 0x70
	u[8] = u[8]&0x3f | 0x80
	return u
}

// Job kinds of a machine's lifecycle, as rookery.machines and rookery.hosts
// enqueue them.
const (
	CreateKind  = "machines.create"
	DestroyKind = "machines.destroy"
)

// Interrupted is the problem of a machine whose create or destroy job
// stopped before it finished, such as with the server.
var Interrupted = Problem{Status: 14, Reason: "machine.interrupted", Retryable: true,
	Message: "Rookery stopped before this machine's work finished", Fix: "retry the machine, or remove it"}

// Standing is where a machine stands for its callers, and its problem
// (rookery.machines.lifecycle_from_jobs, failed_state and made_state):
// creating or removing while such a job is queued or runs, failed when
// one failed or stopped before it finished, else the engine's state.
func Standing(ctx context.Context, p rk.State, m Machine) (string, *Problem) {
	page, err := p.Jobs().List(ctx, rk.JobQuery{Subject: URI(m.ID), States: []rk.JobState{rk.JobQueued, rk.JobRunning}, Limit: 1})
	if err == nil && len(page.Jobs) > 0 {
		switch page.Jobs[0].Kind {
		case CreateKind:
			return Creating, nil
		case DestroyKind:
			return Removing, nil
		}
	}
	switch m.Lifecycle {
	case Failed:
		return Failed, m.Problem
	case Creating, Removing:
		pr := m.Problem
		if pr == nil {
			x := Interrupted
			pr = &x
		}
		return Failed, pr
	}
	return m.State, m.Problem
}

// RetryWork is the job kind a retry of a failed machine runs, or "" when
// it has not failed.
func RetryWork(m Machine) string {
	switch {
	case m.Lifecycle == Removing, m.Lifecycle == Failed && m.FailedWork == Destroy:
		return DestroyKind
	case m.Lifecycle == Creating, m.Lifecycle == Failed:
		return CreateKind
	}
	return ""
}
