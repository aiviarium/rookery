//go:build linux

package hostd

import (
	"context"
	"os"
	"path/filepath"

	"github.com/aiviarium/rookery/rookery/meshleftover"
)

// meshUnit is the unit an earlier release ran the host's Nebula as.
const meshUnit = meshleftover.Unit

// hasMesh reports whether the host still has the mesh's profile, and it
// is not the server's own, which the server takes away.
func (d *Daemon) hasMesh() bool {
	return meshleftover.Present(d.layout.Mesh) && !meshleftover.Control(d.layout.Mesh)
}

// removeMesh stops the host's Nebula and removes it with its certificate,
// its key and the mesh's names in the host's name lookup
// (rookery.network.mesh_leftovers.host_leftovers). The daemon calls it
// once at its start when the host still has the mesh.
func (d *Daemon) removeMesh(ctx context.Context) {
	d.log.Info("removing the mesh an earlier release set up")
	hostsFile := meshleftover.HostsFile(d.layout.Mesh)
	if d.systemd() {
		if _, err := d.systemctl(ctx, "systemctl", "disable", "--now", meshUnit); err != nil {
			d.log.Warn("cannot stop the mesh's unit; it stays", "unit", meshUnit, "err", err)
			return
		}
		_ = os.Remove(filepath.Join("/etc/systemd/system", meshUnit))
		_, _ = d.systemctl(ctx, "systemctl", "daemon-reload")
		if hostsFile == "" {
			hostsFile = meshleftover.HostsPath
		}
	}
	if hostsFile != "" {
		if err := meshleftover.DropNames(hostsFile); err != nil {
			d.log.Warn("cannot remove the mesh's names from the hosts file", "file", hostsFile, "err", err)
		}
	}
	if err := os.RemoveAll(d.layout.Mesh); err != nil {
		d.log.Warn("cannot remove the mesh's files", "dir", d.layout.Mesh, "err", err)
		return
	}
	d.log.Info("removed the mesh", "dir", d.layout.Mesh)
}
