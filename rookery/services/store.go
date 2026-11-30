package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/internal/stored"
)

// Namespace is where services, their revisions and volumes' records are
// stored.
const Namespace = "rookery.services"

// Service is a service's record.
type Service struct {
	ID        [16]byte  `json:"id"`
	Name      string    `json:"name"`
	Host      [16]byte  `json:"host"`
	Revision  uint64    `json:"revision"`
	Image     string    `json:"image"`
	Deployed  *Deployed `json:"deployed,omitempty"`
	State     string    `json:"state"`
	Problem   *Failure  `json:"problem,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Deployed is a service's last deploy.
type Deployed struct {
	Revision uint64    `json:"revision"`
	At       time.Time `json:"at"`
	OK       bool      `json:"ok"`
	Job      [16]byte  `json:"job"`
}

// Failure is what went wrong last.
type Failure struct {
	Status  uint64 `json:"status"`
	Message string `json:"message"`
}

// Revision is a service's spec at one revision.
type Revision struct {
	Revision uint64    `json:"revision"`
	Spec     Spec      `json:"spec"`
	At       time.Time `json:"at"`
	By       string    `json:"by"`
	Note     string    `json:"note,omitempty"`
}

// VolumeRecord is what Rookery keeps of a volume it made.
type VolumeRecord struct {
	Host      [16]byte  `json:"host"`
	Name      string    `json:"name"`
	Keep      bool      `json:"keep"`
	Owner     string    `json:"owner,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// States a service can be in, by their names in the interface.
const (
	StateDraft     = "draft"
	StateDeploying = "deploying"
	StateRunning   = "running"
	StateStopped   = "stopped"
	StateDegraded  = "degraded"
	StateFailed    = "failed"
	StateUnknown   = "unknown"
)

// URI is a service's resource for grants: service://<hex>.
func URI(id [16]byte) string { return "service://" + hex.EncodeToString(id[:]) }

// Store keeps services in the platform's storage.
type Store struct{ P api.Platform }

func (s Store) records() stored.Records {
	return stored.Records{Storage: s.P.Storage(), Namespace: Namespace}
}

func svcKey(id [16]byte) string { return "svc/" + hex.EncodeToString(id[:]) }

func revKey(id [16]byte, rev uint64) string {
	return fmt.Sprintf("rev/%s/%016x", hex.EncodeToString(id[:]), rev)
}

func volKey(host [16]byte, name string) string {
	return "vol/" + hex.EncodeToString(host[:]) + "/" + name
}

// Get is a service; api.ErrNotFound when there is none.
func (s Store) Get(ctx context.Context, id [16]byte) (Service, error) {
	var r Service
	_, err := s.get(ctx, id, &r)
	return r, err
}

func (s Store) get(ctx context.Context, id [16]byte, r *Service) (uint64, error) {
	e, err := s.records().Get(ctx, svcKey(id), r)
	if err != nil {
		return 0, err
	}
	if e == nil {
		return 0, api.ErrNotFound
	}
	return e.Revision, nil
}

// List is every service, by name and id.
func (s Store) List(ctx context.Context) ([]Service, error) {
	out, err := stored.List[Service](ctx, s.records(), "svc/")
	sort.Slice(out, func(i, j int) bool { return pageKey(out[i]) < pageKey(out[j]) })
	return out, err
}

func pageKey(r Service) string { return r.Name + "\x00" + hex.EncodeToString(r.ID[:]) }

// Create stores a new service at revision 1.
func (s Store) Create(ctx context.Context, name string, host [16]byte, spec Spec, by string) (Service, Revision, error) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	r := Service{ID: NewID(), Name: name, Host: host, Revision: 1, Image: spec.Image, State: StateDraft, CreatedAt: now, UpdatedAt: now}
	rev := Revision{Revision: 1, Spec: spec.Normalized(), At: now, By: by}
	if err := s.records().Put(ctx, revKey(r.ID, 1), rev, nil); err != nil {
		return r, rev, err
	}
	zero := uint64(0)
	return r, rev, s.records().Put(ctx, svcKey(r.ID), r, &zero)
}

