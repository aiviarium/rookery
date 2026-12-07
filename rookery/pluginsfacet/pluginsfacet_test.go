package pluginsfacet_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/pluginfake"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginsfacet"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state/statetest"
	"github.com/aiviarium/rookery/rookery/webbuild"
)

func TestImplementsPluginsInterface(t *testing.T) {
	f, err := pluginsfacet.Build(facet.Deps{State: statetest.New(t)})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Plugins)
}

type world struct {
	e    *testenv.Env
	p    rk.State
	ada  *node.Node
	t    *sval.Types
	rt   *pluginfake.PluginRuntime
	recs facet.PluginRecords
	web  *webbuild.Store
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	return newSerialWorld(t)
}

// newSerialWorld is a world for a test that changes the package's test
// hooks, so it can't run beside the others.
func newSerialWorld(t *testing.T) *world {
	t.Helper()
	return newSerialWorldWith(t, nil)
}

// newSerialWorldWith is newSerialWorld with the runtime wrapped, as a
// test counts or holds its evaluations.
func newSerialWorldWith(t *testing.T, wrap func(*pluginfake.PluginRuntime) facet.PluginRuntime) *world {
	t.Helper()
	e := testenv.New(t)
	o := e.ServeOptions()
	recs := pluginfake.NewPluginRecords()
	rt := pluginfake.NewPluginRuntime(recs)
	var runtime facet.PluginRuntime = rt
	if wrap != nil {
		runtime = wrap(rt)
	}
	web := &webbuild.Store{Dir: filepath.Join(t.TempDir(), "hub", "web")}
	o.PluginRuntime, o.PluginRecords, o.StateDir, o.Web = runtime, recs, t.TempDir(), web
	e.Serve(o, true)
	ada := e.Client(testenv.AdminToken)
	// The session's list of facets is the hub's at connect time, which may
	// still lack ours, and a nil facet fails the first call.
	e.Eventually("the administrator sees "+pluginsfacet.Name, func() bool { return testenv.Sees(ada, pluginsfacet.Name) })
	return &world{e: e, p: o.State, ada: ada, t: sval.New(ada.Session().PeerFacet(pluginsfacet.Name)), rt: rt, recs: o.PluginRecords, web: web}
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
func (w *world) job(t *testing.T, ref any) rk.Job {
	t.Helper()
	r, err := w.t.Fields("JobRef", ref)
	if err != nil {
		t.Fatal(err)
	}
	id := r["id"].(value.UUID)
	var j rk.Job
	w.e.Eventually("the job ends", func() bool {
		j, err = w.p.Jobs().Get(w.e.Ctx, id)
		return err == nil && j.State.Done()
	})
	return j
}

func (w *world) succeeds(t *testing.T, ref any) {
	t.Helper()
	if j := w.job(t, ref); j.State != rk.JobSucceeded {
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

const (
	notesV1 = `{"id":"notes","version":"1.0.0","name":"Notes","entry":{"definition":"plugin.ts","server":"host.ts"},"permissions":["jobs"]}`
	notesV2 = `{"id":"notes","version":"1.1.0","name":"Notes","entry":{"definition":"plugin.ts","server":"host.ts"},"permissions":["jobs"]}`
	shelfV1 = `{"id":"shelf","version":"1.0.0","name":"Shelf","entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}`
	shelfV2 = `{"id":"shelf","version":"2.0.0","name":"Shelf","entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}`
)

func writePlugins(t *testing.T, dir, notes, shelf string) {
	t.Helper()
	for name, data := range heronFiles(t, map[string]string{
		"notes/plugin.json":          notes,
		"notes/plugin.ts":            "// evaluated by the test's runtime\n",
		"notes/host.ts":              "export default {}\n",
		"more/shelf/plugin.json":     shelf,
		"more/shelf/plugin.ts":       "// evaluated by the test's runtime\n",
		"more/shelf/tasks/books.yml": "---\n- name: Shelve\n  ansible.builtin.debug:\n    msg: books\n",
	}) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// books is shelf's feature at a version: shelves is a number at 1.0.0
// and text at 2.0.0.
func books(version string, shelves schema.TypeRef, def any) *plugindef.Definition {
	return &plugindef.Definition{Features: []plugindef.Feature{{ID: "books", Label: "Books", HostTypes: []string{"nest"}, Tasks: "tasks/books.yml",
		Facet: plugindef.FeatureFacet("shelf.books", version, plugindef.ConfigField("shelves", shelves, "Shelves", def))}}}
}

func (w *world) define() {
	w.rt.Server("notes", "host.ts")
	w.rt.Define("notes", "1.0.0", &plugindef.Definition{})
	w.rt.Define("notes", "1.1.0", &plugindef.Definition{})
	w.rt.Define("shelf", "1.0.0", books("1.0.0", schema.Named(schema.TypeInt), int64(1)))
	w.rt.Define("shelf", "2.0.0", books("2.0.0", schema.Named(schema.TypeString), "one"))
}

// review reviews plugins of a source at a commit ("" for its own) and
// answers their reviews by id.
func (w *world) review(t *testing.T, src [16]byte, commit string, ids ...string) map[string]map[string]any {
	t.Helper()
	in := map[string]any{"source": value.UUID(src), "plugins": anyList(ids)}
	if commit != "" {
		in["commit"] = commit
	}
	out := map[string]map[string]any{}
	for _, v := range w.must(t, "Plugins.review", w.t.MustStruct("ReviewPlugins", in)).([]any) {
		f, err := w.t.Fields("PluginReview", v)
		if err != nil {
			t.Fatal(err)
		}
		out[sval.String(f, "plugin")] = f
	}
	return out
}

// accepted are the reviews as AcceptedPlugin values.
func (w *world) accepted(rs map[string]map[string]any) []any {
	var out []any
	for id, r := range rs {
		out = append(out, w.t.MustStruct("AcceptedPlugin", map[string]any{"plugin": id, "digest": r["digest"]}))
	}
	return out
}

func anyList(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// jobFails waits for a job and checks it failed for reason.
func (w *world) jobFails(t *testing.T, ref any, reason string) {
	t.Helper()
	j := w.job(t, ref)
	if j.State != rk.JobFailed || j.Failure == nil || j.Failure.Reason != reason {
		t.Fatalf("the job %s: %s %+v, not failed for %s", j.Kind, j.State, j.Failure, reason)
	}
}

func TestSourcesAndPlugins(t *testing.T) {
	w := newWorld(t)
	w.define()
	ctx := w.e.Ctx

	// The built-in plugins are there from the start, with their stored
	// definitions.
	ps := w.plugins(t)
	if ps["docker"] == nil || w.t.EnumName(ps["docker"]["state"]) != "active" || len(sval.List(ps["docker"], "permissions")) == 0 {
		t.Fatalf("the built-in plugins: %v", ps["docker"])
	}
	if def, _ := w.t.Fields("PluginDefinition", ps["docker"]["definition"]); len(sval.List(def, "features")) != 1 {
		t.Fatalf("docker's definition: %v", def)
	}
	if b := w.source(t, pluginsfacet.BuiltinSource); w.t.EnumName(b["kind"]) != "builtin" || len(sval.List(b, "plugins")) != 9 {
		t.Fatalf("the built-in source: %v", b)
	}

	// A folder: read as a job, pinned to the hash of its files.
	dir := t.TempDir()
	writePlugins(t, dir, notesV1, shelfV1)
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

	// Review shows the manifest and the definition together; install
	// takes what was reviewed, by its digest.
	rs := w.review(t, srcID, "", "shelf", "notes")
	if r := rs["shelf"]; sval.String(r, "version") != "1.0.0" || len(sval.List(r, "permissions")) != 1 || len(r["digest"].([]byte)) != 32 || r["installed"] != nil {
		t.Fatalf("shelf's review: %v", r)
	}
	if _, err := w.call(t, "Plugins.review", w.t.MustStruct("ReviewPlugins", map[string]any{"source": value.UUID(srcID), "plugins": []any{"nope"}})); session.Code(err) != status.NotFound {
		t.Fatalf("reviewing a plugin the source does not hold: %v", err)
	}
	install := func(rs map[string]map[string]any) any {
		return w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{"source": value.UUID(srcID), "plugins": w.accepted(rs)}))
	}
	bad := map[string]map[string]any{"shelf": {"digest": make([]byte, 32)}}
	w.jobFails(t, install(bad), "plugins.changed")
	if _, err := w.call(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{"source": value.UUID(srcID),
		"plugins": []any{w.t.MustStruct("AcceptedPlugin", map[string]any{"plugin": "nope", "digest": []byte{1}})}})); session.Code(err) != status.NotFound {
		t.Fatalf("a plugin the source does not hold: %v", err)
	}
	w.succeeds(t, install(rs))
	if _, err := w.call(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{"source": value.UUID(srcID), "plugins": w.accepted(map[string]map[string]any{"shelf": rs["shelf"]})})); session.Code(err) != status.AlreadyExists {
		t.Fatalf("installing again: %v", err)
	}
	ps = w.plugins(t)
	if ps["shelf"] == nil || w.t.EnumName(ps["shelf"]["state"]) != "active" || sval.String(ps["shelf"], "commit") != c1 {
		t.Fatalf("shelf: %v", ps["shelf"])
	}
	if n := ps["notes"]; n == nil || w.t.EnumName(n["state"]) != "active" || len(sval.List(n, "facets")) != 1 {
		t.Fatalf("notes: %v", n)
	}
	if w.rt.Commit("notes") != c1 {
		t.Fatalf("the runtime installed notes at %q", w.rt.Commit("notes"))
	}
	if recs, _ := w.recs.List(ctx); len(recs) != 2 {
		t.Fatalf("records: %v", recs)
	}
	avail, err := pluginsfacet.Available(w.p, w.recs)(ctx)
	if err != nil || avail["shelf"] == nil || avail["docker"] == nil {
		t.Fatalf("the plugins profiles can use: %v", err)
	}
	if got, want := avail["shelf"].Source, (provision.Source{Kind: "folder", Location: dir, Commit: c1}); !reflect.DeepEqual(got, want) {
		t.Fatalf("shelf's source: %+v, want %+v", got, want)
	}
	if got, want := avail["docker"].Source, (provision.Source{Kind: "builtin", Location: "rookery"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("a built-in plugin's source: %+v, want %+v", got, want)
	}
	if f, ok := provision.NewCatalogue(avail).Feature("shelf/books"); !ok || plugindef.ConfigType(f.Facet) == nil || plugindef.ConfigType(f.Facet).Fields[0].Name != "shelves" {
		t.Fatalf("shelf/books: %+v", f)
	}

	// A node lists shelf/books.
	h, err := w.p.Hosts().Create(ctx, rk.Host{Name: "n1", Type: rk.HostType("nest")})
	if err != nil {
		t.Fatal(err)
	}
	prof := profiles.Store{P: w.p}
	use := provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "shelf/books", Config: map[string]any{"shelves": int64(2)}}}}
	if _, err := prof.Put(ctx, h, 0, use, "user:ada"); err != nil {
		t.Fatal(err)
	}

	// A change to the folder is seen by check, and taken only on accept,
	// of plugins reviewed at the new commit.
	writePlugins(t, dir, notesV2, shelfV2)
	w.succeeds(t, w.must(t, "Sources.check", w.t.MustStruct("CheckUpdates", map[string]any{"source": value.UUID(srcID)})))
	src = w.source(t, srcID)
	c2 := sval.String(src, "latest")
	if sval.String(src, "commit") != c1 || c2 == "" || c2 == c1 {
		t.Fatalf("after check: %v", src)
	}
	accept := func(rs map[string]map[string]any) any {
		return w.must(t, "Sources.accept", w.t.MustStruct("AcceptUpdate", map[string]any{"source": value.UUID(srcID), "commit": c2, "plugins": w.accepted(rs)}))
	}
	if _, err := w.call(t, "Sources.accept", w.t.MustStruct("AcceptUpdate", map[string]any{"source": value.UUID(srcID), "commit": "sha256:0", "plugins": []any{}})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("accepting a commit check did not find: %v", err)
	}
	// shelf 2.0.0 takes text, n1 gives a number, and it brings no migrate.
	rs = w.review(t, srcID, c2, "shelf", "notes")
	if sval.String(rs["shelf"], "installed") != "1.0.0" || !strings.Contains(sval.String(rs["shelf"], "refused"), "n1: shelves: ") {
		t.Fatalf("shelf 2.0.0's review: %v", rs["shelf"])
	}
	w.jobFails(t, accept(rs), "plugins.incompatible")
	w.jobFails(t, accept(map[string]map[string]any{"shelf": rs["shelf"]}), "plugins.not_reviewed")
	// With a migrate, n1's value is carried over.
	migrated := books("2.0.0", schema.Named(schema.TypeString), "one")
	migrated.Migrates = true
	w.rt.Define("shelf", "2.0.0", migrated)
	w.rt.Migrates = func(feature, from string, c map[string]any) map[string]any {
		return map[string]any{"shelves": fmt.Sprintf("%v from %s/%s", c["shelves"], feature, from)}
	}
	rs = w.review(t, srcID, c2, "shelf", "notes")
	if r := rs["shelf"]["refused"]; r != nil {
		t.Fatalf("shelf 2.0.0 with migrate is refused: %v", r)
	}
	w.succeeds(t, accept(rs))
	ps = w.plugins(t)
	if sval.String(ps["notes"], "version") != "1.1.0" || sval.String(ps["notes"], "commit") != c2 || w.rt.Commit("notes") != c2 || sval.String(ps["shelf"], "version") != "2.0.0" {
		t.Fatalf("after accept: %v %v", ps["notes"], ps["shelf"])
	}
	cur, _ := prof.Current(ctx, h)
	if cur.Revision != 2 || cur.Profile.Features[0].Config["shelves"] != "2 from books/1.0.0" || cur.By != "plugin:shelf" {
		t.Fatalf("n1's profile after accept: %+v", cur)
	}

	// Off and on, and a built-in one too.
	off := w.must(t, "Plugins.setEnabled", w.t.MustStruct("SetEnabled", map[string]any{"plugin": "notes", "enabled": false}))
	if f, _ := w.t.Fields("PluginInfo", off); w.t.EnumName(f["state"]) != "disabled" {
		t.Fatalf("notes turned off: %v", f)
	}
	w.must(t, "Plugins.setEnabled", w.t.MustStruct("SetEnabled", map[string]any{"plugin": "docker", "enabled": false}))
	if avail, _ := pluginsfacet.Available(w.p, w.recs)(ctx); avail["docker"] != nil {
		t.Fatal("a plugin turned off is still available to profiles")
	}
	w.must(t, "Plugins.setEnabled", w.t.MustStruct("SetEnabled", map[string]any{"plugin": "docker", "enabled": true}))
	if _, err := w.recs.Get(ctx, "docker"); err == nil {
		t.Fatal("docker, on again, still has a record")
	}

	// A plugin a profile uses stays; so does a source in use.
	if _, err := w.call(t, "Plugins.uninstall", "shelf"); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("uninstalling a plugin in use: %v", err)
	}
	if _, err := prof.Put(ctx, h, 2, provision.Profile{Type: "nest"}, "user:ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.call(t, "Sources.remove", value.UUID(srcID)); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("removing a source in use: %v", err)
	}
	// What was granted on shelf goes with it; others' grants stay.
	for _, g := range []rk.Grant{{Principal: "user:ann", Facet: "rookery.p.shelf", Level: "use"}, {Principal: "user:ann", Facet: "rookery.p.shelf.books", Level: "use"},
		{Principal: "user:ann", Facet: "rookery.p.shelves", Level: "use"}} {
		if err := w.p.Grants().Put(ctx, g); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.p.Access().Grant(ctx, rk.ResourceGrant{Resource: "plugin://shelf", Principal: "user:ann", Level: rk.LevelManage, CreatedBy: "user:ada"}); err != nil {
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
	if l, _ := w.p.Access().Level(ctx, "user:ann", "plugin://shelf"); l != rk.LevelNone {
		t.Fatalf("ann still holds %v on plugin://shelf", l)
	}
	if _, ok, _ := w.rt.State(ctx, "notes"); ok {
		t.Fatal("notes is still in the runtime")
	}
	w.must(t, "Sources.remove", value.UUID(srcID))
	if _, err := w.call(t, "Plugins.get", "shelf"); session.Code(err) != status.NotFound {
		t.Fatalf("shelf after uninstall: %v", err)
	}
}

func TestAGitSource(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("no git")
	}
	w := newWorld(t)
	repo := t.TempDir()
	w.define()
	writePlugins(t, repo, notesV1, shelfV1)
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
	rs := w.review(t, srcID, "", "shelf")
	w.succeeds(t, w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{"source": value.UUID(srcID), "plugins": w.accepted(rs)})))
	if ps := w.plugins(t); sval.String(ps["shelf"], "commit") != sval.String(src, "commit") {
		t.Fatalf("shelf: %v", ps["shelf"])
	}
	avail, err := pluginsfacet.Available(w.p, w.recs)(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := avail["shelf"].Source, (provision.Source{Kind: "git", Location: "file://" + repo, Commit: sval.String(src, "commit")}); !reflect.DeepEqual(got, want) {
		t.Fatalf("shelf's source: %+v, want %+v", got, want)
	}
}

