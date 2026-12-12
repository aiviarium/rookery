package facets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/filesiface"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/documents"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

const directoryType = "inode/directory"

func buildDocumentFiles(d Deps) (*node.Facet, error) {
	if d.Data == nil || d.Documents == nil {
		return nil, nil
	}
	f := &documentsFacet{newBase(d, interfaces.Documents, "rookery.documents")}
	facet, err := filesiface.FacetFor("rookery.documents.files", func(ctx context.Context, call *session.ServerCall) (filesiface.Backend, error) {
		c, err := f.who(ctx, call)
		if err != nil {
			return nil, wire(err)
		}
		if c.guest {
			return nil, filesiface.ErrDenied
		}
		return documentFiles{f, c}, nil
	})
	if err != nil {
		return nil, err
	}
	conform.Titled(&facet.Def, "Project files", "The pages of your spaces, as files.")
	return facet, nil
}

type documentFiles struct {
	*documentsFacet
	c caller
}

// A page with children has two entries. Its file holds the content and
// its folder holds the children (rookery.projects.documents.document_file).
type pageEntry struct {
	doc   documents.Document
	uri   string
	space [16]byte
	dir   bool
	level api.Level
}

func (e pageEntry) stat() filesiface.Stat {
	s := filesiface.Stat{Dir: e.dir, Modified: e.doc.UpdatedAt, Created: e.doc.CreatedAt, ReadOnly: e.level < api.LevelUse}
	if !e.dir {
		s.MediaType = e.doc.MediaType
		s.Size = e.doc.Size
		s.Revision = fmt.Sprintf("%x:%d", e.doc.ID, e.doc.Revision)
	}
	return s
}

var safeTitle = strings.NewReplacer("/", "∕", "\x00", "�")

func pageName(title string) string {
	switch title {
	case "", ".", "..":
		return "Untitled"
	}
	return safeTitle.Replace(title)
}

// Allocate names in creation order, accounting for literal suffixes too.
func addPage(m map[string]pageEntry, name string, e pageEntry) {
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 2; ; i++ {
		if _, ok := m[name]; !ok {
			m[name] = e
			return
		}
		name = fmt.Sprintf("%s (%d)%s", base, i, ext)
	}
}

func spaceEntry(s data.Space) pageEntry {
	return pageEntry{uri: SpaceURI(s.ID), space: s.ID, dir: true, level: s.Level, doc: documents.Document{CreatedAt: s.CreatedAt, UpdatedAt: s.CreatedAt}}
}

