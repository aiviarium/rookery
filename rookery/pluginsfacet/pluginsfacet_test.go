package pluginsfacet_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/pluginsfacet"
)

func TestImplementsPluginsInterface(t *testing.T) {
	f, err := pluginsfacet.Build(facet.Deps{Platform: platformfake.New().Open()})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Plugins)
}

// runtime is a plugin runtime that holds what it was given.
type runtime struct {
	mu      sync.Mutex
	plugins map[string]*facet.RuntimePlugin
	commits map[string]string
	dirs    map[string]string
}

func newRuntime() *runtime {
	return &runtime{plugins: map[string]*facet.RuntimePlugin{}, commits: map[string]string{}, dirs: map[string]string{}}
}

func (r *runtime) Install(_ context.Context, dir, _ string, commit string) error {
	if _, err := os.Stat(filepath.Join(dir, "plugin.json")); err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		return err
	}
	id := filepath.Base(dir)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.plugins[id] == nil {
		r.plugins[id] = &facet.RuntimePlugin{Enabled: true}
	}
	r.plugins[id].Active = r.plugins[id].Enabled
	r.plugins[id].Facets = []string{"rookery.p." + id + ".notes"}
	r.commits[id], r.dirs[id] = commit, string(b)
	return nil
}

func (r *runtime) Uninstall(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.plugins, id)
	return nil
}

func (r *runtime) SetEnabled(_ context.Context, id string, on bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.plugins[id].Enabled, r.plugins[id].Active = on, on
	return nil
}

func (r *runtime) State(_ context.Context, id string) (facet.RuntimePlugin, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.plugins[id]
	if !ok {
		return facet.RuntimePlugin{}, false, nil
	}
	return *p, true, nil
}

type world struct {
	e   *testenv.Env
	p   api.Platform
	ada *node.Node
	t   *sval.Types
	rt  *runtime
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	rt := newRuntime()
	o.PluginRuntime, o.StateDir = rt, t.TempDir()
	e.Serve(o, true)
	ada := e.Client(testenv.AdminToken)
	return &world{e: e, p: o.Platform, ada: ada, t: sval.New(ada.Session().PeerFacet(pluginsfacet.Name)), rt: rt}
}

func (w *world) call(t *testing.T, method string, in any) (any, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(w.e.Ctx, 15*time.Second)
	defer cancel()
	return w.ada.Call(ctx, pluginsfacet.Name, method, in)
}

func (w *world) must(t *testing.T, method string, in any) any {
	t.Helper()
	v, err := w.call(t, method, in)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return v
}

// job waits for the job a method started and returns it.
func (w *world) job(t *testing.T, ref any) api.Job {
	t.Helper()
	r, err := w.t.Fields("JobRef", ref)
	if err != nil {
		t.Fatal(err)
	}
	id := r["id"].(value.UUID)
	var j api.Job
	w.e.Eventually("the job ends", func() bool {
		j, err = w.p.Jobs().Get(w.e.Ctx, id)
		return err == nil && j.State.Done()
	})
	return j
}

func (w *world) succeeds(t *testing.T, ref any) {
	t.Helper()
	if j := w.job(t, ref); j.State != api.JobSucceeded {
		t.Fatalf("the job %s: %s %+v", j.Kind, j.State, j.Failure)
	}
}

func (w *world) plugins(t *testing.T) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, v := range w.must(t, "Plugins.list", nil).([]any) {
		f, err := w.t.Fields("PluginInfo", v)
		if err != nil {
			t.Fatal(err)
		}
		out[sval.String(f, "id")] = f
	}
	return out
}

func (w *world) source(t *testing.T, id [16]byte) map[string]any {
	t.Helper()
	for _, v := range w.must(t, "Sources.list", nil).([]any) {
		f, err := w.t.Fields("PluginSource", v)
		if err != nil {
			t.Fatal(err)
		}
		if f["id"].(value.UUID) == value.UUID(id) {
			return f
		}
	}
	t.Fatalf("no source %x", id)
	return nil
}

const notesV1 = `{"id":"notes","version":"1.0.0","name":"Notes","host":"host.ts",
  "contributes":{"rookery.host.views":[{"id":"board","title":"Board"}]}}`

const shelfManifest = `{"id":"shelf","version":"1.0.0","name":"Shelf",
  "contributes":{"hostFeatures":[{"id":"books","label":"Books","types":["node"],"tasks":"tasks/books.yml"}]}}`