func execGit(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	return cmd
}

func TestSignedPlugins(t *testing.T) {
	w := newWorld(t)
	w.define()
	addFolder := func(dir string, keys ...string) [16]byte {
		t.Helper()
		in := map[string]any{"kind": w.t.Enum("SourceKind.folder"), "location": dir}
		if len(keys) > 0 {
			in["keys"] = anyList(keys)
		}
		added, _ := w.t.Fields("SourceAdded", w.must(t, "Sources.add", w.t.MustStruct("AddSource", in)))
		w.succeeds(t, added["job"])
		return [16]byte(added["source"].(value.UUID))
	}
	priv, pub, err := plugindef.NewKey(plugindef.Hybrid)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := plugindef.ParsePrivateKey(priv)
	id, _ := plugindef.KeyID(pub)
	_, other, _ := plugindef.NewKey(plugindef.Ed25519)
	sign := func(digest []byte) []byte {
		sig, err := plugindef.Sign(key, digest)
		if err != nil {
			t.Fatal(err)
		}
		return sig
	}

	// What an author signs: the digest a review shows.
	plain := t.TempDir()
	writePlugins(t, plain, notesV1, shelfV1)
	r := w.review(t, addFolder(plain), "", "notes")["notes"]
	digest := r["digest"].([]byte)
	if r["signer"] != nil || r["refused"] != nil {
		t.Fatalf("an unsigned plugin from a source that trusts no keys: %v", r)
	}

	if _, err := w.call(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{"kind": w.t.Enum("SourceKind.folder"),
		"location": t.TempDir(), "keys": []any{"mldsa65-ed25519:nope"}})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a key that is not one: %v", err)
	}

	// The same files with notes signed, from a source that trusts the key.
	dir := t.TempDir()
	writePlugins(t, dir, notesV1, shelfV1)
	if err := os.WriteFile(filepath.Join(dir, "notes", plugindef.SignatureFile), sign(digest), 0o644); err != nil {
		t.Fatal(err)
	}
	src := addFolder(dir, pub, pub, id)
	if keys := sval.List(w.source(t, src), "keys"); len(keys) != 1 || keys[0] != pub {
		t.Fatalf("the source's keys, once each however written: %v", keys)
	}
	rs := w.review(t, src, "", "notes", "shelf")
	if n := rs["notes"]; n["signer"] != id || n["refused"] != nil || !bytes.Equal(n["digest"].([]byte), digest) {
		t.Fatalf("signed notes: %v", n)
	}
	if why, _ := rs["shelf"]["refused"].(string); !strings.Contains(why, "not signed") {
		t.Fatalf("unsigned shelf from a source that trusts a key: %v", rs["shelf"])
	}
	installs := func(rs map[string]map[string]any) any {
		return w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{"source": value.UUID(src), "plugins": w.accepted(rs)}))
	}
	w.jobFails(t, installs(map[string]map[string]any{"shelf": rs["shelf"]}), "plugins.untrusted")

	// Another key: the signature no longer counts, and the install job
	// checks it again.
	if _, err := w.call(t, "Sources.trust", w.t.MustStruct("TrustKeys", map[string]any{"source": value.UUID(src), "keys": []any{other}})); err != nil {
		t.Fatal(err)
	}
	if why, _ := w.review(t, src, "", "notes")["notes"]["refused"].(string); !strings.Contains(why, "is not one") {
		t.Fatalf("notes signed by a key the source does not trust: %q", why)
	}
	w.jobFails(t, installs(map[string]map[string]any{"notes": rs["notes"]}), "plugins.untrusted")
	// The short form of the hybrid key trusts it as the whole key does.
	w.must(t, "Sources.trust", w.t.MustStruct("TrustKeys", map[string]any{"source": value.UUID(src), "keys": []any{id}}))
	w.succeeds(t, installs(map[string]map[string]any{"notes": rs["notes"]}))
	if w.plugins(t)["notes"] == nil {
		t.Fatal("signed notes did not install")
	}

	// A file changed after signing breaks the signature.
	bent := t.TempDir()
	writePlugins(t, bent, notesV1, shelfV1)
	_ = os.WriteFile(filepath.Join(bent, "notes", plugindef.SignatureFile), sign(digest), 0o644)
	_ = os.WriteFile(filepath.Join(bent, "notes", "host.ts"), []byte("export default {changed: true}\n"), 0o644)
	if r := w.review(t, addFolder(bent, pub), "", "notes")["notes"]; !strings.Contains(fmt.Sprint(r["refused"]), "does not match") || r["signer"] != nil {
		t.Fatalf("notes changed after signing: %v", r)
	}

	if _, err := w.call(t, "Sources.trust", w.t.MustStruct("TrustKeys", map[string]any{"source": value.UUID(pluginsfacet.BuiltinSource), "keys": []any{pub}})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("keys for the built-in source: %v", err)
	}
}

