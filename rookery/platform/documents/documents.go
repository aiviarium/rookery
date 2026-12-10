// Package documents is the Go half of the platform's documents: the app's
// collections (a document's record and whole Yjs state, its saved
// versions, and the transitional updates of rows moved from its old
// tables), the permissions, and the link to the live replica.
//
// The live replica is Hocuspocus on Bun (spec: rookery.platform.documents),
// in packages/replica, which package replica runs. It loads a document
// through rookery.doctable, which Go serves it on the replica's pipe
// session (TableFacet), and stores whole states back through it. Go asks
// the replica, through the facet it publishes (ReplicaName), for what
// needs Yjs: sync streams, reading and editing content, conversions and
// states for versions.
//
// A document's resource is document://<32 hex> (URI). Its owner is who made
// it, and its parent in the grants is the entity it is attached to, so it
// inherits that entity's grants: view reads it, use edits it, manage
// deletes it.
//
// When is an edit saved? Hocuspocus stores a document a moment after its
// last change, and when its last connection ends; a server-side edit
// answers once its store has happened. A live client's update is sent to
// the others first and stored behind them, in order: a crash of the
// replica loses only what no client still holds, since every client's next
// sync step 2 brings it back.
package documents

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/entities"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// Scheme is the URI scheme of documents.
const Scheme = "document"

// URI is a document's resource and entity URI.
func URI(id [16]byte) string { return Scheme + "://" + ids.Hex(id) }

// Link reaches the replica's current session; replica.Replica
// implements it.
type Link interface {
	// Session is the replica's current session, waiting up to ctx
	// while it starts or restarts.
	Session(ctx context.Context) (*session.Session, error)
}

// EntityIndex is the entity index documents are registered in;
// *entities.Entities is one.
type EntityIndex interface {
	Register(ctx context.Context, namespace string, r entities.Record) (entities.Entity, error)
	Remove(ctx context.Context, namespace, uri string) (bool, error)
}

// Options configure New.
type Options struct {
	Data     data.Storage
	Platform api.Facilities
	// Link reaches the replica. Without one, the methods that need Yjs
	// answer unavailable.
	Link Link
	// Entities, if set, holds every document as an entity, with its
	// mentions as references, so search finds it and backlinks work.
	Entities EntityIndex
	Log      *slog.Logger
}

// Documents are the documents on the platform's collections.
type Documents struct {
	data data.Storage
	fac  api.Facilities
	link Link
	ents EntityIndex
	log  *slog.Logger
}

