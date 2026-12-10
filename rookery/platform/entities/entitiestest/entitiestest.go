// Package entitiestest checks that an implementation of entities.Storage
// behaves as the index expects, through the entities it serves. The
// Postgres storage and the SQLite one run the same checks
// (storage.conformance.one_suite).
package entitiestest

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/rookery/platform/entities"
)

// Backend is a fresh, migrated, empty backend for one check.
type Backend struct {
	Storage entities.Storage
	// Platform gives the access the index sets owners and parents in;
	// nil makes an in-memory one.
	Platform api.Facilities
}

// Backing makes a Backend and returns a function that opens another
// handle on it (storage.conformance.fresh_backend,
// storage.conformance.restart_checks).
type Backing func(t *testing.T) (open func() Backend)

// Run runs every check of entities.Storage.
func Run(t *testing.T, backing Backing) {
	t.Run("storage.entities.register_replaces", func(t *testing.T) { t.Parallel(); register(t, backing(t)()) })
	t.Run("storage.entities.register_checked", func(t *testing.T) { t.Parallel(); registerChecked(t, backing(t)()) })
	t.Run("storage.entities.own_schemes", func(t *testing.T) { t.Parallel(); ownSchemes(t, backing(t)()) })
	t.Run("storage.entities.entity_access", func(t *testing.T) { t.Parallel(); entityAccess(t, backing(t)()) })
	t.Run("storage.entities.visible_entities", func(t *testing.T) { t.Parallel(); visibleEntities(t, backing(t)()) })
	t.Run("storage.entities.one_namespace_per_entity", func(t *testing.T) { t.Parallel(); oneNamespace(t, backing(t)()) })
	t.Run("storage.entities.remove_entity", func(t *testing.T) { t.Parallel(); remove(t, backing(t)()) })
	t.Run("storage.entities.alias_needs_target", func(t *testing.T) { t.Parallel(); alias(t, backing(t)()) })
	t.Run("storage.entities.resolve", func(t *testing.T) { t.Parallel(); resolve(t, backing(t)()) })
	t.Run("storage.entities.references_replaced", func(t *testing.T) { t.Parallel(); references(t, backing(t)()) })
	t.Run("storage.entities.references_listed", func(t *testing.T) { t.Parallel(); referencesListed(t, backing(t)()) })
	t.Run("storage.entities.search_words", func(t *testing.T) { t.Parallel(); search(t, backing(t)()) })
	t.Run("storage.entities.search_rank", func(t *testing.T) { t.Parallel(); searchRank(t, backing(t)()) })
	t.Run("storage.entities.search_counts", func(t *testing.T) { t.Parallel(); searchCounts(t, backing(t)()) })
	t.Run("storage.conformance.restart_checks", func(t *testing.T) { t.Parallel(); restart(t, backing(t)) })
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return c
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func is(t *testing.T, err, want error, what string) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: got %v, want %v", what, err, want)
	}
}

func index(t *testing.T, b Backend) (*entities.Entities, entities.Viewer) {
	t.Helper()
	e, v, _ := indexWithPlatform(t, b)
	return e, v
}

func indexWithPlatform(t *testing.T, b Backend) (*entities.Entities, entities.Viewer, api.Facilities) {
	t.Helper()
	platform := b.Platform
	if platform == nil {
		platform = apitest.NewFake().Open()
	}
	e, err := entities.New(entities.Options{Storage: b.Storage, Platform: platform})
	must(t, err)
	return e, entities.Viewer{Principal: "user:ada", Admin: true}, platform
}

