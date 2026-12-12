package documents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// keep puts content and its texts in blobs and answers the fields of the row
// that holds them, and the blobs it put, which go with the row or, when the
// write fails, at once. It puts nothing when it fails.
func (d *Documents) keep(ctx context.Context, c Content) (api.Values, [][16]byte, error) {
	mt := strings.TrimSpace(c.MediaType)
	if _, ok := mediaTypeOf(mt); !ok {
		return nil, nil, fmt.Errorf("%q is not a media type such as text/markdown: %w", c.MediaType, api.ErrInvalid)
	}
	if c.Preview != nil && len(*c.Preview) > MaxPreview {
		return nil, nil, fmt.Errorf("a preview is at most %d bytes, not %d: %w", MaxPreview, len(*c.Preview), api.ErrInvalid)
	}
	in := c.Data
	if in == nil {
		in = strings.NewReader("")
	}
	// Text of up to MaxText is read first: its texts come from it.
	var ix Index
	derived := false
	if isText(mt) {
		head, err := io.ReadAll(io.LimitReader(in, MaxText+1))
		if err != nil {
			return nil, nil, err
		}
		in = io.MultiReader(bytes.NewReader(head), in)
		if derived = len(head) <= MaxText && utf8.Valid(head); derived {
			ix = derive(mt, string(head))
		}
	}
	var put [][16]byte
	fail := func(err error) (api.Values, [][16]byte, error) {
		d.drop(ctx, put...)
		return nil, nil, err
	}
	content, err := d.put(ctx, "content", mt, in)
	if err != nil {
		return fail(err)
	}
	put = append(put, content.ID)
	vals := api.Values{"mediaType": mt, "size": int64(content.Size), "sha256": content.SHA256, "contentBlob": ids.Hex(content.ID),
		"canReadText": derived, "contentTitle": truncate(ix.Title, MaxTitle), "mentions": mentionsValue(ix.Mentions),
		"preview": nil, "searchBlob": nil, "searchSize": nil}
	switch {
	case c.Preview != nil:
		vals["preview"] = emptyIsNone(*c.Preview)
	case derived:
		vals["preview"] = emptyIsNone(previewOf(ix.Text))
	}
	search := c.Search
	if search == nil && derived && ix.Text != "" {
		search = strings.NewReader(ix.Text)
	}
	if search != nil {
		b, err := d.put(ctx, "search-text", "text/plain", search)
		if err != nil {
			return fail(err)
		}
		if b.Size == 0 {
			d.drop(ctx, b.ID)
		} else {
			put = append(put, b.ID)
			vals["searchBlob"], vals["searchSize"] = ids.Hex(b.ID), int64(b.Size)
		}
	}
	return vals, put, nil
}

// put keeps bytes as a blob of the documents app.
func (d *Documents) put(ctx context.Context, name, contentType string, r io.Reader) (blobs.Blob, error) {
	return d.blobs.Put(ctx, blobs.Put{Name: name, ContentType: contentType, By: actor.Principal}, r)
}

// link makes the blobs of a document's or version's content again, as
// records of their own that share its bytes, and answers the fields of the
// row that holds them, and the blobs it made.
func (d *Documents) link(ctx context.Context, from data.Row) (api.Values, [][16]byte, error) {
	vals := api.Values{}
	for _, f := range []string{"mediaType", "size", "sha256", "preview", "searchSize", "contentTitle", "mentions", "canReadText"} {
		vals[f] = from.Values[f]
	}
	var made [][16]byte
	for field, name := range map[string]string{"contentBlob": "content", "searchBlob": "search-text"} {
		vals[field] = nil
		id, ok := blobID(from.Values[field])
		if !ok {
			continue
		}
		b, err := d.blobs.Get(ctx, id)
		if err == nil {
			b, err = d.blobs.Link(ctx, b, name, actor.Principal)
		}
		if err != nil {
			d.drop(ctx, made...)
			return nil, nil, err
		}
		made = append(made, b.ID)
		vals[field] = ids.Hex(b.ID)
	}
	return vals, made, nil
}

