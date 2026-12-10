// Package documents is the Go half of the platform's documents: the app's
// collections (a document's record and its Markdown content, and its saved
// versions) and the permissions.
//
// A document's content is CommonMark text in its row, with a revision that
// counts how often the content changed. An edit names the revision it read
// and is refused when someone changed the content since, so people and
// agents editing one document never overwrite each other unseen.
//
// A document's resource is document://<32 hex> (URI). Its owner is who made
// it, and its parent in the grants is the entity it is attached to, so it
// inherits that entity's grants: view reads it, use edits it, manage
// deletes it.
package documents

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/entities"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// Scheme is the URI scheme of documents.
const Scheme = "document"

// URI is a document's resource and entity URI.
func URI(id [16]byte) string { return Scheme + "://" + ids.Hex(id) }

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
	// Entities, if set, holds every document as an entity, with its
	// mentions as references, so search finds it and backlinks work.
	Entities EntityIndex
	Log      *slog.Logger
}

// Documents are the documents on the platform's collections.
type Documents struct {
	data data.Storage
	fac  api.Facilities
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
	return &Documents{data: o.Data, fac: o.Platform, ents: o.Entities, log: o.Log}, nil
}

// Document is a document's record.
type Document struct {
	ID        [16]byte
	Parent    string // the entity it is attached to
	Space     *[16]byte
	Title     string // its title: the one given, else its content's first line, else Untitled
	Rank      string // its place among the documents attached to the same parent
	Revision  uint64 // how often its content changed, from 1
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
	// Content is its first content, as Markdown, or "" for none.
	Content string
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
	if err := checkContent(n.Content); err != nil {
		return Document{}, err
	}
	ix := Extract(n.Content)
	vals := api.Values{"parent": n.Parent, "title": truncate(strings.TrimSpace(n.Title), MaxTitle),
		"madeBy": n.CreatedBy, "editedBy": n.CreatedBy, "content": n.Content, "revision": int64(1)}
	indexPatch(ix, vals)
	if n.Space != nil {
		vals["space"] = ids.Hex(*n.Space)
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
	d.mentioned(ctx, doc.ID, doc.Title, n.CreatedBy, nil, ix.Mentions)
	return doc, nil
}

// checkContent refuses what a document does not hold: text that is too
// long or not UTF-8.
func checkContent(content string) error {
	if len(content) > MaxContent {
		return fmt.Errorf("a document holds at most %d bytes of Markdown, not %d: %w", MaxContent, len(content), api.ErrInvalid)
	}
	if !utf8.ValidString(content) {
		return fmt.Errorf("a document's content is UTF-8 text: %w", api.ErrInvalid)
	}
	return nil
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

// Delete removes a document with its versions and grants. It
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

// Index is what a document's content puts in the indexes.
type Index struct {
	Title    string // the first line of the first block with text
	Text     string
	Mentions []string // entity URIs, in order, without duplicates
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
		// The mentioned person's own groups, with no call to forward more.
		if lvl, err := d.fac.Access().Level(ctx, u.Principal, nil, URI(id)); err != nil || lvl < api.LevelView {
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

// Indexed is what the content put in the indexes.
func (d *Documents) Indexed(ctx context.Context, id [16]byte) (Index, error) {
	r, err := d.get(ctx, id)
	if err != nil {
		return Index{}, err
	}
	return Index{Title: str(r.Values["contentTitle"]), Text: str(r.Values["searchText"]),
		Mentions: mentionsOf(r.Values["mentions"])}, nil
}

// StaleError is the failure of an edit that named a revision the document
// has moved past. It is an api.ErrConflict.
type StaleError struct {
	// Revision is the revision the document is at now.
	Revision uint64
}

func (e *StaleError) Error() string {
	return fmt.Sprintf("the document is at revision %d now: read it again and edit that: %v", e.Revision, api.ErrConflict)
}

// Is makes a StaleError an api.ErrConflict.
func (e *StaleError) Is(target error) bool { return target == api.ErrConflict }

// maxAttempts is how often an edit looks again when the row changed under
// it, such as by a rename, with its content still at the revision named.
const maxAttempts = 5

// Content is a document's Markdown and the revision it is at.
func (d *Documents) Content(ctx context.Context, id [16]byte) (string, uint64, error) {
	r, err := d.get(ctx, id)
	if err != nil {
		return "", 0, err
	}
	return str(r.Values["content"]), revisionOf(r), nil
}

// Edit replaces a document's content, when it is at revision, and answers
// the new revision. Otherwise it changes nothing and fails with a
// StaleError.
func (d *Documents) Edit(ctx context.Context, id [16]byte, revision uint64, content, by string) (uint64, error) {
	if err := checkContent(content); err != nil {
		return 0, err
	}
	for range maxAttempts {
		r, err := d.get(ctx, id)
		if err != nil {
			return 0, err
		}
		if now := revisionOf(r); now != revision {
			return 0, &StaleError{Revision: now}
		}
		_, next, err := d.replace(ctx, r, nil, content, by)
		if errors.Is(err, api.ErrConflict) {
			continue
		}
		return next, err
	}
	return 0, fmt.Errorf("the document keeps changing under the edit, try again: %w", api.ErrConflict)
}

// replace makes content the document's, as the next revision, in one
// write with ops before it, when the row is still as r read it, and
// indexes it. It answers the results of ops and the new revision.
func (d *Documents) replace(ctx context.Context, r data.Row, ops []data.Op, content, by string) ([]data.Result, uint64, error) {
	next := revisionOf(r) + 1
	ix := Extract(content)
	patch := api.Values{"content": content, "revision": int64(next)}
	indexPatch(ix, patch)
	if by != "" {
		patch["editedBy"] = by
	}
	u := &data.Update{Collection: documentsRef, ID: r.ID, Patch: patch, IfRev: &r.Rev}
	rs, err := d.data.Batch(ctx, actor, append(ops, data.Op{Update: u}), "")
	if err != nil {
		if errors.Is(err, api.ErrNotFound) {
			return nil, 0, fmt.Errorf("no such document: %w", api.ErrNotFound)
		}
		return nil, 0, err
	}
	d.index(ctx, r.ID)
	title := str(r.Values["title"])
	if title == "" {
		title = ix.Title
	}
	d.mentioned(ctx, r.ID, title, by, mentionsOf(r.Values["mentions"]), ix.Mentions)
	return rs, next, nil
}

// Version kinds.
const (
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

func versionInsert(id [16]byte, kind, name, content, by string) data.Insert {
	vals := api.Values{"document": URI(id), "kind": kind, "content": content}
	if name = truncate(strings.TrimSpace(name), 200); name != "" {
		vals["name"] = name
	}
	if by != "" {
		vals["madeBy"] = by
	}
	return data.Insert{Collection: versionsRef, Values: vals}
}

// SaveVersion saves the document's content now as a version.
func (d *Documents) SaveVersion(ctx context.Context, id [16]byte, kind, name, by string) (Version, error) {
	switch kind {
	case VersionNamed, VersionRestore:
	default:
		return Version{}, fmt.Errorf("a version is named or restore, not %q: %w", kind, api.ErrInvalid)
	}
	content, _, err := d.Content(ctx, id)
	if err != nil {
		return Version{}, err
	}
	r, err := d.data.Insert(ctx, actor, versionInsert(id, kind, name, content, by), "")
	if err != nil {
		return Version{}, err
	}
	return versionOf(r), nil
}

// Restore makes a version the document's content again, as its next
// revision, and answers the version it saved of the content before, in the
// same write.
func (d *Documents) Restore(ctx context.Context, id, version [16]byte, by string) (Version, error) {
	_, content, err := d.Version(ctx, id, version)
	if err != nil {
		return Version{}, err
	}
	for range maxAttempts {
		r, err := d.get(ctx, id)
		if err != nil {
			return Version{}, err
		}
		before := versionInsert(id, VersionRestore, "", str(r.Values["content"]), by)
		rs, _, err := d.replace(ctx, r, []data.Op{{Insert: &before}}, content, by)
		if errors.Is(err, api.ErrConflict) {
			continue
		}
		if err != nil {
			return Version{}, err
		}
		return versionOf(*rs[0].Row), nil
	}
	return Version{}, fmt.Errorf("the document keeps changing under the restore, try again: %w", api.ErrConflict)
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

// Version is a version and its Markdown.
func (d *Documents) Version(ctx context.Context, id, version [16]byte) (Version, string, error) {
	rs, err := d.data.Get(ctx, actor, versionsRef, [][16]byte{version}, false)
	if err != nil {
		return Version{}, "", err
	}
	if len(rs) == 0 {
		return Version{}, "", fmt.Errorf("no such version: %w", api.ErrNotFound)
	}
	v := versionOf(rs[0])
	if v.Document != id {
		return Version{}, "", fmt.Errorf("no such version: %w", api.ErrNotFound)
	}
	return v, str(rs[0].Values["content"]), nil
}