func TestDevSourceRestrictions(t *testing.T) {
	w := newWorld(t)
	ctx := w.e.Ctx
	st := pluginsfacet.Store{P: w.p}
	srcID := pluginsfacet.NewID()
	if err := st.PutSource(ctx, pluginsfacet.Source{
		ID: srcID, Kind: pluginsfacet.KindDev, Location: "/tmp/dev-plugin", Commit: pluginsfacet.DevCommit, Plugins: []string{"shelf"},
	}); err != nil {
		t.Fatal(err)
	}
	src := w.source(t, srcID)
	if w.t.EnumName(src["kind"]) != "dev" || sval.String(src, "commit") != pluginsfacet.DevCommit {
		t.Fatalf("dev source = %v", src)
	}
	if _, err := w.call(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{"kind": w.t.Enum("SourceKind.dev"), "location": "/tmp/x"})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("adding a dev source via API: %v", err)
	}
	if _, err := w.call(t, "Sources.trust", w.t.MustStruct("TrustKeys", map[string]any{"source": value.UUID(srcID), "keys": []any{}})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("trusting a dev source: %v", err)
	}
	if _, err := w.call(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{
		"source": value.UUID(srcID), "plugins": []any{w.t.MustStruct("AcceptedPlugin", map[string]any{"plugin": "shelf", "digest": []byte{1}})},
	})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("installing from a dev source via API: %v", err)
	}
	w.succeeds(t, w.must(t, "Sources.check", w.t.MustStruct("CheckUpdates", map[string]any{"source": value.UUID(srcID)})))
}

