package serverfacet_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/aiviarium/sparrow/go/compat"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serverfacet"
	"github.com/aiviarium/rookery/rookery/state/statetest"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// records are installed plugins' records, in memory.
type records struct {
	mu sync.Mutex
	m  map[string]facet.PluginRecord
}

func (r *records) List(context.Context) ([]facet.PluginRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []facet.PluginRecord
	for _, v := range r.m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *records) Get(_ context.Context, id string) (facet.PluginRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.m[id]
	if !ok {
		return v, rk.ErrNotFound
	}
	return v, nil
}

func (r *records) Put(_ context.Context, v facet.PluginRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.m[v.ID] = v
	return nil
}

func (r *records) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.m, id)
	return nil
}

// mirror is a release source whose releases provide what manifests says,
// by tag; a tag without one has no release.json.
func mirror(t *testing.T, latest string, manifests map[string]map[string]string) release.Source {
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(rw http.ResponseWriter, _ *http.Request) { fmt.Fprintln(rw, latest) })
	mux.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) {
		tag, file, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		prov, ok := manifests[tag]
		m, _ := json.Marshal(compat.Manifest{Schema: 1, Component: "rookery", Version: strings.TrimPrefix(tag, "v"),
			Commit: strings.Repeat("ab", 20), Provides: prov, Requires: map[string]string{}})
		switch {
		case file == "SHA256SUMS":
			prog := sha256.Sum256([]byte("program"))
			fmt.Fprintf(rw, "%s  rookery-linux-amd64\n", hex.EncodeToString(prog[:]))
			if ok {
				sum := sha256.Sum256(m)
				fmt.Fprintf(rw, "%s  release.json\n", hex.EncodeToString(sum[:]))
			}
		case file == "release.json" && ok:
			_, _ = rw.Write(m)
		default:
			http.NotFound(rw, r)
		}
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return release.Source{URL: s.URL}
}

func preflightWorld(t *testing.T, src release.Source, opts ...func(*facet.Deps)) (*testenv.Env, *node.Node, *records) {
	e := testenv.New(t)
	dir := t.TempDir()
	l := upgrade.Layout{Dir: filepath.Join(dir, "upgrade"), RequestDir: filepath.Join(dir, "upgrade", "request"), UnitDir: filepath.Join(dir, "units")}
	put(t, filepath.Join(l.UnitDir, install.UpgradePath), "")
	if err := os.MkdirAll(l.RequestDir, 0o750); err != nil {
		t.Fatal(err)
	}
	recs := &records{m: map[string]facet.PluginRecord{}}
	var who testenv.Actor
	who.Set(rk.Actor{Principal: "user:ada"})
	d := facet.Deps{State: statetest.New(t), Caller: who.Get, PluginRecords: recs, ReleaseSource: src,
		Release: release.New("2.0.0", "", t.TempDir()), Upgrade: &upgrade.Channel{L: l}}
	for _, o := range opts {
		o(&d)
	}
	f, err := serverfacet.Build(d)
	if err != nil {
		t.Fatal(err)
	}
	return e, e.Direct(f), recs
}

func installed(id, version, requires string, caps ...string) facet.PluginRecord {
	m := map[string]any{"id": id, "name": id, "version": version, "entry": map[string]string{"definition": "plugin.ts"},
		"requires": map[string]any{"rookery": requires, "capabilities": caps}}
	b, _ := json.Marshal(m)
	return facet.PluginRecord{ID: id, Source: strings.Repeat("0", 32), Version: version, Manifest: b, Enabled: true}
}

func call(t *testing.T, e *testenv.Env, n *node.Node, method string, in any) (map[string]any, error) {
	t.Helper()
	res, err := n.Call(e.Ctx, serverfacet.Name, method, in)
	if err != nil {
		return nil, err
	}
	tp := testenv.Types(n, serverfacet.Name)
	switch method {
	case "Server.upgrade":
		return tp.Fields("JobRef", res)
	default:
		return tp.Fields("ServerInfo", res)
	}
}

func blockers(t *testing.T, n *node.Node, info map[string]any) []string {
	t.Helper()
	tp := testenv.Types(n, serverfacet.Name)
	rel, err := tp.Fields("ReleaseCheck", info["release"])
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	list, _ := rel["blockers"].([]any)
	for _, b := range list {
		f, err := tp.Fields("ReleaseBlocker", b)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, f["message"].(string))
	}
	return out
}

