package facets_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/documents"
	"github.com/aiviarium/rookery/rookery/platform/facets"
)

func TestDocumentsImplementsInterface(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	d := newFacDeps(t, ctx)
	docs, err := documents.New(documents.Options{Platform: apitest.NewFake().Open(), Data: nopDocumentsData{}, Blobs: d.blobs})
	if err != nil {
		t.Fatal(err)
	}
	fs, err := facets.Build(facets.Deps{Platform: apitest.NewFake().Open(), Documents: docs,
		Caller: func(context.Context, *session.ServerCall) api.Actor { return api.System }})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		if f.Def.Name == "rookery.documents" {
			conform.AssertImplements(t, f, interfaces.Documents)
			return
		}
	}
	t.Fatal("no rookery.documents")
}

// nopDocumentsData installs the declarations and nothing else: the
// conformance test only builds the facet.
type nopDocumentsData struct{ data.Storage }

func (nopDocumentsData) Install(context.Context, string, data.Declarations) error { return nil }

// Documents through the facet: content as bytes or text, ranges, texts,
// metadata, versions and the event that tells workers to read.
func TestDocumentsFacet(t *testing.T) {
	const fs = "rookery.documents"
	e := newPagesEnv(t)
	dt, et := e.ty(fs), e.ty("rookery.entities")
	e.grant(mo, e.project, api.LevelUse)
	const zed = "user:zed@" + testIssuer // sees nothing
	home := facets.SpaceURI(e.project)
	pdf := bytes.Repeat([]byte("%PDF-sparrow "), 1000)
	pdfSum := sha256.Sum256(pdf)

	text := func(s string) value.Union { return dt.MustUnion("Body", "text", s) }
	stream := func(token uint64) value.Union { return dt.MustUnion("Body", "data", value.Token(token)) }
	// send calls a method, writing each of the streams on the tokens 1, 2, ...
	send := func(as, method, typ string, in map[string]any, streams ...[]byte) (any, error) {
		t.Helper()
		cc := e.open(as, fs, method, dt.MustStruct(typ, in))
		for i, b := range streams {
			w := cc.Writer(e.ctx, uint64(i+1))
			go func() {
				_, _ = w.Write(b)
				_ = w.Close()
			}()
		}
		return cc.Response(e.ctx)
	}
	info := func(out any, err error) map[string]any {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return e.fields(fs, "DocumentInfo", out)
	}
	create := func(in map[string]any, streams ...[]byte) map[string]any {
		t.Helper()
		in["parent"] = home
		return info(send(mo, "Documents.create", "CreateDocument", in, streams...))
	}
	get := func(doc map[string]any) map[string]any {
		return info(e.call(mo, fs, "Documents.get", doc["id"]))
	}
	read := func(as string, in map[string]any) (map[string]any, []byte, error) {
		t.Helper()
		cc := e.open(as, fs, "Documents.read", dt.MustStruct("ReadDocument", in))
		out, err := cc.Response(e.ctx)
		if err != nil {
			return nil, nil, err
		}
		d := e.fields(fs, "DocumentData", out)
		b, err := io.ReadAll(readCtx{e.ctx, cc.Reader(uint64(d["data"].(value.Token)))})
		return d, b, err
	}
	readText := func(as string, in map[string]any) (map[string]any, error) {
		t.Helper()
		out, err := e.call(as, fs, "Documents.readText", dt.MustStruct("ReadText", in))
		if err != nil {
			return nil, err
		}
		return e.fields(fs, "DocumentText", out), nil
	}
	edited := func(out any, err error) uint64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return e.fields(fs, "Edited", out)["revision"].(uint64)
	}
	changes := func(as string) <-chan api.Event {
		return e.st.Events().Subscribe(e.ctx, api.Actor{Principal: as}, []string{facets.DocumentsChangedEvent})
	}
	mine, theirs := changes(mo), changes(zed)
	// wantChanged waits for the next event mo gets.
	wantChanged := func(doc map[string]any, revision int64, mediaType string) {
		t.Helper()
		select {
		case ev := <-mine:
			pl, _ := ev.Payload.(map[string]any)
			if len(pl) != 3 || pl["id"] != doc["id"] || pl["revision"] != revision || pl["mediaType"] != mediaType || ev.Audience.Space != home {
				t.Fatalf("changed event: %+v", ev)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no rookery.documents.changed event for revision %d", revision)
		}
	}

	var doc map[string]any
	t.Run("projects.documents.content_any_type", func(t *testing.T) {
		doc = create(map[string]any{"title": "Field guide", "mediaType": "application/pdf", "content": stream(1)}, pdf)
		if doc["mediaType"] != "application/pdf" || doc["size"] != uint64(len(pdf)) || !bytes.Equal(doc["sha256"].([]byte), pdfSum[:]) ||
			doc["revision"] != uint64(1) || doc["preview"] != nil || doc["searchSize"] != nil {
			t.Fatalf("%v", doc)
		}
		d, got, err := read(mo, map[string]any{"id": doc["id"]})
		if d["filesFacet"] != "rookery.documents.files" || !strings.HasSuffix(sval.String(d, "filesPath"), "/Field guide") || sval.String(d, "filesRevision") == "" {
			t.Fatalf("no file target: %v", d)
		}
		if err != nil || !bytes.Equal(got, pdf) || d["mediaType"] != "application/pdf" || d["size"] != uint64(len(pdf)) || d["revision"] != uint64(1) {
			t.Fatalf("%v: %d bytes, %v", d, len(got), err)
		}
		if _, got, err = read(mo, map[string]any{"id": doc["id"], "offset": uint64(5), "length": uint64(7)}); err != nil || string(got) != "sparrow" {
			t.Fatalf("a range: %q, %v", got, err)
		}
		_, _, err = read(mo, map[string]any{"id": doc["id"], "offset": uint64(len(pdf)) + 1})
		wantCode(t, "past the end", err, status.OutOfRange)
		_, _, err = read(zed, map[string]any{"id": doc["id"]})
		wantCode(t, "someone who cannot see it", err, status.NotFound)
		_, err = send(mo, "Documents.create", "CreateDocument", map[string]any{"parent": home, "mediaType": "application/pdf", "content": stream(1)}, make([]byte, 2<<20))
		wantCode(t, "content over the blob limit", err, status.ResourceExhausted)
		_, err = send(mo, "Documents.create", "CreateDocument", map[string]any{"parent": home, "mediaType": "not a type", "content": text("x")})
		wantCode(t, "a bad media type", err, status.InvalidArgument)
		wantChanged(doc, 1, "application/pdf")
	})

	t.Run("projects.documents.content_as_text", func(t *testing.T) {
		_, err := readText(mo, map[string]any{"id": doc["id"]})
		wantCode(t, "a PDF as text", err, status.FailedPrecondition)
		md := create(map[string]any{"content": text("# Heron\n\nWading birds.")})
		got, err := readText(mo, map[string]any{"id": md["id"]})
		if err != nil || got["text"] != "# Heron\n\nWading birds." || got["mediaType"] != "text/markdown" || got["revision"] != uint64(1) || got["title"] != "Heron" {
			t.Fatalf("%v, %v", got, err)
		}
		if get(doc)["canReadText"] != false || get(md)["canReadText"] != true {
			t.Fatal("text actions need text")
		}
		wantChanged(md, 1, "text/markdown")
	})

	t.Run("projects.documents.text_variants", func(t *testing.T) {
		// create_text and edit_text are create and edit for content that is only text.
		made := info(send(mo, "Documents.createText", "CreateText", map[string]any{"parent": home, "text": "# Egret\n\nTall and white."}))
		if made["mediaType"] != "text/markdown" || made["title"] != "Egret" || made["revision"] != uint64(1) {
			t.Fatalf("%v", made)
		}
		wantChanged(made, 1, "text/markdown")
		if rev := edited(send(mo, "Documents.editText", "EditText", map[string]any{"id": made["id"], "revision": uint64(1), "text": "# Egret\n\nTall, white and shy."})); rev != 2 {
			t.Fatalf("revision %d", rev)
		}
		got, err := readText(mo, map[string]any{"id": made["id"]})
		if err != nil || got["text"] != "# Egret\n\nTall, white and shy." || got["revision"] != uint64(2) {
			t.Fatalf("%v, %v", got, err)
		}
		_, err = send(mo, "Documents.editText", "EditText", map[string]any{"id": made["id"], "revision": uint64(1), "text": "stale"})
		wantCode(t, "a stale revision", err, status.Aborted)
		wantChanged(made, 2, "text/markdown")
	})

	t.Run("projects.documents.texts_given_or_derived", func(t *testing.T) {
		given := create(map[string]any{"title": "Scan", "mediaType": "image/png", "content": stream(1), "preview": "A scanned page", "searchText": stream(2)},
			[]byte("\x89PNG"), []byte("harrier marsh survey"))
		if given["preview"] != "A scanned page" || given["searchSize"] != uint64(len("harrier marsh survey")) {
			t.Fatalf("%v", given)
		}
		wantChanged(given, 1, "image/png")
		_, got, err := read(mo, map[string]any{"id": given["id"], "part": dt.Enum("Part.searchText")})
		if err != nil || string(got) != "harrier marsh survey" {
			t.Fatalf("%q, %v", got, err)
		}
		d, err := readText(mo, map[string]any{"id": given["id"], "part": dt.Enum("Part.searchText")})
		if err != nil || d["text"] != "harrier marsh survey" || d["mediaType"] != "text/plain" {
			t.Fatalf("%v, %v", d, err)
		}
		html := create(map[string]any{"mediaType": "text/html", "content": text("<h1>Egret</h1><script>x()</script><p>Tall &amp; white.</p>")})
		if html["preview"] != "Egret\nTall & white." || html["title"] != "Egret" {
			t.Fatalf("%v", html)
		}
		wantChanged(html, 1, "text/html")
	})

	t.Run("projects.documents.edit_at_revision", func(t *testing.T) {
		if rev := edited(send(mo, "Documents.edit", "EditDocument", map[string]any{"id": doc["id"], "revision": uint64(1), "content": stream(1)}, append([]byte("%PDF-2 "), pdf...))); rev != 2 {
			t.Fatalf("revision %d", rev)
		}
		wantChanged(doc, 2, "application/pdf")
		_, err := send(mo, "Documents.edit", "EditDocument", map[string]any{"id": doc["id"], "revision": uint64(1), "content": text("late")})
		wantCode(t, "an edit at a past revision", err, status.Aborted)
		if got := get(doc); got["revision"] != uint64(2) || got["size"] != uint64(len(pdf)+7) {
			t.Fatalf("%v", got)
		}
		_, err = send(zed, "Documents.edit", "EditDocument", map[string]any{"id": doc["id"], "revision": uint64(2), "content": text("x")})
		wantCode(t, "an edit by someone who cannot see it", err, status.NotFound)
	})

	t.Run("projects.documents.describe_at_revision", func(t *testing.T) {
		scan := create(map[string]any{"title": "Ledger", "mediaType": "image/png", "content": stream(1)}, []byte("\x89PNG"))
		wantChanged(scan, 1, "image/png")
		if got := get(scan); got["preview"] != nil || got["searchSize"] != nil {
			t.Fatalf("texts of a new image: %v", got)
		}
		_, err := send(mo, "Documents.describe", "Describe", map[string]any{"id": scan["id"], "revision": uint64(2), "preview": "x"})
		wantCode(t, "describing a revision that is not current", err, status.Aborted)
		if rev := edited(send(mo, "Documents.describe", "Describe", map[string]any{"id": scan["id"], "revision": uint64(1),
			"preview": "Ledger of osprey sightings", "searchText": text("osprey ledger")})); rev != 1 {
			t.Fatalf("describing changed the revision to %d", rev)
		}
		if got := get(scan); got["preview"] != "Ledger of osprey sightings" || got["searchSize"] != uint64(len("osprey ledger")) || got["revision"] != uint64(1) {
			t.Fatalf("%v", got)
		}
		r := e.fields("rookery.entities", "SearchResult", e.must(mo, "rookery.entities", "Entities.search",
			et.MustStruct("EntitySearch", map[string]any{"text": "osprey", "schemes": []any{"document"}, "spaces": []any{}})))
		if hits := r["hits"].([]any); len(hits) != 1 {
			t.Fatalf("search: %v", r)
		}
		// Describing sends no event: the next one is the edit's.
		edited(send(mo, "Documents.edit", "EditDocument", map[string]any{"id": scan["id"], "revision": uint64(1), "mediaType": "text/markdown", "content": text("# Notes")}))
		wantChanged(scan, 2, "text/markdown")
		if got := get(scan); got["preview"] != "Notes" || got["searchSize"] != uint64(len("Notes")) {
			t.Fatalf("texts of content edited to text: %v", got)
		}
	})

	t.Run("projects.documents.metadata_kept", func(t *testing.T) {
		meta := func(d map[string]any) map[string]any {
			m, err := sval.ValuesIn(dt, d["metadata"])
			if err != nil {
				t.Fatal(err)
			}
			return m
		}
		withMeta := create(map[string]any{"content": text("x"), "metadata": map[string]any{"lang": dt.MustUnion("Value", "text", "en"), "pages": dt.MustUnion("Value", "int", int64(3))}})
		wantChanged(withMeta, 1, "text/markdown")
		if m := meta(withMeta); len(m) != 2 || m["lang"] != "en" || m["pages"] != int64(3) {
			t.Fatalf("%v", m)
		}
		upd := info(e.call(mo, fs, "Documents.update", dt.MustStruct("UpdateDocument",
			map[string]any{"id": withMeta["id"], "metadata": map[string]any{"owner": dt.MustUnion("Value", "text", "ada")}})))
		if m := meta(upd); len(m) != 1 || m["owner"] != "ada" || upd["revision"] != uint64(1) {
			t.Fatalf("metadata is replaced whole, and is no content: %v", upd)
		}
		_, err := e.call(mo, fs, "Documents.update", dt.MustStruct("UpdateDocument",
			map[string]any{"id": withMeta["id"], "metadata": map[string]any{"big": dt.MustUnion("Value", "text", strings.Repeat("a", 64<<10))}}))
		wantCode(t, "metadata over 64 KiB", err, status.InvalidArgument)
	})

	t.Run("projects.documents.versions_name_content", func(t *testing.T) {
		v := create(map[string]any{"content": text("# First\n\nfirst draft")})
		wantChanged(v, 1, "text/markdown")
		saved := e.fields(fs, "Version", e.must(mo, fs, "Documents.saveVersion", dt.MustStruct("SaveVersion", map[string]any{"id": v["id"], "name": "draft"})))
		if saved["name"] != "draft" || saved["mediaType"] != "text/markdown" || saved["size"] != uint64(len("# First\n\nfirst draft")) || saved["preview"] != "First\nfirst draft" {
			t.Fatalf("%v", saved)
		}
		edited(send(mo, "Documents.edit", "EditDocument", map[string]any{"id": v["id"], "revision": uint64(1), "mediaType": "text/plain", "content": text("second")}))
		wantChanged(v, 2, "text/plain")
		_, got, err := read(mo, map[string]any{"id": v["id"], "version": saved["id"]})
		if err != nil || string(got) != "# First\n\nfirst draft" {
			t.Fatalf("a saved version: %q, %v", got, err)
		}
		e.must(mo, fs, "Documents.restore", dt.MustStruct("RestoreVersion", map[string]any{"id": v["id"], "version": saved["id"]}))
		wantChanged(v, 3, "text/markdown")
		if got := get(v); got["mediaType"] != "text/markdown" || got["revision"] != uint64(3) || got["preview"] != "First\nfirst draft" {
			t.Fatalf("restored: %v", got)
		}
		if vs := e.must(mo, fs, "Documents.versions", v["id"]).([]any); len(vs) != 2 {
			t.Fatalf("a named version and the content before the restore: %v", vs)
		}
	})

	t.Run("projects.documents.content_changed_event", func(t *testing.T) {
		select {
		case ev := <-theirs:
			t.Fatalf("someone who may not view the space got %+v", ev)
		case ev := <-mine:
			t.Fatalf("an event nothing caused: %+v", ev)
		case <-time.After(100 * time.Millisecond):
		}
	})
}