func (f documentFiles) folder(ctx context.Context, parent pageEntry) (map[string]pageEntry, error) {
	m := map[string]pageEntry{}
	if !parent.dir {
		return nil, filesiface.Errorf(filesiface.ErrPrecondition, "%s is a file", parent.doc.Title)
	}
	if parent.uri == "" {
		spaces, err := f.d.Data.Spaces(ctx, f.c.Actor)
		if err != nil {
			return nil, wire(err)
		}
		for _, s := range spaces {
			m[s.Slug] = spaceEntry(s)
		}
		return m, nil
	}
	docs, err := f.d.Documents.Children(ctx, []string{parent.uri})
	if err != nil {
		return nil, wire(err)
	}
	slices.SortFunc(docs, func(a, b documents.Document) int {
		if n := a.CreatedAt.Compare(b.CreatedAt); n != 0 {
			return n
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	var pages []pageEntry
	var parents []string
	for _, d := range docs {
		l, err := f.level(ctx, f.c, d.URI())
		if err != nil {
			return nil, wire(err)
		}
		if l < api.LevelView {
			continue
		}
		pages = append(pages, pageEntry{doc: d, uri: d.URI(), space: parent.space, level: l})
		if d.MediaType != directoryType {
			parents = append(parents, d.URI())
		}
	}
	children, err := f.d.Documents.Children(ctx, parents)
	if err != nil {
		return nil, wire(err)
	}
	has := map[string]bool{}
	for _, d := range children {
		if has[d.Parent] {
			continue
		}
		l, err := f.level(ctx, f.c, d.URI())
		if err != nil {
			return nil, wire(err)
		}
		has[d.Parent] = l >= api.LevelView
	}
	for _, e := range pages {
		title := pageName(e.doc.Title)
		if e.doc.MediaType != directoryType {
			name := title
			if e.doc.MediaType == documents.Markdown {
				name += ".md"
			}
			addPage(m, name, e)
		}
		if e.doc.MediaType == directoryType || has[e.uri] {
			e.dir = true
			addPage(m, title, e)
		}
	}
	return m, nil
}

func (f documentFiles) lookup(ctx context.Context, p string) (pageEntry, error) {
	if p == "/" {
		return pageEntry{dir: true, level: api.LevelView}, nil
	}
	parts := strings.Split(p[1:], "/")
	s, err := f.d.Data.Space(ctx, f.c.Actor, data.SpaceRef{Slug: parts[0]})
	if errors.Is(err, api.ErrNotFound) {
		return pageEntry{}, filesiface.ErrNotFound
	}
	if err != nil {
		return pageEntry{}, wire(err)
	}
	e := spaceEntry(s)
	for _, name := range parts[1:] {
		entries, err := f.folder(ctx, e)
		if err != nil {
			return pageEntry{}, err
		}
		var ok bool
		if e, ok = entries[name]; !ok {
			return pageEntry{}, filesiface.ErrNotFound
		}
	}
	return e, nil
}

// fileOf follows the page's actual ancestry, then walks the caller's
// folders by identity. Which siblings are visible determines the suffix.
func (f documentFiles) fileOf(ctx context.Context, doc documents.Document) (string, string) {
	if doc.Space == nil || f.c.guest || f.d.Data == nil {
		return "", ""
	}
	space, err := f.d.Data.Space(ctx, f.c.Actor, data.SpaceRef{ID: doc.Space})
	if err != nil {
		return "", ""
	}
	root := spaceEntry(space)
	chain := [][16]byte{doc.ID}
	seen := map[[16]byte]bool{doc.ID: true}
	for parent := doc.Parent; parent != root.uri; {
		rest, ok := strings.CutPrefix(parent, documents.Scheme+"://")
		if !ok {
			return "", ""
		}
		id, ok := ids.Parse(rest)
		if !ok || seen[id] {
			return "", ""
		}
		seen[id] = true
		d, err := f.d.Documents.Get(ctx, id)
		if err != nil {
			return "", ""
		}
		chain = append(chain, id)
		parent = d.Parent
	}
	p := "/" + space.Slug
	for i := len(chain) - 1; i >= 0; i-- {
		entries, err := f.folder(ctx, root)
		if err != nil {
			return "", ""
		}
		found := false
		for name, child := range entries {
			if child.doc.ID == chain[i] && child.dir == (i > 0) {
				p += "/" + name
				root = child
				found = true
				break
			}
		}
		if !found {
			return "", ""
		}
	}
	return p, root.stat().Revision
}

func (f documentFiles) Stat(ctx context.Context, p string) (filesiface.Stat, error) {
	e, err := f.lookup(ctx, p)
	return e.stat(), err
}

func (f documentFiles) List(ctx context.Context, p string) ([]filesiface.Entry, error) {
	e, err := f.lookup(ctx, p)
	if err != nil {
		return nil, err
	}
	entries, err := f.folder(ctx, e)
	if err != nil {
		return nil, err
	}
	out := make([]filesiface.Entry, 0, len(entries))
	for name, e := range entries {
		out = append(out, filesiface.Entry{Name: name, Dir: e.dir, Size: e.stat().Size, Modified: e.doc.UpdatedAt})
	}
	return out, nil
}

func (f documentFiles) Read(ctx context.Context, p string, offset, length int64) (io.ReadCloser, error) {
	e, err := f.lookup(ctx, p)
	if err != nil {
		return nil, err
	}
	if e.dir {
		return nil, filesiface.Errorf(filesiface.ErrPrecondition, "%s is a folder", p)
	}
	if length == 0 || uint64(offset) >= e.doc.Size {
		return io.NopCloser(strings.NewReader("")), nil
	}
	got, err := f.d.Documents.Read(ctx, e.doc.ID, nil, documents.PartContent, uint64(offset), uint64(max(length, 0)))
	return got.Reader, wire(blobErr(err))
}

func titleAndType(name string) (string, string) {
	if title, ok := strings.CutSuffix(name, ".md"); ok {
		return title, documents.Markdown
	}
	typ, _, _ := strings.Cut(mime.TypeByExtension(path.Ext(name)), ";")
	if typ == "" {
		typ = "application/octet-stream"
	}
	return name, typ
}

func (f documentFiles) destination(ctx context.Context, p string) (pageEntry, string, error) {
	parent, name := filesiface.Split(p)
	e, err := f.lookup(ctx, parent)
	if errors.Is(err, filesiface.ErrNotFound) || err == nil && !e.dir {
		return pageEntry{}, "", filesiface.Errorf(filesiface.ErrPrecondition, "%s is not a folder", parent)
	}
	if err != nil {
		return pageEntry{}, "", err
	}
	if e.level < api.LevelUse {
		return pageEntry{}, "", filesiface.ErrDenied
	}
	if strings.TrimSpace(name) != name || len(name) > documents.MaxTitle {
		return pageEntry{}, "", filesiface.ErrInvalid
	}
	return e, name, nil
}

func (f documentFiles) createPage(ctx context.Context, p string, in io.Reader, dir bool) (filesiface.Stat, error) {
	parent, name, err := f.destination(ctx, p)
	if err != nil {
		return filesiface.Stat{}, err
	}
	title, typ := titleAndType(name)
	if dir {
		title, typ = name, directoryType
	}
	if pageName(strings.TrimSpace(title)) != title {
		return filesiface.Stat{}, filesiface.ErrInvalid
	}
	d, err := f.d.Documents.Create(ctx, documents.NewDocument{Parent: parent.uri, Space: &parent.space, Title: title, CreatedBy: f.c.by(), Content: documents.Content{MediaType: typ, Data: in}})
	if err != nil {
		return filesiface.Stat{}, wire(blobErr(err))
	}
	f.changed(ctx, f.c, d)
	return pageEntry{doc: d, dir: dir, level: api.LevelManage}.stat(), nil
}

func (f documentFiles) Write(ctx context.Context, p string, in io.Reader, create, overwrite bool) (filesiface.Stat, error) {
	return f.write(ctx, p, in, create, overwrite, "")
}

func (f documentFiles) Replace(ctx context.Context, p, revision string, in io.Reader) (filesiface.Stat, error) {
	if revision == "" {
		return filesiface.Stat{}, filesiface.ErrInvalid
	}
	return f.write(ctx, p, in, false, true, revision)
}

func (f documentFiles) write(ctx context.Context, p string, in io.Reader, create, overwrite bool, revision string) (filesiface.Stat, error) {
	e, err := f.lookup(ctx, p)
	if errors.Is(err, filesiface.ErrNotFound) {
		if create {
			return f.createPage(ctx, p, in, false)
		}
		if _, _, err := f.destination(ctx, p); err != nil {
			return filesiface.Stat{}, err
		}
	}
	if err != nil {
		return filesiface.Stat{}, err
	}
	if e.dir {
		return filesiface.Stat{}, filesiface.Errorf(filesiface.ErrPrecondition, "%s is a folder", p)
	}
	if !overwrite {
		return filesiface.Stat{}, filesiface.ErrExists
	}
	if e.level < api.LevelUse {
		return filesiface.Stat{}, filesiface.ErrDenied
	}
	var check func() error
	if revision != "" {
		if revision != e.stat().Revision {
			return filesiface.Stat{}, filesiface.ErrConflict
		}
		check = func() error {
			current, err := f.lookup(ctx, p)
			if err != nil {
				return err
			}
			if current.level < api.LevelUse {
				return filesiface.ErrDenied
			}
			if current.stat().Revision != revision {
				return filesiface.ErrConflict
			}
			return nil
		}
	}
	d, err := f.d.Documents.EditIf(ctx, e.doc.ID, e.doc.Revision, documents.Content{Data: in}, f.c.by(), check)
	if err != nil {
		if errors.Is(err, filesiface.ErrDenied) || errors.Is(err, filesiface.ErrConflict) || errors.Is(err, filesiface.ErrNotFound) {
			return filesiface.Stat{}, err
		}
		return filesiface.Stat{}, wire(blobErr(err))
	}
	f.changed(ctx, f.c, d)
	e.doc = d
	return e.stat(), nil
}

func (f documentFiles) MakeDirectory(ctx context.Context, p string) error {
	if _, err := f.lookup(ctx, p); err == nil {
		return filesiface.ErrExists
	} else if !errors.Is(err, filesiface.ErrNotFound) {
		return err
	}
	_, err := f.createPage(ctx, p, nil, true)
	return err
}

func (f documentFiles) Delete(ctx context.Context, p string, recursive bool) error {
	e, err := f.lookup(ctx, p)
	if err != nil {
		return err
	}
	if e.doc.Parent == "" || e.level < api.LevelManage {
		return filesiface.ErrDenied
	}
	if e.dir && !recursive {
		return filesiface.Errorf(filesiface.ErrPrecondition, "%s is a folder: delete it recursively", p)
	}
	// Check the whole subtree before removing anything, then remove leaves first.
	ids := [][16]byte{e.doc.ID}
	parents := []string{e.uri}
	for len(parents) > 0 {
		docs, err := f.d.Documents.Children(ctx, parents)
		if err != nil {
			return wire(err)
		}
		if len(docs) > 0 && !e.dir {
			return filesiface.Errorf(filesiface.ErrPrecondition, "delete the folder of %s recursively instead", p)
		}
		parents = nil
		for _, d := range docs {
			l, err := f.level(ctx, f.c, d.URI())
			if err != nil {
				return wire(err)
			}
			if l < api.LevelManage {
				return filesiface.ErrDenied
			}
			ids = append(ids, d.ID)
			parents = append(parents, d.URI())
		}
	}
	for i := len(ids) - 1; i >= 0; i-- {
		if _, err := f.d.Documents.Delete(ctx, ids[i]); err != nil {
			return wire(err)
		}
	}
	return nil
}

func (f documentFiles) Rename(ctx context.Context, from, to string, overwrite bool) error {
	e, err := f.lookup(ctx, from)
	if err != nil {
		return err
	}
	if e.doc.Parent == "" || e.level < api.LevelUse {
		return filesiface.ErrDenied
	}
	if _, err := f.lookup(ctx, to); err == nil {
		if !overwrite {
			return filesiface.ErrExists
		}
		if from == to {
			return nil
		}
		return filesiface.Errorf(filesiface.ErrPrecondition, "a rename cannot replace another page")
	} else if !errors.Is(err, filesiface.ErrNotFound) {
		return err
	}
	dest, name, err := f.destination(ctx, to)
	if err != nil {
		return err
	}
	if dest.space != e.space || filesiface.Within(to, from) {
		return filesiface.ErrPrecondition
	}
	title, typ := titleAndType(name)
	if e.dir {
		title, typ = name, e.doc.MediaType
	}
	if typ != e.doc.MediaType || pageName(strings.TrimSpace(title)) != title {
		return filesiface.ErrPrecondition
	}
	_, err = f.d.Documents.Move(ctx, e.doc.ID, documents.Move{Parent: dest.uri, Title: &title}, f.c.by())
	return wire(err)
}

type fileVersion struct {
	id       [16]byte
	dir      bool
	revision uint64
	modified time.Time
}

func (f documentFiles) snapshot(ctx context.Context, p string, recursive bool) (map[string]fileVersion, error) {
	e, err := f.lookup(ctx, p)
	if err != nil {
		return nil, err
	}
	out := map[string]fileVersion{}
	var visit func(string, pageEntry) error
	visit = func(at string, e pageEntry) error {
		id := e.doc.ID
		if e.doc.Parent == "" {
			id = e.space
		}
		out[at] = fileVersion{id, e.dir, e.doc.Revision, e.doc.UpdatedAt}
		if !e.dir || at != p && !recursive {
			return nil
		}
		entries, err := f.folder(ctx, e)
		if err != nil {
			return err
		}
		for name, child := range entries {
			if err := visit(filesiface.Join(at, name), child); err != nil {
				return err
			}
		}
		return nil
	}
	return out, visit(p, e)
}

// A fresh view of the same paths also catches changes made outside this
// facet, including a change to grants, or a rename due to a name collision.
func (f documentFiles) Watch(ctx context.Context, p string, recursive bool) (*filesiface.Feed, error) {
	ctx, cancel := context.WithCancel(ctx)
	var changes <-chan struct{}
	if source, ok := f.d.Platform.(data.Signals); ok {
		changes = source.Signal(ctx, "data:"+documents.App+"/documents")
	}
	before, err := f.snapshot(ctx, p, recursive)
	if err != nil {
		cancel()
		return nil, err
	}
	feed := filesiface.NewFeed(ctx)
	feed.OnClose(cancel)
	go func() {
		// A store signal follows a committed row, just before a create
		// or move finishes updating grants. Coalesce bursts briefly so
		// the next read includes the resulting access changes as well.
		const poll = 500 * time.Millisecond
		interval := poll
		if changes != nil {
			interval = 30 * time.Second
		}
		timer := time.NewTimer(interval)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-changes:
				if !ok {
					changes = nil
					interval = poll
				}
				timer.Reset(50 * time.Millisecond)
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
			case <-timer.C:
			}
			now, err := f.snapshot(ctx, p, recursive)
			if err != nil && !errors.Is(err, filesiface.ErrNotFound) {
				feed.Fail(err)
				return
			}
			tellPageChanges(feed, before, now)
			before = now
			timer.Reset(interval)
		}
	}()
	return feed, nil
}

// A folder that goes away is one deletion. Announce a new folder before
// its contents, including when a move replaces a path with another page.
func tellPageChanges(feed *filesiface.Feed, before, now map[string]fileVersion) {
	same := func(at string) bool {
		a, was := before[at]
		b, is := now[at]
		return was && is && a.id == b.id && a.dir == b.dir
	}
	for at := range before {
		if same(at) {
			continue
		}
		parent := path.Dir(at)
		if _, ok := before[parent]; ok && parent != at && !same(parent) {
			continue
		}
		feed.Send(filesiface.Change{Path: at, Kind: filesiface.Deleted})
	}
	for _, at := range slices.Sorted(maps.Keys(now)) {
		if !same(at) {
			feed.Send(filesiface.Change{Path: at, Kind: filesiface.Created})
		} else if before[at] != now[at] {
			feed.Send(filesiface.Change{Path: at, Kind: filesiface.Changed})
		}
	}
}