// register keeps an entity and replaces it when registered again
// (storage.entities.register_replaces).
func register(t *testing.T, b Backend) {
	c := ctx(t)
	e, v := index(t, b)
	x, err := e.Register(c, "", entities.Record{URI: "note://one", Title: "First", Subtitle: "A note", SearchText: "the body of the note",
		Owner: "user:ada"})
	must(t, err)
	if x.URI != "note://one" || x.Scheme != "note" || x.ID != "one" || x.Namespace != "rookery" || x.Title != "First" || x.UpdatedAt.IsZero() {
		t.Fatalf("registered %+v", x)
	}
	if got, err := e.Get(c, v, "note://one"); err != nil || got.Title != "First" || got.Subtitle != "A note" {
		t.Fatalf("got %+v %v", got, err)
	}
	// Registering again replaces its fields and text.
	time.Sleep(2 * time.Millisecond)
	x2, err := e.Register(c, "", entities.Record{URI: "note://one", Title: "Second", SearchText: "replaced"})
	must(t, err)
	if !x2.UpdatedAt.After(x.UpdatedAt) {
		t.Fatalf("the update time did not move: %v then %v", x.UpdatedAt, x2.UpdatedAt)
	}
	got, err := e.Get(c, v, "note://one")
	must(t, err)
	if got.Title != "Second" || got.Subtitle != "" {
		t.Fatalf("after registering again: %+v", got)
	}
	if _, err := e.Get(c, v, "note://missing"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("a missing entity: %v", err)
	}
}

// ownSchemes lets a namespace register only its own schemes
// (storage.entities.own_schemes).
func ownSchemes(t *testing.T, b Backend) {
	c := ctx(t)
	e, _ := index(t, b)
	if _, err := e.Register(c, "notes", entities.Record{URI: "tasks://one", Title: "not its own"}); !errors.Is(err, api.ErrDenied) {
		t.Fatalf("another namespace's scheme: %v", err)
	}
	if _, err := e.Register(c, "notes", entities.Record{URI: "notes://one", Title: "its own"}); err != nil {
		t.Fatalf("its own scheme: %v", err)
	}
}

