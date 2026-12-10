package facets

import (
	"context"
	"errors"
	"strings"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/documents"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// rookery.documents: a document is attached to an entity and inherits its
// grants. View reads it, use edits it, renames it and saves or restores
// versions, manage deletes it. Making one needs use on
// the entity, except for an app's node attaching it to an entity of its
// own scheme.
type documentsFacet struct{ base }

func buildDocuments(d Deps) (*node.Facet, error) {
	if d.Documents == nil {
		return nil, nil
	}
	f := &documentsFacet{newBase(d, interfaces.Documents, "rookery.documents")}
	return f.bind(interfaces.Documents, "rookery.documents", map[string]handler{
		"Documents.create":      f.create,
		"Documents.get":         f.get,
		"Documents.list":        f.list,
		"Documents.update":      f.update,
		"Documents.delete":      f.delete,
		"Documents.read":        f.read,
		"Documents.edit":        f.edit,
		"Documents.versions":    f.versions,
		"Documents.saveVersion": f.saveVersion,
		"Documents.restore":     f.restore,
	})
}

func (f *documentsFacet) info(doc documents.Document, l api.Level) value.Struct {
	m := map[string]any{"id": value.UUID(doc.ID), "uri": doc.URI(), "title": doc.Title, "parent": doc.Parent, "rank": doc.Rank,
		"createdAt": doc.CreatedAt, "createdBy": doc.CreatedBy, "updatedAt": doc.UpdatedAt, "level": f.levelOut(l)}
	if doc.Space != nil {
		m["space"] = value.UUID(*doc.Space)
	}
	return f.mustStruct("DocumentInfo", m)
}

// open is a document the caller holds at least l on. One they cannot see
// is not found; one they see without l is denied.
func (f *documentsFacet) open(ctx context.Context, c caller, v any, l api.Level) (documents.Document, api.Level, error) {
	id, ok := uuidIn(v)
	if !ok {
		return documents.Document{}, 0, invalid("a document's id is a UUID")
	}
	doc, err := f.d.Documents.Get(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return doc, 0, f.t.NotFound("document", ids.Hex(id))
	}
	if err != nil {
		return doc, 0, err
	}
	have, err := f.level(ctx, c, doc.URI())
	if err != nil {
		return doc, 0, err
	}
	if have < api.LevelView {
		return doc, 0, f.t.NotFound("document", ids.Hex(id))
	}
	if have < l {
		return doc, have, f.denied(doc.URI(), l)
	}
	return doc, have, nil
}

// ownScheme reports whether an entity is of the calling node's own
// scheme: <app> or <app>.<more>.
func (c caller) ownScheme(uri string) bool {
	app, ok := api.NodeApp(c.Principal)
	if !ok {
		return false
	}
	scheme, _, ok := strings.Cut(uri, "://")
	return ok && (scheme == app || strings.HasPrefix(scheme, app+"."))
}

func (f *documentsFacet) create(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "CreateDocument")
	if err != nil {
		return nil, err
	}
	parent := sval.String(in, "parent")
	if !strings.Contains(parent, "://") {
		return nil, invalid("a document's parent is an entity's URI")
	}
	if !c.ownScheme(parent) {
		if err := f.need(ctx, c, parent, api.LevelUse); err != nil {
			return nil, err
		}
	}
	n := documents.NewDocument{Parent: parent, Title: sval.String(in, "title"), Content: sval.String(in, "content"), CreatedBy: c.by()}
	if s, ok := uuidIn(in["space"]); ok {
		n.Space = &s
	}
	doc, err := f.d.Documents.Create(ctx, n)
	if err != nil {
		return nil, err
	}
	return f.info(doc, api.LevelManage), nil
}

func (f *documentsFacet) get(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	doc, l, err := f.open(ctx, c, in, api.LevelView)
	if err != nil {
		return nil, err
	}
	return f.info(doc, l), nil
}

func (f *documentsFacet) list(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	parent, _ := in.(string)
	docs, err := f.d.Documents.List(ctx, parent)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(docs))
	for _, doc := range docs {
		l, err := f.level(ctx, c, doc.URI())
		if err != nil {
			return nil, err
		}
		if l >= api.LevelView {
			out = append(out, f.info(doc, l))
		}
	}
	return out, nil
}

func (f *documentsFacet) update(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "UpdateDocument")
	if err != nil {
		return nil, err
	}
	doc, l, err := f.open(ctx, c, in["id"], api.LevelUse)
	if err != nil {
		return nil, err
	}
	var m documents.Move
	if p, ok := in["parent"].(string); ok && p != doc.Parent {
		if err := f.mayMove(ctx, c, doc, l, p); err != nil {
			return nil, err
		}
		m.Parent = p
	}
	for k, to := range map[string]**[16]byte{"after": &m.After, "before": &m.Before} {
		if in[k] == nil {
			continue
		}
		id, ok := uuidIn(in[k])
		if !ok {
			return nil, invalid("a document's id is a UUID")
		}
		*to = &id
	}
	if m.Parent != "" || m.After != nil || m.Before != nil {
		if doc, err = f.d.Documents.Move(ctx, doc.ID, m, c.by()); err != nil {
			return nil, err
		}
	}
	if t, ok := in["title"].(string); ok {
		if doc, err = f.d.Documents.Rename(ctx, doc.ID, t, c.by()); err != nil {
			return nil, err
		}
	}
	return f.info(doc, l), nil
}