func TestRequiresRookeryRefusesInstallAndUpgrade(t *testing.T) {
	w := newWorld(t)
	dir := t.TempDir()
	writeFiles := func(files map[string]string) {
		t.Helper()
		for name, data := range heronFiles(t, files) {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeFiles(map[string]string{
		"shelf/plugin.json":  `{"id":"shelf","name":"Shelf","version":"1.0.0","requires":{"rookery":">=1.1.0","capabilities":["plugin-sources"]},"entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}`,
		"shelf/plugin.ts":    "// evaluated by the test's runtime\n",
		"future/plugin.json": `{"id":"future","name":"Future","version":"1.0.0","requires":{"rookery":">=2.0.0","capabilities":["plugin-v2"]},"entry":{"definition":"plugin.ts"}}`,
		"future/plugin.ts":   "// evaluated by the test's runtime\n",
	})
	w.rt.Define("shelf", "1.0.0", books("1.0.0", schema.Named(schema.TypeInt), int64(1)))

	added, _ := w.t.Fields("SourceAdded", w.must(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{
		"kind": w.t.Enum("SourceKind.folder"), "location": dir,
	})))
	w.succeeds(t, added["job"])
	srcID := [16]byte(added["source"].(value.UUID))

	rs := w.review(t, srcID, "", "shelf", "future")
	if r := rs["shelf"]["refused"]; r != nil {
		t.Fatalf("shelf with supported requirements refused: %v", r)
	}
	if caps := sval.List(rs["shelf"], "capabilities"); len(caps) != 1 || caps[0] != "plugin-sources" {
		t.Fatalf("shelf capabilities = %v", caps)
	}
	why, _ := rs["future"]["refused"].(string)
	if !strings.Contains(why, ">=2.0.0") || !strings.Contains(why, "plugin-v2") {
		t.Fatalf("future review refused = %q", why)
	}
	w.jobFails(t, w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{
		"source": value.UUID(srcID), "plugins": w.accepted(map[string]map[string]any{"future": rs["future"]}),
	})), "plugins.requires")

	// Install shelf cleanly at v1, then publish an upgrade needing a newer capability.
	w.succeeds(t, w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{
		"source": value.UUID(srcID), "plugins": w.accepted(map[string]map[string]any{"shelf": rs["shelf"]}),
	})))
	writeFiles(map[string]string{
		"shelf/plugin.json": `{"id":"shelf","name":"Shelf","version":"2.0.0","requires":{"capabilities":["plugin-v2"]},"entry":{"definition":"plugin.ts"},"permissions":["machines:apply"]}`,
	})
	w.succeeds(t, w.must(t, "Sources.check", w.t.MustStruct("CheckUpdates", map[string]any{"source": value.UUID(srcID)})))
	c2 := sval.String(w.source(t, srcID), "latest")
	rs2 := w.review(t, srcID, c2, "shelf")
	if sval.String(rs2["shelf"], "installed") != "1.0.0" {
		t.Fatalf("upgrade review missing installed version: %v", rs2["shelf"])
	}
	if why, _ := rs2["shelf"]["refused"].(string); !strings.Contains(why, "plugin-v2") {
		t.Fatalf("upgrade review refused = %q", why)
	}
	w.jobFails(t, w.must(t, "Sources.accept", w.t.MustStruct("AcceptUpdate", map[string]any{
		"source": value.UUID(srcID), "commit": c2, "plugins": w.accepted(rs2),
	})), "plugins.requires")
	if p := w.plugins(t)["shelf"]; sval.String(p, "version") != "1.0.0" {
		t.Fatalf("failed upgrade altered installed shelf: %v", p)
	}
}

