// Package profiles keeps hosts' profiles, with their revisions, and the
// record of each host's last apply, in the platform's storage, and serves
// them as the facet rookery.profiles (interface rookery.profiles@1).
package profiles

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/aiviarium/rookery/rookery/internal/stored"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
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
type Store struct{ P rk.State }

func (s Store) records() stored.Records {
	return stored.Records{Storage: s.P.Storage(), Namespace: Namespace}
}

func key(kind string, id [16]byte) string { return kind + "/" + hex.EncodeToString(id[:]) }

func revKey(id [16]byte, rev uint64) string { return key("rev", id) + fmt.Sprintf("/%016x", rev) }

func (s Store) read(ctx context.Context, k string, v any) (*rk.Entry, error) {
	return s.records().Get(ctx, k, v)
}

func (s Store) write(ctx context.Context, k string, v any, ifRevision *uint64) error {
	return s.records().Put(ctx, k, v, ifRevision)
}

// Current is a host's current profile. A host whose profile was never
// stored has revision 0: its type and nothing else.
func (s Store) Current(ctx context.Context, h rk.Host) (Record, error) {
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

// Revision is a host's profile at an earlier revision; rk.ErrNotFound
// when there is none. Revisions start at 1, so 0 is not found too.
func (s Store) Revision(ctx context.Context, h rk.Host, rev uint64) (Record, error) {
	var r Record
	e, err := s.read(ctx, revKey(h.ID, rev), &r)
	if err == nil && e == nil {
		err = rk.ErrNotFound
	}
	return r, err
}

// Put stores a new revision made from base; rk.ErrConflict when the
// current revision is not base. The profile holds no secret values
// (provision.SplitSecrets takes them out): the changes are the secrets to
// set and clear once the revision is stored.
func (s Store) Put(ctx context.Context, h rk.Host, base uint64, p provision.Profile, by string, changes ...provision.SecretChange) (Record, error) {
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
		return Record{}, fmt.Errorf("%w: the profile is at revision %d, not %d", rk.ErrConflict, cur.Revision, base)
	}
	if p.Features == nil {
		p.Features = []provision.FeatureUse{}
	}
	if p.Settings == nil {
		p.Settings = map[string]any{}
	}
	r := Record{Revision: base + 1, Profile: p, At: time.Now().UTC().Truncate(time.Millisecond), By: by}
	// The revision and the current pointer are one write: a failure leaves
	// neither.
	err = s.records().PutMany(ctx, []stored.Update{
		{Key: revKey(h.ID, r.Revision), Value: r},
		{Key: key("current", h.ID), Value: r, IfRevision: &at},
	})
	if err != nil {
		if errors.Is(err, rk.ErrConflict) {
			return Record{}, fmt.Errorf("%w: the profile changed meanwhile", rk.ErrConflict)
		}
		return Record{}, err
	}
	if err := s.applySecrets(ctx, h, by, changes); err != nil {
		return r, err
	}
	// Pruning is best effort: the revision is stored, and a failed prune
	// only leaves older revisions in place.
	_ = s.prune(ctx, h)
	return r, nil
}

// keepRevisions is how many revisions of a host's profile are kept, besides
// the one last applied to it.
const keepRevisions = 50

// Restore stores a new revision, made by by, from the profile at an earlier
// revision; rk.ErrNotFound when there is no such revision. The
// secrets of the features the restored profile no longer lists are
// forgotten, as a write that drops a feature forgets them; the values of
// the features it still lists stay as the host has them.
func (s Store) Restore(ctx context.Context, h rk.Host, rev uint64, by string) (Record, error) {
	old, err := s.Revision(ctx, h, rev)
	if err != nil {
		return Record{}, err
	}
	cur, err := s.Current(ctx, h)
	if err != nil {
		return Record{}, err
	}
	kept := make(map[string]bool, len(old.Profile.Features))
	for _, u := range old.Profile.Features {
		kept[u.Feature] = true
	}
	var changes []provision.SecretChange
	for _, u := range cur.Profile.Features {
		if kept[u.Feature] {
			continue
		}
		for _, field := range u.Secrets {
			changes = append(changes, provision.SecretChange{Feature: u.Feature, Field: field, Clear: true})
		}
	}
	return s.Put(ctx, h, cur.Revision, old.Profile, by, changes...)
}

// prune forgets the revision records older than the newest keepRevisions of
// a host, keeping the revision last applied to it.
func (s Store) prune(ctx context.Context, h rk.Host) error {
	cur, err := s.Current(ctx, h)
	if err != nil {
		return err
	}
	if cur.Revision <= keepRevisions {
		return nil
	}
	applied, err := s.Applied(ctx, h.ID)
	if err != nil {
		return err
	}
	for rev := uint64(1); rev+keepRevisions <= cur.Revision; rev++ {
		if applied != nil && applied.Revision == rev {
			continue
		}
		if err := s.records().Delete(ctx, revKey(h.ID, rev)); err != nil {
			return err
		}
	}
	return nil
}

// History lists revisions newest first, before a revision (0: all).
func (s Store) History(ctx context.Context, h rk.Host, before uint64, limit int) ([]Record, error) {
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
		if errors.Is(err, rk.ErrNotFound) {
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
func (s Store) Forget(ctx context.Context, h rk.Host) error {
	cur, err := s.Current(ctx, h)
	if err != nil {
		return err
	}
	for rev := uint64(1); rev <= cur.Revision; rev++ {
		if err := s.records().Delete(ctx, revKey(h.ID, rev)); err != nil {
			return err
		}
	}
	if err := s.forgetSecrets(ctx, h, cur); err != nil {
		return err
	}
	for _, k := range []string{"current", "applied"} {
		if err := s.records().Delete(ctx, key(k, h.ID)); err != nil {
			return err
		}
	}
	return nil
}