func TestUpgradeRefusedWhenAPluginWouldStopWorking(t *testing.T) {
	src := mirror(t, "v3.0.0", map[string]map[string]string{
		"v3.0.0": {"rookery.plugin-api": "2.0.0", "rookery.capability.plugin-sources": "1.0.0"},
		"v2.1.0": {"rookery.plugin-api": "1.4.0"},
	})
	e, n, recs := preflightWorld(t, src)
	_ = recs.Put(e.Ctx, installed("shelf", "1.2.0", "^1.1.0", "plugin-sources"))
	_ = recs.Put(e.Ctx, installed("crate", "0.4.0", ">=1.0.0"))
	tp := testenv.Types(n, serverfacet.Name)
	req := func(m map[string]any) any { return tp.MustStruct("UpgradeRequest", m) }

	info, err := call(t, e, n, "Server.checkRelease", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "Rookery 3.0.0 has plugin API 2.0.0, and the installed plugin shelf 1.2.0 needs ^1.1.0: it would stop working. Update the plugin's source first, or upgrade with force."
	if got := blockers(t, n, info); len(got) != 1 || got[0] != want {
		t.Fatalf("blockers: %q", got)
	}
	_, err = call(t, e, n, "Server.upgrade", req(map[string]any{}))
	if code(err) != status.FailedPrecondition || !strings.Contains(err.Error(), want) {
		t.Fatalf("upgrade: %v", err)
	}
	// A release the plugin needs a capability from, which it drops.
	_, err = call(t, e, n, "Server.upgrade", req(map[string]any{"version": "2.1.0"}))
	wantCap := "Rookery 2.1.0 has plugin API 1.4.0, and the installed plugin shelf 1.2.0 needs capability plugin-sources, which Rookery 2.1.0 drops: it would stop working. Update the plugin's source first, or upgrade with force."
	if code(err) != status.FailedPrecondition || !strings.Contains(err.Error(), wantCap) {
		t.Fatalf("upgrade to 2.1.0: %v", err)
	}
	// With force it goes ahead, to the release that was checked.
	if _, err := call(t, e, n, "Server.upgrade", req(map[string]any{"force": true})); err != nil {
		t.Fatalf("forced: %v", err)
	}
}

func TestUpgradeWithoutAManifestIsBlocked(t *testing.T) {
	src := mirror(t, "v2.1.0", map[string]map[string]string{})
	e, n, _ := preflightWorld(t, src)
	tp := testenv.Types(n, serverfacet.Name)
	info, err := call(t, e, n, "Server.checkRelease", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := blockers(t, n, info); len(got) != 1 || !strings.HasPrefix(got[0], "The installed plugins can't be checked against Rookery 2.1.0: ") {
		t.Fatalf("blockers: %q", got)
	}
	if _, err := call(t, e, n, "Server.upgrade", tp.MustStruct("UpgradeRequest", map[string]any{})); code(err) != status.FailedPrecondition {
		t.Fatalf("upgrade: %v", err)
	}
	if _, err := call(t, e, n, "Server.upgrade", tp.MustStruct("UpgradeRequest", map[string]any{"force": true})); err != nil {
		t.Fatalf("forced: %v", err)
	}
}

func TestUpgradeWithPluginsThatFit(t *testing.T) {
	src := mirror(t, "v2.1.0", map[string]map[string]string{"v2.1.0": {"rookery.plugin-api": "1.4.0", "rookery.capability.plugin-sources": "1.0.0"}})
	e, n, recs := preflightWorld(t, src)
	_ = recs.Put(e.Ctx, installed("shelf", "1.2.0", "^1.1.0", "plugin-sources"))
	info, err := call(t, e, n, "Server.checkRelease", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := blockers(t, n, info); len(got) != 0 {
		t.Fatalf("blockers: %q", got)
	}
	if _, err := call(t, e, n, "Server.upgrade", testenv.Types(n, serverfacet.Name).MustStruct("UpgradeRequest", map[string]any{})); err != nil {
		t.Fatal(err)
	}
}

// A release that runs no mesh waits for the hosts still on it
// (rookery.network.mesh_leftovers.upgrade_waits_for_mesh_hosts).
func TestUpgradeWaitsForMeshHosts(t *testing.T) {
	src := mirror(t, "v3.0.0", map[string]map[string]string{
		"v3.0.0": {"rookery.plugin-api": "2.0.0"},
		"v2.1.0": {"rookery.plugin-api": "1.4.0", "rookery.mesh": "1.0.0"},
	})
	move := &facet.MeshMove{Moved: []string{"alpha"}, Waiting: []facet.HostWaiting{{Host: "zeta", Reason: facet.WaitingOffline}, {Host: "beta", Reason: facet.WaitingBehind}}}
	e, n, _ := preflightWorld(t, src, func(d *facet.Deps) {
		d.Mesh = func() *authority.Authority { return &authority.Authority{} }
		d.MeshMove = func() *facet.MeshMove { return move }
	})
	tp := testenv.Types(n, serverfacet.Name)
	info, err := call(t, e, n, "Server.checkRelease", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "Rookery 3.0.0 runs no mesh, and these hosts are still on it: beta, zeta. They would lose their link. Let them move to a direct link first (each needs to be online), or upgrade with force and run rookery host rehome as root on each."
	if got := blockers(t, n, info); len(got) != 1 || got[0] != want {
		t.Fatalf("blockers: %q", got)
	}
	if _, err := call(t, e, n, "Server.upgrade", tp.MustStruct("UpgradeRequest", map[string]any{})); code(err) != status.FailedPrecondition || !strings.Contains(err.Error(), want) {
		t.Fatalf("upgrade: %v", err)
	}
	// A release that still runs the mesh has no such blocker.
	if _, err := call(t, e, n, "Server.upgrade", tp.MustStruct("UpgradeRequest", map[string]any{"version": "2.1.0"})); err != nil {
		t.Fatalf("upgrade to 2.1.0: %v", err)
	}
	// Once every host moved, the release has none either.
	move = &facet.MeshMove{Moved: []string{"alpha", "beta", "zeta"}, Waiting: []facet.HostWaiting{}}
	if _, err := call(t, e, n, "Server.upgrade", tp.MustStruct("UpgradeRequest", map[string]any{})); err != nil {
		t.Fatalf("upgrade after the move: %v", err)
	}
}
