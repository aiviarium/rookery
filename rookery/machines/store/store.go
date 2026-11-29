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

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/internal/stored"
	"github.com/aiviarium/rookery/rookery/machine"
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
}

// Problem is what went wrong last.
type Problem struct {
	Status  uint64 `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message"`
}

// URI is a machine's name for grants.
func URI(id [16]byte) string { return "machine://" + hex.EncodeToString(id[:]) }

// Store keeps machines in the platform's storage.
type Store struct{ P api.Platform }

func (s Store) records() stored.Records {
	return stored.Records{Storage: s.P.Storage(), Namespace: Namespace}
}

// Get is one machine; api.ErrNotFound when there is none.
func (s Store) Get(ctx context.Context, id [16]byte) (Machine, error) {
	var m Machine
	e, err := s.records().Get(ctx, hex.EncodeToString(id[:]), &m)
	if err == nil && e == nil {
		err = api.ErrNotFound
	}
	if m.Arguments == nil {
		m.Arguments = map[string]any{}
	}
	return m, err
}

// List is every machine, by name.
func (s Store) List(ctx context.Context) ([]Machine, error) {
	out, err := stored.List[Machine](ctx, s.records(), "")
	for i := range out {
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