func TestServerHalvesAreRefusedWhileTheRuntimeIsOff(t *testing.T) {
	w := newWorld(t)
	dir := t.TempDir()
	for id, entry := range map[string]string{"sync": "host.ts", "later": "host.ts", "plain": ""} {
		if entry != "" {
			w.rt.Server(id, entry)
		}
		for name, data := range heronFiles(t, map[string]string{
			id + "/plugin.json": `{"id":"` + id + `","name":"X","version":"1.0.0","entry":{"definition":"plugin.ts"},"permissions":["jobs"]}`,
		}) {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		w.rt.Define(id, "1.0.0", &plugindef.Definition{})
	}
	added, _ := w.t.Fields("SourceAdded", w.must(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{
		"kind": w.t.Enum("SourceKind.folder"), "location": dir,
	})))
	w.succeeds(t, added["job"])
	srcID := [16]byte(added["source"].(value.UUID))
	install := func(rs map[string]map[string]any, id string) any {
		return w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{
			"source": value.UUID(srcID), "plugins": w.accepted(map[string]map[string]any{id: rs[id]}),
		}))
	}

	// On, the plugin with a server half installs.
	rs := w.review(t, srcID, "", "sync", "later", "plain")
	w.succeeds(t, install(rs, "sync"))

	// Off, a new review refuses it, and so does the install of what was reviewed on.
	w.rt.SetServerRuntime(false)
	rs2 := w.review(t, srcID, "", "sync", "later", "plain")
	if why, _ := rs2["sync"]["refused"].(string); why != facet.ServerRuntimeOffMessage("sync") {
		t.Errorf("sync's review is refused for %q", why)
	}
	if why, _ := rs2["plain"]["refused"].(string); why != "" {
		t.Errorf("a plugin with no server half was refused: %q", why)
	}
	w.jobFails(t, install(rs, "later"), facet.ServerRuntimeOffReason)
	if _, ok := w.plugins(t)["later"]; ok {
		t.Error("later was installed")
	}

	// The one installed earlier is failed, and says why.
	p := w.plugins(t)["sync"]
	if w.t.EnumName(p["state"]) != "failed" {
		t.Fatalf("sync's state: %v", p["state"])
	}
	if prob, _ := w.t.Fields("Failure", p["problem"]); sval.String(prob, "message") != facet.ServerRuntimeOffMessage("sync") {
		t.Errorf("sync's problem: %v", p["problem"])
	}
	w.succeeds(t, install(rs2, "plain"))
	if w.t.EnumName(w.plugins(t)["plain"]["state"]) != "active" {
		t.Errorf("plain's state: %v", w.plugins(t)["plain"]["state"])
	}
}

