package serve_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/logring"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// A server whose server.json still names an earlier release's mesh asks
// the upgrade unit once to remove it, and its problems name the step for
// a host that had not moved (rookery.network.mesh_leftovers.server_leftovers,
// late_host).
func TestMeshLeftoversAskOnce(t *testing.T) {
	e := testenv.New(t)
	dir := t.TempDir()
	l := upgrade.Layout{Dir: filepath.Join(dir, "upgrade"), RequestDir: filepath.Join(dir, "upgrade", "request"), UnitDir: filepath.Join(dir, "units")}
	for _, d := range []string{l.RequestDir, l.UnitDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(l.UnitDir, install.UpgradePath), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ch := upgrade.Channel{L: l}
	ring := logring.New(16)
	o := e.ServeOptions()
	o.Log = slog.New(ring.Handler(e.Log.Handler()))
	o.Problems = ring
	o.MeshLeftovers, o.Upgrade, o.MoveEvery = true, &ch, 10*time.Millisecond
	o.EdgeURL = "https://hub.example.test:7443"
	e.Serve(o, true)

	var asked []upgrade.Request
	e.Eventually("the remove-mesh request", func() bool {
		if r, err := ch.Take(); err == nil {
			asked = append(asked, r)
		}
		return len(asked) > 0
	})
	if asked[0].Action != upgrade.ActionRemoveMesh {
		t.Fatalf("the request: %+v", asked[0])
	}
	// Once: no second request follows.
	time.Sleep(100 * time.Millisecond)
	if r, err := ch.Take(); err == nil {
		t.Fatalf("a second request: %+v", r)
	}
	found := false
	for _, en := range ring.Entries() {
		found = found || strings.Contains(en.Attrs["fix"], "rookery host rehome --hub https://hub.example.test:7443")
	}
	if !found {
		t.Fatalf("the problems name no rehome step: %+v", ring.Entries())
	}
}

// A server without a mesh asks nothing.
func TestNoMeshAsksNothing(t *testing.T) {
	e := testenv.New(t)
	dir := t.TempDir()
	l := upgrade.Layout{Dir: filepath.Join(dir, "upgrade"), RequestDir: filepath.Join(dir, "upgrade", "request"), UnitDir: filepath.Join(dir, "units")}
	if err := os.MkdirAll(l.UnitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.UnitDir, install.UpgradePath), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ch := upgrade.Channel{L: l}
	o := e.ServeOptions()
	o.Upgrade, o.MoveEvery = &ch, 10*time.Millisecond
	e.Serve(o, true)
	time.Sleep(100 * time.Millisecond)
	if r, err := ch.Take(); err == nil {
		t.Fatalf("a request: %+v", r)
	}
}
