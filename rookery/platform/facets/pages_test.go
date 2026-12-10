package facets_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/documents"
	"github.com/aiviarium/rookery/rookery/platform/entities"
	"github.com/aiviarium/rookery/rookery/platform/facets"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	pgblobs "github.com/aiviarium/rookery/rookery/platform/pg/blobs"
	pgdata "github.com/aiviarium/rookery/rookery/platform/pg/data"
	pgentities "github.com/aiviarium/rookery/rookery/platform/pg/entities"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
	"github.com/aiviarium/rookery/rookery/platform/pg/store"
)

// pagesEnv serves rookery.documents, rookery.spaces and rookery.entities on
// a store. ada is the administrator; mo a person who sees what grants
// give; the project PLAT holds the project ROOK.
type pagesEnv struct {
	*env
	st      *store.Store
	ents    *entities.Entities
	docs    *documents.Documents
	data    data.Storage
	outer   [16]byte
	project [16]byte
}

func newPagesEnv(t *testing.T) *pagesEnv {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	t.Cleanup(cancel)
	st, err := store.Open(ctx, store.Options{URL: pgtest.URL(t), Key: pgtest.Key(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	d, err := pgdata.New(pgdata.Options{Pool: st.Pool(), Platform: st, Signals: st})
	if err != nil {
		t.Fatal(err)
	}
	ents, err := entities.New(entities.Options{Storage: pgentities.Storage{Pool: st.Pool()}, Platform: st})
	if err != nil {
		t.Fatal(err)
	}
	bl, err := blobs.Open(blobs.Options{Storage: pgblobs.Storage{Pool: st.Pool()}, Dir: t.TempDir(), MaxSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	docs, err := documents.New(documents.Options{Data: d, Platform: st, Entities: ents, Blobs: bl})
	if err != nil {
		t.Fatal(err)
	}
	fs, err := facets.Build(facets.Deps{Platform: st, Data: d, Entities: ents, Documents: docs, Blobs: bl, Caller: testCaller})
	if err != nil {
		t.Fatal(err)
	}
	srv := node.New(node.Options{ID: "rookery"})
	for _, f := range fs {
		if _, err := srv.Add(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	c, s := mem.Pipe(mem.Options{})
	go func() { _ = srv.Serve(ctx, s, nil) }()
	client := node.New(node.Options{})
	if err := client.Connect(ctx, c, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	e := &env{t: t, ctx: ctx, client: client, types: map[string]*sval.Types{}}
	for _, f := range fs {
		e.types[f.Def.Name] = sval.New(&f.Def)
	}
	e.seen()
	pe := &pagesEnv{env: e, st: st, ents: ents, docs: docs, data: d}
	admin := api.Actor{Principal: ada}
	outer, err := d.CreateSpace(ctx, admin, data.NewSpace{Name: "Platform", Kind: "project", Key: "PLAT"})
	if err != nil {
		t.Fatal(err)
	}
	project, err := d.CreateSpace(ctx, admin, data.NewSpace{Name: "Rook", Kind: "project", Key: "ROOK", Parent: &outer.ID})
	if err != nil {
		t.Fatal(err)
	}
	pe.outer, pe.project = outer.ID, project.ID
	return pe
}

func (e *pagesEnv) grant(principal string, space [16]byte, l api.Level) {
	e.t.Helper()
	if _, err := e.st.Access().Grant(e.ctx, api.ResourceGrant{Resource: "space://" + ids.Hex(space), Principal: principal, Level: l, CreatedBy: ada}); err != nil {
		e.t.Fatal(err)
	}
}

// Documents as pages: ordered by rank, moved between spaces and pages,
// found by search, with backlinks from their mentions.
func TestDocumentPages(t *testing.T) {
	e := newPagesEnv(t)
	dt := e.ty("rookery.documents")
	et := e.ty("rookery.entities")
	e.grant(mo, e.project, api.LevelUse)
	garden, err := e.data.CreateSpace(e.ctx, api.Actor{Principal: ada}, data.NewSpace{Name: "Garden", Kind: "project", Key: "GRDN"})
	if err != nil {
		t.Fatal(err)
	}
	e.grant(mo, garden.ID, api.LevelUse)
	home := "space://" + ids.Hex(e.project)

	info := func(v any) map[string]any { return e.fields("rookery.documents", "DocumentInfo", v) }
	create := func(as, parent, title string) map[string]any {
		t.Helper()
		return info(e.must(as, "rookery.documents", "Documents.create", dt.MustStruct("CreateDocument",
			map[string]any{"parent": parent, "title": title})))
	}
	update := func(as string, doc map[string]any, more map[string]any) (map[string]any, error) {
		t.Helper()
		m := map[string]any{"id": doc["id"]}
		for k, v := range more {
			m[k] = v
		}
		out, err := e.call(as, "rookery.documents", "Documents.update", dt.MustStruct("UpdateDocument", m))
		if err != nil {
			return nil, err
		}
		return info(out), nil
	}
	titles := func(parent string) []string {
		t.Helper()
		var out []string
		for _, v := range e.must(ada, "rookery.documents", "Documents.list", parent).([]any) {
			out = append(out, info(v)["title"].(string))
		}
		return out
	}
	want := func(parent string, list ...string) {
		t.Helper()
		if got := titles(parent); !slices.Equal(got, list) {
			t.Fatalf("under %s: %v, want %v", parent, got, list)
		}
	}
	uri := func(doc map[string]any) string { return doc["uri"].(string) }

	// New pages go last.
	a, b, c := create(ada, home, "Alder"), create(ada, home, "Birch"), create(ada, home, "Cedar")
	want(home, "Alder", "Birch", "Cedar")
	if r, _ := a["rank"].(string); r == "" || r >= b["rank"].(string) {
		t.Fatalf("ranks: %v, %v", a["rank"], b["rank"])
	}

	// Reordering, by someone with use.
	if _, err := update(mo, c, map[string]any{"before": a["id"]}); err != nil {
		t.Fatal(err)
	}
	want(home, "Cedar", "Alder", "Birch")
	if _, err := update(mo, b, map[string]any{"after": c["id"]}); err != nil {
		t.Fatal(err)
	}
	want(home, "Cedar", "Birch", "Alder")
	if _, err := update(mo, a, map[string]any{"after": c["id"], "before": b["id"]}); err != nil {
		t.Fatal(err)
	}
	want(home, "Cedar", "Alder", "Birch")
	_, err = update(mo, a, map[string]any{"after": b["id"], "before": c["id"]})
	wantCode(t, "between two the wrong way round", err, status.InvalidArgument)
	_, err = update(mo, a, map[string]any{"after": a["id"]})
	wantCode(t, "after itself", err, status.InvalidArgument)

	// Into a page of the same space, by someone with use; it goes last.
	moved, err := update(mo, b, map[string]any{"parent": uri(a)})
	if err != nil {
		t.Fatal(err)
	}
	if moved["parent"] != uri(a) {
		t.Fatalf("moved: %v", moved)
	}
	want(home, "Cedar", "Alder")
	want(uri(a), "Birch")
	d := create(mo, uri(b), "Dogwood")
	_, err = update(ada, a, map[string]any{"parent": uri(d)})
	wantCode(t, "under a page under it", err, status.InvalidArgument)
	_, err = update(ada, a, map[string]any{"parent": uri(a)})
	wantCode(t, "under itself", err, status.InvalidArgument)
	_, err = update(ada, a, map[string]any{"after": d["id"]})
	wantCode(t, "after a page of another parent", err, status.InvalidArgument)

	// Search finds pages by their text, and mentions are backlinks.
	notes := "kestrel migration notes, see [Cedar](" + uri(c) + ")"
	edit := func(revision uint64) error {
		_, err := e.call(mo, "rookery.documents", "Documents.edit", dt.MustStruct("EditDocument",
			map[string]any{"id": d["id"], "revision": revision, "content": dt.MustUnion("Body", "text", notes)}))
		return err
	}
	if err := edit(1); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "an edit at a past revision", edit(1), status.Aborted)
	r := e.fields("rookery.entities", "SearchResult", e.must(mo, "rookery.entities", "Entities.search",
		et.MustStruct("EntitySearch", map[string]any{"text": "kestrel", "schemes": []any{"document"}, "spaces": []any{}})))
	hits := r["hits"].([]any)
	if len(hits) != 1 {
		t.Fatalf("search: %v", r)
	}
	hit := e.fields("rookery.entities", "Hit", hits[0])
	ent := e.fields("rookery.entities", "EntityInfo", hit["entity"])
	if ent["uri"] != uri(d) || ent["title"] != "Dogwood" || ent["parent"] != uri(b) {
		t.Fatalf("the page found: %v", ent)
	}
	refs := e.must(mo, "rookery.entities", "Entities.references", et.MustStruct("ReferenceQuery",
		map[string]any{"uri": uri(c), "direction": et.Enum("Direction.to")})).([]any)
	if len(refs) != 1 || e.fields("rookery.entities", "Reference", refs[0])["from"] != uri(d) {
		t.Fatalf("backlinks of Cedar: %v", refs)
	}
	tr := e.fields("rookery.entities", "TextResult", e.must(mo, "rookery.entities", "Entities.text",
		et.MustStruct("TextRequest", map[string]any{"uris": []any{uri(d)}})))
	if texts := tr["texts"].([]any); len(texts) != 1 {
		t.Fatalf("text: %v", tr)
	}

	// A rename reaches the index.
	if _, err := update(mo, d, map[string]any{"title": "Dogwood notes"}); err != nil {
		t.Fatal(err)
	}
	if got := entity(t, e, uri(d)); got.Title != "Dogwood notes" {
		t.Fatalf("renamed: %v", got)
	}

	// To another space: mo has use there, but not manage on Alder.
	_, err = update(mo, a, map[string]any{"parent": "space://" + ids.Hex(garden.ID)})
	wantCode(t, "mo moves Alder to another space", err, status.PermissionDenied)
	moved, err = update(ada, a, map[string]any{"parent": "space://" + ids.Hex(garden.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if moved["space"] != value.UUID(garden.ID) {
		t.Fatalf("Alder's space: %v", moved)
	}
	for _, doc := range []map[string]any{a, b, d} {
		if got := entity(t, e, uri(doc)); got.Space == nil || *got.Space != garden.ID {
			t.Fatalf("%s did not go to Garden: %+v", doc["title"], got)
		}
		got, err := e.docs.Get(e.ctx, uuidOf(t, doc))
		if err != nil || got.Space == nil || *got.Space != garden.ID {
			t.Fatalf("%s's record: %+v, %v", doc["title"], got, err)
		}
	}
	want(home, "Cedar")

	// A document attached to anything but a space or a document stays with it.
	note := create(ada, "note://kestrel", "Attached")
	_, err = update(ada, note, map[string]any{"parent": home})
	wantCode(t, "move an attached document", err, status.InvalidArgument)

	// Deleting takes it out of the index.
	e.must(ada, "rookery.documents", "Documents.delete", d["id"])
	if _, err := e.ents.Get(e.ctx, entities.Viewer{Admin: true}, uri(d)); err == nil {
		t.Fatal("a deleted page is still an entity")
	}
}

func uuidOf(t *testing.T, doc map[string]any) [16]byte {
	t.Helper()
	id, ok := ids.Parse(doc["uri"].(string)[len("document://"):])
	if !ok {
		t.Fatalf("a document's URI: %v", doc["uri"])
	}
	return id
}

func entity(t *testing.T, e *pagesEnv, uri string) entities.Entity {
	t.Helper()
	got, err := e.ents.Get(e.ctx, entities.Viewer{Admin: true}, uri)
	if err != nil {
		t.Fatalf("%s: %v", uri, err)
	}
	return got
}