// A project is a folder of the standard files facet. Calls through it and
// Documents see the same pages and enforce the same grants.
func TestProjectFolder(t *testing.T) {
	const facet = "rookery.documents.files"
	e := newPagesEnv(t)
	e.grant(mo, e.project, api.LevelUse)
	space, err := e.data.Space(e.ctx, api.Actor{Principal: mo}, data.SpaceRef{ID: &e.project})
	if err != nil {
		t.Fatal(err)
	}
	root := "/" + space.Slug
	p := root + "/Overview.md"
	_, err = e.call(eve, facet, "Files.stat", value.Struct{0: root})
	wantCode(t, "private project", err, status.NotFound)
	cc := e.open(mo, facet, "Files.write", value.Struct{0: p, 1: value.Token(1), 2: true})
	w := cc.Writer(e.ctx, 1)
	if _, err := io.WriteString(w, "# Garden"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := cc.Response(e.ctx); err != nil {
		t.Fatal(err)
	}
	pages, err := e.docs.List(e.ctx, facets.SpaceURI(e.project))
	if err != nil || len(pages) != 1 || pages[0].Title != "Overview" || pages[0].MediaType != documents.Markdown {
		t.Fatalf("project pages: %+v %v", pages, err)
	}
	if _, err := e.docs.Edit(e.ctx, pages[0].ID, pages[0].Revision, documents.Content{Data: strings.NewReader("new")}, ada); err != nil {
		t.Fatal(err)
	}
	cc = e.open(mo, facet, "Files.read", value.Struct{0: p})
	b, err := io.ReadAll(readCtx{e.ctx, cc.Reader(0)})
	if err != nil || string(b) != "new" {
		t.Fatalf("read: %q %v", b, err)
	}
	if err := cc.Wait(e.ctx); err != nil {
		t.Fatal(err)
	}
}
