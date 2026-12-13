// Package catalogue is rookery.catalogue@1: the curated package catalogue
// embedded in the server, and a search across it and a host's package
// managers.
package catalogue

import (
	"context"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Name is the facet's name.
const Name = "rookery.catalogue"

// noHost is the note a search answers when no host is online.
const noHost = "No host is online to search its packages; showing the catalogue only."

// HostTimeout bounds one call to a host's packages facet.
const HostTimeout = 30 * time.Second

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

// hostPackage is one package a host found.
type hostPackage struct {
	ID, Name, Description string
	Size                  int64
	Installed             bool
}

// hostCaller searches one host's packages.
type hostCaller interface {
	Search(ctx context.Context, h rk.Host, source, text string) ([]hostPackage, error)
}

type catalogueFacet struct {
	d      facet.Deps
	t      *sval.Types
	caller hostCaller
	// source are the entries the installed plugins add, or nil.
	source Source
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	return build(d, hubPackages{d})
}

// build makes the facet with a caller, which tests replace.
func build(d facet.Deps, caller hostCaller) (*node.Facet, error) {
	f := &catalogueFacet{d: d, t: sval.New(conform.Facet(interfaces.Catalogue, Name)), caller: caller, source: pluginSource(d)}
	return conform.Bind(interfaces.Catalogue, Name, map[string]session.Handler{
		"Catalogue.list":   session.HandlerFunc(f.listHandler),
		"Catalogue.search": session.HandlerFunc(f.searchHandler),
	})
}

func (f *catalogueFacet) listHandler(ctx context.Context, call *session.ServerCall) (any, error) {
	v, err := call.Input()
	if err != nil {
		return nil, err
	}
	in, err := f.t.Fields("ListInput", v)
	if err != nil {
		return nil, err
	}
	page, err := f.list(ctx, listInput{
		Text: sval.String(in, "text"), Group: sval.String(in, "group"),
		Sources: stringsOf(sval.List(in, "sources")), Cursor: sval.String(in, "cursor"),
		Limit: int(intOf(in, "limit")),
	})
	if err != nil {
		return nil, err
	}
	items := make([]any, len(page.Items))
	for i, e := range page.Items {
		items[i] = f.entryValue(e)
	}
	out := map[string]any{"items": items, "total": int64(page.Total)}
	if page.Next != "" {
		out["next"] = page.Next
	}
	return f.t.MustStruct("EntryPage", out), nil
}

func (f *catalogueFacet) searchHandler(ctx context.Context, call *session.ServerCall) (any, error) {
	v, err := call.Input()
	if err != nil {
		return nil, err
	}
	in, err := f.t.Fields("SearchInput", v)
	if err != nil {
		return nil, err
	}
	result, err := f.search(ctx, searchInput{
		Text: sval.String(in, "text"), Source: sval.String(in, "source"), Host: sval.String(in, "host"),
	})
	if err != nil {
		return nil, err
	}
	items := make([]any, len(result.Items))
	for i, e := range result.Items {
		items[i] = f.entryValue(e)
	}
	out := map[string]any{"items": items}
	if result.Host != "" {
		out["host"] = result.Host
	}
	if result.Note != "" {
		out["note"] = result.Note
	}
	return f.t.MustStruct("SearchResult", out), nil
}

// entryValue is one entry as the interface carries it.
func (f *catalogueFacet) entryValue(e entry) any {
	m := map[string]any{"id": e.ID, "label": e.Label, "description": e.Description, "curated": e.Curated}
	if e.Group != "" {
		m["group"] = e.Group
	}
	if e.Size > 0 {
		m["size"] = e.Size
	}
	if e.Installed != nil {
		m["installed"] = *e.Installed
	}
	return f.t.MustStruct("CatalogueEntry", m)
}

// entry is one entry of a result.
type entry struct {
	ID, Label, Description, Group string
	Size                          int64
	Curated                       bool
	Installed                     *bool
}

// listInput is what to list.
type listInput struct {
	Text, Group string
	Sources     []string
	Cursor      string
	Limit       int
}

// entryPage is a page of the catalogue.
type entryPage struct {
	Items []entry
	Next  string
	Total int
}

// list filters and pages the catalogue. Plugins' entries come after the
// core's, unless they have the same id.
func (f *catalogueFacet) list(_ context.Context, in listInput) (entryPage, error) {
	offset := 0
	if in.Cursor != "" {
		n, err := strconv.Atoi(in.Cursor)
		if err != nil || n < 0 {
			return entryPage{}, f.t.Invalid(nil, fmt.Sprintf("cursor %q is the offset of the first entry, as a decimal number", in.Cursor))
		}
		offset = n
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	all := Match(f.all(), in.Text, in.Group, in.Sources)
	page := entryPage{Total: len(all)}
	start := min(offset, len(all))
	end := min(start+limit, len(all))
	for _, e := range all[start:end] {
		page.Items = append(page.Items, entry{ID: e.ID, Label: e.Label, Description: e.Description, Group: e.Group, Size: e.Size, Curated: true})
	}
	if end < len(all) {
		page.Next = strconv.Itoa(end)
	}
	return page, nil
}

// searchInput is what to search for.
type searchInput struct {
	Text, Source, Host string
}

// searchResult is what a search found.
type searchResult struct {
	Items []entry
	Host  string
	Note  string
}

// search answers the catalogue's matches first, then a host's, marking
// the catalogue's entries with whether the host has them installed. A
// host that is not online or fails leaves the matches and a note.
func (f *catalogueFacet) search(ctx context.Context, in searchInput) (searchResult, error) {
	var sources []string
	if in.Source != "" {
		sources = []string{in.Source}
	}
	matches := Match(f.all(), in.Text, "", sources)
	result := searchResult{}
	for _, e := range matches {
		result.Items = append(result.Items, entry{ID: e.ID, Label: e.Label, Description: e.Description, Group: e.Group, Size: e.Size, Curated: true})
	}
	h, err := f.pickHost(ctx, in.Host)
	if err != nil {
		return searchResult{}, err
	}
	if h == nil {
		result.Note = noHost
		return result, nil
	}
	result.Host = h.Name
	found, err := f.caller.Search(ctx, *h, in.Source, in.Text)
	if err != nil {
		result.Note = err.Error()
		return result, nil
	}
	reported := make(map[string]hostPackage, len(found))
	for _, p := range found {
		if _, ok := reported[p.ID]; !ok {
			reported[p.ID] = p
		}
	}
	curated := make(map[string]bool, len(result.Items))
	for i := range result.Items {
		curated[result.Items[i].ID] = true
		if p, ok := reported[result.Items[i].ID]; ok {
			installed := p.Installed
			result.Items[i].Installed = &installed
		}
	}
	for _, p := range found {
		if curated[p.ID] {
			continue
		}
		curated[p.ID] = true
		installed := p.Installed
		result.Items = append(result.Items, entry{ID: p.ID, Label: p.Name, Description: p.Description, Size: p.Size, Installed: &installed})
	}
	return result, nil
}

// pickHost answers the named host, by id or name, or else the first
// connected workstation. It answers nil when no host is online.
func (f *catalogueFacet) pickHost(ctx context.Context, want string) (*rk.Host, error) {
	if want != "" {
		if id, ok := hostID(want); ok {
			h, err := f.d.State.Hosts().Get(ctx, id)
			if err != nil {
				return nil, f.t.NotFound("host", want)
			}
			return &h, nil
		}
		h, err := f.d.State.Hosts().GetByName(ctx, want)
		if err != nil {
			return nil, f.t.NotFound("host", want)
		}
		return &h, nil
	}
	q := rk.HostQuery{Types: []rk.HostType{rk.HostWorkstation}, Limit: 1000}
	for {
		page, err := f.d.State.Hosts().List(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, h := range page.Hosts {
			if f.connected(h) {
				return &h, nil
			}
		}
		if page.Next == "" {
			return nil, nil
		}
		q.After = page.Next
	}
}

// connected says whether the hub has the host's node.
func (f *catalogueFacet) connected(h rk.Host) bool {
	if f.d.Nodes == nil {
		return false
	}
	state, _, ok := f.d.Nodes.Node(facet.HostNodeID(h.ID))
	return ok && state == "connected"
}

// all is the catalogue with the entries the installed plugins add.
func (f *catalogueFacet) all() []Entry {
	core := Core()
	if f.source == nil {
		return core
	}
	return Merge(core, f.source())
}

// pluginSource reads the entries of every installed plugin's definition,
// in the order of their ids. It reads the plugins serve keeps; nil when
// there are none.
func pluginSource(d facet.Deps) Source {
	if d.Plugins == nil {
		return nil
	}
	return func() []Entry {
		all, err := d.Plugins(context.Background())
		if err != nil {
			if d.Log != nil {
				d.Log.Warn("the plugins' package catalogue", "error", err)
			}
			return nil
		}
		return PluginEntries(all)
	}
}

// PluginEntries merges the package entries in plugin id order. Use the same
// catalogue in the profile editor and in package search.
func PluginEntries(all map[string]*provision.Plugin) []Entry {
	ids := make([]string, 0, len(all))
	for id := range all {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []Entry
	for _, id := range ids {
		if all[id].Definition == nil {
			continue
		}
		for _, e := range all[id].Definition.Catalogue {
			out = append(out, Entry{ID: e.ID, Label: e.Label, Description: e.Description, Group: e.Group, Size: e.Size})
		}
	}
	return out
}

// hubPackages calls a host's rookery.packages through the hub.
type hubPackages struct{ d facet.Deps }

func (h hubPackages) Search(ctx context.Context, host rk.Host, source, text string) ([]hostPackage, error) {
	n, err := h.d.HubNode()
	if err != nil {
		return nil, err
	}
	id := facet.HostNodeID(host.ID)
	var pf *schema.Facet
	if s := n.Session(); s != nil {
		pf = s.PeerFacet(id)
	}
	if pf == nil {
		return nil, fmt.Errorf("%s's rookeryd is not connected", host.Name)
	}
	packages := sval.New(pf)
	if !hasMethod(pf, "Packages", "search") {
		return nil, fmt.Errorf("%s's rookeryd predates package search; update it with rookery host update %s", host.Name, host.Name)
	}
	in := packages.MustStruct("SearchInput", map[string]any{"source": source, "text": text})
	ctx, cancel := context.WithTimeout(ctx, HostTimeout)
	defer cancel()
	out, err := n.Call(ctx, id, "Packages.search", in)
	if err != nil {
		return nil, fmt.Errorf("%s's packages: %w", host.Name, err)
	}
	list, err := packages.Fields("PackageList", out)
	if err != nil {
		return nil, err
	}
	var found []hostPackage
	for _, v := range sval.List(list, "items") {
		p, err := packages.Fields("Package", v)
		if err != nil {
			return nil, err
		}
		found = append(found, hostPackage{
			ID: sval.String(p, "id"), Name: sval.String(p, "name"), Description: sval.String(p, "description"),
			Size: intOf(p, "size"), Installed: boolOf(p, "installed"),
		})
	}
	return found, nil
}

func hasMethod(f *schema.Facet, service, method string) bool {
	for _, s := range f.Services {
		if s.Name != service {
			continue
		}
		for _, m := range s.Methods {
			if m.Name == method {
				return true
			}
		}
	}
	return false
}

// hostID reads a host's id as 32 hex digits, with or without dashes.
func hostID(s string) ([16]byte, bool) {
	var id [16]byte
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil || len(b) != len(id) {
		return id, false
	}
	copy(id[:], b)
	return id, true
}

func stringsOf(v []any) []string {
	out := make([]string, 0, len(v))
	for _, x := range v {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func intOf(m map[string]any, k string) int64 {
	switch v := m[k].(type) {
	case int64:
		return v
	case uint64:
		return int64(v)
	}
	return 0
}

func boolOf(m map[string]any, k string) bool {
	b, _ := m[k].(bool)
	return b
}