// A plugin whose definition still declares platform parts is refused on
// its own: the rest of its source reviews and installs.
func TestPlatformPartsRefuseOnlyTheirPlugin(t *testing.T) {
	w := newWorld(t)
	dir := t.TempDir()
	for _, id := range []string{"shelf", "ledger"} {
		for name, data := range heronFiles(t, map[string]string{
			id + "/plugin.json": `{"id":"` + id + `","name":"X","version":"1.0.0","entry":{"definition":"plugin.ts"},"permissions":["jobs"]}`,
		}) {
			p := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.rt.Define("shelf", "1.0.0", &plugindef.Definition{})
	w.rt.Define("ledger", "1.0.0", &plugindef.Definition{PlatformParts: []string{"collections", "migrateData"}})
	added, _ := w.t.Fields("SourceAdded", w.must(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{
		"kind": w.t.Enum("SourceKind.folder"), "location": dir,
	})))
	w.succeeds(t, added["job"])
	srcID := [16]byte(added["source"].(value.UUID))

	rs := w.review(t, srcID, "", "shelf", "ledger")
	if why, _ := rs["shelf"]["refused"].(string); why != "" {
		t.Errorf("shelf was refused: %q", why)
	}
	want := "it declares collections, migrateData, which Rookery no longer keeps for plugins (" + plugindef.PlatformPartsReason + ")"
	if why, _ := rs["ledger"]["refused"].(string); why != want {
		t.Errorf("ledger's review is refused for %q", why)
	}
	install := func(id string) any {
		return w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{
			"source": value.UUID(srcID), "plugins": w.accepted(map[string]map[string]any{id: rs[id]}),
		}))
	}
	w.jobFails(t, install("ledger"), "plugins.invalid")
	w.succeeds(t, install("shelf"))
	ps := w.plugins(t)
	if _, ok := ps["ledger"]; ok {
		t.Error("ledger was installed")
	}
	if w.t.EnumName(ps["shelf"]["state"]) != "active" {
		t.Errorf("shelf's state: %v", ps["shelf"]["state"])
	}
}

