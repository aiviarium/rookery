package facets

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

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
// grants. View reads it, use edits and describes it, renames it and saves or
// restores versions, manage deletes it. Making one needs use on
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
		"Documents.createText":  f.createText,
		"Documents.get":         f.get,
		"Documents.list":        f.list,
		"Documents.update":      f.update,
		"Documents.delete":      f.delete,
		"Documents.read":        f.read,
		"Documents.readText":    f.readText,
		"Documents.edit":        f.edit,
		"Documents.editText":    f.editText,
		"Documents.describe":    f.describe,
		"Documents.versions":    f.versions,
		"Documents.saveVersion": f.saveVersion,
		"Documents.restore":     f.restore,
	})
}

func (f *documentsFacet) info(doc documents.Document, l api.Level) value.Struct {
	return f.documentInfo(doc, l, nil)
}

func (f *documentsFacet) documentInfo(doc documents.Document, l api.Level, text *bool) value.Struct {
	m := map[string]any{"id": value.UUID(doc.ID), "uri": doc.URI(), "title": doc.Title, "parent": doc.Parent, "rank": doc.Rank,
		"mediaType": doc.MediaType, "size": doc.Size, "sha256": doc.SHA256, "revision": doc.Revision, "metadata": f.valuesOut(doc.Metadata),
		"createdAt": doc.CreatedAt, "createdBy": doc.CreatedBy, "updatedAt": doc.UpdatedAt, "level": f.levelOut(l)}
	if doc.Space != nil {
		m["space"] = value.UUID(*doc.Space)
	}
	if doc.Preview != "" {
		m["preview"] = doc.Preview
	}
	if doc.SearchSize > 0 {
		m["searchSize"] = doc.SearchSize
	}
	if text != nil {
		m["canReadText"] = *text
	}
	return f.mustStruct("DocumentInfo", m)
}

// DocumentsChangedEvent is published on rookery.events when a document's content
// changes. It names the document, its revision and media type, to those who
// may view its space, so a worker that gives texts knows when to read.
const DocumentsChangedEvent = "rookery.documents.changed"

func (f *documentsFacet) changed(ctx context.Context, c caller, doc documents.Document) {
	var aud api.Audience
	if doc.Space != nil {
		aud.Space = SpaceURI(*doc.Space)
	}
	f.d.Platform.Events().Publish(ctx, api.Event{Name: DocumentsChangedEvent, At: time.Now().UTC(), Source: c.Principal, Audience: aud,
		Payload: api.Values{"id": value.UUID(doc.ID), "revision": int64(doc.Revision), "mediaType": doc.MediaType}})
}

// failed is a write's error as the call's: a stale revision is aborted, with
// the revision the document is at, and the blob store's errors have codes of
// their own.
func (f *documentsFacet) failed(err error) error {
	var stale *documents.StaleError
	if errors.As(err, &stale) {
		return f.t.Error(status.Aborted, stale.Error(), "conflict", "Conflict", map[string]any{"revision": stale.Revision})
	}
	return blobErr(err)
}

// body is the bytes of a Body, nil when there is none: text of at most
// 1 MiB, or the byte stream the call carries.
func (f *documentsFacet) body(ctx context.Context, call *session.ServerCall, v any) (io.Reader, error) {
	if v == nil {
		return nil, nil
	}
	switch name, x := f.t.Variant("Body", v); name {
	case "text":
		s, _ := x.(string)
		if len(s) > documents.MaxText {
			return nil, invalid("text is at most %d bytes, not %d: send larger content as data", documents.MaxText, len(s))
		}
		return strings.NewReader(s), nil
	case "data":
		if tok, ok := x.(value.Token); ok {
			return readerCtx{ctx, call.Reader(uint64(tok))}, nil
		}
	}
	return nil, invalid("a body is text or a byte stream")
}

// content is the Content a call gives.
func (f *documentsFacet) content(ctx context.Context, call *session.ServerCall, in map[string]any) (documents.Content, error) {
	c := documents.Content{MediaType: sval.String(in, "mediaType")}
	var err error
	if c.Data, err = f.body(ctx, call, in["content"]); err != nil {
		return c, err
	}
	if p, ok := in["preview"].(string); ok {
		c.Preview = &p
	}
	c.Search, err = f.body(ctx, call, in["searchText"])
	return c, err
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
	return f.make(ctx, call, c, "CreateDocument")
}

// createText is create with the content as text.
func (f *documentsFacet) createText(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	return f.make(ctx, call, c, "CreateText")
}

// textBody gives a call that takes its content as text the input of one that
// takes a Body.
func (f *documentsFacet) textBody(typ string, in map[string]any) {
	if typ == "CreateText" || typ == "EditText" {
		in["content"] = f.t.MustUnion("Body", "text", sval.String(in, "text"))
	}
}

