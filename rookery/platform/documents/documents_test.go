package documents_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/documents"
	"github.com/aiviarium/rookery/rookery/platform/entities"
	pgblobs "github.com/aiviarium/rookery/rookery/platform/pg/blobs"
	pgdata "github.com/aiviarium/rookery/rookery/platform/pg/data"
	pgentities "github.com/aiviarium/rookery/rookery/platform/pg/entities"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
	sqlblobs "github.com/aiviarium/rookery/rookery/platform/sqlite/blobs"
	sqldata "github.com/aiviarium/rookery/rookery/platform/sqlite/data"
	sqlentities "github.com/aiviarium/rookery/rookery/platform/sqlite/entities"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/sqlitetest"
)

const space = "space://0123456789abcdef0123456789abcdef"

// env is the documents' parts on one backend, with blobs that hold up to 4 MiB.
type env struct {
	ctx   context.Context
	data  data.Storage
	p     *apitest.Fake
	blobs *blobs.Blobs
	dir   string // the blobs' files
	ents  *entities.Entities
	docs  *documents.Documents
}

type backend struct {
	name string
	open func(t *testing.T, e *env)
}

var backends = []backend{
	{"postgres", func(t *testing.T, e *env) {
		pool := pgtest.Pool(t, pgtest.URL(t))
		var err error
		e.data, err = pgdata.New(pgdata.Options{Pool: pool, Platform: e.p})
		must(t, err)
		e.blobs, err = blobs.Open(blobs.Options{Storage: pgblobs.Storage{Pool: pool}, Dir: e.dir, MaxSize: 4 << 20})
		must(t, err)
		e.ents, err = entities.New(entities.Options{Storage: pgentities.Storage{Pool: pool}, Platform: e.p})
		must(t, err)
	}},
	{"sqlite", func(t *testing.T, e *env) {
		s := sqlitetest.New(t).Open(t)
		var err error
		e.data, err = sqldata.New(sqldata.Options{Pool: s.Writer(), Platform: e.p})
		must(t, err)
		e.blobs, err = blobs.Open(blobs.Options{Storage: sqlblobs.Storage{DB: s.Writer()}, Dir: e.dir, MaxSize: 4 << 20})
		must(t, err)
		e.ents, err = entities.New(entities.Options{Storage: sqlentities.Storage{DB: s.Writer()}, Platform: e.p})
		must(t, err)
	}},
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// newEnv opens a backend, and the documents on it unless open is false.
func newEnv(t *testing.T, b backend, open bool) *env {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	e := &env{ctx: ctx, p: apitest.NewFake().Open(), dir: t.TempDir()}
	b.open(t, e)
	if open {
		e.reopen(t)
	}
	return e
}

func (e *env) reopen(t *testing.T) {
	t.Helper()
	var err error
	e.docs, err = documents.New(documents.Options{Data: e.data, Platform: e.p, Blobs: e.blobs, Entities: e.ents})
	must(t, err)
}

func (e *env) create(t *testing.T, n documents.NewDocument) documents.Document {
	t.Helper()
	n.Parent, n.CreatedBy = space, "user:a"
	doc, err := e.docs.Create(e.ctx, n)
	must(t, err)
	return doc
}

// records and files count the blobs' records and the files that hold their
// bytes, once for each hash.
func (e *env) records(t *testing.T) int {
	t.Helper()
	l, err := e.blobs.List(e.ctx)
	must(t, err)
	return len(l)
}

func (e *env) files(t *testing.T) int {
	t.Helper()
	l, _ := filepath.Glob(filepath.Join(e.dir, "*", "*"))
	return len(l)
}

func (e *env) read(t *testing.T, id [16]byte, version *[16]byte, p documents.Part) string {
	t.Helper()
	d, err := e.docs.Read(e.ctx, id, version, p, 0, 0)
	must(t, err)
	defer d.Reader.Close()
	b, err := io.ReadAll(d.Reader)
	must(t, err)
	return string(b)
}

func (e *env) text(t *testing.T, id [16]byte, p documents.Part) documents.Text {
	t.Helper()
	got, err := e.docs.ReadText(e.ctx, id, nil, p)
	must(t, err)
	return got
}

func md(s string) documents.Content { return documents.Content{Data: strings.NewReader(s)} }

func typed(mediaType string, b []byte) documents.Content {
	return documents.Content{MediaType: mediaType, Data: bytes.NewReader(b)}
}

func given(s string) *string { return &s }

func is(t *testing.T, what string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: %v, want %v", what, err, want)
	}
}

