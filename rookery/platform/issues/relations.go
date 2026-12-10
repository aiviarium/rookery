package issues

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// Relation kinds, seen from the issue that has the relation.
const (
	Blocks       = "blocks"
	BlockedBy    = "blockedBy"
	Related      = "related"
	Duplicates   = "duplicates"
	DuplicatedBy = "duplicatedBy"
)

// RelationKinds are the kinds, as the interface names them.
var RelationKinds = []string{Blocks, BlockedBy, Related, Duplicates, DuplicatedBy}

// Relation is a relation to another issue.
type Relation struct {
	Kind  string
	Issue [16]byte
	Key   string
	// Space is the other issue's, which may be one the caller of a
	// facet does not see.
	Space [16]byte
}

// stored turns a relation seen from a into the row that keeps it.
func stored(a, b [16]byte, kind string) (from, to [16]byte, k string, err error) {
	switch kind {
	case Blocks, Duplicates:
		return a, b, kind, nil
	case BlockedBy:
		return b, a, Blocks, nil
	case DuplicatedBy:
		return b, a, Duplicates, nil
	case Related:
		if string(b[:]) < string(a[:]) {
			a, b = b, a
		}
		return a, b, Related, nil
	}
	return a, b, "", fmt.Errorf("no such relation %q: %w", kind, api.ErrInvalid)
}

func (s *Issues) fillRelations(ctx context.Context, list []Issue) error {
	if len(list) == 0 {
		return nil
	}
	at := make(map[[16]byte]int, len(list))
	uris := make([]any, 0, len(list))
	for n, i := range list {
		at[i.ID] = n
		uris = append(uris, i.URI())
	}
	p, err := s.o.Data.Find(ctx, actor, data.Query{Collection: relationsRef,
		Where:   map[string]any{"or": []any{map[string]any{"issue": map[string]any{"in": uris}}, map[string]any{"other": map[string]any{"in": uris}}}},
		OrderBy: []data.Order{{Field: "createdAt"}}})
	if err != nil {
		return err
	}
	if len(p.Rows) == 0 {
		return nil
	}
	want := [][16]byte{}
	for _, r := range p.Rows {
		for _, side := range []string{"issue", "other"} {
			if id := refID("issue", str(r.Values[side])); id != nil && !slices.Contains(want, *id) {
				want = append(want, *id)
			}
		}
	}
	known := map[[16]byte]Issue{}
	for start := 0; start < len(want); start += 500 {
		end := min(start+500, len(want))
		rows, err := s.o.Data.Get(ctx, actor, issuesRef, want[start:end], false)
		if err != nil {
			return err
		}
		issues, err := s.rowsIssues(ctx, rows)
		if err != nil {
			return err
		}
		for _, i := range issues {
			known[i.ID] = i
		}
	}
	for _, r := range p.Rows {
		kind := str(r.Values["kind"])
		from, to := refID("issue", str(r.Values["issue"])), refID("issue", str(r.Values["other"]))
		if from == nil || to == nil {
			continue
		}
		if n, ok := at[*from]; ok {
			if other, ok := known[*to]; ok {
				list[n].Relations = append(list[n].Relations, Relation{Kind: kind, Issue: other.ID, Key: other.Key(), Space: other.Space})
			}
		}
		if n, ok := at[*to]; ok {
			if other, ok := known[*from]; ok {
				list[n].Relations = append(list[n].Relations, Relation{Kind: opposite(kind), Issue: other.ID, Key: other.Key(), Space: other.Space})
			}
		}
	}
	return nil
}

// opposite is a relation seen from its other end.
func opposite(kind string) string {
	switch kind {
	case Blocks:
		return BlockedBy
	case BlockedBy:
		return Blocks
	case Duplicates:
		return DuplicatedBy
	case DuplicatedBy:
		return Duplicates
	}
	return kind
}

