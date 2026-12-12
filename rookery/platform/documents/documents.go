// Package documents is the Go half of the platform's documents: the app's
// collections (a document's record and its saved versions), the permissions,
// and the content, which is kept as blobs.
//
// A document holds content of any media type, with metadata, a preview and a
// search text. The content and the search text are blobs the documents app
// puts, and the row says what they are: media type, size and SHA-256. A saved
// version owns blobs of its own that share the bytes of the document's, which
// the blob store keeps once for each hash. The revision counts how often the
// content changed. An edit names the revision it read and is refused when
// someone changed the content since, so people and agents editing one
// document never overwrite each other unseen.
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
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/entities"
	"github.com/aiviarium/rookery/rookery/platform/internal/dyn"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// Scheme is the URI scheme of documents.
const Scheme = "document"

// Markdown is the media type of a document made without one.
const Markdown = "text/markdown"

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
	// Blobs keeps the content and the search texts.
	Blobs *blobs.Blobs
	// Entities, if set, holds every document as an entity, with the
	// mentions of its Markdown as references, so search finds it and
	// backlinks work.
	Entities EntityIndex
	Log      *slog.Logger
}

// Documents are the documents on the platform's collections.
type Documents struct {
	data  data.Storage
	fac   api.Facilities
	blobs *blobs.Blobs
	ents  EntityIndex
	log   *slog.Logger
}

