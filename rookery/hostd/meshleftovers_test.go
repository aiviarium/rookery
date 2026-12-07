//go:build linux

package hostd_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/meshleftover"
)

// A host that still has an earlier release's mesh removes it once, at the
// daemon's start: its directory and its names in the hosts file go, and
// the file's other lines stay (rookery.network.mesh_leftovers.host_leftovers).
func TestDaemonRemovesTheMeshAtStart(t *testing.T) {
	hostsFile := filepath.Join(t.TempDir(), "hosts")
	const other = "127.0.0.1 localhost\n"
	block := "# BEGIN rookery mesh (written by Rookery; edits here are replaced)\n10.42.0.1 hub.mesh.internal\n# END rookery mesh\n"
	if err := os.WriteFile(hostsFile, []byte(other+block), 0o644); err != nil {
		t.Fatal(err)
	}
	var mesh string
	h := startServing(t, nil, func(_ *host, o *hostd.Options) {
		mesh = o.Layout.Mesh
		writeProfile(t, mesh, `{"role":"host","hostsFile":"`+hostsFile+`"}`)
	})
	h.e.Eventually("the mesh's directory is gone", func() bool {
		_, err := os.Stat(mesh)
		return os.IsNotExist(err)
	})
	if b, _ := os.ReadFile(hostsFile); string(b) != other {
		t.Fatalf("the hosts file: %q", b)
	}
}

// The server's own profile is the server's to remove: a daemon on it
// leaves it.
func TestDaemonLeavesTheServersMesh(t *testing.T) {
	var mesh string
	// startServing answers once the host is at the hub, after the start.
	startServing(t, nil, func(_ *host, o *hostd.Options) {
		mesh = o.Layout.Mesh
		writeProfile(t, mesh, `{"role":"control"}`)
	})
	if !meshleftover.Present(mesh) {
		t.Fatal("the daemon removed the server's mesh")
	}
}

func writeProfile(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, meshleftover.ProfileName), []byte(strings.TrimSpace(text)), 0o644); err != nil {
		t.Fatal(err)
	}
}