// A rule is checked on each backend, on documents of its own.
var rules = []struct {
	name string
	run  func(t *testing.T, e *env)
}{
	{"content_any_type", contentAnyType},
	{"content_as_text", contentAsText},
	{"texts_given_or_derived", textsGivenOrDerived},
	{"texts_follow_content", textsFollowContent},
	{"describe_at_revision", describeAtRevision},
	{"metadata_kept", metadataKept},
	{"edit_at_revision", editAtRevision},
	{"versions_name_content", versionsNameContent},
	{"document_access", documentAccess},
	{"document_index", documentIndex},
	{"mentions_notify", mentionsNotify},
}

func TestDocuments(t *testing.T) {
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			for _, r := range rules {
				t.Run("projects.documents."+r.name, func(t *testing.T) { r.run(t, newEnv(t, b, true)) })
			}
			t.Run("projects.documents.row_content_moved", func(t *testing.T) { rowContentMoved(t, newEnv(t, b, false)) })
		})
	}
}

func contentAnyType(t *testing.T, e *env) {
	pdf := make([]byte, 3000)
	for i := range pdf {
		pdf[i] = byte(i)
	}
	sum := sha256.Sum256(pdf)
	doc := e.create(t, documents.NewDocument{Title: "Report", Content: typed("application/pdf", pdf)})
	if doc.MediaType != "application/pdf" || doc.Size != 3000 || !bytes.Equal(doc.SHA256, sum[:]) || doc.Revision != 1 ||
		doc.Preview != "" || doc.SearchSize != 0 {
		t.Fatalf("%+v", doc)
	}
	if got := e.read(t, doc.ID, nil, documents.PartContent); got != string(pdf) {
		t.Fatalf("the content comes back as it was kept: %d bytes", len(got))
	}
	d, err := e.docs.Read(e.ctx, doc.ID, nil, documents.PartContent, 5, 10)
	must(t, err)
	part, _ := io.ReadAll(d.Reader)
	d.Reader.Close()
	if !bytes.Equal(part, pdf[5:15]) || d.Size != 3000 || d.MediaType != "application/pdf" || d.Revision != 1 {
		t.Fatalf("a range: %v %+v", part, d)
	}
	_, err = e.docs.Read(e.ctx, doc.ID, nil, documents.PartContent, 3001, 0)
	is(t, "a read past the end", err, blobs.ErrRange)
	_, err = e.docs.Read(e.ctx, doc.ID, nil, documents.PartSearchText, 0, 0)
	is(t, "a document without a search text", err, api.ErrNotFound)

	// A media type is type/subtype, and content stays under the blob limit,
	// leaving no blob behind when a later one of the same write is refused.
	before := e.records(t)
	_, err = e.docs.Create(e.ctx, documents.NewDocument{Parent: space, CreatedBy: "user:a", Content: typed("pdf", nil)})
	is(t, "a media type with no slash", err, api.ErrInvalid)
	_, err = e.docs.Create(e.ctx, documents.NewDocument{Parent: space, CreatedBy: "user:a", Content: typed("application/pdf", make([]byte, 5<<20))})
	is(t, "content over the blob limit", err, blobs.ErrTooLarge)
	big := typed("application/pdf", []byte("small"))
	big.Search = bytes.NewReader(make([]byte, 5<<20))
	_, err = e.docs.Create(e.ctx, documents.NewDocument{Parent: space, CreatedBy: "user:a", Content: big})
	is(t, "a search text over the blob limit", err, blobs.ErrTooLarge)
	if n := e.records(t); n != before {
		t.Fatalf("%d blobs, were %d: a refused write left some behind", n, before)
	}
}

func contentAsText(t *testing.T, e *env) {
	doc := e.create(t, documents.NewDocument{Content: md("# Plan\n\nBody *text*.")})
	got := e.text(t, doc.ID, documents.PartContent)
	if got.Text != "# Plan\n\nBody *text*." || got.MediaType != "text/markdown" || got.Revision != 1 {
		t.Fatalf("%+v", got)
	}
	if got := e.text(t, doc.ID, documents.PartSearchText); got.Text != "Plan\nBody text." || got.MediaType != "text/plain" {
		t.Fatalf("the search text: %+v", got)
	}
	pdf := e.create(t, documents.NewDocument{Content: typed("application/pdf", []byte("%PDF"))})
	_, err := e.docs.ReadText(e.ctx, pdf.ID, nil, documents.PartContent)
	is(t, "a PDF as text", err, api.ErrPrecondition)
	long := e.create(t, documents.NewDocument{Content: typed("text/plain", bytes.Repeat([]byte("a"), documents.MaxText+1))})
	_, err = e.docs.ReadText(e.ctx, long.ID, nil, documents.PartContent)
	is(t, "text over 1 MiB", err, api.ErrPrecondition)
	if d, err := e.docs.Read(e.ctx, long.ID, nil, documents.PartContent, 0, 0); err != nil || d.Size != documents.MaxText+1 {
		t.Fatalf("but as bytes: %+v %v", d, err)
	} else {
		d.Reader.Close()
	}
	latin := e.create(t, documents.NewDocument{Content: typed("text/plain", []byte("caf\xe9"))})
	_, err = e.docs.ReadText(e.ctx, latin.ID, nil, documents.PartContent)
	is(t, "text that is not UTF-8", err, api.ErrPrecondition)
	if !e.docs.CanReadText(e.ctx, doc) || e.docs.CanReadText(e.ctx, pdf) || e.docs.CanReadText(e.ctx, long) || e.docs.CanReadText(e.ctx, latin) {
		t.Fatal("only small, valid UTF-8 text has a text view")
	}
}

