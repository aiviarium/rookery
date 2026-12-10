package pluginsfacet

import (
	"container/list"
	"context"
	"encoding/base64"
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

// A source's plugins as its last read saw them. The list and the reviews
// are kept in memory by source and commit: both come from the snapshot,
// so they only change when the source is read again.

type sourceFeature struct {
	ID    string
	Label string
}

type sourcePlugin struct {
	Name        string
	Label       string
	Description string
	Version     string
	Features    []sourceFeature
	Permissions []string
	Signer      string
	Installed   string
}

// Cursors are opaque: the base64 of the last row's label and name.
const (
	defaultPluginsPage = 50
	maxPluginsPage     = 200
)

var (
	pluginCacheMu sync.Mutex
	pluginLists   = map[string][]sourcePlugin{}
	reviewCache   = newReviewCache(256)
)

// pluginsFromSnapshot reads a snapshot's metadata into the list. Feature
// labels come from a definition, which a snapshot does not keep, so a
// plugin lists no features until one does.
func pluginsFromSnapshot(ctx context.Context, sn Snapshot) ([]sourcePlugin, error) {
	manifests, err := sn.Manifests(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]sourcePlugin, 0, len(manifests))
	for id, m := range manifests {
		out = append(out, sourcePlugin{
			Name:        id,
			Label:       m.Name,
			Description: m.Description,
			Version:     m.Version,
			Permissions: append([]string(nil), m.Permissions...),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Label), strings.ToLower(out[j].Label)
		if a != b {
			return a < b
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func pluginsAt(ctx context.Context, src [16]byte, commit string, sn Snapshot) ([]sourcePlugin, error) {
	key := hexID(src) + "/" + commit
	pluginCacheMu.Lock()
	list, ok := pluginLists[key]
	pluginCacheMu.Unlock()
	if ok {
		return list, nil
	}
	list, err := pluginsFromSnapshot(ctx, sn)
	if err != nil {
		return nil, err
	}
	pluginCacheMu.Lock()
	pluginLists[key] = list
	pluginCacheMu.Unlock()
	return list, nil
}

// clearSourceCache forgets a source's list and reviews, as a read or a
// removal makes them stale.
func clearSourceCache(src [16]byte) {
	prefix := hexID(src) + "/"
	pluginCacheMu.Lock()
	defer pluginCacheMu.Unlock()
	for key := range pluginLists {
		if strings.HasPrefix(key, prefix) {
			delete(pluginLists, key)
		}
	}
	reviewCache.removePrefix(prefix)
}

func cachedReview(key string) (value.Struct, bool) {
	pluginCacheMu.Lock()
	defer pluginCacheMu.Unlock()
	return reviewCache.get(key)
}

func storeReview(key string, v value.Struct) {
	pluginCacheMu.Lock()
	defer pluginCacheMu.Unlock()
	reviewCache.put(key, v)
}

// reviewCache is a small LRU: the reviews of the last 256 plugins read.
type reviewCacheLRU struct {
	max   int
	order *list.List
	byKey map[string]*list.Element
}

type reviewEntry struct {
	key string
	val value.Struct
}

func newReviewCache(max int) *reviewCacheLRU {
	return &reviewCacheLRU{max: max, order: list.New(), byKey: map[string]*list.Element{}}
}

func (c *reviewCacheLRU) get(key string) (value.Struct, bool) {
	e, ok := c.byKey[key]
	if !ok {
		return value.Struct{}, false
	}
	c.order.MoveToFront(e)
	return e.Value.(reviewEntry).val, true
}

func (c *reviewCacheLRU) put(key string, v value.Struct) {
	if e, ok := c.byKey[key]; ok {
		e.Value = reviewEntry{key: key, val: v}
		c.order.MoveToFront(e)
		return
	}
	c.byKey[key] = c.order.PushFront(reviewEntry{key: key, val: v})
	for c.order.Len() > c.max {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.byKey, last.Value.(reviewEntry).key)
	}
}

func (c *reviewCacheLRU) removePrefix(prefix string) {
	for key := range c.byKey {
		if strings.HasPrefix(key, prefix) {
			c.order.Remove(c.byKey[key])
			delete(c.byKey, key)
		}
	}
}

// installedVersions are the versions installed from a source, by plugin.
func (f *pluginsFacet) installedVersions(ctx context.Context, src [16]byte) (map[string]string, error) {
	es, err := f.entries(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	from := hexID(src)
	for _, e := range es {
		if e.rec.Source == from {
			out[e.rec.ID] = e.rec.Version
		}
	}
	return out, nil
}

func (f *pluginsFacet) sourcePluginOut(p sourcePlugin) value.Struct {
	features := make([]any, 0, len(p.Features))
	for _, x := range p.Features {
		features = append(features, f.t.MustStruct("SourceFeature", map[string]any{"id": x.ID, "label": x.Label}))
	}
	fields := map[string]any{
		"name":        p.Name,
		"label":       p.Label,
		"version":     p.Version,
		"features":    features,
		"permissions": anyStrings(p.Permissions),
	}
	if p.Description != "" {
		fields["description"] = p.Description
	}
	if p.Signer != "" {
		fields["signer"] = p.Signer
	}
	if p.Installed != "" {
		fields["installed"] = p.Installed
	}
	return f.t.MustStruct("SourcePlugin", fields)
}

// listSourcePlugins answers a page of a source's plugins from its last
// read, with no plugin code run.
func (f *pluginsFacet) listSourcePlugins(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	q, err := f.t.Fields("SourcePluginsQuery", in)
	if err != nil {
		return nil, err
	}
	src, err := f.source(ctx, q["source"])
	if err != nil {
		return nil, err
	}
	var all []sourcePlugin
	if src.Commit != "" {
		sn, err := f.s.Snapshot(ctx, src.ID, src.Commit)
		switch {
		case errors.Is(err, rk.ErrNotFound):
			// A source that has never been read has nothing to list.
		case err != nil:
			return nil, err
		default:
			if all, err = pluginsAt(ctx, src.ID, src.Commit, sn); err != nil {
				return nil, err
			}
		}
	}
	installed, err := f.installedVersions(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(sval.String(q, "search")))
	var wantInstalled *bool
	if v, ok := q["installed"]; ok {
		b, _ := v.(bool)
		wantInstalled = &b
	}
	matching := make([]sourcePlugin, 0, len(all))
	for _, p := range all {
		if search != "" && !pluginMatches(p, search) {
			continue
		}
		version, isInstalled := installed[p.Name]
		if wantInstalled != nil && *wantInstalled != isInstalled {
			continue
		}
		p.Installed = version
		matching = append(matching, p)
	}
	start, err := cursorStart(matching, sval.String(q, "cursor"))
	if err != nil {
		return nil, f.t.Invalid([]string{"cursor"}, err.Error())
	}
	limit := int(sval.Uint(q, "limit"))
	if limit <= 0 {
		limit = defaultPluginsPage
	}
	if limit > maxPluginsPage {
		limit = maxPluginsPage
	}
	end := start + limit
	if end > len(matching) {
		end = len(matching)
	}
	items := make([]any, 0, end-start)
	for _, p := range matching[start:end] {
		items = append(items, f.sourcePluginOut(p))
	}
	fields := map[string]any{"items": items, "total": uint64(len(matching))}
	if end < len(matching) {
		fields["next"] = encodeCursor(matching[end-1])
	}
	return f.t.MustStruct("SourcePluginsPage", fields), nil
}

func pluginMatches(p sourcePlugin, search string) bool {
	return strings.Contains(strings.ToLower(p.Name), search) ||
		strings.Contains(strings.ToLower(p.Label), search) ||
		strings.Contains(strings.ToLower(p.Description), search)
}

func encodeCursor(p sourcePlugin) string {
	return base64.RawURLEncoding.EncodeToString([]byte(p.Label + "\x00" + p.Name))
}

// cursorStart is where a page after the row the cursor names begins: the
// first row that sorts after its label and name.
func cursorStart(items []sourcePlugin, cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, errors.New("the cursor is not one a page gave")
	}
	label, name, ok := strings.Cut(string(raw), "\x00")
	if !ok {
		return 0, errors.New("the cursor is not one a page gave")
	}
	label = strings.ToLower(label)
	return sort.Search(len(items), func(i int) bool {
		at := strings.ToLower(items[i].Label)
		return at > label || (at == label && items[i].Name > name)
	}), nil
}