// tgz is a tar.gz of files by name, sorted and with no times.
func tgz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, n := range names {
		b := []byte(files[n])
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// rawTar is a tar.gz of the headers alone, for an archive that must be
// refused.
func rawTar(t *testing.T, headers ...tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for i := range headers {
		if err := tw.WriteHeader(&headers[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// upload sends an archive to Sources.upload and answers its SourceAdded.
func (w *world) upload(t *testing.T, in map[string]any, data []byte) (map[string]any, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(w.e.Ctx, 30*time.Second)
	defer cancel()
	in["data"] = value.Token(1)
	cc, err := w.ada.Open(ctx, pluginsfacet.Name, "Sources.upload", w.t.MustStruct("SourceUpload", in), nil)
	if err != nil {
		return nil, err
	}
	wr := cc.Writer(ctx, 1)
	werr := wr.WriteAll(data)
	if werr == nil {
		werr = wr.Close()
	}
	res, err := cc.Response(ctx)
	if err == nil && werr != nil {
		return nil, werr
	}
	if err != nil {
		return nil, err
	}
	return w.t.Fields("SourceAdded", res)
}

// addedSource uploads an archive for a new source and answers its id.
func (w *world) addedSource(t *testing.T, name string, data []byte) ([16]byte, map[string]any) {
	t.Helper()
	added, err := w.upload(t, map[string]any{"name": name}, data)
	if err != nil {
		t.Fatalf("uploading %s: %v", name, err)
	}
	id := [16]byte(added["source"].(value.UUID))
	w.succeeds(t, added["job"])
	return id, added
}

func (w *world) contentDirs(t *testing.T, id [16]byte) []string {
	t.Helper()
	dir := filepath.Join(pluginsfacet.SourcesRoot(w.web), hex.EncodeToString(id[:]))
	es, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

func pluginFiles(t *testing.T, notes, shelf string) map[string]string {
	return heronFiles(t, map[string]string{
		"notes/plugin.json":      notes,
		"notes/plugin.ts":        "// evaluated by the test's runtime\n",
		"more/shelf/plugin.json": shelf,
		"more/shelf/plugin.ts":   "// evaluated by the test's runtime\n",
		"more/shelf/tasks/b.yml": "---\n- name: Shelve\n  ansible.builtin.debug:\n    msg: books\n",
	})
}

func TestUploadASource(t *testing.T) {
	w := newWorld(t)
	w.define()
	root := pluginsfacet.SourcesRoot(w.web)

	// A new source, made by an upload, pinned to the hash of the files.
	v1 := tgz(t, pluginFiles(t, notesV1, shelfV1))
	srcID, _ := w.addedSource(t, "team", v1)
	src := w.source(t, srcID)
	c1 := sval.String(src, "commit")
	sum := sha256.Sum256(v1)
	loc := filepath.Join(root, hex.EncodeToString(srcID[:]), hex.EncodeToString(sum[:]))
	if c1 == "" || len(sval.List(src, "plugins")) != 2 || sval.String(src, "location") != loc || sval.String(src, "name") != "team" {
		t.Fatalf("the uploaded source: %v", src)
	}
	if _, err := os.Stat(filepath.Join(loc, "notes", "plugin.heron")); err != nil {
		t.Fatalf("the folder: %v", err)
	}
	if len(w.contentDirs(t, srcID)) != 1 {
		t.Fatalf("content folders: %v", w.contentDirs(t, srcID))
	}
	// Its plugins review as a folder's do.
	if r := w.review(t, srcID, "", "shelf"); sval.String(r["shelf"], "version") != "1.0.0" {
		t.Fatalf("shelf's review: %v", r["shelf"])
	}
	// A name is taken once.
	if _, err := w.upload(t, map[string]any{"name": "team"}, v1); session.Code(err) != status.AlreadyExists {
		t.Fatalf("the same name again: %v", err)
	}
	if _, err := w.upload(t, map[string]any{}, v1); session.Code(err) != status.InvalidArgument {
		t.Fatalf("no name and no source: %v", err)
	}

	// A replace puts the new content beside the old and waits to be
	// accepted, as a folder's newer commit does.
	v2 := tgz(t, pluginFiles(t, notesV2, shelfV2))
	added, err := w.upload(t, map[string]any{"source": value.UUID(srcID)}, v2)
	if err != nil {
		t.Fatal(err)
	}
	w.succeeds(t, added["job"])
	src = w.source(t, srcID)
	c2 := sval.String(src, "latest")
	if sval.String(src, "commit") != c1 || c2 == "" || c2 == c1 || len(w.contentDirs(t, srcID)) != 2 {
		t.Fatalf("after the replace: %v, %v", src, w.contentDirs(t, srcID))
	}
	if r := w.review(t, srcID, c2, "shelf"); sval.String(r["shelf"], "version") != "2.0.0" {
		t.Fatalf("shelf at the newer commit: %v", r["shelf"])
	}
	w.succeeds(t, w.must(t, "Sources.accept", w.t.MustStruct("AcceptUpdate", map[string]any{
		"source": value.UUID(srcID), "commit": c2, "plugins": []any{},
	})))
	if src = w.source(t, srcID); sval.String(src, "commit") != c2 || sval.String(src, "latest") != "" {
		t.Fatalf("after the accept: %v", src)
	}

	// Only the current content and the one before it stay.
	v3 := tgz(t, pluginFiles(t, notesV1, shelfV2))
	added, err = w.upload(t, map[string]any{"source": value.UUID(srcID)}, v3)
	if err != nil {
		t.Fatal(err)
	}
	w.succeeds(t, added["job"])
	src = w.source(t, srcID)
	c3 := sval.String(src, "latest")
	if c3 == "" || c3 == c2 {
		t.Fatalf("the third content: %v", src)
	}
	if got := len(w.contentDirs(t, srcID)); got != 3 {
		t.Fatalf("content folders before the accept: %d", got)
	}
	w.succeeds(t, w.must(t, "Sources.accept", w.t.MustStruct("AcceptUpdate", map[string]any{
		"source": value.UUID(srcID), "commit": c3, "plugins": []any{},
	})))
	dirs := w.contentDirs(t, srcID)
	if len(dirs) != 2 {
		t.Fatalf("content folders after the accept: %v", dirs)
	}
	if _, err := os.Stat(loc); !os.IsNotExist(err) {
		t.Fatalf("the first content is still there: %v", err)
	}
	if _, err := os.Stat(sval.String(w.source(t, srcID), "location")); err != nil {
		t.Fatalf("the current content: %v", err)
	}

	// Removing it deletes its folder.
	w.must(t, "Sources.remove", value.UUID(srcID))
	if _, err := os.Stat(filepath.Join(root, hex.EncodeToString(srcID[:]))); !os.IsNotExist(err) {
		t.Fatalf("the source's folder after remove: %v", err)
	}
	for _, v := range w.must(t, "Sources.list", nil).([]any) {
		f, _ := w.t.Fields("PluginSource", v)
		if f["id"].(value.UUID) == value.UUID(srcID) {
			t.Fatal("the source is still listed")
		}
	}
}

func TestUploadRefused(t *testing.T) {
	w := newWorld(t)
	w.define()
	root := pluginsfacet.SourcesRoot(w.web)

	// A folder source that no upload made, and a git source, keep their
	// content.
	folder := t.TempDir()
	writePlugins(t, folder, notesV1, shelfV1)
	added, _ := w.t.Fields("SourceAdded", w.must(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{
		"kind": w.t.Enum("SourceKind.folder"), "location": folder,
	})))
	w.succeeds(t, added["job"])
	folderID := [16]byte(added["source"].(value.UUID))
	if _, err := w.upload(t, map[string]any{"source": value.UUID(folderID)}, tgz(t, pluginFiles(t, notesV2, shelfV2))); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("replacing a folder source add made: %v", err)
	}
	git, _ := w.t.Fields("SourceAdded", w.must(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{
		"kind": w.t.Enum("SourceKind.git"), "location": "file://" + t.TempDir(),
	})))
	gitID := [16]byte(git["source"].(value.UUID))
	if _, err := w.upload(t, map[string]any{"source": value.UUID(gitID)}, tgz(t, pluginFiles(t, notesV2, shelfV2))); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("replacing a git source: %v", err)
	}
	if _, err := w.upload(t, map[string]any{"source": value.UUID(pluginsfacet.BuiltinSource)}, tgz(t, pluginFiles(t, notesV2, shelfV2))); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("replacing the built-in source: %v", err)
	}
	if len(w.contentDirs(t, folderID)) != 0 {
		t.Fatal("a folder source add made got an uploaded folder")
	}

	// Traversal and links are refused whole.
	before := len(w.must(t, "Sources.list", nil).([]any))
	link := rawTar(t, tar.Header{Name: "notes/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd", Mode: 0o777})
	if _, err := w.upload(t, map[string]any{"name": "linked"}, link); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a symlink: %v", err)
	}
	traversal := rawTar(t, tar.Header{Name: "../evil", Typeflag: tar.TypeReg, Mode: 0o644})
	if _, err := w.upload(t, map[string]any{"name": "traversal"}, traversal); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a name that leaves the folder: %v", err)
	}
	if after := len(w.must(t, "Sources.list", nil).([]any)); after != before {
		t.Fatalf("%d sources after refused uploads, %d before", after, before)
	}

	// Over the archive limit is refused from the size alone, and from the
	// bytes when the size lies.
	if _, err := w.upload(t, map[string]any{"name": "big", "size": uint64(pluginsfacet.MaxUploadArchive + 1)}, []byte("x")); session.Code(err) != status.ResourceExhausted {
		t.Fatalf("an archive over the limit, said by its size: %v", err)
	}
	big := make([]byte, pluginsfacet.MaxUploadArchive+1)
	if _, err := w.upload(t, map[string]any{"name": "big", "size": uint64(1)}, big); session.Code(err) != status.ResourceExhausted {
		t.Fatalf("an archive over the limit, its size lied about: %v", err)
	}
	// An archive that unpacks to too much is refused too.
	var over bytes.Buffer
	zw := gzip.NewWriter(&over)
	tw := tar.NewWriter(zw)
	body := bytes.Repeat([]byte("x"), 1<<20)
	for i := 0; i < 257; i++ {
		if err := tw.WriteHeader(&tar.Header{Name: "notes/" + fmt.Sprint(i), Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	zw.Close()
	if over.Len() > pluginsfacet.MaxUploadArchive {
		t.Skip("the archives compress to more than the limit")
	}
	if _, err := w.upload(t, map[string]any{"name": "huge"}, over.Bytes()); session.Code(err) != status.InvalidArgument {
		t.Fatalf("an archive that unpacks to too much: %v", err)
	}
	// And a digest that does not match.
	if _, err := w.upload(t, map[string]any{"name": "summed", "sha256": strings.Repeat("0", 64)}, tgz(t, pluginFiles(t, notesV1, shelfV1))); session.Code(err) != status.DataLoss {
		t.Fatalf("an archive whose SHA-256 is not the one given: %v", err)
	}
	if got := len(w.must(t, "Sources.list", nil).([]any)); got != before {
		t.Fatalf("%d sources after everything refused, %d before", got, before)
	}
	if es, err := os.ReadDir(root); err == nil {
		for _, e := range es {
			if e.IsDir() && e.Name() != hex.EncodeToString(folderID[:]) {
				t.Fatalf("an upload left %s behind", e.Name())
			}
		}
	}
}