func textsGivenOrDerived(t *testing.T, e *env) {
	// Markdown, HTML and other text have their markup stripped.
	cases := []struct{ mediaType, content, title, search string }{
		{"text/markdown", "# Plan\n\nSee [Ada](user://x) and [the web](https://example.test/a).\n\n```\ncode\n```", "Plan", "Plan\nSee Ada and the web.\ncode"},
		{"text/html; charset=utf-8", "<html><head><title>Garden</title><style>p { color: red }</style></head><body><h1>Plan</h1>" +
			"<p>Fish &amp; chips <b>and</b> un<i>believ</i>able peas</p><script>alert(1)</script><ul><li>one</li><li>two</li></ul></body></html>",
			"Garden", "Garden\nPlan\nFish & chips and unbelievable peas\none\ntwo"},
		{"text/csv", "a,b\n1,2\n", "a,b", "a,b\n1,2\n"},
	}
	for _, c := range cases {
		doc := e.create(t, documents.NewDocument{Content: typed(c.mediaType, []byte(c.content))})
		if doc.Title != c.title || doc.Preview != strings.TrimSpace(c.search) || doc.SearchSize != uint64(len(c.search)) {
			t.Fatalf("%s: %+v", c.mediaType, doc)
		}
		if got := e.text(t, doc.ID, documents.PartSearchText).Text; got != c.search {
			t.Fatalf("%s: the search text is %q, not %q", c.mediaType, got, c.search)
		}
	}

	// The preview is the first 500 characters, cut at a word.
	words := strings.Repeat("alpha beta gamma ", 100)
	doc := e.create(t, documents.NewDocument{Content: md(words)})
	if len([]rune(doc.Preview)) > 500 || !strings.HasPrefix(words, doc.Preview) || !strings.HasPrefix(words[len(doc.Preview):], " ") || len(doc.Preview) < 480 {
		t.Fatalf("a preview cut at a word: %q", doc.Preview)
	}
	one := e.create(t, documents.NewDocument{Content: md(strings.Repeat("é", 600))})
	if len([]rune(one.Preview)) != 500 {
		t.Fatalf("a word with no break is cut at 500 characters: %d", len([]rune(one.Preview)))
	}

	// What the writer gives wins, each text for itself, for any type.
	c := md("# Own words")
	c.Preview = given("A summary.")
	if doc := e.create(t, documents.NewDocument{Content: c}); doc.Preview != "A summary." ||
		e.text(t, doc.ID, documents.PartSearchText).Text != "Own words" {
		t.Fatalf("a given preview and a derived search text: %+v", doc)
	}
	c = typed("application/pdf", []byte("%PDF"))
	c.Preview, c.Search = given("Annual report"), strings.NewReader("revenue grew")
	doc = e.create(t, documents.NewDocument{Content: c})
	if doc.Preview != "Annual report" || e.text(t, doc.ID, documents.PartSearchText).Text != "revenue grew" || doc.SearchSize != 12 {
		t.Fatalf("given texts: %+v", doc)
	}
	c = md("text")
	c.Preview = given(strings.Repeat("x", documents.MaxPreview+1))
	_, err := e.docs.Create(e.ctx, documents.NewDocument{Parent: space, CreatedBy: "user:a", Content: c})
	is(t, "a preview over 4 KiB", err, api.ErrInvalid)
	if doc := e.create(t, documents.NewDocument{Title: "Mine", Content: md("# Theirs")}); doc.Title != "Mine" {
		t.Fatalf("the title given wins: %q", doc.Title)
	}
	if doc := e.create(t, documents.NewDocument{Content: typed("application/pdf", []byte("%PDF"))}); doc.Title != "Untitled" {
		t.Fatalf("no title and no text: %q", doc.Title)
	}
}