func (f *documentsFacet) make(ctx context.Context, call *session.ServerCall, c caller, typ string) (any, error) {
	in, err := f.input(call, typ)
	if err != nil {
		return nil, err
	}
	f.textBody(typ, in)
	parent := sval.String(in, "parent")
	if !strings.Contains(parent, "://") {
		return nil, invalid("a document's parent is an entity's URI")
	}
	if !c.ownScheme(parent) {
		if err := f.need(ctx, c, parent, api.LevelUse); err != nil {
			return nil, err
		}
	}
	n := documents.NewDocument{Parent: parent, Title: sval.String(in, "title"), CreatedBy: c.by()}
	if s, ok := uuidIn(in["space"]); ok {
		n.Space = &s
	}
	if n.Content, err = f.content(ctx, call, in); err != nil {
		return nil, err
	}
	if raw := in["metadata"]; raw != nil {
		if n.Metadata, err = f.valuesIn(raw); err != nil {
			return nil, err
		}
	}
	doc, err := f.d.Documents.Create(ctx, n)
	if err != nil {
		return nil, f.failed(err)
	}
	f.changed(ctx, c, doc)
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
	text := f.d.Documents.CanReadText(ctx, doc)
	return f.documentInfo(doc, l, &text), nil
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
	var ch documents.Change
	if t, ok := in["title"].(string); ok {
		ch.Title = &t
	}
	if raw := in["metadata"]; raw != nil {
		if ch.Metadata, err = f.valuesIn(raw); err != nil {
			return nil, err
		}
	}
	if ch.Title != nil || ch.Metadata != nil {
		if doc, err = f.d.Documents.Update(ctx, doc.ID, ch, c.by()); err != nil {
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

// part is the part of a document a call reads: its content by default.
func (f *documentsFacet) part(v any) documents.Part {
	if f.t.EnumName(v) == "searchText" {
		return documents.PartSearchText
	}
	return documents.PartContent
}

// version is the saved version a read names, or nil.
func version(v any) *[16]byte {
	if id, ok := uuidIn(v); ok {
		return &id
	}
	return nil
}

// read answers with the document's bytes' description first, then sends the
// bytes on the output's token, so the caller can start reading at once.
func (f *documentsFacet) read(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "ReadDocument")
	if err != nil {
		return nil, err
	}
	doc, _, err := f.open(ctx, c, in["id"], api.LevelView)
	if err != nil {
		return nil, err
	}
	got, err := f.d.Documents.Read(ctx, doc.ID, version(in["version"]), f.part(in["part"]), sval.Uint(in, "offset"), sval.Uint(in, "length"))
	if err != nil {
		return nil, f.failed(err)
	}
	defer got.Reader.Close()
	m := map[string]any{"id": value.UUID(doc.ID), "mediaType": got.MediaType, "size": got.Size,
		"revision": got.Revision, "data": value.Token(readToken)}
	if f.part(in["part"]) == documents.PartContent && sval.Uint(in, "offset") == 0 && sval.Uint(in, "length") == 0 {
		if path, rev := (documentFiles{f, c}).fileOf(ctx, doc); path != "" {
			m["filesFacet"], m["filesPath"], m["filesRevision"] = "rookery.documents.files", path, rev
		}
	}
	out := f.mustStruct("DocumentData", m)
	if err := call.Respond(ctx, out); err != nil {
		return nil, err
	}
	w := call.Writer(ctx, readToken)
	if _, err := io.Copy(w, got.Reader); err != nil {
		return nil, err
	}
	return nil, w.Close()
}

func (f *documentsFacet) readText(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "ReadText")
	if err != nil {
		return nil, err
	}
	doc, _, err := f.open(ctx, c, in["id"], api.LevelView)
	if err != nil {
		return nil, err
	}
	got, err := f.d.Documents.ReadText(ctx, doc.ID, version(in["version"]), f.part(in["part"]))
	if err != nil {
		return nil, f.failed(err)
	}
	return f.mustStruct("DocumentText", map[string]any{"id": value.UUID(doc.ID), "title": doc.Title, "mediaType": got.MediaType,
		"text": got.Text, "revision": got.Revision}), nil
}

func (f *documentsFacet) edit(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	return f.change(ctx, call, c, "EditDocument")
}

// editText is edit with the content as text.
func (f *documentsFacet) editText(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	return f.change(ctx, call, c, "EditText")
}

func (f *documentsFacet) change(ctx context.Context, call *session.ServerCall, c caller, typ string) (any, error) {
	in, err := f.input(call, typ)
	if err != nil {
		return nil, err
	}
	f.textBody(typ, in)
	doc, _, err := f.open(ctx, c, in["id"], api.LevelUse)
	if err != nil {
		return nil, err
	}
	ct, err := f.content(ctx, call, in)
	if err != nil {
		return nil, err
	}
	doc, err = f.d.Documents.Edit(ctx, doc.ID, sval.Uint(in, "revision"), ct, c.by())
	if err != nil {
		return nil, f.failed(err)
	}
	f.changed(ctx, c, doc)
	return f.mustStruct("Edited", map[string]any{"revision": doc.Revision}), nil
}

func (f *documentsFacet) describe(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "Describe")
	if err != nil {
		return nil, err
	}
	doc, _, err := f.open(ctx, c, in["id"], api.LevelUse)
	if err != nil {
		return nil, err
	}
	ct, err := f.content(ctx, call, in)
	if err != nil {
		return nil, err
	}
	revision := sval.Uint(in, "revision")
	if err := f.d.Documents.Describe(ctx, doc.ID, revision, ct.Preview, ct.Search); err != nil {
		return nil, f.failed(err)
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
		"kind": f.t.Enum("VersionKind." + v.Kind), "createdAt": v.CreatedAt, "createdBy": v.CreatedBy,
		"mediaType": v.MediaType, "size": v.Size, "preview": opt(v.Preview)})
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
	v, doc, err := f.d.Documents.Restore(ctx, doc.ID, vid, c.by())
	if err != nil {
		return nil, err
	}
	f.changed(ctx, c, doc)
	return f.versionOut(v), nil
}