// blobIDs are the blobs a row holds.
func blobIDs(r data.Row) [][16]byte {
	var out [][16]byte
	for _, f := range []string{"contentBlob", "searchBlob"} {
		if id, ok := blobID(r.Values[f]); ok {
			out = append(out, id)
		}
	}
	return out
}

// drop deletes blobs no row holds. When that fails the records stay, so it
// is logged and not returned.
func (d *Documents) drop(ctx context.Context, blobs ...[16]byte) {
	for _, id := range blobs {
		if _, err := d.blobs.Delete(context.WithoutCancel(ctx), id); err != nil {
			d.log.Warn("cannot delete a blob no document holds", "blob", ids.Hex(id), "err", err)
		}
	}
}

// Part is what of a document to read.
type Part string

// The parts of a document.
const (
	PartContent    Part = "content"
	PartSearchText Part = "search_text"
)

// source is the blob that holds a part of a document, or of one of its
// versions, with its media type and the document's revision.
func (d *Documents) source(ctx context.Context, id [16]byte, version *[16]byte, p Part) (blobs.Blob, string, uint64, error) {
	r, err := d.get(ctx, id)
	if err != nil {
		return blobs.Blob{}, "", 0, err
	}
	revision, row := revisionOf(r), r
	if version != nil {
		if row, err = d.versionRow(ctx, id, *version); err != nil {
			return blobs.Blob{}, "", 0, err
		}
	}
	field, mediaType := "contentBlob", str(row.Values["mediaType"])
	if p == PartSearchText {
		field, mediaType = "searchBlob", "text/plain"
	}
	blob, ok := blobID(row.Values[field])
	if !ok {
		return blobs.Blob{}, "", 0, fmt.Errorf("the document has no %s: %w", strings.ReplaceAll(string(p), "_", " "), api.ErrNotFound)
	}
	b, err := d.blobs.Get(ctx, blob)
	return b, mediaType, revision, err
}

// Data is bytes of a document.
type Data struct {
	MediaType string
	Size      uint64 // of the whole part
	Revision  uint64
	// Reader reads the bytes asked for. The caller closes it.
	Reader io.ReadCloser
}

// Read opens a part of a document, or of one of its versions, from offset
// for length bytes: all to the end when length is 0. A read past the end
// fails with blobs.ErrRange.
func (d *Documents) Read(ctx context.Context, id [16]byte, version *[16]byte, p Part, offset, length uint64) (Data, error) {
	b, mediaType, revision, err := d.source(ctx, id, version, p)
	if err != nil {
		return Data{}, err
	}
	rc, _, err := d.blobs.Open(b, offset, length)
	if err != nil {
		return Data{}, err
	}
	return Data{MediaType: mediaType, Size: b.Size, Revision: revision, Reader: rc}, nil
}

// Text is a part of a document as text.
type Text struct {
	MediaType string
	Text      string
	Revision  uint64
}

// CanReadText reads bytes only for older documents that did not keep
// the result of the check at the time of writing.
func (d *Documents) CanReadText(ctx context.Context, doc Document) bool {
	if doc.textKnown {
		return doc.text
	}
	if !isText(doc.MediaType) || doc.Size > MaxText {
		return false
	}
	got, err := d.ReadText(ctx, doc.ID, nil, PartContent)
	return err == nil && got.Revision == doc.Revision
}

// ReadText reads a part of a document, or of one of its versions, as text.
// Content that is not of a text type, is over MaxText or is not UTF-8 fails
// with api.ErrPrecondition.
func (d *Documents) ReadText(ctx context.Context, id [16]byte, version *[16]byte, p Part) (Text, error) {
	b, mediaType, revision, err := d.source(ctx, id, version, p)
	if err != nil {
		return Text{}, err
	}
	switch {
	case !isText(mediaType) && p == PartContent:
		return Text{}, fmt.Errorf("content of type %s is not text, read it as bytes: %w", mediaType, api.ErrPrecondition)
	case b.Size > MaxText:
		return Text{}, fmt.Errorf("%d bytes are over the %d a text is read as, read them as bytes: %w", b.Size, MaxText, api.ErrPrecondition)
	}
	rc, _, err := d.blobs.Open(b, 0, 0)
	if err != nil {
		return Text{}, err
	}
	defer rc.Close()
	raw, err := io.ReadAll(rc)
	if err != nil {
		return Text{}, err
	}
	if !utf8.Valid(raw) {
		return Text{}, fmt.Errorf("the bytes are not UTF-8 text, read them as bytes: %w", api.ErrPrecondition)
	}
	return Text{MediaType: mediaType, Text: string(raw), Revision: revision}, nil
}

