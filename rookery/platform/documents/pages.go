package documents

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/entities"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// index registers a document in the entity index as it is now: its
// title, space, parent, as much of its search text as the index holds and
// the entities its Markdown mentions. The index is derived, and the next
// change registers it again, so a failure is logged, not returned.
func (d *Documents) index(ctx context.Context, id [16]byte) {
	if d.ents == nil {
		return
	}
	if err := d.register(ctx, id); err != nil {
		d.log.Warn("cannot index a document", "document", URI(id), "err", err)
	}
}

func (d *Documents) register(ctx context.Context, id [16]byte) error {
	r, err := d.get(ctx, id)
	if err != nil {
		return err
	}
	text, err := d.searchText(ctx, r, entities.MaxSearchText)
	if err != nil {
		return err
	}
	doc := documentOf(r)
	refs := make([]string, 0, 16)
	for _, m := range mentionsOf(r.Values["mentions"]) {
		if _, _, err := entities.ParseURI(m); err == nil && m != doc.URI() && len(refs) < 1000 {
			refs = append(refs, m)
		}
	}
	_, err = d.ents.Register(ctx, "", entities.Record{URI: doc.URI(), Title: doc.Title, Space: doc.Space, Parent: doc.Parent,
		Owner: doc.CreatedBy, SearchText: text, Refs: refs})
	return err
}

// IsPage reports whether an entity may hold pages: a space or a document.
// Only pages move between parents, since other documents belong to the
// thing they are attached to.
func IsPage(parent string) bool {
	if rest, ok := strings.CutPrefix(parent, "space://"); ok {
		_, ok := ids.Parse(rest)
		return ok
	}
	if rest, ok := strings.CutPrefix(parent, Scheme+"://"); ok {
		_, ok := ids.Parse(rest)
		return ok
	}
	return false
}

// PageSpace is the space of the pages under parent, a space or a
// document: the space itself, or the document's.
func (d *Documents) PageSpace(ctx context.Context, parent string) (*[16]byte, error) {
	if rest, ok := strings.CutPrefix(parent, "space://"); ok {
		if id, ok := ids.Parse(rest); ok {
			return &id, nil
		}
	}
	if rest, ok := strings.CutPrefix(parent, Scheme+"://"); ok {
		if id, ok := ids.Parse(rest); ok {
			doc, err := d.Get(ctx, id)
			if err != nil {
				return nil, err
			}
			return doc.Space, nil
		}
	}
	return nil, fmt.Errorf("%q is neither a space nor a document: %w", parent, api.ErrInvalid)
}

// Move is where to move a document.
type Move struct {
	// Title, if set, changes the title together with the parent.
	Title *string
	// Parent is the space or document to move a page to; "" keeps its
	// parent.
	Parent string
	// After and Before are documents of the same parent to put it
	// between. Neither keeps its place, or puts it last under a new
	// parent.
	After, Before *[16]byte
}

// maxDepth bounds the walk up a page's parents and down its subpages.
const maxDepth = 1000

// Move moves a document among the documents of its parent, or a page to
// another parent. Under a new parent it takes that parent's grants, and
// it and the pages under it take that parent's space. The caller checked
// who may.
func (d *Documents) Move(ctx context.Context, id [16]byte, m Move, by string) (Document, error) {
	old, err := d.Get(ctx, id)
	if err != nil {
		return Document{}, err
	}
	parent, space := old.Parent, old.Space
	reparent := m.Parent != "" && m.Parent != old.Parent
	if reparent {
		if !IsPage(old.Parent) || !IsPage(m.Parent) {
			return Document{}, fmt.Errorf("only a page moves to another parent: a document attached to a space or a document, to a space or a document: %w", api.ErrInvalid)
		}
		if m.Parent == old.URI() {
			return Document{}, fmt.Errorf("a page is not its own parent: %w", api.ErrInvalid)
		}
		if space, err = d.PageSpace(ctx, m.Parent); err != nil {
			return Document{}, err
		}
		if err := d.checkLoop(ctx, id, m.Parent); err != nil {
			return Document{}, err
		}
		parent = m.Parent
	}
	if (m.After != nil && *m.After == id) || (m.Before != nil && *m.Before == id) {
		return Document{}, fmt.Errorf("a document is not placed next to itself: %w", api.ErrInvalid)
	}
	patch := api.Values{"parent": parent, "space": spaceValue(space)}
	if m.Title != nil {
		patch["title"] = truncate(strings.TrimSpace(*m.Title), MaxTitle)
	}
	if by != "" {
		patch["editedBy"] = by
	}
	u := data.Update{Collection: documentsRef, ID: id, Patch: patch}
	if reparent || m.After != nil || m.Before != nil {
		u.Ops = []data.FieldOp{{Field: "rank", Op: "place", Value: data.Place{After: m.After, Before: m.Before}}}
	}
	r, err := d.data.Update(ctx, actor, u, "")
	if err != nil {
		if errors.Is(err, api.ErrNotFound) {
			return Document{}, fmt.Errorf("no such document: %w", api.ErrNotFound)
		}
		return Document{}, err
	}
	doc := documentOf(r)
	if m.Title != nil || reparent {
		defer d.index(ctx, doc.ID)
	}
	if !reparent {
		return doc, nil
	}
	if err := d.fac.Access().SetParent(ctx, doc.URI(), parent); err != nil {
		return Document{}, err
	}
	if sameSpace(old.Space, space) {
		return doc, nil
	}
	if err := d.moveSpace(ctx, doc.URI(), space); err != nil {
		return Document{}, err
	}
	return doc, nil
}