// Update changes a service's record with f, retrying when it changed
// meanwhile.
func (s Store) Update(ctx context.Context, id [16]byte, f func(*Service) error) (Service, error) {
	for range 5 {
		var r Service
		at, err := s.get(ctx, id, &r)
		if err != nil {
			return r, err
		}
		if err := f(&r); err != nil {
			return r, err
		}
		err = s.records().Put(ctx, svcKey(id), r, &at)
		if errors.Is(err, api.ErrConflict) {
			continue
		}
		return r, err
	}
	return Service{}, fmt.Errorf("%w: the service changed meanwhile", api.ErrConflict)
}

// Put stores a new revision made from base; api.ErrConflict when the
// latest revision is not base.
func (s Store) Put(ctx context.Context, id [16]byte, base uint64, spec Spec, by, note string) (Revision, error) {
	var r Service
	at, err := s.get(ctx, id, &r)
	if err != nil {
		return Revision{}, err
	}
	if r.Revision != base {
		return Revision{}, fmt.Errorf("%w: the service is at revision %d, not %d", api.ErrConflict, r.Revision, base)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	rev := Revision{Revision: base + 1, Spec: spec.Normalized(), At: now, By: by, Note: note}
	r.Revision, r.Image, r.UpdatedAt = rev.Revision, spec.Image, now
	if err := s.records().Put(ctx, svcKey(id), r, &at); err != nil {
		if errors.Is(err, api.ErrConflict) {
			return Revision{}, fmt.Errorf("%w: the service changed meanwhile", api.ErrConflict)
		}
		return Revision{}, err
	}
	return rev, s.records().Put(ctx, revKey(id, rev.Revision), rev, nil)
}

// Revision is one revision; api.ErrNotFound when there is none.
func (s Store) Revision(ctx context.Context, id [16]byte, rev uint64) (Revision, error) {
	var r Revision
	e, err := s.records().Get(ctx, revKey(id, rev), &r)
	if err == nil && e == nil {
		err = api.ErrNotFound
	}
	r.Spec = r.Spec.Normalized()
	return r, err
}

// Revisions lists revisions newest first, before a revision (0: all).
func (s Store) Revisions(ctx context.Context, id [16]byte, before uint64, limit int) ([]Revision, error) {
	r, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	top := r.Revision
	if before > 0 && before-1 < top {
		top = before - 1
	}
	var out []Revision
	for rev := top; rev >= 1 && len(out) < limit; rev-- {
		x, err := s.Revision(ctx, id, rev)
		if errors.Is(err, api.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// Forget removes a service and its revisions.
func (s Store) Forget(ctx context.Context, id [16]byte) error {
	r, err := s.Get(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	for rev := uint64(1); rev <= r.Revision; rev++ {
		if err := s.records().Delete(ctx, revKey(id, rev)); err != nil {
			return err
		}
	}
	return s.records().Delete(ctx, svcKey(id))
}

// Volume is a volume's record, or nil.
func (s Store) Volume(ctx context.Context, host [16]byte, name string) (*VolumeRecord, error) {
	var v VolumeRecord
	e, err := s.records().Get(ctx, volKey(host, name), &v)
	if err != nil || e == nil {
		return nil, err
	}
	return &v, nil
}

// Volumes are a host's volumes' records, by name.
func (s Store) Volumes(ctx context.Context, host [16]byte) (map[string]VolumeRecord, error) {
	l, err := stored.List[VolumeRecord](ctx, s.records(), "vol/"+hex.EncodeToString(host[:])+"/")
	out := map[string]VolumeRecord{}
	for _, v := range l {
		out[v.Name] = v
	}
	return out, err
}

// PutVolume stores a volume's record.
func (s Store) PutVolume(ctx context.Context, v VolumeRecord) error {
	return s.records().Put(ctx, volKey(v.Host, v.Name), v, nil)
}

// ForgetVolume removes a volume's record.
func (s Store) ForgetVolume(ctx context.Context, host [16]byte, name string) error {
	return s.records().Delete(ctx, volKey(host, name))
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
