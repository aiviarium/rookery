package provisioners

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/internal/stored"
	"github.com/aiviarium/rookery/rookery/machine"
)

// Namespace is where provisioners and resources are stored.
const Namespace = "rookery.provisioners"

// Record is a registered provisioner. Its secrets are in the platform's
// secrets, namespace provisioner:<hex>.
type Record struct {
	ID       [16]byte       `json:"id"`
	Name     string         `json:"name"`
	Type     string         `json:"type"`
	Facet    string         `json:"facet"`
	Node     *[16]byte      `json:"node,omitempty"`
	Settings map[string]any `json:"settings"`
	Health   *Health        `json:"health,omitempty"`
	// Auto is set for one registered for a node's offer.
	Auto      bool      `json:"auto,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// Health is what a provisioner's last check said.
type Health struct {
	State   string    `json:"state"`
	Message string    `json:"message,omitempty"`
	At      time.Time `json:"at"`
}

// Resource is a resource's record.
type Resource struct {
	ID          [16]byte           `json:"id"`
	Name        string             `json:"name"`
	Kind        string             `json:"kind"`
	Provisioner [16]byte           `json:"provisioner"`
	Host        *[16]byte          `json:"host,omitempty"`
	ExternalID  string             `json:"externalId,omitempty"`
	State       string             `json:"state"`
	Address     string             `json:"address,omitempty"`
	Endpoints   []machine.Endpoint `json:"endpoints,omitempty"`
	Arguments   map[string]any     `json:"arguments"`
	Spec        string             `json:"spec,omitempty"`
	Secrets     []Binding          `json:"secrets,omitempty"`
	CreatedAt   time.Time          `json:"createdAt"`
	CheckedAt   *time.Time         `json:"checkedAt,omitempty"`
	Problem     *Problem           `json:"problem,omitempty"`
}

// Binding is a secret a resource is given as a variable.
type Binding struct {
	Secret   string `json:"secret"`
	Variable string `json:"variable"`
}

// Problem is what went wrong last.
type Problem struct {
	Status  uint64 `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message"`
}

// Store keeps provisioners and resources in the platform's storage.
type Store struct{ P api.Platform }

// ProvisionerURI is a provisioner's name for grants.
func ProvisionerURI(id [16]byte) string { return "provisioner://" + hex.EncodeToString(id[:]) }

// ResourceURI is a resource's name for grants.
func ResourceURI(id [16]byte) string { return "resource://" + hex.EncodeToString(id[:]) }

// SecretNamespace is where a provisioner's secrets are.
func SecretNamespace(id [16]byte) string { return "provisioner:" + hex.EncodeToString(id[:]) }

// SecretKey names one of a provisioner's secrets.
func SecretKey(id [16]byte, name string) api.SecretKey {
	return api.SecretKey{Namespace: SecretNamespace(id), Name: name}
}

func (s Store) records() stored.Records {
	return stored.Records{Storage: s.P.Storage(), Namespace: Namespace}
}

func (s Store) get(ctx context.Context, k string, v any) (bool, error) {
	e, err := s.records().Get(ctx, k, v)
	return e != nil, err
}

func (s Store) secretNames(ctx context.Context, id [16]byte) ([]string, error) {
	infos, err := s.P.Secrets().List(ctx, api.SecretQuery{Namespace: SecretNamespace(id), Owners: []string{""}})
	names := make([]string, len(infos))
	for i, in := range infos {
		names[i] = in.Key.Name
	}
	return names, err
}

// Get is one provisioner; api.ErrNotFound when it is not registered.
func (s Store) Get(ctx context.Context, id [16]byte) (Record, error) {
	var r Record
	ok, err := s.get(ctx, "p/"+hex.EncodeToString(id[:]), &r)
	if err == nil && !ok {
		err = api.ErrNotFound
	}
	if r.Settings == nil {
		r.Settings = map[string]any{}
	}
	return r, err
}

// List is every provisioner, by name.
func (s Store) List(ctx context.Context) ([]Record, error) {
	out, err := stored.List[Record](ctx, s.records(), "p/")
	for i := range out {
		if out[i].Settings == nil {
			out[i].Settings = map[string]any{}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// ByName is one provisioner by name.
func (s Store) ByName(ctx context.Context, name string) (Record, error) {
	all, err := s.List(ctx)
	if err != nil {
		return Record{}, err
	}
	for _, r := range all {
		if strings.EqualFold(r.Name, name) {
			return r, nil
		}
	}
	return Record{}, api.ErrNotFound
}

// Put stores a provisioner.
func (s Store) Put(ctx context.Context, r Record) error {
	if r.Settings == nil {
		r.Settings = map[string]any{}
	}
	return s.records().Put(ctx, "p/"+hex.EncodeToString(r.ID[:]), r, nil)
}

// Delete forgets a provisioner with its secrets.
func (s Store) Delete(ctx context.Context, id [16]byte) error {
	names, err := s.secretNames(ctx, id)
	if err != nil {
		return err
	}
	for _, n := range names {
		if _, err := s.P.Secrets().Delete(ctx, SecretKey(id, n)); err != nil {
			return err
		}
	}
	return s.records().Delete(ctx, "p/"+hex.EncodeToString(id[:]))
}

// Config is what a provisioner's calls carry: its settings and secrets.
func (s Store) Config(ctx context.Context, r Record) (machine.Config, error) {
	c := machine.Config{Settings: api.Values{}, Secrets: map[string][]byte{}}
	for k, v := range r.Settings {
		c.Settings[k] = v
	}
	names, err := s.secretNames(ctx, r.ID)
	if err != nil {
		return c, err
	}
	for _, n := range names {
		v, err := s.P.Secrets().Get(ctx, SecretKey(r.ID, n))
		if err != nil {
			return c, fmt.Errorf("secret %s of %s: %w", n, r.Name, err)
		}
		c.Secrets[n] = v
	}
	return c, nil
}

// SecretNames are the names of a provisioner's secrets that have values.
func (s Store) SecretNames(ctx context.Context, id [16]byte) (map[string]bool, error) {
	names, err := s.secretNames(ctx, id)
	out := map[string]bool{}
	for _, n := range names {
		out[n] = true
	}
	return out, err
}

// GetResource is one resource; api.ErrNotFound when there is none.
func (s Store) GetResource(ctx context.Context, id [16]byte) (Resource, error) {
	var r Resource
	ok, err := s.get(ctx, "r/"+hex.EncodeToString(id[:]), &r)
	if err == nil && !ok {
		err = api.ErrNotFound
	}
	if r.Arguments == nil {
		r.Arguments = map[string]any{}
	}
	return r, err
}

// Resources is every resource, by name.
func (s Store) Resources(ctx context.Context) ([]Resource, error) {
	out, err := stored.List[Resource](ctx, s.records(), "r/")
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

// PutResource stores a resource.
func (s Store) PutResource(ctx context.Context, r Resource) error {
	if r.Arguments == nil {
		r.Arguments = map[string]any{}
	}
	return s.records().Put(ctx, "r/"+hex.EncodeToString(r.ID[:]), r, nil)
}

// DeleteResource forgets a resource.
func (s Store) DeleteResource(ctx context.Context, id [16]byte) error {
	return s.records().Delete(ctx, "r/"+hex.EncodeToString(id[:]))
}

// Held counts the resources of each provisioner.
func (s Store) Held(ctx context.Context) (map[[16]byte]int, error) {
	rs, err := s.Resources(ctx)
	out := map[[16]byte]int{}
	for _, r := range rs {
		out[r.Provisioner]++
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
