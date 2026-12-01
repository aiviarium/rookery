// Package console is the facet rookery.console (interface
// rookery.console@1): views a screen of the console needs in one call, and
// the console's web module, which the facet ships in web.modules. Nothing
// outside the module depends on it; everything it answers can also be had
// from the other facets.
package console

import (
	"context"
	_ "embed"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/web"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hubctl"
)

// Name is the facet's name.
const Name = "rookery.console"

// ModuleID is the console's web module. Its namespace is the facet's, so
// its places and parts are named rookery.console.* (spec/ui.md 2.3).
const ModuleID = Name + ".web"

// EditorModuleID is the rich-text editor's web module, lazy: the console
// loads it the first time a view draws a rich-text field.
const EditorModuleID = Name + ".editor"

// CollabModuleID is Yjs for editor fields on shared documents, lazy too:
// loaded only for such a field, after the editor module, whose ProseMirror
// it uses.
const CollabModuleID = Name + ".collab"

// CodeModuleID is the code editor, Monaco on monaco-vscode-api, lazy: the
// console loads it the first time a view draws a code editor.
const CodeModuleID = Name + ".code"

// HostAPI is the client host's API the module needs: the UI kit came
// with 3.3.0.
const HostAPI = "^3.3.0"

// The modules, built from web/ by make web-bundle.
var (
	//go:embed bundle/console.js
	bundle []byte
	//go:embed bundle/editor.js
	editorBundle []byte
	//go:embed bundle/collab.js
	collabBundle []byte
	//go:embed bundle/code.js
	codeBundle []byte
	//go:embed bundle/version
	bundleVersion string
)

// WebModule is the console's web module, unsigned.
func WebModule() facet.WebModule {
	return facet.WebModule{ID: ModuleID, Version: strings.TrimSpace(bundleVersion), HostAPI: HostAPI, Eager: true, File: bundle}
}

// EditorModule is the editor's web module, unsigned.
func EditorModule() facet.WebModule {
	return facet.WebModule{ID: EditorModuleID, Version: strings.TrimSpace(bundleVersion), HostAPI: HostAPI, File: editorBundle}
}

// CollabModule is the collab module, unsigned.
func CollabModule() facet.WebModule {
	return facet.WebModule{ID: CollabModuleID, Version: strings.TrimSpace(bundleVersion), HostAPI: HostAPI, File: collabBundle}
}

// CodeModule is the code editor's web module, unsigned.
func CodeModule() facet.WebModule {
	return facet.WebModule{ID: CodeModuleID, Version: strings.TrimSpace(bundleVersion), HostAPI: HostAPI, File: codeBundle}
}

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

// overviewHosts is how many hosts the start page lists.
const overviewHosts = 50

type consoleFacet struct {
	d facet.Deps
	t *sval.Types
}

// Build makes the facet, with the module in web.modules when d.Web is
// set.
func Build(d facet.Deps) (*node.Facet, error) {
	c := &consoleFacet{d: d, t: sval.New(conform.Facet(interfaces.Console, Name))}
	f, err := conform.Bind(interfaces.Console, Name, map[string]session.Handler{
		"Console.hostPage": session.HandlerFunc(c.hostPage),
		"Console.overview": session.HandlerFunc(c.overview),
	})
	if err != nil {
		return nil, err
	}
	if d.Web != nil {
		mods := []facet.WebModule{WebModule(), EditorModule(), CollabModule(), CodeModule()}
		list := cbor.AppendArrayHead(nil, len(mods))
		for _, m := range mods {
			entry, err := d.Web.Publish(m)
			if err != nil {
				if d.Log != nil {
					d.Log.Warn("the console's web modules are not served", "module", m.ID, "err", err)
				}
				return f, nil
			}
			list = cbor.AppendRaw(list, entry)
		}
		if f.Def.Annotations == nil {
			f.Def.Annotations = schema.Annotations{}
		}
		f.Def.Annotations[web.AnnModules] = list
	}
	return f, nil
}

// state is how a host is: online while its node is connected, offline
// once it has been seen, pending before.
func (c *consoleFacet) state(x api.Host) string {
	if c.d.Nodes != nil {
		if st, _, ok := c.d.Nodes.Node(nodeID(x.ID)); ok {
			if st == "connected" {
				return "online"
			}
			return "offline"
		}
	}
	if x.LastSeenAt != nil {
		return "offline"
	}
	return "pending"
}

func (c *consoleFacet) lastSeen(x api.Host) *time.Time {
	if c.d.Nodes != nil {
		if _, at, ok := c.d.Nodes.Node(nodeID(x.ID)); ok && !at.IsZero() {
			return &at
		}
	}
	return x.LastSeenAt
}

func nodeID(id [16]byte) string { return "host." + hex.EncodeToString(id[:]) }

// privileged is whether the caller sees everything: the local socket,
// and the roles that manage every host (administrators and ops).
func privileged(cl api.Actor) bool {
	return cl.Local || hubctl.RoleLevel(cl.Groups, "host.*") >= api.LevelManage
}