func textsFollowContent(t *testing.T, e *env) {
	c := typed("application/pdf", []byte("%PDF one"))
	c.Preview, c.Search = given("The first report"), strings.NewReader("first words")
	doc := e.create(t, documents.NewDocument{Content: c})
	records := e.records(t)

	// New content of a type that cannot be read has none until given.
	next, err := e.docs.Edit(e.ctx, doc.ID, 1, typed("application/pdf", []byte("%PDF two")), "user:a")
	must(t, err)
	if next.Revision != 2 || next.Preview != "" || next.SearchSize != 0 {
		t.Fatalf("the texts of the content before went with it: %+v", next)
	}
	_, err = e.docs.ReadText(e.ctx, doc.ID, nil, documents.PartSearchText)
	is(t, "the search text after the edit", err, api.ErrNotFound)
	if n := e.records(t); n != records-1 {
		t.Fatalf("%d blobs, want the content's and not the search text's: %d", n, records-1)
	}
	// Text is derived again, and what is given wins.
	if next, err = e.docs.Edit(e.ctx, doc.ID, 2, documents.Content{MediaType: "text/markdown", Data: strings.NewReader("# Notes\n\nfresh")}, "user:a"); err != nil ||
		next.Preview != "Notes\nfresh" || next.MediaType != "text/markdown" {
		t.Fatalf("derived again: %+v %v", next, err)
	}
	c = typed("application/pdf", []byte("%PDF three"))
	c.Search = strings.NewReader("third words")
	if next, err = e.docs.Edit(e.ctx, doc.ID, 3, c, "user:a"); err != nil || next.Preview != "" || e.text(t, doc.ID, documents.PartSearchText).Text != "third words" {
		t.Fatalf("given again: %+v %v", next, err)
	}
}

func describeAtRevision(t *testing.T, e *env) {
	doc := e.create(t, documents.NewDocument{Content: typed("application/pdf", []byte("%PDF one"))})
	// A worker that read revision 1 gives its texts.
	must(t, e.docs.Describe(e.ctx, doc.ID, 1, given("Scanned letter"), strings.NewReader("dear sir")))
	got, err := e.docs.Get(e.ctx, doc.ID)
	must(t, err)
	if got.Revision != 1 || got.Preview != "Scanned letter" || got.SearchSize != 8 || e.text(t, doc.ID, documents.PartSearchText).Text != "dear sir" {
		t.Fatalf("%+v", got)
	}
	// Absent keeps what there is, and empty takes it away.
	must(t, e.docs.Describe(e.ctx, doc.ID, 1, given("Letter"), nil))
	must(t, e.docs.Describe(e.ctx, doc.ID, 1, nil, strings.NewReader("")))
	if got, _ = e.docs.Get(e.ctx, doc.ID); got.Preview != "Letter" || got.SearchSize != 0 || e.records(t) != 1 {
		t.Fatalf("%+v, %d blobs", got, e.records(t))
	}
	// The content moved on: the worker's texts are for what it read.
	if _, err := e.docs.Edit(e.ctx, doc.ID, 1, typed("application/pdf", []byte("%PDF two")), "user:a"); err != nil {
		t.Fatal(err)
	}
	before := e.records(t)
	err = e.docs.Describe(e.ctx, doc.ID, 1, given("Old"), strings.NewReader("old words"))
	var stale *documents.StaleError
	if !errors.As(err, &stale) || stale.Revision != 2 || !errors.Is(err, api.ErrConflict) {
		t.Fatalf("describing a past revision: %v", err)
	}
	if got, _ = e.docs.Get(e.ctx, doc.ID); got.Preview != "" || got.SearchSize != 0 || e.records(t) != before {
		t.Fatalf("a stale describe changed %+v, and left %d blobs, not %d", got, e.records(t), before)
	}
	is(t, "a preview over 4 KiB", e.docs.Describe(e.ctx, doc.ID, 2, given(strings.Repeat("x", documents.MaxPreview+1)), nil), api.ErrInvalid)
}

