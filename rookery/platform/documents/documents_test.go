package documents_test

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/rookery/platform/documents"
	pgdata "github.com/aiviarium/rookery/rookery/platform/pg/data"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
)

func TestCollections(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	p := apitest.NewFake().Open()
	store, err := pgdata.New(pgdata.Options{Pool: pool, Platform: p})
	if err != nil {
		t.Fatal(err)
	}
	d, err := documents.New(documents.Options{Data: store, Platform: p})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Create(ctx, documents.NewDocument{Parent: "nope", CreatedBy: "user:a"}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("a parent that is no URI: %v", err)
	}
	space := "space://0123456789abcdef0123456789abcdef"
	doc, err := d.Create(ctx, documents.NewDocument{Parent: space, Title: " Plan ", CreatedBy: "user:a", Content: "# Plan\n\nSee [Ada](user://x) and [the web](https://example.test/a).\n\n```\ncode\n```"})
	if err != nil {
		t.Fatal(err)
	}
	if doc.Title != "Plan" || doc.Space == nil || doc.CreatedBy != "user:a" || doc.Rank == "" {
		t.Fatalf("%+v", doc)
	}
	// It inherits the space's grants, and its maker owns it.
	if _, err := p.Access().Grant(ctx, api.ResourceGrant{Resource: space, Principal: "user:b", Level: api.LevelView}); err != nil {
		t.Fatal(err)
	}
	for who, want := range map[string]api.Level{"user:a": api.LevelManage, "user:b": api.LevelView, "user:c": api.LevelNone} {
		if l, err := p.Access().Level(ctx, who, nil, doc.URI()); err != nil || l != want {
			t.Fatalf("%s holds %v (%v), want %v", who, l, err, want)
		}
	}

	// The content is kept as it was given, with the indexes it makes: a
	// link to an entity is a mention, a link to the web is not.
	content, rev, err := d.Content(ctx, doc.ID)
	if err != nil || rev != 1 || !strings.HasPrefix(content, "# Plan") {
		t.Fatalf("a new document: %q %d %v", content, rev, err)
	}
	if got, err := d.Indexed(ctx, doc.ID); err != nil || got.Title != "Plan" || !strings.Contains(got.Text, "See Ada and the web.") ||
		!strings.Contains(got.Text, "code") || len(got.Mentions) != 1 || got.Mentions[0] != "user://x" {
		t.Fatalf("%+v %v", got, err)
	}
	// An edit names the revision it read; a stale one changes nothing and
	// says where the document is.
	if rev, err = d.Edit(ctx, doc.ID, 1, "From content\n\nbody [x](user://x)", "user:a"); err != nil || rev != 2 {
		t.Fatalf("edit: %d %v", rev, err)
	}
	_, err = d.Edit(ctx, doc.ID, 1, "lost", "user:b")
	var stale *documents.StaleError
	if !errors.As(err, &stale) || stale.Revision != 2 || !errors.Is(err, api.ErrConflict) {
		t.Fatalf("a stale edit: %v", err)
	}
	if _, err := d.Edit(ctx, doc.ID, 2, strings.Repeat("x", documents.MaxContent+1), "user:a"); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("a too long content: %v", err)
	}
	if content, rev, _ = d.Content(ctx, doc.ID); rev != 2 || !strings.HasPrefix(content, "From content") {
		t.Fatalf("after the stale edit: %q %d", content, rev)
	}
	if got, err := d.Indexed(ctx, doc.ID); err != nil || got.Title != "From content" || got.Text != "From content\nbody x" || len(got.Mentions) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	// A new mention tells the person, once, if they may read it and did
	// not write it.
	uri := func(principal string) string {
		u, err := p.Users().Seen(ctx, principal)
		if err != nil {
			t.Fatal(err)
		}
		return "user://" + hex.EncodeToString(u.ID[:])
	}
	uri("user:first") // the first person seen becomes an administrator
	ma, mb, mc := uri("user:a"), uri("user:b"), uri("user:c")
	for range 2 {
		if rev, err = d.Edit(ctx, doc.ID, rev, "From content\n\nbody [a]("+ma+") [b]("+mb+") [c]("+mc+")", "user:a"); err != nil {
			t.Fatal(err)
		}
	}
	for who, want := range map[string]int{"user:a": 0, "user:b": 1, "user:c": 0} {
		pg, err := p.Notify().List(ctx, who, api.NotifyQuery{})
		if err != nil || len(pg.Notifications) != want {
			t.Fatalf("%s: %+v %v", who, pg, err)
		}
		if want == 1 && (pg.Notifications[0].Kind != documents.MentionKind || pg.Notifications[0].Link != documents.URI(doc.ID)) {
			t.Fatalf("%+v", pg.Notifications[0])
		}
	}
	v, err := d.SaveVersion(ctx, doc.ID, documents.VersionNamed, "v1", "user:a")
	if err != nil || v.Size == 0 || v.Name != "v1" {
		t.Fatalf("%+v %v", v, err)
	}
	saved, _, _ := d.Content(ctx, doc.ID)
	if _, got, err := d.Version(ctx, doc.ID, v.ID); err != nil || got != saved {
		t.Fatalf("%q %v", got, err)
	}
	if rev, err = d.Edit(ctx, doc.ID, rev, "changed", "user:a"); err != nil {
		t.Fatal(err)
	}
	// A restore brings the content back as a new revision and keeps what
	// it replaced as a version.
	before, err := d.Restore(ctx, doc.ID, v.ID, "user:a")
	if err != nil || before.Kind != documents.VersionRestore {
		t.Fatalf("restore: %+v %v", before, err)
	}
	if _, got, _ := d.Version(ctx, doc.ID, before.ID); got != "changed" {
		t.Fatalf("the version before the restore: %q", got)
	}
	if content, r, _ := d.Content(ctx, doc.ID); content != saved || r != rev+1 {
		t.Fatalf("restored: %q %d", content, r)
	}
	if vs, err := d.Versions(ctx, doc.ID, 10); err != nil || len(vs) != 2 {
		t.Fatalf("%v %v", vs, err)
	}
	if list, err := d.List(ctx, space); err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	if doc, err = d.Rename(ctx, doc.ID, "", "user:b"); err != nil || doc.Title != "From content" || doc.UpdatedBy != "user:b" {
		t.Fatalf("without a title of its own: %+v %v", doc, err)
	}

	if ok, err := d.Delete(ctx, doc.ID); !ok || err != nil {
		t.Fatalf("delete: %v %v", ok, err)
	}
	if _, err := d.Get(ctx, doc.ID); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("a deleted document: %v", err)
	}
	if l, _ := p.Access().Level(ctx, "user:a", nil, doc.URI()); l != api.LevelNone {
		t.Fatalf("a deleted document's owner keeps %v", l)
	}
	if _, _, err := d.Content(ctx, doc.ID); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("reading a deleted document: %v", err)
	}
}