func writePlugins(t *testing.T, dir, notes string) {
	t.Helper()
	for name, data := range map[string]string{
		"notes/plugin.json":          notes,
		"notes/host.ts":              "export default {}\n",
		"more/shelf/plugin.json":     shelfManifest,
		"more/shelf/tasks/books.yml": "---\n- name: Shelve\n  ansible.builtin.debug:\n    msg: books\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSourcesAndPlugins(t *testing.T) {
	w := newWorld(t)
	ctx := w.e.Ctx

	// The built-in plugins are there from the start.
	ps := w.plugins(t)
	if ps["docker"] == nil || w.t.EnumName(ps["docker"]["state"]) != "active" || len(sval.List(ps["docker"], "features")) == 0 {
		t.Fatalf("the built-in plugins: %v", ps["docker"])
	}
	if b := w.source(t, pluginsfacet.BuiltinSource); w.t.EnumName(b["kind"]) != "builtin" || len(sval.List(b, "plugins")) == 0 {
		t.Fatalf("the built-in source: %v", b)
	}

	// A folder: read as a job, pinned to the hash of its files.
	dir := t.TempDir()
	writePlugins(t, dir, notesV1)
	if _, err := w.call(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{"kind": w.t.Enum("SourceKind.folder"), "location": "plugins"})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a relative folder: %v", err)
	}
	add := w.must(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{"kind": w.t.Enum("SourceKind.folder"), "location": dir}))
	added, _ := w.t.Fields("SourceAdded", add)
	srcID := [16]byte(added["source"].(value.UUID))
	w.succeeds(t, added["job"])
	if _, err := w.call(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{"kind": w.t.Enum("SourceKind.folder"), "location": dir})); session.Code(err) != status.AlreadyExists {
		t.Fatalf("the folder again: %v", err)
	}
	src := w.source(t, srcID)
	c1 := sval.String(src, "commit")
	if len(c1) < 10 || len(sval.List(src, "plugins")) != 2 {
		t.Fatalf("the folder's source: %v", src)
	}

	// Installing: shelf has host features only, notes a host half.
	if _, err := w.call(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{"source": value.UUID(srcID), "plugins": []any{"nope"}})); session.Code(err) != status.NotFound {
		t.Fatalf("a plugin the source does not hold: %v", err)
	}
	w.succeeds(t, w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{"source": value.UUID(srcID), "plugins": []any{"shelf", "notes"}})))
	if _, err := w.call(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{"source": value.UUID(srcID), "plugins": []any{"shelf"}})); session.Code(err) != status.AlreadyExists {
		t.Fatalf("installing again: %v", err)
	}
	ps = w.plugins(t)
	if ps["shelf"] == nil || w.t.EnumName(ps["shelf"]["state"]) != "active" || sval.String(ps["shelf"], "commit") != c1 {
		t.Fatalf("shelf: %v", ps["shelf"])
	}
	if n := ps["notes"]; n == nil || w.t.EnumName(n["state"]) != "active" || len(sval.List(n, "facets")) != 1 {
		t.Fatalf("notes: %v", n)
	}
	if w.rt.commits["notes"] != c1 {
		t.Fatalf("the runtime installed notes at %q", w.rt.commits["notes"])
	}
	avail, err := pluginsfacet.Available(w.p)(ctx)
	if err != nil || avail["shelf"] == nil || avail["docker"] == nil {
		t.Fatalf("the plugins profiles can use: %v", err)
	}
	cs := w.must(t, "Plugins.contributions", w.t.MustStruct("ContributionQuery", map[string]any{"point": "rookery.host.views"})).([]any)
	if len(cs) != 1 {
		t.Fatalf("contributions: %v", cs)
	}

	// A change to the folder is seen by check, and taken only on accept.
	writePlugins(t, dir, `{"id":"notes","version":"1.1.0","name":"Notes","host":"host.ts"}`)
	w.succeeds(t, w.must(t, "Sources.check", w.t.MustStruct("CheckUpdates", map[string]any{"source": value.UUID(srcID)})))
	src = w.source(t, srcID)
	c2 := sval.String(src, "latest")
	if sval.String(src, "commit") != c1 || c2 == "" || c2 == c1 {
		t.Fatalf("after check: %v", src)
	}
	if _, err := w.call(t, "Sources.accept", w.t.MustStruct("AcceptUpdate", map[string]any{"source": value.UUID(srcID), "commit": "sha256:0"})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("accepting a commit check did not find: %v", err)
	}
	w.succeeds(t, w.must(t, "Sources.accept", w.t.MustStruct("AcceptUpdate", map[string]any{"source": value.UUID(srcID), "commit": c2})))
	ps = w.plugins(t)
	if sval.String(ps["notes"], "version") != "1.1.0" || sval.String(ps["notes"], "commit") != c2 || w.rt.commits["notes"] != c2 {
		t.Fatalf("notes after accept: %v", ps["notes"])
	}

	// Off and on.
	off := w.must(t, "Plugins.setEnabled", w.t.MustStruct("SetEnabled", map[string]any{"plugin": "notes", "enabled": false}))
	if f, _ := w.t.Fields("PluginInfo", off); w.t.EnumName(f["state"]) != "disabled" {
		t.Fatalf("notes turned off: %v", f)
	}
	w.must(t, "Plugins.setEnabled", w.t.MustStruct("SetEnabled", map[string]any{"plugin": "shelf", "enabled": false}))
	if avail, _ := pluginsfacet.Available(w.p)(ctx); avail["shelf"] != nil {
		t.Fatal("a plugin turned off is still available to profiles")
	}

	// A source in use stays; once its plugins are gone, it goes.
	if _, err := w.call(t, "Sources.remove", value.UUID(srcID)); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("removing a source in use: %v", err)
	}
	// What was granted on shelf goes with it; others' grants stay.
	for _, g := range []api.Grant{{Principal: "user:ann", Facet: "rookery.p.shelf", Level: "use"}, {Principal: "user:ann", Facet: "rookery.p.shelf.books", Level: "use"},
		{Principal: "user:ann", Facet: "rookery.p.shelves", Level: "use"}} {
		if err := w.p.Grants().Put(ctx, g); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.p.Access().Grant(ctx, api.ResourceGrant{Resource: "plugin://shelf", Principal: "user:ann", Level: api.LevelManage, CreatedBy: "user:ada"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"notes", "shelf"} {
		w.succeeds(t, w.must(t, "Plugins.uninstall", id))
	}
	gs, _ := w.p.Grants().List(ctx)
	var left []string
	for _, g := range gs {
		left = append(left, g.Facet)
	}
	if strings.Join(left, " ") != "rookery.p.shelves" {
		t.Fatalf("grants after uninstalling shelf: %v", left)
	}
	if l, _ := w.p.Access().Level(ctx, "user:ann", "plugin://shelf"); l != api.LevelNone {
		t.Fatalf("ann still holds %v on plugin://shelf", l)
	}
	if _, ok, _ := w.rt.State(ctx, "notes"); ok {
		t.Fatal("notes is still in the runtime")
	}
	w.must(t, "Sources.remove", value.UUID(srcID))
	if _, err := w.call(t, "Plugins.get", "shelf"); session.Code(err) != status.NotFound {
		t.Fatalf("shelf after uninstall: %v", err)
	}

	// No webhooks without the platform's parts.
	if ws := w.must(t, "Webhooks.list", nil).([]any); len(ws) != 0 {
		t.Fatalf("webhooks: %v", ws)
	}
	if _, err := w.call(t, "Webhooks.setSecret", w.t.MustStruct("WebhookSecret", map[string]any{"plugin": "notes", "name": "push", "secret": []byte("s")})); session.Code(err) != status.NotFound {
		t.Fatalf("a secret for no webhook: %v", err)
	}
}

func TestAGitSource(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("no git")
	}
	w := newWorld(t)
	repo := t.TempDir()
	writePlugins(t, repo, notesV1)
	git := func(args ...string) {
		t.Helper()
		cmd := execGit(repo, args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "one")
	add := w.must(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{"kind": w.t.Enum("SourceKind.git"), "location": "file://" + repo, "ref": "main"}))
	added, _ := w.t.Fields("SourceAdded", add)
	srcID := [16]byte(added["source"].(value.UUID))
	w.succeeds(t, added["job"])
	src := w.source(t, srcID)
	if len(sval.String(src, "commit")) != 40 || len(sval.List(src, "plugins")) != 2 {
		t.Fatalf("the repository's source: %v", src)
	}
	w.succeeds(t, w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{"source": value.UUID(srcID), "plugins": []any{"shelf"}})))
	if ps := w.plugins(t); sval.String(ps["shelf"], "commit") != sval.String(src, "commit") {
		t.Fatalf("shelf: %v", ps["shelf"])
	}
}

func execGit(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	return cmd
}
