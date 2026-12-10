package data

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/filter"
)

// TreeStore is a backend with the queries the tree walk needs: its
// readable children and a row even when the caller may not read it, so an
// ancestor chain carries on past a hidden row.
type TreeStore interface {
	Storage
	Children(ctx context.Context, a api.Actor, ref Ref, parents [][16]byte) ([]Row, error)
	// TreeRow answers a row and whether the caller may read it; its values
	// are there even when they may not.
	TreeRow(ctx context.Context, a api.Actor, ref Ref, id [16]byte) (Row, bool, error)
}

// Limits of a tree walk.
const (
	MaxTreeRows  = 10000
	MaxAncestors = 500
	MaxTreePage  = 500
)

// Ancestors answers a row's ancestors from the root down to its parent,
// leaving out the ones the caller may not read but carrying on past them.
func Ancestors(ctx context.Context, s TreeStore, a api.Actor, ref Ref, id [16]byte) ([]Row, error) {
	_, tree, _, err := treeInfo(ctx, s, ref)
	if err != nil {
		return nil, err
	}
	seen := map[[16]byte]bool{id: true}
	cur := id
	var up []Row
	for depth := 0; depth < MaxTreeRows; depth++ {
		row, readable, err := s.TreeRow(ctx, a, ref, cur)
		if err != nil {
			if depth > 0 && errors.Is(err, api.ErrNotFound) {
				break
			}
			return nil, err
		}
		if depth > 0 && readable {
			up = append(up, row)
		}
		parent, _ := row.Values[tree.Name].(string)
		if parent == "" {
			break
		}
		pid, ok := refID(parent)
		if !ok || seen[pid] {
			break
		}
		seen[pid] = true
		cur = pid
	}
	if len(up) > MaxAncestors {
		up = up[len(up)-MaxAncestors:]
	}
	out := make([]Row, len(up))
	for i := range up {
		out[i] = up[len(up)-1-i]
	}
	return out, nil
}

// Descendants answers a row's subtree to depth rows down, in the tree's
// order, a page at a time.
func Descendants(ctx context.Context, s TreeStore, a api.Actor, ref Ref, id [16]byte, depth int, after string) (Page, error) {
	if depth < 1 || depth > 100 {
		return Page{}, fmt.Errorf("a tree walk is 1 to 100 deep: %w", api.ErrInvalid)
	}
	_, tree, order, err := treeInfo(ctx, s, ref)
	if err != nil {
		return Page{}, err
	}
	children := map[[16]byte][]Row{}
	frontier := [][16]byte{id}
	total := 0
	for level := 1; level <= depth && len(frontier) > 0; level++ {
		rows, err := s.Children(ctx, a, ref, frontier)
		if err != nil {
			return Page{}, err
		}
		total += len(rows)
		if total > MaxTreeRows {
			return Page{}, fmt.Errorf("the subtree is too large to walk: %w", api.ErrInvalid)
		}
		next := make([][16]byte, 0, len(rows))
		for _, r := range rows {
			parent, _ := r.Values[tree.Name].(string)
			pid, ok := refID(parent)
			if !ok {
				continue
			}
			children[pid] = append(children[pid], r)
			next = append(next, r.ID)
		}
		frontier = next
	}
	for pid := range children {
		sortSiblings(children[pid], order)
	}
	var walk []Row
	var visit func(pid [16]byte, level int) bool
	visit = func(pid [16]byte, level int) bool {
		for _, r := range children[pid] {
			walk = append(walk, r)
			if len(walk) > MaxTreeRows {
				return false
			}
			if level < depth && !visit(r.ID, level+1) {
				return false
			}
		}
		return true
	}
	if !visit(id, 1) {
		return Page{}, fmt.Errorf("the subtree is too large to walk: %w", api.ErrInvalid)
	}
	start := 0
	if after != "" {
		afterID, err := decodeTreeCursor(after)
		if err != nil {
			return Page{}, err
		}
		pos := -1
		for i := range walk {
			if walk[i].ID == afterID {
				pos = i
				break
			}
		}
		if pos < 0 {
			return Page{}, fmt.Errorf("the cursor is not one of this walk's: %w", api.ErrInvalid)
		}
		start = pos + 1
	}
	p := Page{}
	end := min(start+MaxTreePage, len(walk))
	if start < end {
		p.Rows = walk[start:end]
		p.Next = encodeTreeCursor(walk[end-1].ID)
	}
	if end >= len(walk) {
		p.Next = ""
	}
	return p, nil
}

// treeInfo finds a collection's tree field and the order field its
// children sort by.
func treeInfo(ctx context.Context, s Storage, ref Ref) (Info, *FieldInfo, *FieldInfo, error) {
	infos, err := s.Collections(ctx, ref.Namespace)
	if err != nil {
		return Info{}, nil, nil, err
	}
	var info *Info
	for i := range infos {
		if infos[i].Collection.Name == ref.Name {
			info = &infos[i]
			break
		}
	}
	if info == nil {
		return Info{}, nil, nil, fmt.Errorf("no collection %s: %w", ref, api.ErrNotFound)
	}
	var tree *FieldInfo
	for i := range info.Fields {
		if info.Fields[i].Tree {
			tree = &info.Fields[i]
			break
		}
	}
	if tree == nil {
		return *info, nil, nil, fmt.Errorf("%s has no tree field: %w", ref, api.ErrInvalid)
	}
	var order *FieldInfo
	for i := range info.Fields {
		if info.Fields[i].Type == "order" && info.Fields[i].Group == tree.Name {
			order = &info.Fields[i]
			break
		}
	}
	if order == nil {
		for i := range info.Fields {
			if info.Fields[i].Type == "order" {
				order = &info.Fields[i]
				break
			}
		}
	}
	return *info, tree, order, nil
}

// sortSiblings orders rows by the order field, then by creation and id.
func sortSiblings(rows []Row, order *FieldInfo) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if order != nil {
			av, aok := a.Values[order.Name].(string)
			bv, bok := b.Values[order.Name].(string)
			switch {
			case aok && bok && av != bv:
				return av < bv
			case aok != bok:
				return aok
			}
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return bytes.Compare(a.ID[:], b.ID[:]) < 0
	})
}

func refID(uri string) ([16]byte, bool) {
	_, id, err := filter.ParseReference(uri)
	if err != nil {
		return [16]byte{}, false
	}
	return filter.ParseUUID(id)
}

func encodeTreeCursor(id [16]byte) string {
	return base64.RawURLEncoding.EncodeToString(id[:])
}

func decodeTreeCursor(s string) ([16]byte, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) != 16 {
		return [16]byte{}, fmt.Errorf("the cursor %q is not one of this walk's: %w", s, api.ErrInvalid)
	}
	var id [16]byte
	copy(id[:], b)
	return id, nil
}
