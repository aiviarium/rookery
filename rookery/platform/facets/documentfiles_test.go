package facets

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/filesiface"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/documents"
	sqliteblobs "github.com/aiviarium/rookery/rookery/platform/sqlite/blobs"
	sqlitedata "github.com/aiviarium/rookery/rookery/platform/sqlite/data"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/sqlitetest"
)

func TestDocumentFiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	st := sqlitetest.New(t).Open(t)
	rows, err := sqlitedata.New(sqlitedata.Options{Pool: st.Writer(), Platform: st, Signals: st})
	if err != nil {
		t.Fatal(err)
	}
	bl, err := blobs.Open(blobs.Options{Storage: sqliteblobs.Storage{DB: st.Writer()}, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	docs, err := documents.New(documents.Options{Data: rows, Platform: st, Blobs: bl})
	if err != nil {
		t.Fatal(err)
	}
	f := documentFiles{&documentsFacet{base{d: Deps{Data: rows, Documents: docs, Platform: st}}}, caller{Actor: api.Actor{Principal: "user:ada@lab"}, admin: true}}
	viewer := documentFiles{f.documentsFacet, caller{Actor: api.Actor{Principal: "user:mo@lab"}}}
	for _, u := range []string{f.c.Principal, viewer.c.Principal} {
		if _, err := st.Users().Seen(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	s, err := rows.CreateSpace(ctx, f.c.Actor, data.NewSpace{Name: "Garden", Kind: "project", Slug: "garden"})
	if err != nil {
		t.Fatal(err)
	}
	const root = "/garden"
	const p = root + "/Log.md"
	if _, err := viewer.Stat(ctx, root); !errors.Is(err, filesiface.ErrNotFound) {
		t.Fatalf("hidden space: %v", err)
	}
	if _, err := st.Access().Grant(ctx, api.ResourceGrant{Resource: SpaceURI(s.ID), Principal: viewer.c.Principal, Level: api.LevelView, CreatedBy: f.c.Principal}); err != nil {
		t.Fatal(err)
	}
	watch, err := viewer.Watch(ctx, root, true)
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if _, err := f.Write(ctx, p, strings.NewReader("first"), true, false); err != nil {
		t.Fatal(err)
	}
	if change, err := watch.Next(ctx); err != nil || change.Path != p || change.Kind != filesiface.Created {
		t.Fatalf("watch: %+v %v", change, err)
	}
	if _, err := viewer.Write(ctx, p, strings.NewReader("overwrite"), true, true); !errors.Is(err, filesiface.ErrDenied) {
		t.Fatalf("view only: %v", err)
	}
	e, err := f.lookup(ctx, p)
	if err != nil || e.doc.Title != "Log" || e.doc.MediaType != documents.Markdown {
		t.Fatalf("file: %+v %v", e, err)
	}
	if _, err := docs.Create(ctx, documents.NewDocument{Title: "Log", Parent: SpaceURI(s.ID), CreatedBy: f.c.Principal}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Stat(ctx, root+"/Log (2).md"); err != nil {
		t.Fatal(err)
	}
	// The first save is still reading its bytes when another editor wins.
	// Retrying the first one with a fresh revision would lose the second save.
	r1, w1 := io.Pipe()
	defer context.AfterFunc(ctx, func() { _ = r1.CloseWithError(ctx.Err()) })()
	defer r1.Close()
	defer w1.Close()
	done := make(chan error, 1)
	go func() {
		_, err := f.Write(ctx, p, r1, false, true)
		_ = r1.CloseWithError(err)
		done <- err
	}()
	if _, err := io.WriteString(w1, "third"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(ctx, p, strings.NewReader("second"), false, true); err != nil {
		t.Fatal(err)
	}
	if err := w1.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if code(err) != status.Aborted {
			t.Fatalf("stale revision: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := f.MakeDirectory(ctx, root+"/Archive"); err != nil {
		t.Fatal(err)
	}
	const moved = root + "/Archive/Notes.md"
	if err := f.Rename(ctx, p, moved, false); err != nil {
		t.Fatal(err)
	}
	r, err := viewer.Read(ctx, moved, 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if b, err := io.ReadAll(r); err != nil || string(b) != "eco" {
		t.Fatalf("read: %q %v", b, err)
	}
	if err := f.Delete(ctx, root+"/Archive", false); !errors.Is(err, filesiface.ErrPrecondition) {
		t.Fatalf("nonrecursive: %v", err)
	}
	if err := f.Delete(ctx, root+"/Archive", true); err != nil {
		t.Fatal(err)
	}
	if _, err := docs.Get(ctx, e.doc.ID); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("deleted child: %v", err)
	}
}

func TestDocumentFolderChanges(t *testing.T) {
	feed := filesiface.NewFeed(t.Context())
	before := map[string]fileVersion{"/old": {dir: true}, "/old/page.md": {}}
	now := map[string]fileVersion{"/new": {dir: true}, "/new/page.md": {}}
	tellPageChanges(feed, before, now)
	feed.Close()
	for _, want := range []filesiface.Change{
		{Path: "/old", Kind: filesiface.Deleted},
		{Path: "/new", Kind: filesiface.Created},
		{Path: "/new/page.md", Kind: filesiface.Created},
	} {
		got, err := feed.Next(t.Context())
		if err != nil || got != want {
			t.Fatalf("got %+v %v, want %+v", got, err, want)
		}
	}
	if got, err := feed.Next(t.Context()); err != io.EOF {
		t.Fatalf("unexpected change: %+v %v", got, err)
	}
}