func metadataKept(t *testing.T, e *env) {
	meta := api.Values{"owner": "ada", "pages": int64(12), "tags": []any{"a", "b"}, "nested": api.Values{"ok": true, "raw": []byte{1, 2}}}
	doc := e.create(t, documents.NewDocument{Content: md("x"), Metadata: meta})
	if got, _ := e.docs.Get(e.ctx, doc.ID); !reflect.DeepEqual(got.Metadata, meta) {
		t.Fatalf("%v", got.Metadata)
	}
	// An update replaces all of it.
	upd, err := e.docs.Update(e.ctx, doc.ID, documents.Change{Metadata: api.Values{"only": "this"}}, "user:b")
	if err != nil || !reflect.DeepEqual(upd.Metadata, api.Values{"only": "this"}) || upd.UpdatedBy != "user:b" {
		t.Fatalf("%+v %v", upd, err)
	}
	if upd, err = e.docs.Update(e.ctx, doc.ID, documents.Change{Metadata: api.Values{}}, "user:b"); err != nil || len(upd.Metadata) != 0 {
		t.Fatalf("emptied: %+v %v", upd, err)
	}
	big := api.Values{"text": strings.Repeat("x", documents.MaxMetadata)}
	_, err = e.docs.Update(e.ctx, doc.ID, documents.Change{Metadata: big}, "user:b")
	is(t, "metadata over 64 KiB", err, api.ErrInvalid)
	_, err = e.docs.Create(e.ctx, documents.NewDocument{Parent: space, CreatedBy: "user:a", Metadata: big})
	is(t, "a document with metadata over 64 KiB", err, api.ErrInvalid)
	// A title alone leaves the metadata.
	if _, err = e.docs.Update(e.ctx, doc.ID, documents.Change{Metadata: meta}, ""); err != nil {
		t.Fatal(err)
	}
	if upd, err = e.docs.Update(e.ctx, doc.ID, documents.Change{Title: given("Renamed")}, ""); err != nil || upd.Title != "Renamed" || !reflect.DeepEqual(upd.Metadata, meta) {
		t.Fatalf("%+v %v", upd, err)
	}
}

func editAtRevision(t *testing.T, e *env) {
	doc := e.create(t, documents.NewDocument{Content: md("first")})
	next, err := e.docs.Edit(e.ctx, doc.ID, 1, documents.Content{Data: strings.NewReader("second")}, "user:a")
	if err != nil || next.Revision != 2 || next.MediaType != "text/markdown" || next.UpdatedBy != "user:a" {
		t.Fatalf("an edit keeps the media type: %+v %v", next, err)
	}
	before := e.records(t)
	_, err = e.docs.Edit(e.ctx, doc.ID, 1, typed("application/pdf", []byte("lost")), "user:b")
	var stale *documents.StaleError
	if !errors.As(err, &stale) || stale.Revision != 2 || !errors.Is(err, api.ErrConflict) {
		t.Fatalf("a stale edit: %v", err)
	}
	// It changed nothing and put nothing, even when its content reads on.
	_, err = e.docs.Edit(e.ctx, doc.ID, 2, typed("application/pdf", make([]byte, 5<<20)), "user:b")
	is(t, "an edit over the blob limit", err, blobs.ErrTooLarge)
	c := typed("application/pdf", []byte("lost"))
	c.Search = bytes.NewReader(make([]byte, 5<<20))
	_, err = e.docs.Edit(e.ctx, doc.ID, 2, c, "user:b")
	is(t, "an edit whose search text is over the limit", err, blobs.ErrTooLarge)
	_, err = e.docs.Edit(e.ctx, doc.ID, 2, typed("nonsense", nil), "user:b")
	is(t, "an edit with no media type", err, api.ErrInvalid)
	if got := e.text(t, doc.ID, documents.PartContent); got.Text != "second" || got.Revision != 2 || e.records(t) != before {
		t.Fatalf("after the refused edits: %+v, %d blobs, not %d", got, e.records(t), before)
	}
	_, err = e.docs.Edit(e.ctx, [16]byte{1}, 1, md("x"), "user:a")
	is(t, "an edit of a document that is not there", err, api.ErrNotFound)
}