// searchText is up to max bytes of a document's search text, which are
// valid UTF-8 whatever the writer gave.
func (d *Documents) searchText(ctx context.Context, r data.Row, max uint64) (string, error) {
	id, ok := blobID(r.Values["searchBlob"])
	if !ok {
		return "", nil
	}
	b, err := d.blobs.Get(ctx, id)
	if err != nil {
		return "", err
	}
	rc, _, err := d.blobs.Open(b, 0, max)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	raw, err := io.ReadAll(rc)
	return strings.ToValidUTF8(string(raw), ""), err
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
	MediaType string
	Size      uint64
	Preview   string
}

func versionInsert(id [16]byte, kind, name string, vals api.Values, by string) data.Insert {
	vals["document"], vals["kind"] = URI(id), kind
	if name = truncate(strings.TrimSpace(name), 200); name != "" {
		vals["name"] = name
	}
	if by != "" {
		vals["madeBy"] = by
	}
	return data.Insert{Collection: versionsRef, Values: vals}
}

// SaveVersion saves the document's content now as a version, naming its
// bytes rather than copying them.
func (d *Documents) SaveVersion(ctx context.Context, id [16]byte, kind, name, by string) (Version, error) {
	switch kind {
	case VersionNamed, VersionRestore:
	default:
		return Version{}, fmt.Errorf("a version is named or restore, not %q: %w", kind, api.ErrInvalid)
	}
	r, err := d.get(ctx, id)
	if err != nil {
		return Version{}, err
	}
	vals, made, err := d.link(ctx, r)
	if err != nil {
		return Version{}, err
	}
	row, err := d.data.Insert(ctx, actor, versionInsert(id, kind, name, vals, by), "")
	if err != nil {
		d.drop(ctx, made...)
		return Version{}, err
	}
	return versionOf(row), nil
}

// Restore makes a version the document's content again, as its next
// revision, and answers the version it saved of the content before, in the
// same write, with the document.
func (d *Documents) Restore(ctx context.Context, id, version [16]byte, by string) (Version, Document, error) {
	v, err := d.versionRow(ctx, id, version)
	if err != nil {
		return Version{}, Document{}, err
	}
	for range maxAttempts {
		r, err := d.get(ctx, id)
		if err != nil {
			return Version{}, Document{}, err
		}
		before, made, err := d.link(ctx, r)
		if err != nil {
			return Version{}, Document{}, err
		}
		vals, again, err := d.link(ctx, v)
		made = append(made, again...)
		if err != nil {
			d.drop(ctx, made...)
			return Version{}, Document{}, err
		}
		ins := versionInsert(id, VersionRestore, "", before, by)
		rs, doc, err := d.replace(ctx, r, []data.Op{{Insert: &ins}}, vals, by)
		if errors.Is(err, api.ErrConflict) {
			d.drop(ctx, made...)
			continue
		}
		if err != nil {
			d.drop(ctx, made...)
			return Version{}, Document{}, err
		}
		return versionOf(*rs[0].Row), doc, nil
	}
	return Version{}, Document{}, fmt.Errorf("the document keeps changing under the restore, try again: %w", api.ErrConflict)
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

// versionRow is a version of a document.
func (d *Documents) versionRow(ctx context.Context, id, version [16]byte) (data.Row, error) {
	rs, err := d.data.Get(ctx, actor, versionsRef, [][16]byte{version}, false)
	if err != nil {
		return data.Row{}, err
	}
	if len(rs) == 0 || documentIDOf(rs[0]) != id {
		return data.Row{}, fmt.Errorf("no such version: %w", api.ErrNotFound)
	}
	return rs[0], nil
}

func documentIDOf(r data.Row) [16]byte {
	id, _ := documentID(r.Values["document"])
	return id
}