// New makes the documents and declares the app's collections. It starts
// nothing.
func New(o Options) (*Documents, error) {
	if o.Data == nil || o.Platform == nil {
		return nil, errors.New("documents: the data and the platform are required")
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if err := o.Data.Install(context.Background(), App, Declarations); err != nil {
		return nil, err
	}
	return &Documents{data: o.Data, fac: o.Platform, link: o.Link, ents: o.Entities, log: o.Log}, nil
}

// SetLink sets the link to the replica, for wiring that makes the
// replica after the documents.
func (d *Documents) SetLink(l Link) { d.link = l }

// Document is a document's record.
type Document struct {
	ID        [16]byte
	Parent    string // the entity it is attached to
	Space     *[16]byte
	Title     string // its title: the one given, else its content's first line, else Untitled
	Rank      string // its place among the documents attached to the same parent
	CreatedAt time.Time
	CreatedBy string
	UpdatedAt time.Time
	UpdatedBy string
}

// URI is the document's URI.
func (doc Document) URI() string { return URI(doc.ID) }

// NewDocument is a document to make.
type NewDocument struct {
	Parent    string
	Space     *[16]byte // the parent's when it is a space and this is nil
	Title     string
	CreatedBy string // the owner: a person or a node
	// Initial is the first Yjs state, or nil for none.
	Initial []byte
}

// MaxTitle is the longest title kept, in bytes.
const MaxTitle = 4096

// MaxIndex is the most bytes of the search text kept.
const MaxSearchText = 1 << 20

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func checkURI(what, uri string) error {
	scheme, rest, ok := strings.Cut(uri, "://")
	if !ok || scheme == "" || rest == "" || len(uri) > 500 {
		return fmt.Errorf("%s %q is not a URI such as notes.note://<id>: %w", what, uri, api.ErrInvalid)
	}
	return nil
}

// get is a document's row.
func (d *Documents) get(ctx context.Context, id [16]byte) (data.Row, error) {
	rs, err := d.data.Get(ctx, actor, documentsRef, [][16]byte{id}, false)
	if err != nil {
		return data.Row{}, err
	}
	if len(rs) == 0 {
		return data.Row{}, fmt.Errorf("no such document: %w", api.ErrNotFound)
	}
	return rs[0], nil
}

// Create makes a document, owned by n.CreatedBy and inheriting the
// parent's grants. The caller has checked the creator may.
func (d *Documents) Create(ctx context.Context, n NewDocument) (Document, error) {
	if err := checkURI("the parent", n.Parent); err != nil {
		return Document{}, err
	}
	if n.CreatedBy == "" {
		return Document{}, fmt.Errorf("a document needs an owner: %w", api.ErrInvalid)
	}
	if n.Space == nil {
		if rest, ok := strings.CutPrefix(n.Parent, "space://"); ok {
			if id, ok := ids.Parse(rest); ok {
				n.Space = &id
			}
		}
	}
	vals := api.Values{"parent": n.Parent, "title": truncate(strings.TrimSpace(n.Title), MaxTitle),
		"madeBy": n.CreatedBy, "editedBy": n.CreatedBy}
	if n.Space != nil {
		vals["space"] = ids.Hex(*n.Space)
	}
	if n.Initial != nil {
		vals["state"] = n.Initial
	}
	r, err := d.data.Insert(ctx, actor, data.Insert{Collection: documentsRef, Values: vals,
		Ops: []data.FieldOp{{Field: "rank", Op: "place", Value: data.Place{}}}}, "")
	if err != nil {
		return Document{}, err
	}
	doc := documentOf(r)
	if err := d.fac.Access().SetOwner(ctx, doc.URI(), n.CreatedBy); err != nil {
		_ = d.purge(ctx, doc.ID)
		return Document{}, err
	}
	if err := d.fac.Access().SetParent(ctx, doc.URI(), n.Parent); err != nil {
		_ = d.purge(ctx, doc.ID)
		return Document{}, err
	}
	d.index(ctx, doc.ID)
	return doc, nil
}

// Get is a document's record.
func (d *Documents) Get(ctx context.Context, id [16]byte) (Document, error) {
	r, err := d.get(ctx, id)
	if err != nil {
		return Document{}, err
	}
	return documentOf(r), nil
}

// List is the documents attached to an entity in their order, by rank,
// at most 500.
func (d *Documents) List(ctx context.Context, parent string) ([]Document, error) {
	p, err := d.data.Find(ctx, actor, data.Query{Collection: documentsRef, Where: map[string]any{"parent": parent},
		OrderBy: []data.Order{{Field: "rank"}}, Limit: 500})
	if err != nil {
		return nil, err
	}
	out := make([]Document, len(p.Rows))
	for i, r := range p.Rows {
		out[i] = documentOf(r)
	}
	return out, nil
}

// Rename changes a document's given title.
func (d *Documents) Rename(ctx context.Context, id [16]byte, title, by string) (Document, error) {
	patch := api.Values{"title": truncate(strings.TrimSpace(title), MaxTitle)}
	if by != "" {
		patch["editedBy"] = by
	}
	r, err := d.data.Update(ctx, actor, data.Update{Collection: documentsRef, ID: id, Patch: patch}, "")
	if err != nil {
		if errors.Is(err, api.ErrNotFound) {
			return Document{}, fmt.Errorf("no such document: %w", api.ErrNotFound)
		}
		return Document{}, err
	}
	d.index(ctx, id)
	return documentOf(r), nil
}

// Delete removes a document with its states, versions and grants. It
// reports whether there was one.
func (d *Documents) Delete(ctx context.Context, id [16]byte) (bool, error) {
	_, err := d.data.Delete(ctx, actor, data.Delete{Collection: documentsRef, ID: id, Purge: true})
	if errors.Is(err, api.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if d.ents != nil {
		if _, err := d.ents.Remove(ctx, "", URI(id)); err != nil {
			d.log.Warn("cannot take a deleted document out of the entities", "document", URI(id), "err", err)
		}
	}
	return true, d.fac.Access().Forget(ctx, URI(id))
}

func (d *Documents) purge(ctx context.Context, id [16]byte) error {
	_, err := d.data.Delete(context.WithoutCancel(ctx), actor, data.Delete{Collection: documentsRef, ID: id, Purge: true})
	return err
}

// LoadState is a document's whole state and the updates after it, oldest
// first. A document moved from its old tables may still have updates; the
// replica merges them and the next store clears them.
func (d *Documents) LoadState(ctx context.Context, id [16]byte) (state []byte, pending [][]byte, err error) {
	r, err := d.get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	state, _ = r.Values["state"].([]byte)
	pending, err = d.pending(ctx, id)
	return state, pending, err
}

func (d *Documents) pending(ctx context.Context, id [16]byte) ([][]byte, error) {
	out := [][]byte{}
	q := data.Query{Collection: updatesRef, Where: map[string]any{"document": URI(id)}, OrderBy: []data.Order{{Field: "position"}}}
	q.Limit = data.MaxLimit
	for {
		p, err := d.data.Find(ctx, actor, q)
		if err != nil {
			return nil, err
		}
		for _, r := range p.Rows {
			if b, ok := r.Values["data"].([]byte); ok {
				out = append(out, b)
			}
		}
		if p.Next == "" {
			return out, nil
		}
		q.After = p.Next
	}
}

// StoreState stores a document's whole state, who wrote it and, when ix is
// set, what it puts in the indexes. It clears the updates it covers.
func (d *Documents) StoreState(ctx context.Context, id [16]byte, state []byte, by string, ix *Index) error {
	if len(state) == 0 {
		return fmt.Errorf("an empty state: %w", api.ErrInvalid)
	}
	var before []string
	if ix != nil {
		old, err := d.Indexed(ctx, id)
		if err != nil {
			return err
		}
		before = old.Mentions
	}
	patch, _ := indexPatch(ix)
	if patch == nil {
		patch = api.Values{}
	}
	patch["state"] = state
	if by != "" {
		patch["editedBy"] = by
	}
	ops := []data.Op{{Update: &data.Update{Collection: documentsRef, ID: id, Patch: patch}}}
	// The pending updates are cleared with the state they are in.
	for {
		p, err := d.data.Find(ctx, actor, data.Query{Collection: updatesRef, Where: map[string]any{"document": URI(id)},
			Limit: data.MaxBatch - len(ops)})
		if err != nil {
			return err
		}
		if len(p.Rows) == 0 {
			break
		}
		for _, r := range p.Rows {
			ops = append(ops, data.Op{Delete: &data.Delete{Collection: updatesRef, ID: r.ID, Purge: true}})
		}
		if _, err := d.data.Batch(ctx, actor, ops, ""); err != nil {
			if errors.Is(err, api.ErrNotFound) {
				return fmt.Errorf("no such document: %w", api.ErrNotFound)
			}
			return err
		}
		ops = nil
	}
	if len(ops) > 0 {
		if _, err := d.data.Batch(ctx, actor, ops, ""); err != nil {
			if errors.Is(err, api.ErrNotFound) {
				return fmt.Errorf("no such document: %w", api.ErrNotFound)
			}
			return err
		}
	}
	if ix != nil {
		d.index(ctx, id)
		d.mentioned(ctx, id, ix.Title, by, before, ix.Mentions)
	}
	return nil
}

// Index is what a document's content puts in the indexes.
type Index struct {
	Title    string // the first line of the first block with text
	Text     string
	Mentions []string // entity URIs, in order, without duplicates
}

// SetIndex stores what the content puts in the indexes.
func (d *Documents) SetIndex(ctx context.Context, id [16]byte, ix Index) error {
	before, err := d.Indexed(ctx, id)
	if err != nil {
		return err
	}
	patch, _ := indexPatch(&ix)
	if _, err := d.data.Update(ctx, actor, data.Update{Collection: documentsRef, ID: id, Patch: patch}, ""); err != nil {
		if errors.Is(err, api.ErrNotFound) {
			return fmt.Errorf("no such document: %w", api.ErrNotFound)
		}
		return err
	}
	doc, err := d.Get(ctx, id)
	if err != nil {
		return err
	}
	d.index(ctx, id)
	d.mentioned(ctx, id, doc.Title, doc.UpdatedBy, before.Mentions, ix.Mentions)
	return nil
}

// MentionKind is the kind of the notification a person gets when a
// document starts to mention them.
const MentionKind = "rookery.mention"

// mentioned tells each person a document newly mentions (user://<id>),
// who may read it and did not write the mention themselves.
func (d *Documents) mentioned(ctx context.Context, id [16]byte, title, by string, before, after []string) {
	if d.fac == nil {
		return
	}
	had := make(map[string]bool, len(before))
	for _, m := range before {
		had[m] = true
	}
	who := ""
	if by != "" {
		if u, err := d.fac.Users().GetByPrincipal(ctx, by); err == nil && u.Name != "" {
			who = u.Name
		}
	}
	if title == "" {
		title = "a document"
	}
	for _, m := range after {
		hexID, ok := strings.CutPrefix(m, "user://")
		if !ok || had[m] {
			continue
		}
		uid, ok := ids.Parse(hexID)
		if !ok {
			continue
		}
		u, err := d.fac.Users().Get(ctx, uid)
		if err != nil || u.Disabled || u.Principal == by {
			continue
		}
		if lvl, err := d.fac.Access().Level(ctx, u.Principal, URI(id)); err != nil || lvl < api.LevelView {
			continue
		}
		head := "You were mentioned in " + title
		if who != "" {
			head = who + " mentioned you in " + title
		}
		if _, err := d.fac.Notify().Send(ctx, api.Notification{To: u.Principal, Kind: MentionKind, Title: head, Link: URI(id), From: by,
			Data: api.Values{"document": URI(id)}}); err != nil {
			d.log.Warn("cannot tell a person they were mentioned", "document", URI(id), "to", u.Principal, "err", err)
		}
	}
}

// Indexed is what was stored by SetIndex.
func (d *Documents) Indexed(ctx context.Context, id [16]byte) (Index, error) {
	r, err := d.get(ctx, id)
	if err != nil {
		return Index{}, err
	}
	return Index{Title: str(r.Values["contentTitle"]), Text: str(r.Values["searchText"]),
		Mentions: mentionsOf(r.Values["mentions"])}, nil
}

// Version kinds.
const (
	VersionAuto    = "auto"
	VersionNamed   = "named"
	VersionRestore = "restore"
)

// Version is a saved version of a document.
type Version struct {
	ID        [16]byte
	Document  [16]byte
	Kind      string
	Name      string
	CreatedAt time.Time
	CreatedBy string
	Size      uint64
}

// AddVersion saves a state as a version.
func (d *Documents) AddVersion(ctx context.Context, id [16]byte, kind, name string, state []byte, by string) (Version, error) {
	switch kind {
	case VersionAuto, VersionNamed, VersionRestore:
	default:
		return Version{}, fmt.Errorf("a version is auto, named or restore, not %q: %w", kind, api.ErrInvalid)
	}
	vals := api.Values{"document": URI(id), "kind": kind, "state": state}
	if name = truncate(strings.TrimSpace(name), 200); name != "" {
		vals["name"] = name
	}
	if by != "" {
		vals["madeBy"] = by
	}
	r, err := d.data.Insert(ctx, actor, data.Insert{Collection: versionsRef, Values: vals}, "")
	if err != nil {
		if errors.Is(err, api.ErrNotFound) {
			return Version{}, fmt.Errorf("no such document: %w", api.ErrNotFound)
		}
		return Version{}, err
	}
	return versionOf(r), nil
}

// Versions are a document's versions, newest first, at most limit (500
// when 0).
func (d *Documents) Versions(ctx context.Context, id [16]byte, limit int) ([]Version, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	p, err := d.data.Find(ctx, actor, data.Query{Collection: versionsRef, Where: map[string]any{"document": URI(id)},
		OrderBy: []data.Order{{Field: "createdAt", Descending: true}}, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]Version, len(p.Rows))
	for i, r := range p.Rows {
		out[i] = versionOf(r)
	}
	return out, nil
}

// Version is a version and its state.
func (d *Documents) Version(ctx context.Context, id, version [16]byte) (Version, []byte, error) {
	rs, err := d.data.Get(ctx, actor, versionsRef, [][16]byte{version}, false)
	if err != nil {
		return Version{}, nil, err
	}
	if len(rs) == 0 {
		return Version{}, nil, fmt.Errorf("no such version: %w", api.ErrNotFound)
	}
	v := versionOf(rs[0])
	if v.Document != id {
		return Version{}, nil, fmt.Errorf("no such version: %w", api.ErrNotFound)
	}
	state, _ := rs[0].Values["state"].([]byte)
	return v, state, nil
}

// LastVersionAt is when the newest version was saved, zero for none.
func (d *Documents) LastVersionAt(ctx context.Context, id [16]byte) (time.Time, error) {
	p, err := d.data.Find(ctx, actor, data.Query{Collection: versionsRef, Where: map[string]any{"document": URI(id)},
		OrderBy: []data.Order{{Field: "createdAt", Descending: true}}, Limit: 1})
	if err != nil || len(p.Rows) == 0 {
		return time.Time{}, err
	}
	return p.Rows[0].CreatedAt, nil
}
