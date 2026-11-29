package provisioners

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/machine"
)

// Namespace is where provisioners and resources are stored.
const Namespace = "rookery.provisioners"

// Record is a registered provisioner. Its secrets are in the platform's
// secrets, scope provisioner:<hex>.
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

// SecretScope is where a provisioner's secrets are.
func SecretScope(id [16]byte) string { return "provisioner:" + hex.EncodeToString(id[:]) }

func skey(k string) api.StorageKey {
	return api.StorageKey{Namespace: Namespace, Scope: api.StorageGlobal, Key: k}
}

func (s Store) get(ctx context.Context, k string, v any) (bool, error) {
	e, err := s.P.Storage().Get(ctx, skey(k))
	if err != nil || e == nil {
		return false, err
	}
	m, _ := e.Value.(map[string]any)
	txt, _ := m["json"].(string)
	return true, json.Unmarshal([]byte(txt), v)
}

func (s Store) put(ctx context.Context, k string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.P.Storage().Set(ctx, skey(k), api.Values{"json": string(b)}, nil)
	return err
}

func (s Store) list(ctx context.Context, prefix string, each func(v []byte) error) error {
	after := ""
	for {
		es, next, err := s.P.Storage().List(ctx, api.StorageList{Namespace: Namespace, Scope: api.StorageGlobal, Prefix: prefix, After: after, Limit: 1000})
		if err != nil {
			return err
		}
		for _, e := range es {
			m, _ := e.Value.(map[string]any)
			txt, _ := m["json"].(string)
			if err := each([]byte(txt)); err != nil {
				return err
			}
		}
		if next == "" {
			return nil
		}
		after = next
	}
}

// Get is one provisioner; api.ErrNotFound when it is not registered.
func (s Store) Get(ctx context.Context, id [16]byte) (Record, error) {
	var r Record
	ok, err := s.get(ctx, "p/"+hex.EncodeToString(id[:]), &r)
	if err == nil && !ok {
		err = api.ErrNotFound
	}
	r.Settings = Numbers(r.Settings)
	return r, err
}

// List is every provisioner, by name.
func (s Store) List(ctx context.Context) ([]Record, error) {
	var out []Record
	err := s.list(ctx, "p/", func(b []byte) error {
		var r Record
		if err := json.Unmarshal(b, &r); err != nil {
			return err
		}
		r.Settings = Numbers(r.Settings)
		out = append(out, r)
		return nil
	})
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
	return s.put(ctx, "p/"+hex.EncodeToString(r.ID[:]), r)
}

// Delete forgets a provisioner with its secrets.
func (s Store) Delete(ctx context.Context, id [16]byte) error {
	names, err := s.P.Secrets().List(ctx, SecretScope(id))
	if err != nil {
		return err
	}
	for _, n := range names {
		if err := s.P.Secrets().Delete(ctx, SecretScope(id), n); err != nil && !errors.Is(err, api.ErrNotFound) {
			return err
		}
	}
	_, err = s.P.Storage().Delete(ctx, skey("p/"+hex.EncodeToString(id[:])), nil)
	return err
}

// Config is what a provisioner's calls carry: its settings and secrets.
func (s Store) Config(ctx context.Context, r Record) (machine.Config, error) {
	c := machine.Config{Settings: api.Values{}, Secrets: map[string][]byte{}}
	for k, v := range r.Settings {
		c.Settings[k] = v
	}
	names, err := s.P.Secrets().List(ctx, SecretScope(r.ID))
	if err != nil {
		return c, err
	}
	for _, n := range names {
		v, err := s.P.Secrets().Get(ctx, SecretScope(r.ID), n)
		if err != nil {
			return c, fmt.Errorf("secret %s of %s: %w", n, r.Name, err)
		}
		c.Secrets[n] = v
	}
	return c, nil
}

// SecretNames are the names of a provisioner's secrets that have values.
func (s Store) SecretNames(ctx context.Context, id [16]byte) (map[string]bool, error) {
	names, err := s.P.Secrets().List(ctx, SecretScope(id))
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
	r.Arguments = Numbers(r.Arguments)
	return r, err
}

// Resources is every resource, by name.
func (s Store) Resources(ctx context.Context) ([]Resource, error) {
	var out []Resource
	err := s.list(ctx, "r/", func(b []byte) error {
		var r Resource
		if err := json.Unmarshal(b, &r); err != nil {
			return err
		}
		r.Arguments = Numbers(r.Arguments)
		out = append(out, r)
		return nil
	})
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
	return s.put(ctx, "r/"+hex.EncodeToString(r.ID[:]), r)
}

// DeleteResource forgets a resource.
func (s Store) DeleteResource(ctx context.Context, id [16]byte) error {
	_, err := s.P.Storage().Delete(ctx, skey("r/"+hex.EncodeToString(id[:])), nil)
	return err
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

// Numbers turns the whole numbers JSON decoded as floats back into
// int64, as the values came in.
func Numbers(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	for k, v := range m {
		m[k] = number(v)
	}
	return m
}

func number(v any) any {
	switch x := v.(type) {
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x)
		}
	case []any:
		for i := range x {
			x[i] = number(x[i])
		}
	case map[string]any:
		return Numbers(x)
	}
	return v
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