func versionsNameContent(t *testing.T, e *env) {
	c := typed("application/pdf", []byte("%PDF one"))
	c.Preview, c.Search = given("One"), strings.NewReader("first words")
	doc := e.create(t, documents.NewDocument{Content: c})
	files, records := e.files(t), e.records(t)
	v, err := e.docs.SaveVersion(e.ctx, doc.ID, documents.VersionNamed, "v1", "user:a")
	if err != nil || v.Name != "v1" || v.MediaType != "application/pdf" || v.Size != 8 || v.Preview != "One" || v.Kind != documents.VersionNamed {
		t.Fatalf("%+v %v", v, err)
	}
	// The version has blobs of its own, for the bytes the document has.
	if e.files(t) != files || e.records(t) != records+2 {
		t.Fatalf("%d files, %d blobs; the version should share the %d files and add two blobs to %d", e.files(t), e.records(t), files, records)
	}
	next, err := e.docs.Edit(e.ctx, doc.ID, 1, documents.Content{MediaType: "text/markdown", Data: strings.NewReader("# Two")}, "user:a")
	must(t, err)
	if e.files(t) != files+2 {
		t.Fatalf("%d files, want the version's %d and the new content's and search text's", e.files(t), files)
	}
	if got := e.read(t, doc.ID, &v.ID, documents.PartContent); got != "%PDF one" {
		t.Fatalf("the version's content: %q", got)
	}
	if got := e.text(t, doc.ID, documents.PartContent); got.Text != "# Two" {
		t.Fatalf("the content: %+v", got)
	}
	if vt, err := e.docs.ReadText(e.ctx, doc.ID, &v.ID, documents.PartSearchText); err != nil || vt.Text != "first words" || vt.Revision != next.Revision {
		t.Fatalf("the version's search text, at the revision the document is at: %+v %v", vt, err)
	}
	// A restore makes the version the content again, texts and type with it,
	// as a new revision, and saves what it replaces.
	before, restored, err := e.docs.Restore(e.ctx, doc.ID, v.ID, "user:a")
	if err != nil || before.Kind != documents.VersionRestore || before.MediaType != "text/markdown" || restored.Revision != 3 ||
		restored.MediaType != "application/pdf" || restored.Preview != "One" {
		t.Fatalf("restore: %+v %+v %v", before, restored, err)
	}
	if !e.docs.CanReadText(e.ctx, next) || e.docs.CanReadText(e.ctx, restored) {
		t.Fatal("text availability did not follow the restored version")
	}
	if got := e.read(t, doc.ID, nil, documents.PartContent); got != "%PDF one" || e.text(t, doc.ID, documents.PartSearchText).Text != "first words" {
		t.Fatalf("restored: %q", got)
	}
	if got := e.read(t, doc.ID, &before.ID, documents.PartContent); got != "# Two" {
		t.Fatalf("the version before the restore: %q", got)
	}
	if vs, err := e.docs.Versions(e.ctx, doc.ID, 10); err != nil || len(vs) != 2 || vs[0].ID != before.ID {
		t.Fatalf("newest first: %v %v", vs, err)
	}
	other := e.create(t, documents.NewDocument{Content: md("other")})
	_, err = e.docs.Read(e.ctx, other.ID, &v.ID, documents.PartContent, 0, 0)
	is(t, "another document's version", err, api.ErrNotFound)
	_, _, err = e.docs.Restore(e.ctx, other.ID, v.ID, "user:a")
	is(t, "restoring another document's version", err, api.ErrNotFound)

	// A delete takes the blobs of the document and of its versions.
	if ok, err := e.docs.Delete(e.ctx, doc.ID); !ok || err != nil {
		t.Fatalf("delete: %v %v", ok, err)
	}
	if n := e.records(t); n != 2 { // other's content and search text
		t.Fatalf("%d blobs after the delete, want those of the other document", n)
	}
}

func documentAccess(t *testing.T, e *env) {
	_, err := e.docs.Create(e.ctx, documents.NewDocument{Parent: "nope", CreatedBy: "user:a"})
	is(t, "a parent that is no URI", err, api.ErrInvalid)
	doc := e.create(t, documents.NewDocument{Title: " Plan ", Content: md("# Plan")})
	if doc.Title != "Plan" || doc.Space == nil || doc.CreatedBy != "user:a" || doc.Rank == "" {
		t.Fatalf("%+v", doc)
	}
	// It inherits the space's grants, and its maker owns it.
	_, err = e.p.Access().Grant(e.ctx, api.ResourceGrant{Resource: space, Principal: "user:b", Level: api.LevelView})
	must(t, err)
	for who, want := range map[string]api.Level{"user:a": api.LevelManage, "user:b": api.LevelView, "user:c": api.LevelNone} {
		if l, err := e.p.Access().Level(e.ctx, who, nil, doc.URI()); err != nil || l != want {
			t.Fatalf("%s holds %v (%v), want %v", who, l, err, want)
		}
	}
	if list, err := e.docs.List(e.ctx, space); err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	if ok, err := e.docs.Delete(e.ctx, doc.ID); !ok || err != nil {
		t.Fatalf("delete: %v %v", ok, err)
	}
	if _, err := e.docs.Get(e.ctx, doc.ID); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("a deleted document: %v", err)
	}
	if l, _ := e.p.Access().Level(e.ctx, "user:a", nil, doc.URI()); l != api.LevelNone {
		t.Fatalf("a deleted document's owner keeps %v", l)
	}
	if ok, err := e.docs.Delete(e.ctx, doc.ID); ok || err != nil {
		t.Fatalf("a second delete: %v %v", ok, err)
	}
	if n := e.records(t); n != 0 {
		t.Fatalf("%d blobs left", n)
	}
}