func sameSpace(a, b *[16]byte) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// checkLoop refuses to put a page under itself or a page under it.
func (d *Documents) checkLoop(ctx context.Context, id [16]byte, parent string) error {
	for depth := 0; depth < maxDepth; depth++ {
		rest, ok := strings.CutPrefix(parent, Scheme+"://")
		if !ok {
			return nil
		}
		up, ok := ids.Parse(rest)
		if !ok {
			return fmt.Errorf("%q is not a document's URI: %w", parent, api.ErrInvalid)
		}
		if up == id {
			return fmt.Errorf("a page cannot move under itself or a page under it: %w", api.ErrInvalid)
		}
		doc, err := d.Get(ctx, up)
		if errors.Is(err, api.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		parent = doc.Parent
	}
	return fmt.Errorf("a page cannot move under itself or a page under it: %w", api.ErrInvalid)
}

// moveSpace gives a page's subtree another space, a page at a time.
func (d *Documents) moveSpace(ctx context.Context, root string, space *[16]byte) error {
	level := []string{root}
	for depth := 0; depth < maxDepth && len(level) > 0; depth++ {
		var next []string
		idsAt := make([][16]byte, 0, len(level))
		for _, parent := range level {
			p, err := d.data.Find(ctx, actor, data.Query{Collection: documentsRef, Where: map[string]any{"parent": parent},
				Limit: data.MaxLimit})
			if err != nil {
				return err
			}
			for _, r := range p.Rows {
				idsAt = append(idsAt, r.ID)
				next = append(next, URI(r.ID))
			}
			for p.Next != "" {
				q := data.Query{Collection: documentsRef, Where: map[string]any{"parent": parent},
					Limit: data.MaxLimit, After: p.Next}
				if p, err = d.data.Find(ctx, actor, q); err != nil {
					return err
				}
				for _, r := range p.Rows {
					idsAt = append(idsAt, r.ID)
					next = append(next, URI(r.ID))
				}
			}
		}
		for len(idsAt) > 0 {
			n := min(len(idsAt), data.MaxBatch)
			ops := make([]data.Op, n)
			for i := 0; i < n; i++ {
				ops[i] = data.Op{Update: &data.Update{Collection: documentsRef, ID: idsAt[i],
					Patch: api.Values{"space": spaceValue(space)}}}
			}
			if _, err := d.data.Batch(ctx, actor, ops, ""); err != nil {
				return err
			}
			for _, m := range idsAt[:n] {
				d.index(ctx, m)
			}
			idsAt = idsAt[n:]
		}
		level = next
	}
	return nil
}

// EntityText is a document's title and its search text, up to MaxText bytes,
// for the entity index's Text; ok is false for a URI that is not a document's.
func (d *Documents) EntityText(ctx context.Context, uri string) (string, bool, error) {
	rest, ok := strings.CutPrefix(uri, Scheme+"://")
	if !ok {
		return "", false, nil
	}
	id, ok := ids.Parse(rest)
	if !ok {
		return "", false, nil
	}
	r, err := d.get(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	text, err := d.searchText(ctx, r, MaxText)
	if err != nil {
		return "", false, err
	}
	title := documentOf(r).Title
	if text == "" {
		return title, true, nil
	}
	return title + "\n\n" + text, true, nil
}

// Children returns every page attached to the given parents, including
// children beyond the first page of a Documents.list call. The caller
// checks grants before presenting the result.
func (d *Documents) Children(ctx context.Context, parents []string) ([]Document, error) {
	var docs []Document
	for len(parents) > 0 {
		n := min(len(parents), 500)
		names := make([]any, n)
		for i, s := range parents[:n] {
			names[i] = s
		}
		q := data.Query{Collection: documentsRef, Where: map[string]any{"parent": map[string]any{"in": names}}}
		if err := d.each(ctx, q, func(r data.Row) error { docs = append(docs, documentOf(r)); return nil }); err != nil {
			return nil, err
		}
		parents = parents[n:]
	}
	return docs, nil
}