// oneNamespacePerEntity keeps an entity its namespace's
// (storage.entities.one_namespace_per_entity).
func oneNamespace(t *testing.T, b Backend) {
	c := ctx(t)
	_, err := b.Storage.Put(c, "notes", entities.Entity{URI: "note://one", Scheme: "note", ID: "one", Namespace: "notes", Title: "one"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.Storage.Put(c, "tasks", entities.Entity{URI: "note://one", Scheme: "note", ID: "one", Namespace: "tasks", Title: "taken"}, "", nil)
	is(t, err, api.ErrDenied, "another namespace's entity")
	if ns, ok, err := b.Storage.Namespace(c, "note://one"); err != nil || !ok || ns != "notes" {
		t.Fatalf("the namespace: %q %v %v", ns, ok, err)
	}
	if _, ok, err := b.Storage.Namespace(c, "note://missing"); err != nil || ok {
		t.Fatalf("a missing namespace: %v %v", ok, err)
	}
}

// remove takes an entity out with the references it makes
// (storage.entities.remove_entity).
func remove(t *testing.T, b Backend) {
	c := ctx(t)
	e, v := index(t, b)
	_, err := e.Register(c, "notes", entities.Record{URI: "notes://one", Title: "one", Refs: []string{"notes://two"}})
	must(t, err)
	gone, err := e.Remove(c, "notes", "notes://one")
	must(t, err)
	if !gone {
		t.Fatal("removing an existing entity answered false")
	}
	if _, err := e.Get(c, v, "notes://one"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("after removing: %v", err)
	}
	refs, err := b.Storage.Refs(c, "notes://one", false)
	must(t, err)
	if len(refs) != 0 {
		t.Fatalf("the references it made are still there: %+v", refs)
	}
	gone, err = e.Remove(c, "notes", "notes://one")
	must(t, err)
	if gone {
		t.Fatal("removing a missing entity answered true")
	}
	// A namespace removes only its own.
	_, err = e.Register(c, "notes", entities.Record{URI: "notes://two", Title: "two"})
	must(t, err)
	if _, err := e.Remove(c, "tasks", "notes://two"); !errors.Is(err, api.ErrDenied) {
		t.Fatalf("another namespace's entity: %v", err)
	}
}

// alias makes a URI resolve to an entity that exists
// (storage.entities.alias_needs_target, storage.entities.resolve).
func alias(t *testing.T, b Backend) {
	c := ctx(t)
	e, v := index(t, b)
	_, err := e.Register(c, "", entities.Record{URI: "note://target", Title: "target"})
	must(t, err)
	if err := e.Alias(c, "", "note://alias", "note://missing"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("an alias to a missing entity: %v", err)
	}
	must(t, e.Alias(c, "", "note://alias", "note://target"))
	if got, err := e.Get(c, v, "note://alias"); err != nil || got.URI != "note://target" {
		t.Fatalf("the alias resolves to %+v %v", got, err)
	}
	// Setting it again replaces the target.
	_, err = e.Register(c, "", entities.Record{URI: "note://other", Title: "other"})
	must(t, err)
	must(t, e.Alias(c, "", "note://alias", "note://other"))
	al, err := b.Storage.Aliases(c, []string{"note://alias", "note://target"})
	must(t, err)
	if al["note://alias"] != "note://other" || len(al) != 1 {
		t.Fatalf("the aliases: %v", al)
	}
}

// references keeps an entity's references by field, replacing them
// (storage.entities.references_replaced, storage.entities.references_listed).
func references(t *testing.T, b Backend) {
	c := ctx(t)
	e, v := index(t, b)
	_, err := e.Register(c, "notes", entities.Record{URI: "notes://src", Title: "src", Refs: []string{"notes://a", "notes://b"}})
	must(t, err)
	_, err = e.Register(c, "notes", entities.Record{URI: "notes://a", Title: "a"})
	must(t, err)
	_, err = e.Register(c, "notes", entities.Record{URI: "notes://b", Title: "b"})
	must(t, err)
	refs, err := e.References(c, v, "notes://src", false)
	must(t, err)
	if len(refs) != 2 || refs[0].To != "notes://a" || refs[0].Entity == nil || refs[1].To != "notes://b" {
		t.Fatalf("the references: %+v", refs)
	}
	// What refers to b, and what refers to it through an alias.
	must(t, e.Alias(c, "notes", "notes://bee", "notes://b"))
	must(t, e.SetRefs(c, "notes://src", "", []string{"notes://b", "notes://bee"}))
	back, err := e.References(c, v, "notes://b", true)
	must(t, err)
	if len(back) != 2 {
		t.Fatalf("what refers to b: %+v", back)
	}
	// Setting a field again replaces its references, and another field is
	// kept.
	must(t, e.SetRefs(c, "notes://src", "", []string{"notes://b"}))
	must(t, e.SetRefs(c, "notes://src", "mentions", []string{"notes://a"}))
	refs, err = e.References(c, v, "notes://src", false)
	must(t, err)
	var fields []string
	for _, r := range refs {
		fields = append(fields, r.Field+":"+r.To)
	}
	if len(fields) != 2 || fields[0] != ":notes://b" || fields[1] != "mentions:notes://a" {
		t.Fatalf("after replacing: %v", fields)
	}
}

// search finds entities by the words of their title, subtitle and text,
// best first, and counts them by scheme (storage.entities.search_words,
// storage.entities.search_rank, storage.entities.search_counts).
func search(t *testing.T, b Backend) {
	c := ctx(t)
	e, v := index(t, b)
	for _, r := range []entities.Record{
		{URI: "note://planning", Title: "Planning", SearchText: "the quarterly plan"},
		{URI: "note://plants", Title: "Garden", SearchText: "planning the planting"},
		{URI: "task://plan", Title: "A task", Subtitle: "planning"},
	} {
		_, err := e.Register(c, "", r)
		must(t, err)
	}
	res, err := e.Search(c, v, entities.Search{Text: "plan"})
	must(t, err)
	if len(res.Hits) != 3 {
		t.Fatalf("the search: %+v", res)
	}
	if res.Hits[0].Entity.URI != "note://planning" {
		t.Fatalf("the title's match does not come first: %+v", res.Hits)
	}
	if res.Counts["note"] != 2 || res.Counts["task"] != 1 {
		t.Fatalf("the counts: %v", res.Counts)
	}
	// A page and its cursor.
	res, err = e.Search(c, v, entities.Search{Text: "plan", Limit: 1})
	must(t, err)
	if len(res.Hits) != 1 || res.Next == "" {
		t.Fatalf("a page: %+v", res)
	}
	next, err := e.Search(c, v, entities.Search{Text: "plan", Limit: 1, After: res.Next})
	must(t, err)
	if len(next.Hits) != 1 || next.Hits[0].Entity.URI == res.Hits[0].Entity.URI {
		t.Fatalf("the next page: %+v", next)
	}
	// No words: the newest first.
	if res, err := e.Search(c, v, entities.Search{}); err != nil || len(res.Hits) != 3 {
		t.Fatalf("no words: %+v %v", res, err)
	}
}

// restart keeps the index when the backend opens again
// (storage.conformance.restart_checks).
func restart(t *testing.T, open func() Backend) {
	c := ctx(t)
	e, _ := index(t, open())
	_, err := e.Register(c, "", entities.Record{URI: "note://kept", Title: "kept", SearchText: "kept"})
	must(t, err)
	e2, v2 := index(t, open())
	got, err := e2.Get(c, v2, "note://kept")
	must(t, err)
	if got.Title != "kept" {
		t.Fatalf("after opening again: %+v", got)
	}
	res, err := e2.Search(c, v2, entities.Search{Text: "kept"})
	must(t, err)
	if len(res.Hits) != 1 {
		t.Fatalf("the search after opening again: %+v", res)
	}
}

// registerChecked refuses a bad URI, a bad parent, an entity its own parent
// and more than 1000 references.
func registerChecked(t *testing.T, b Backend) {
	c := ctx(t)
	e, _ := index(t, b)
	for _, r := range []entities.Record{
		{URI: "not-a-uri"},
		{URI: "note://one", Parent: "not-a-uri"},
		{URI: "note://one", Parent: "note://one"},
	} {
		if _, err := e.Register(c, "", r); !errors.Is(err, api.ErrInvalid) {
			t.Fatalf("%+v: %v", r, err)
		}
	}
	refs := make([]string, 1001)
	for i := range refs {
		refs[i] = "note://" + strconv.Itoa(i)
	}
	if _, err := e.Register(c, "", entities.Record{URI: "note://many", Refs: refs}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("1001 references: %v", err)
	}
}

// entityAccess makes the registrant the resource's owner and its parent or
// space its parent.
func entityAccess(t *testing.T, b Backend) {
	c := ctx(t)
	e, _, platform := indexWithPlatform(t, b)
	acc := platform.Access()
	_, err := e.Register(c, "", entities.Record{URI: "note://parent", Title: "parent", Owner: "user:ada"})
	must(t, err)
	_, err = e.Register(c, "", entities.Record{URI: "note://child", Title: "child", Parent: "note://parent"})
	must(t, err)
	level, err := acc.Level(c, "user:ada", nil, "note://child")
	must(t, err)
	if level != api.LevelManage {
		t.Fatalf("the parent's owner does not manage the child: %v", level)
	}
	// A private entity has no parent to inherit from.
	_, err = e.Register(c, "", entities.Record{URI: "note://private", Title: "private", Parent: "note://parent", Owner: "user:bob", Private: true})
	must(t, err)
	level, err = acc.Level(c, "user:ada", nil, "note://private")
	must(t, err)
	if level != api.LevelNone {
		t.Fatalf("a private entity inherited its parent's level: %v", level)
	}
	gs, err := acc.Grants(c, "note://private")
	must(t, err)
	if gs.Owner != "user:bob" {
		t.Fatalf("a private entity's owner: %+v", gs)
	}
}

// visibleEntities shows an entity to its namespace, the administrators, and
// those with view, and to nobody else.
func visibleEntities(t *testing.T, b Backend) {
	c := ctx(t)
	e, _, platform := indexWithPlatform(t, b)
	acc := platform.Access()
	_, err := e.Register(c, "notes", entities.Record{URI: "notes://one", Title: "one", Owner: "user:ada"})
	must(t, err)
	for _, v := range []entities.Viewer{{Principal: "user:ada"}, {Namespace: "notes"}, {Admin: true}} {
		if _, err := e.Get(c, v, "notes://one"); err != nil {
			t.Fatalf("%+v does not see it: %v", v, err)
		}
	}
	if _, err := e.Get(c, entities.Viewer{Principal: "user:bob"}, "notes://one"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("bob sees it without a grant: %v", err)
	}
	if _, err := acc.Grant(c, api.ResourceGrant{Resource: "notes://one", Principal: "user:bob", Level: api.LevelView}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Get(c, entities.Viewer{Principal: "user:bob"}, "notes://one"); err != nil {
		t.Fatalf("bob with view: %v", err)
	}
}

// resolve follows aliases, keeps the order asked and answers each entity
// once, refusing more than 100 URIs.
func resolve(t *testing.T, b Backend) {
	c := ctx(t)
	e, v := index(t, b)
	for _, u := range []string{"note://a", "note://b"} {
		_, err := e.Register(c, "", entities.Record{URI: u, Title: u})
		must(t, err)
	}
	must(t, e.Alias(c, "", "note://alias", "note://b"))
	got, err := e.Resolve(c, v, []string{"note://b", "note://alias", "note://a", "note://b"})
	must(t, err)
	if len(got) != 2 || got[0].URI != "note://b" || got[1].URI != "note://a" {
		t.Fatalf("resolved: %+v", got)
	}
	tooMany := make([]string, 101)
	for i := range tooMany {
		tooMany[i] = "note://" + strconv.Itoa(i)
	}
	if _, err := e.Resolve(c, v, tooMany); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("101 URIs: %v", err)
	}
}

// referencesListed lists what an entity refers to, and what refers to it or
// to an alias, marking a dangling reference.
func referencesListed(t *testing.T, b Backend) {
	c := ctx(t)
	e, v := index(t, b)
	_, err := e.Register(c, "notes", entities.Record{URI: "notes://src", Title: "src", Refs: []string{"notes://a", "notes://missing"}})
	must(t, err)
	_, err = e.Register(c, "notes", entities.Record{URI: "notes://a", Title: "a"})
	must(t, err)
	refs, err := e.References(c, v, "notes://src", false)
	must(t, err)
	if len(refs) != 2 || refs[0].To != "notes://a" || refs[0].Entity == nil || refs[1].To != "notes://missing" || refs[1].Entity != nil {
		t.Fatalf("the references: %+v", refs)
	}
	must(t, e.Alias(c, "notes", "notes://alias", "notes://a"))
	_, err = e.Register(c, "notes", entities.Record{URI: "notes://other", Title: "other"})
	must(t, err)
	must(t, e.SetRefs(c, "notes://other", "", []string{"notes://alias"}))
	back, err := e.References(c, v, "notes://a", true)
	must(t, err)
	if len(back) != 2 || back[0].From != "notes://src" || back[1].From != "notes://other" {
		t.Fatalf("what refers to a through its alias: %+v", back)
	}
}

// searchRank puts a title match first, then a subtitle, then text, newest
// first and by URI.
func searchRank(t *testing.T, b Backend) {
	c := ctx(t)
	e, v := index(t, b)
	for _, r := range []entities.Record{
		{URI: "note://text", Title: "Garden", SearchText: "planning"},
		{URI: "note://title", Title: "Planning"},
		{URI: "note://sub", Title: "Garden", Subtitle: "planning"},
	} {
		_, err := e.Register(c, "", r)
		must(t, err)
	}
	res, err := e.Search(c, v, entities.Search{Text: "plan"})
	must(t, err)
	if len(res.Hits) != 3 || res.Hits[0].Entity.URI != "note://title" || res.Hits[1].Entity.URI != "note://sub" || res.Hits[2].Entity.URI != "note://text" {
		t.Fatalf("the ranked search: %+v", res.Hits)
	}
}

// searchCounts counts the matches by scheme over every scheme, also when
// the page names one.
func searchCounts(t *testing.T, b Backend) {
	c := ctx(t)
	e, v := index(t, b)
	for _, r := range []entities.Record{
		{URI: "note://a", Title: "plan a"},
		{URI: "note://b", Title: "plan b"},
		{URI: "task://c", Title: "plan c"},
	} {
		_, err := e.Register(c, "", r)
		must(t, err)
	}
	res, err := e.Search(c, v, entities.Search{Text: "plan", Schemes: []string{"note"}})
	must(t, err)
	if len(res.Hits) != 2 || res.Counts["note"] != 2 || res.Counts["task"] != 1 {
		t.Fatalf("the counts: %+v %v", res.Hits, res.Counts)
	}
}