// New makes the documents and declares the app's collections, moving the
// content that rows still hold into blobs (row_content_moved). It starts
// nothing else.
func New(o Options) (*Documents, error) {
	if o.Data == nil || o.Platform == nil || o.Blobs == nil {
		return nil, errors.New("documents: the data, the platform and the blobs are required")
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	d := &Documents{data: o.Data, fac: o.Platform, blobs: o.Blobs, ents: o.Entities, log: o.Log}
	if err := d.install(context.Background()); err != nil {
		return nil, err
	}
	return d, nil
}

// Document is a document's record.
type Document struct {
	ID         [16]byte
	Parent     string // the entity it is attached to
	Space      *[16]byte
	Title      string // its title: the one given, else its content's first line, else Untitled
	Rank       string // its place among the documents attached to the same parent
	Revision   uint64 // how often its content changed, from 1
	MediaType  string
	Size       uint64 // of its content, in bytes
	SHA256     []byte // of its content
	Preview    string // "" when it has none
	SearchSize uint64 // of its search text, 0 when it has none
	Metadata   api.Values
	CreatedAt  time.Time
	CreatedBy  string
	UpdatedAt  time.Time
	UpdatedBy  string

	text, textKnown bool // whether the content can be read as text, absent on older documents
}

// URI is the document's URI.
func (doc Document) URI() string { return URI(doc.ID) }

// Content is content to keep, with the texts its writer gives.
type Content struct {
	// MediaType is the media type of Data: text/markdown for a new
	// document, and on an edit the document's own.
	MediaType string
	// Data is the bytes, nil for none.
	Data io.Reader
	// Preview and Search are the texts the writer gives, which win over the
	// ones derived. Nil gives none: content of a text type then has them
	// derived, and other content has none.
	Preview *string
	Search  io.Reader
}

// NewDocument is a document to make.
type NewDocument struct {
	Parent    string
	Space     *[16]byte // the parent's when it is a space and this is nil
	Title     string
	CreatedBy string // the owner: a person or a node
	Content
	Metadata api.Values
}

// MaxTitle is the longest title kept, in bytes.
const MaxTitle = 4096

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

// checkMetadata refuses metadata that is too large once encoded.
func checkMetadata(m api.Values) error {
	b, err := dyn.MarshalValues(m)
	if err != nil {
		return fmt.Errorf("the metadata cannot be kept: %w", err)
	}
	if len(b) > MaxMetadata {
		return fmt.Errorf("metadata is at most %d bytes encoded, not %d: %w", MaxMetadata, len(b), api.ErrInvalid)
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
	if err := checkMetadata(n.Metadata); err != nil {
		return Document{}, err
	}
	if n.MediaType == "" {
		n.MediaType = Markdown
	}
	vals, put, err := d.keep(ctx, n.Content)
	if err != nil {
		return Document{}, err
	}
	vals["parent"], vals["title"] = n.Parent, truncate(strings.TrimSpace(n.Title), MaxTitle)
	vals["madeBy"], vals["editedBy"], vals["revision"] = n.CreatedBy, n.CreatedBy, int64(1)
	vals["indexedAt"] = time.Now()
	if n.Metadata != nil {
		vals["metadata"] = n.Metadata
	}
	if n.Space != nil {
		vals["space"] = ids.Hex(*n.Space)
	}
	r, err := d.data.Insert(ctx, actor, data.Insert{Collection: documentsRef, Values: vals,
		Ops: []data.FieldOp{{Field: "rank", Op: "place", Value: data.Place{}}}}, "")
	if err != nil {
		d.drop(ctx, put...)
		return Document{}, err
	}
	doc := documentOf(r)
	if err := d.fac.Access().SetOwner(ctx, doc.URI(), n.CreatedBy); err != nil {
		_, _ = d.Delete(context.WithoutCancel(ctx), doc.ID)
		return Document{}, err
	}
	if err := d.fac.Access().SetParent(ctx, doc.URI(), n.Parent); err != nil {
		_, _ = d.Delete(context.WithoutCancel(ctx), doc.ID)
		return Document{}, err
	}
	d.index(ctx, doc.ID)
	d.mentioned(ctx, doc.ID, doc.Title, n.CreatedBy, nil, mentionsOf(vals["mentions"]))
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

// Change is a change of a document's record besides its place. Nil changes
// nothing.
type Change struct {
	Title *string
	// Metadata replaces all of the document's.
	Metadata api.Values
}

// Update changes a document's title or metadata.
func (d *Documents) Update(ctx context.Context, id [16]byte, ch Change, by string) (Document, error) {
	patch := api.Values{}
	if ch.Title != nil {
		patch["title"] = truncate(strings.TrimSpace(*ch.Title), MaxTitle)
	}
	if ch.Metadata != nil {
		if err := checkMetadata(ch.Metadata); err != nil {
			return Document{}, err
		}
		patch["metadata"] = ch.Metadata
	}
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

// Delete removes a document with its versions, their blobs and its grants.
// It reports whether there was one.
func (d *Documents) Delete(ctx context.Context, id [16]byte) (bool, error) {
	r, err := d.get(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	gone := blobIDs(r)
	err = d.each(ctx, data.Query{Collection: versionsRef, Where: map[string]any{"document": URI(id)},
		Select: []string{"contentBlob", "searchBlob"}}, func(v data.Row) error {
		gone = append(gone, blobIDs(v)...)
		return nil
	})
	if err != nil {
		return false, err
	}
	_, err = d.data.Delete(ctx, actor, data.Delete{Collection: documentsRef, ID: id, Purge: true})
	if errors.Is(err, api.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	d.drop(ctx, gone...)
	if d.ents != nil {
		if _, err := d.ents.Remove(ctx, "", URI(id)); err != nil {
			d.log.Warn("cannot take a deleted document out of the entities", "document", URI(id), "err", err)
		}
	}
	return true, d.fac.Access().Forget(ctx, URI(id))
}

// each calls fn for every row of a query, a page at a time.
func (d *Documents) each(ctx context.Context, q data.Query, fn func(data.Row) error) error {
	q.Limit = 100
	for {
		p, err := d.data.Find(ctx, actor, q)
		if err != nil {
			return err
		}
		for _, r := range p.Rows {
			if err := fn(r); err != nil {
				return err
			}
		}
		if p.Next == "" {
			return nil
		}
		q.After = p.Next
	}
}

// Index is what a text puts in the indexes.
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

// maxAttempts is how often a write looks again when the row changed under
// it, such as by a rename, with its content still at the revision named.
const maxAttempts = 5

// atRevision runs write on the document's row while the row is at revision,
// and fails with a StaleError once it is not. A write that finds the row
// changed under it, with an api.ErrConflict, is run again on the new row.
func (d *Documents) atRevision(ctx context.Context, id [16]byte, revision uint64, write func(r data.Row) error) error {
	for range maxAttempts {
		r, err := d.get(ctx, id)
		if err != nil {
			return err
		}
		if now := revisionOf(r); now != revision {
			return &StaleError{Revision: now}
		}
		if err := write(r); !errors.Is(err, api.ErrConflict) {
			return err
		}
	}
	return fmt.Errorf("the document keeps changing under the write, try again: %w", api.ErrConflict)
}

// Edit replaces a document's content, with its media type and texts, when it
// is at revision, and answers the document. Otherwise it changes nothing and
// fails with a StaleError.
func (d *Documents) Edit(ctx context.Context, id [16]byte, revision uint64, c Content, by string) (Document, error) {
	return d.EditIf(ctx, id, revision, c, by, nil)
}

// EditIf runs check after taking the bytes, just before each attempt to
// commit. A caller editing through a path can check it still leads here.
func (d *Documents) EditIf(ctx context.Context, id [16]byte, revision uint64, c Content, by string, check func() error) (Document, error) {
	var doc Document
	var vals api.Values
	var put [][16]byte
	err := d.atRevision(ctx, id, revision, func(r data.Row) (err error) {
		if vals == nil { // the bytes are read once, and not at all for a stale edit
			if c.MediaType == "" {
				c.MediaType = str(r.Values["mediaType"])
			}
			if vals, put, err = d.keep(ctx, c); err != nil {
				return err
			}
		}
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		_, doc, err = d.replace(ctx, r, nil, vals, by)
		return err
	})
	if err != nil {
		d.drop(ctx, put...)
	}
	return doc, err
}

// replace makes the content in vals the document's, as the next revision,
// in one write with ops before it, when the row is still as r read it. It
// indexes the document, tells those it newly mentions, deletes the blobs
// of the content before, and answers the results of ops and the document.
func (d *Documents) replace(ctx context.Context, r data.Row, ops []data.Op, vals api.Values, by string) ([]data.Result, Document, error) {
	patch := make(api.Values, len(vals)+3)
	for k, v := range vals {
		patch[k] = v
	}
	patch["revision"] = int64(revisionOf(r) + 1)
	patch["indexedAt"] = time.Now()
	if by != "" {
		patch["editedBy"] = by
	}
	u := &data.Update{Collection: documentsRef, ID: r.ID, Patch: patch, IfRev: &r.Rev}
	rs, err := d.data.Batch(ctx, actor, append(ops, data.Op{Update: u}), "")
	if err != nil {
		if errors.Is(err, api.ErrNotFound) {
			return nil, Document{}, fmt.Errorf("no such document: %w", api.ErrNotFound)
		}
		return nil, Document{}, err
	}
	title := str(r.Values["title"])
	if title == "" {
		title = str(vals["contentTitle"])
	}
	d.drop(ctx, blobIDs(r)...)
	d.index(ctx, r.ID)
	d.mentioned(ctx, r.ID, title, by, mentionsOf(r.Values["mentions"]), mentionsOf(vals["mentions"]))
	return rs, documentOf(*rs[len(ops)].Row), nil
}

// Describe sets a document's preview or search text, when its content is at
// revision: nil keeps what it has, and an empty text takes it away. Otherwise
// it changes nothing and fails with a StaleError.
func (d *Documents) Describe(ctx context.Context, id [16]byte, revision uint64, preview *string, search io.Reader) error {
	if preview != nil && len(*preview) > MaxPreview {
		return fmt.Errorf("a preview is at most %d bytes, not %d: %w", MaxPreview, len(*preview), api.ErrInvalid)
	}
	var patch api.Values
	var put [][16]byte
	err := d.atRevision(ctx, id, revision, func(r data.Row) error {
		if patch == nil { // the bytes are read once, and not at all for a stale call
			patch = api.Values{}
			if preview != nil {
				patch["preview"] = emptyIsNone(*preview)
			}
			if search != nil {
				b, err := d.blobs.Put(ctx, blobs.Put{Name: "search-text", ContentType: "text/plain", By: actor.Principal}, search)
				if err != nil {
					return err
				}
				patch["searchBlob"], patch["searchSize"] = nil, nil
				if b.Size > 0 {
					patch["searchBlob"], patch["searchSize"] = ids.Hex(b.ID), int64(b.Size)
					put = [][16]byte{b.ID}
				} else {
					d.drop(ctx, b.ID)
				}
			}
		}
		if len(patch) == 0 {
			return nil
		}
		if _, err := d.data.Update(ctx, actor, data.Update{Collection: documentsRef, ID: id, Patch: patch, IfRev: &r.Rev}, ""); err != nil {
			return err
		}
		if search != nil {
			if old, ok := blobID(r.Values["searchBlob"]); ok {
				d.drop(ctx, old)
			}
		}
		return nil
	})
	if err != nil {
		d.drop(ctx, put...)
		return err
	}
	d.index(ctx, id)
	return nil
}

func emptyIsNone(s string) any {
	if s == "" {
		return nil
	}
	return s
}