func documentIndex(t *testing.T, e *env) {
	viewer := entities.Viewer{Admin: true}
	find := func(text string) []entities.Hit {
		r, err := e.ents.Search(e.ctx, viewer, entities.Search{Text: text})
		must(t, err)
		return r.Hits
	}
	html := e.create(t, documents.NewDocument{Content: typed("text/html", []byte("<h1>Orchard</h1><p>kestrel nests</p><script>hidden()</script>"))})
	if hits := find("kestrel"); len(hits) != 1 || hits[0].Entity.URI != html.URI() {
		t.Fatalf("HTML found by its words: %+v", hits)
	}
	if hits := find("hidden"); len(hits) != 0 {
		t.Fatalf("markup is no text: %+v", hits)
	}
	// Texts given later reach the index, as do texts of other content.
	pdf := e.create(t, documents.NewDocument{Content: typed("application/pdf", []byte("%PDF"))})
	if hits := find("falconry"); len(hits) != 0 {
		t.Fatalf("%+v", hits)
	}
	must(t, e.docs.Describe(e.ctx, pdf.ID, 1, nil, strings.NewReader("a treatise on falconry")))
	if hits := find("falconry"); len(hits) != 1 || hits[0].Entity.URI != pdf.URI() {
		t.Fatalf("a described PDF found: %+v", hits)
	}
	// Only Markdown mentions.
	link := "see [Ada](user://0123456789abcdef0123456789abcd01)"
	mdDoc := e.create(t, documents.NewDocument{Content: md(link)})
	txt := e.create(t, documents.NewDocument{Content: typed("text/plain", []byte(link))})
	refs := func(doc documents.Document) int {
		r, err := e.ents.References(e.ctx, viewer, doc.URI(), false)
		must(t, err)
		return len(r)
	}
	if refs(mdDoc) != 1 || refs(txt) != 0 {
		t.Fatalf("references: %d from the Markdown, %d from the plain text", refs(mdDoc), refs(txt))
	}
	if ok, _ := e.docs.Delete(e.ctx, html.ID); !ok {
		t.Fatal("delete")
	}
	if hits := find("kestrel"); len(hits) != 0 {
		t.Fatalf("a deleted document is found: %+v", hits)
	}
}

func mentionsNotify(t *testing.T, e *env) {
	uri := func(principal string) string {
		u, err := e.p.Users().Seen(e.ctx, principal)
		must(t, err)
		return "user://" + hex.EncodeToString(u.ID[:])
	}
	uri("user:first") // the first person seen becomes an administrator
	ma, mb := uri("user:a"), uri("user:b")
	_, err := e.p.Access().Grant(e.ctx, api.ResourceGrant{Resource: space, Principal: "user:b", Level: api.LevelView})
	must(t, err)
	doc := e.create(t, documents.NewDocument{Title: "Plan", Content: md("hello")})
	rev := doc.Revision
	inbox := func(who string) []api.Notification {
		pg, err := e.p.Notify().List(e.ctx, who, api.NotifyQuery{})
		must(t, err)
		return pg.Notifications
	}
	// A new mention tells the person once, if they may read it and did not
	// write it.
	for range 2 {
		next, err := e.docs.Edit(e.ctx, doc.ID, rev, md("hi [a]("+ma+") [b]("+mb+")"), "user:a")
		must(t, err)
		rev = next.Revision
	}
	if n := inbox("user:a"); len(n) != 0 {
		t.Fatalf("the author is told of their own mention: %+v", n)
	}
	if n := inbox("user:b"); len(n) != 1 || n[0].Kind != documents.MentionKind || n[0].Link != documents.URI(doc.ID) {
		t.Fatalf("%+v", n)
	}
	// Text that is not Markdown mentions no one.
	plain := e.create(t, documents.NewDocument{Content: typed("text/plain", []byte("[b]("+mb+")"))})
	if _, err := e.docs.Edit(e.ctx, plain.ID, 1, typed("text/html", []byte(`<a href="`+mb+`">[b](`+mb+`)</a>`)), "user:a"); err != nil {
		t.Fatal(err)
	}
	if n := inbox("user:b"); len(n) != 1 {
		t.Fatalf("a person is told of a mention in Markdown only: %+v", n)
	}
}

// oldDeclarations are the collections as a store has them from before
// documents kept their content in blobs: Markdown in the rows.
const oldDeclarations = `{"collections": [
  {"name": "documents", "scope": "global", "access": {"admin": true},
   "indexes": [["parent"], ["space"]],
   "fields": [
    {"name": "space", "type": "text"},
    {"name": "parent", "type": "text", "required": true},
    {"name": "title", "type": "text", "maxLength": 4096},
    {"name": "contentTitle", "type": "text"},
    {"name": "searchText", "type": "longtext", "maxLength": 1048576},
    {"name": "mentions", "type": "json"},
    {"name": "rank", "type": "order", "group": "parent"},
    {"name": "content", "type": "longtext", "maxLength": 1048576},
    {"name": "revision", "type": "integer"},
    {"name": "indexedAt", "type": "datetime"},
    {"name": "madeBy", "type": "text"},
    {"name": "editedBy", "type": "text"}]},
  {"name": "versions", "scope": "global", "access": {"admin": true},
   "fields": [
    {"name": "document", "type": "ref", "collection": "documents", "to": "document", "onDelete": "cascade", "required": true},
    {"name": "kind", "type": "enum", "values": ["named", "restore"]},
    {"name": "name", "type": "text"},
    {"name": "content", "type": "longtext", "maxLength": 1048576},
    {"name": "madeBy", "type": "text"}]}
]}`