// findRelation reads the stored relation between two issues.
func (s *Issues) findRelation(ctx context.Context, from, to [16]byte, kind string) (data.Row, bool, error) {
	p, err := s.o.Data.Find(ctx, actor, data.Query{Collection: relationsRef, Limit: 1,
		Where: map[string]any{"issue": URI(from), "other": URI(to), "kind": kind}})
	if err != nil {
		return data.Row{}, false, err
	}
	if len(p.Rows) == 0 {
		return data.Row{}, false, nil
	}
	return p.Rows[0], true, nil
}

// Relate adds a relation between two issues, recorded on both.
func (s *Issues) Relate(ctx context.Context, a, b [16]byte, kind, by string) (Issue, error) {
	if a == b {
		return Issue{}, fmt.Errorf("an issue does not relate to itself: %w", api.ErrInvalid)
	}
	from, to, k, err := stored(a, b, kind)
	if err != nil {
		return Issue{}, err
	}
	ia, err := s.Get(ctx, a)
	if err != nil {
		return Issue{}, err
	}
	ib, err := s.Get(ctx, b)
	if err != nil {
		return Issue{}, err
	}
	_, exists, err := s.findRelation(ctx, from, to, k)
	if err != nil {
		return Issue{}, err
	}
	if exists {
		return s.Get(ctx, a)
	}
	space := ia.Space
	in := data.Insert{Collection: relationsRef, Space: &space, Values: api.Values{
		"issue": URI(from), "other": URI(to), "kind": k}}
	ops := []data.Op{
		{Insert: &in},
		activityOp(ia.Space, a, by, "relation", nil, api.Values{"kind": kind, "issue": ids.Hex(b)}),
		activityOp(ib.Space, b, by, "relation", nil, api.Values{"kind": opposite(kind), "issue": ids.Hex(a)}),
	}
	if _, err := s.o.Data.Batch(ctx, actorFor(by), ops, ""); err != nil {
		return Issue{}, err
	}
	return s.Get(ctx, a)
}

// Unrelate takes a relation away.
func (s *Issues) Unrelate(ctx context.Context, a, b [16]byte, kind, by string) (Issue, error) {
	from, to, k, err := stored(a, b, kind)
	if err != nil {
		return Issue{}, err
	}
	ia, err := s.Get(ctx, a)
	if err != nil {
		return Issue{}, err
	}
	ib, err := s.Get(ctx, b)
	if err != nil {
		return Issue{}, err
	}
	row, exists, err := s.findRelation(ctx, from, to, k)
	if err != nil {
		return Issue{}, err
	}
	if !exists {
		return s.Get(ctx, a)
	}
	del := data.Delete{Collection: relationsRef, ID: row.ID}
	ops := []data.Op{
		{Delete: &del},
		activityOp(ia.Space, a, by, "relation", api.Values{"kind": kind, "issue": ids.Hex(b)}, nil),
		activityOp(ib.Space, b, by, "relation", api.Values{"kind": opposite(kind), "issue": ids.Hex(a)}, nil),
	}
	if _, err := s.o.Data.Batch(ctx, actorFor(by), ops, ""); err != nil {
		return Issue{}, err
	}
	return s.Get(ctx, a)
}

// Subscribe tells a person of an issue's changes from now on, or stops
// (on false).
func (s *Issues) Subscribe(ctx context.Context, id [16]byte, principal string, on bool) (Issue, error) {
	i, err := s.Get(ctx, id)
	if err != nil {
		return i, err
	}
	if on == slices.Contains(i.Subscribers, principal) {
		return i, nil
	}
	if !strings.HasPrefix(principal, "user:") {
		return i, nil
	}
	op := "append"
	if !on {
		op = "removeValue"
	}
	up := data.Update{Collection: issuesRef, ID: id,
		Ops: []data.FieldOp{{Field: "subscribers", Op: op, Value: userRef(principal)}}}
	if _, err := s.o.Data.Update(ctx, actor, up, ""); err != nil && !errors.Is(err, api.ErrNotFound) {
		return i, err
	}
	return s.Get(ctx, id)
}
