// Package profiles keeps hosts' profiles, with their revisions, and the
// record of each host's last apply, in the platform's storage, and serves
// them as the facet rookery.profiles (interface rookery.profiles@1).
package profiles

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/provision"
)

// Namespace is the storage namespace of profiles and applies.
const Namespace = "rookery.profiles"

// Record is a profile at one revision.
type Record struct {
	Revision uint64            `json:"revision"`
	Profile  provision.Profile `json:"profile"`
	At       time.Time         `json:"at"`
	By       string            `json:"by"`
}

// Applied is the record of a host's last apply that was not a check.
type Applied struct {
	Revision uint64    `json:"revision"`
	At       time.Time `json:"at"`
	OK       bool      `json:"ok"`
	Job      [16]byte  `json:"job"`
	SHA256   string    `json:"sha256"`
}

// Store reads and writes profiles.
type Store struct{ P api.Platform }

func key(kind string, id [16]byte) api.StorageKey {
	return api.StorageKey{Namespace: Namespace, Scope: api.StorageGlobal, Key: kind + "/" + hex.EncodeToString(id[:])}
}

func revKey(id [16]byte, rev uint64) api.StorageKey {
	k := key("rev", id)
	k.Key += fmt.Sprintf("/%016x", rev)
	return k
}

func (s Store) read(ctx context.Context, k api.StorageKey, v any) (*api.Entry, error) {
	e, err := s.P.Storage().Get(ctx, k)
	if err != nil || e == nil {
		return e, err
	}
	m, _ := e.Value.(map[string]any)
	txt, _ := m["json"].(string)
	if err := json.Unmarshal([]byte(txt), v); err != nil {
		return nil, fmt.Errorf("%s: %w", k.Key, err)
	}
	return e, nil
}

func (s Store) write(ctx context.Context, k api.StorageKey, v any, ifRevision *uint64) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.P.Storage().Set(ctx, k, api.Values{"json": string(b)}, ifRevision)
	return err
}

// Current is a host's current profile. A host whose profile was never
// stored has revision 0: its type and nothing else.
func (s Store) Current(ctx context.Context, h api.Host) (Record, error) {
	var r Record
	e, err := s.read(ctx, key("current", h.ID), &r)
	if err != nil {
		return r, err
	}
	if e == nil {
		return Record{Profile: provision.Profile{Type: string(h.Type), Features: []provision.FeatureUse{}, Settings: map[string]any{}}, At: h.CreatedAt}, nil
	}
	return r, nil
}

// Revision is a host's profile at an earlier revision; api.ErrNotFound
// when there is none.
func (s Store) Revision(ctx context.Context, h api.Host, rev uint64) (Record, error) {
	var r Record
	e, err := s.read(ctx, revKey(h.ID, rev), &r)
	if err == nil && e == nil {
		if rev == 0 {
			return s.Current(ctx, h)
		}
		err = api.ErrNotFound
	}
	return r, err
}

// Put stores a new revision made from base; api.ErrConflict when the
// current revision is not base.
func (s Store) Put(ctx context.Context, h api.Host, base uint64, p provision.Profile, by string) (Record, error) {
	var cur Record
	e, err := s.read(ctx, key("current", h.ID), &cur)
	if err != nil {
		return Record{}, err
	}
	var at uint64
	if e != nil {
		at = e.Revision
	}
	if cur.Revision != base {
		return Record{}, fmt.Errorf("%w: the profile is at revision %d, not %d", api.ErrConflict, cur.Revision, base)
	}
	if p.Features == nil {
		p.Features = []provision.FeatureUse{}
	}
	if p.Settings == nil {
		p.Settings = map[string]any{}
	}
	r := Record{Revision: base + 1, Profile: p, At: time.Now().UTC().Truncate(time.Millisecond), By: by}
	if err := s.write(ctx, key("current", h.ID), r, &at); err != nil {
		if errors.Is(err, api.ErrConflict) {
			return Record{}, fmt.Errorf("%w: the profile changed meanwhile", api.ErrConflict)
		}
		return Record{}, err
	}
	return r, s.write(ctx, revKey(h.ID, r.Revision), r, nil)
}

// History lists revisions newest first, before a revision (0: all).
func (s Store) History(ctx context.Context, h api.Host, before uint64, limit int) ([]Record, error) {
	cur, err := s.Current(ctx, h)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	top := cur.Revision
	if before > 0 && before-1 < top {
		top = before - 1
	}
	var out []Record
	for rev := top; rev >= 1 && len(out) < limit; rev-- {
		r, err := s.Revision(ctx, h, rev)
		if errors.Is(err, api.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// Applied is the record of a host's last apply, or nil.
func (s Store) Applied(ctx context.Context, id [16]byte) (*Applied, error) {
	var a Applied
	e, err := s.read(ctx, key("applied", id), &a)
	if err != nil || e == nil {
		return nil, err
	}
	return &a, nil
}

// SetApplied records a host's last apply.
func (s Store) SetApplied(ctx context.Context, id [16]byte, a Applied) error {
	return s.write(ctx, key("applied", id), a, nil)
}

// Forget removes a host's profile, its revisions and its apply.
func (s Store) Forget(ctx context.Context, h api.Host) error {
	cur, err := s.Current(ctx, h)
	if err != nil {
		return err
	}
	for rev := uint64(1); rev <= cur.Revision; rev++ {
		if _, err := s.P.Storage().Delete(ctx, revKey(h.ID, rev), nil); err != nil {
			return err
		}
	}
	for _, k := range []string{"current", "applied"} {
		if _, err := s.P.Storage().Delete(ctx, key(k, h.ID), nil); err != nil {
			return err
		}
	}
	return nil
}
