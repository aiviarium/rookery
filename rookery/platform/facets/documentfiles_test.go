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
	duplicate, err := f.lookup(ctx, root+"/Log (2).md")
	if err != nil {
		t.Fatal(err)
	}
	if path, rev := f.fileOf(ctx, duplicate.doc); path != root+"/Log (2).md" || rev != duplicate.stat().Revision || rev == e.stat().Revision {
		t.Fatalf("duplicate resolves to %q %q", path, rev)
	}
	initial := e.stat().Revision
	if initial == "" {
		t.Fatal("no checked revision")
	}
	if _, err := viewer.Replace(ctx, p, initial, strings.NewReader("denied")); !errors.Is(err, filesiface.ErrDenied) {
		t.Fatalf("view only: %v", err)
	}
	if _, err := f.Write(ctx, root+"/Test", strings.NewReader("plain bytes"), true, false); err != nil {
		t.Fatal(err)
	}
	binary, err := f.lookup(ctx, root+"/Test")
	if err != nil || binary.doc.MediaType != "application/octet-stream" || docs.CanReadText(ctx, binary.doc) {
		t.Fatalf("extensionless file offered text editing: %v %v", binary, err)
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
	if _, err := f.Replace(ctx, p, initial, strings.NewReader("late")); !errors.Is(err, filesiface.ErrConflict) {
		t.Fatalf("late save: %v", err)
	}
	if err := f.MakeDirectory(ctx, root+"/Archive"); err != nil {
		t.Fatal(err)
	}
	const moved = root + "/Archive/Notes.md"
	if err := f.Rename(ctx, p, moved, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Replace(ctx, p, initial, strings.NewReader("wrong page")); !errors.Is(err, filesiface.ErrConflict) {
		t.Fatalf("reused path: %v", err)
	}
	current, err := docs.Get(ctx, e.doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	path, rev := f.fileOf(ctx, current)
	if path != moved || rev == "" || rev == initial {
		t.Fatalf("moved: %q %q", path, rev)
	}
	if got, err := f.Replace(ctx, moved, rev, strings.NewReader("second edit")); err != nil || got.Revision == rev || got.Revision == "" {
		t.Fatalf("checked edit: %+v %v", got, err)
	}
	r, err := viewer.Read(ctx, moved, 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if b, err := io.ReadAll(r); err != nil || string(b) != "eco" {
		t.Fatalf("read: %q %v", b, err)
	}
	// An upload can be in flight while an access grant or a path changes.
	// Wait for it to have taken bytes, then change the target before EOF.
	during := func(as documentFiles, change func()) error {
		t.Helper()
		st, err := as.Stat(ctx, moved)
		if err != nil {
			t.Fatal(err)
		}
		r, w := io.Pipe()
		defer r.Close()
		defer w.Close()
		defer context.AfterFunc(ctx, func() { _ = r.CloseWithError(ctx.Err()) })()
		done := make(chan error, 1)
		go func() {
			_, err := as.Replace(ctx, moved, st.Revision, r)
			_ = r.CloseWithError(err)
			done <- err
		}()
		if _, err := io.WriteString(w, "late"); err != nil {
			t.Fatal(err)
		}
		change()
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return ctx.Err()
		}
	}
	if _, err := st.Access().Grant(ctx, api.ResourceGrant{Resource: SpaceURI(s.ID), Principal: viewer.c.Principal, Level: api.LevelUse, CreatedBy: f.c.Principal}); err != nil {
		t.Fatal(err)
	}
	err = during(viewer, func() {
		if err := st.Access().Revoke(ctx, SpaceURI(s.ID), viewer.c.Principal); err != nil {
			t.Fatal(err)
		}
	})
	if !errors.Is(err, filesiface.ErrNotFound) {
		t.Fatalf("revoked while saving: %v", err)
	}
	const final = root + "/Archive/Final.md"
	err = during(f, func() {
		if err := f.Rename(ctx, moved, final, false); err != nil {
			t.Fatal(err)
		}
	})
	if !errors.Is(err, filesiface.ErrNotFound) {
		t.Fatalf("renamed while saving: %v", err)
	}
	if st, err := f.Stat(ctx, final); err != nil || st.Size != uint64(len("second edit")) {
		t.Fatalf("changed during rejected saves: %+v %v", st, err)
	}
	if err := f.Delete(ctx, root+"/Archive", false); !errors.Is(err, filesiface.ErrPrecondition) {
		t.Fatalf("nonrecursive: %v", err)
	}
	if err := f.Delete(ctx, root+"/Archive", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Replace(ctx, moved, rev, strings.NewReader("gone")); err == nil {
		t.Fatal("recreated a deleted page on a checked write")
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