// level is the caller's level on a host, as rookery.hosts gives it.
func (c *consoleFacet) level(ctx context.Context, x api.Host, cl api.Actor) api.Level {
	return c.d.HostLevel(ctx, x.ID, cl)
}

func (c *consoleFacet) summary(x api.Host) value.Struct {
	f := map[string]any{"id": value.UUID(x.ID), "name": x.Name, "state": c.t.Enum("HostState." + c.state(x))}
	if at := c.lastSeen(x); at != nil {
		f["lastSeenAt"] = *at
	}
	return c.t.MustStruct("HostSummary", f)
}

func (c *consoleFacet) jobRef(j api.Job) value.Struct {
	f := map[string]any{"id": value.UUID(j.ID), "kind": j.Kind}
	if j.Subject != "" {
		f["subject"] = j.Subject
	}
	return c.t.MustStruct("JobRef", f)
}

// jobs are the jobs in some states that the caller may see: every one
// for the privileged, their own otherwise.
func (c *consoleFacet) jobs(ctx context.Context, cl api.Actor, q api.JobQuery, keep func(api.Job) bool) ([]any, error) {
	if !privileged(cl) {
		q.CreatedBy = cl.Principal
	}
	q.Limit = 100
	page, err := c.d.Platform.Jobs().List(ctx, q)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, j := range page.Jobs {
		if keep == nil || keep(j) {
			out = append(out, c.jobRef(j))
		}
	}
	return out, nil
}

// allHosts reads every host, a page at a time.
func (c *consoleFacet) allHosts(ctx context.Context) ([]api.Host, error) {
	var out []api.Host
	q := api.HostQuery{Limit: 500}
	for {
		page, err := c.d.Platform.Hosts().List(ctx, q)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Hosts...)
		if page.Next == "" {
			return out, nil
		}
		q.After = page.Next
	}
}

// stateRank puts hosts with problems first.
var stateRank = map[string]int{"offline": 0, "degraded": 1, "pending": 2, "online": 3}

func (c *consoleFacet) overview(ctx context.Context, call *session.ServerCall) (any, error) {
	cl := c.d.Caller(ctx, call)
	hosts, err := c.allHosts(ctx)
	if err != nil {
		return nil, err
	}
	counts := map[string]any{}
	type ranked struct {
		h     api.Host
		state string
	}
	rs := make([]ranked, 0, len(hosts))
	for _, h := range hosts {
		st := c.state(h)
		n, _ := counts[st].(uint64)
		counts[st] = n + 1
		rs = append(rs, ranked{h, st})
	}
	sort.SliceStable(rs, func(i, j int) bool {
		if stateRank[rs[i].state] != stateRank[rs[j].state] {
			return stateRank[rs[i].state] < stateRank[rs[j].state]
		}
		return rs[i].h.Name < rs[j].h.Name
	})
	list := []any{}
	for i, r := range rs {
		if i == overviewHosts {
			break
		}
		list = append(list, c.summary(r.h))
	}
	running, err := c.jobs(ctx, cl, api.JobQuery{States: []api.JobState{api.JobQueued, api.JobRunning}}, nil)
	if err != nil {
		return nil, err
	}
	since := time.Now().Add(-24 * time.Hour)
	failed, err := c.jobs(ctx, cl, api.JobQuery{States: []api.JobState{api.JobFailed}}, func(j api.Job) bool {
		return j.FinishedAt == nil || j.FinishedAt.After(since)
	})
	if err != nil {
		return nil, err
	}
	var unread uint64
	if strings.HasPrefix(cl.Principal, "user:") {
		if page, err := c.d.Platform.Notify().List(ctx, cl.Principal, api.NotifyQuery{UnreadOnly: true, Limit: 1}); err == nil {
			unread = page.Unread
		}
	}
	return c.t.Struct("Overview", map[string]any{"hosts": list, "hostCounts": counts, "running": running, "failed": failed, "unread": unread})
}

func (c *consoleFacet) hostPage(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	id, ok := in.(value.UUID)
	if !ok {
		return nil, c.t.Invalid(nil, "a host id is a UUID")
	}
	x, err := c.d.Platform.Hosts().Get(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return nil, c.t.NotFound("host", hex.EncodeToString(id[:]))
	}
	if err != nil {
		return nil, err
	}
	cl := c.d.Caller(ctx, call)
	jobs, err := c.jobs(ctx, cl, api.JobQuery{Subject: facet.HostResource(x.ID), States: []api.JobState{api.JobQueued, api.JobRunning}}, nil)
	if err != nil {
		return nil, err
	}
	// Units are the host's own, which the module reads from host.<id>.
	return c.t.Struct("HostPage", map[string]any{
		"host": c.summary(x), "units": []any{}, "jobs": jobs,
		"level": c.t.Enum("Level." + c.level(ctx, x, cl).String()),
	})
}