// mayMove checks the caller, who holds l on a page, may move it under
// parent: use on the new parent, and manage on the page when that takes
// it to another space, where other people's grants reach it.
func (f *documentsFacet) mayMove(ctx context.Context, c caller, doc documents.Document, l api.Level, parent string) error {
	if !documents.IsPage(doc.Parent) || !documents.IsPage(parent) {
		return invalid("only a page moves to another parent: a document attached to a space or a document, to a space or a document")
	}
	if err := f.need(ctx, c, parent, api.LevelUse); err != nil {
		return err
	}
	space, err := f.d.Documents.PageSpace(ctx, parent)
	if err != nil {
		return err
	}
	if (space == nil) != (doc.Space == nil) || (space != nil && *space != *doc.Space) {
		if l < api.LevelManage {
			return f.denied(doc.URI(), api.LevelManage)
		}
	}
	return nil
}

func (f *documentsFacet) delete(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	doc, _, err := f.open(ctx, c, in, api.LevelManage)
	if code(err) == status.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, err = f.d.Documents.Delete(ctx, doc.ID)
	return nil, err
}

func code(err error) status.Code {
	var se *session.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return status.OK
}

func (f *documentsFacet) read(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "ReadDocument")
	if err != nil {
		return nil, err
	}
	doc, _, err := f.open(ctx, c, in["id"], api.LevelView)
	if err != nil {
		return nil, err
	}
	format := strings.TrimPrefix(f.t.EnumName(in["format"]), "Format.")
	content, revision := "", doc.Revision
	if vid, ok := uuidIn(in["version"]); ok {
		if _, content, err = f.d.Documents.Version(ctx, doc.ID, vid); err != nil {
			return nil, err
		}
	} else if content, revision, err = f.d.Documents.Content(ctx, doc.ID); err != nil {
		return nil, err
	}
	if format == formatText {
		content = documents.Extract(content).Text
	}
	out, err := f.t.Union("Content", format, content)
	if err != nil {
		return nil, err
	}
	return f.mustStruct("DocumentContent", map[string]any{"id": value.UUID(doc.ID), "title": doc.Title, "content": out,
		"revision": revision}), nil
}

// formatText is the Format of plain text; the other is Markdown, the
// content as it is kept.
const formatText = "text"

func (f *documentsFacet) edit(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "EditDocument")
	if err != nil {
		return nil, err
	}
	doc, _, err := f.open(ctx, c, in["id"], api.LevelUse)
	if err != nil {
		return nil, err
	}
	revision, err := f.d.Documents.Edit(ctx, doc.ID, sval.Uint(in, "revision"), sval.String(in, "content"), c.by())
	var stale *documents.StaleError
	if errors.As(err, &stale) {
		return nil, f.t.Error(status.Aborted, stale.Error(), "conflict", "Conflict", map[string]any{"revision": stale.Revision})
	}
	if err != nil {
		return nil, err
	}
	return f.mustStruct("Edited", map[string]any{"revision": revision}), nil
}

func (f *documentsFacet) versions(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	doc, _, err := f.open(ctx, c, in, api.LevelView)
	if err != nil {
		return nil, err
	}
	vs, err := f.d.Documents.Versions(ctx, doc.ID, 200)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(vs))
	for i, v := range vs {
		out[i] = f.versionOut(v)
	}
	return out, nil
}

func (f *documentsFacet) versionOut(v documents.Version) value.Struct {
	return f.mustStruct("Version", map[string]any{"id": value.UUID(v.ID), "document": value.UUID(v.Document), "name": opt(v.Name),
		"kind": f.t.Enum("VersionKind." + v.Kind), "createdAt": v.CreatedAt, "createdBy": v.CreatedBy, "size": v.Size})
}

func (f *documentsFacet) saveVersion(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "SaveVersion")
	if err != nil {
		return nil, err
	}
	doc, _, err := f.open(ctx, c, in["id"], api.LevelUse)
	if err != nil {
		return nil, err
	}
	v, err := f.d.Documents.SaveVersion(ctx, doc.ID, documents.VersionNamed, sval.String(in, "name"), c.by())
	if err != nil {
		return nil, err
	}
	return f.versionOut(v), nil
}

func (f *documentsFacet) restore(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "RestoreVersion")
	if err != nil {
		return nil, err
	}
	doc, _, err := f.open(ctx, c, in["id"], api.LevelUse)
	if err != nil {
		return nil, err
	}
	vid, ok := uuidIn(in["version"])
	if !ok {
		return nil, invalid("a version's id is a UUID")
	}
	v, err := f.d.Documents.Restore(ctx, doc.ID, vid, c.by())
	if err != nil {
		return nil, err
	}
	return f.versionOut(v), nil
}