// stopping is a store that fails the first step that drops a field, as a
// process that stops there would.
type stopping struct {
	data.Storage
	stopped bool
}

func (s *stopping) Alter(ctx context.Context, app string, step data.Step) error {
	if !s.stopped {
		s.stopped = true
		return errors.New("the process stopped")
	}
	return s.Storage.Alter(ctx, app, step)
}

func rowContentMoved(t *testing.T, e *env) {
	old, err := data.ParseDeclarations([]byte(oldDeclarations))
	must(t, err)
	must(t, e.data.Install(e.ctx, documents.App, old))
	insert := func(coll string, vals api.Values) data.Row {
		t.Helper()
		in := data.Insert{Collection: documents.Ref(coll), Values: vals}
		if coll == "documents" {
			in.Ops = []data.FieldOp{{Field: "rank", Op: "place", Value: data.Place{}}}
		}
		r, err := e.data.Insert(e.ctx, api.System, in, "")
		must(t, err)
		return r
	}
	plan := insert("documents", api.Values{"parent": space, "space": space[len("space://"):], "madeBy": "user:a", "editedBy": "user:b",
		"content": "# Old plan\n\nSee [Ada](user://x).", "revision": int64(3), "contentTitle": "Old plan", "searchText": "Old plan\nSee Ada.",
		"mentions": []any{"user://x"}})
	empty := insert("documents", api.Values{"parent": space, "content": "", "revision": int64(1)})
	insert("versions", api.Values{"document": documents.URI(plan.ID), "kind": "named", "name": "v1", "content": "# Draft"})

	// The process stops after the content moved, before the fields are
	// dropped: the next start finds the rows moved and drops them.
	stop := &stopping{Storage: e.data}
	if _, err := documents.New(documents.Options{Data: stop, Platform: e.p, Blobs: e.blobs}); err == nil {
		t.Fatal("the stopped process opened the documents")
	}
	moved := e.records(t)
	e.reopen(t)
	if n := e.records(t); n != moved || n != 5 { // the plan's content and search text, the empty one's content, the version's both
		t.Fatalf("%d blobs, %d after the first start: each row moves once, to the blobs of its own", n, moved)
	}
	got, err := e.docs.Get(e.ctx, plan.ID)
	must(t, err)
	if got.Revision != 3 || got.MediaType != "text/markdown" || got.Title != "Old plan" || got.UpdatedBy != "user:b" || got.Preview != "Old plan\nSee Ada." ||
		got.Size != uint64(len("# Old plan\n\nSee [Ada](user://x).")) {
		t.Fatalf("%+v", got)
	}
	if text := e.text(t, plan.ID, documents.PartContent).Text; text != "# Old plan\n\nSee [Ada](user://x)." {
		t.Fatalf("the content: %q", text)
	}
	if text := e.text(t, plan.ID, documents.PartSearchText).Text; text != "Old plan\nSee Ada." {
		t.Fatalf("the search text: %q", text)
	}
	if got, err := e.docs.Get(e.ctx, empty.ID); err != nil || got.Revision != 1 || got.Size != 0 || got.SearchSize != 0 {
		t.Fatalf("an empty document: %+v %v", got, err)
	}
	vs, err := e.docs.Versions(e.ctx, plan.ID, 10)
	if err != nil || len(vs) != 1 || vs[0].Name != "v1" || vs[0].MediaType != "text/markdown" || vs[0].Size != 7 {
		t.Fatalf("the versions: %+v %v", vs, err)
	}
	if text := e.read(t, plan.ID, &vs[0].ID, documents.PartContent); text != "# Draft" {
		t.Fatalf("the version's content: %q", text)
	}
	// The collections are as declared, and another start moves nothing.
	cs, err := e.data.Declared(e.ctx, documents.App)
	must(t, err)
	if !data.SameDefs(cs, documents.Declarations.Collections) {
		t.Fatalf("the collections still have the fields of the old shape: %+v", cs)
	}
	e.reopen(t)
	if n := e.records(t); n != 5 {
		t.Fatalf("%d blobs after another start", n)
	}
	// The documents work as new ones do.
	if next, err := e.docs.Edit(e.ctx, plan.ID, 3, md("# Newer"), "user:a"); err != nil || next.Revision != 4 {
		t.Fatalf("%+v %v", next, err)
	}
}
