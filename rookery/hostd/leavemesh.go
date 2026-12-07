//go:build linux

package hostd

import (
	"context"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/aiviarium/rookery/rookery/mesh/hostsfile"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
)

// meshUnit is the unit an earlier release ran the host's Nebula as.
const meshUnit = "rookery-mesh.service"

// afterLinked runs once a link is up: a host linked over the edge whose
// hub addresses name no mesh address removes the mesh an earlier release
// set up (rookery.network.leaving_the_mesh.host_mesh_removed).
func (d *Daemon) afterLinked(ctx context.Context, li *linkInfo) {
	if li == nil || li.hub == "" || d.mesh.control || !d.hasMesh() {
		return
	}
	d.mu.Lock()
	addrs := append([]string{d.id.Hub}, d.id.HubFallbacks...)
	d.mu.Unlock()
	prefix := d.meshPrefix()
	for _, a := range append(addrs, li.hub) {
		if meshAddress(a, prefix) {
			return
		}
	}
	d.removeMesh(ctx)
}

// hasMesh reports whether the host still has the mesh's profile.
func (d *Daemon) hasMesh() bool {
	if d.layout.Mesh == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(d.layout.Mesh, nebcfg.FileName))
	return err == nil
}

// meshPrefix is the overlay network of the host's mesh certificate.
func (d *Daemon) meshPrefix() netip.Prefix {
	ci, err := d.mesh.cert()
	if err != nil {
		return netip.Prefix{}
	}
	return ci.network
}

// meshAddress reports whether a hub URL names the mesh: a name under
// mesh.internal, or an address of the overlay.
func meshAddress(raw string, overlay netip.Prefix) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == nebcfg.HubName || strings.HasSuffix(h, ".mesh.internal") {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && overlay.IsValid() && overlay.Contains(a.Unmap())
}

// removeMesh stops the host's Nebula and removes it with its certificate,
// its key and the mesh's names in the host's name lookup.
func (d *Daemon) removeMesh(ctx context.Context) {
	d.log.Info("the host links over the edge: removing the mesh an earlier release set up")
	var hostsFile string
	if p, err := nebcfg.Load(filepath.Join(d.layout.Mesh, nebcfg.FileName)); err == nil {
		hostsFile = p.HostsFile
	}
	if d.systemd() {
		if _, err := d.systemctl(ctx, "systemctl", "disable", "--now", meshUnit); err != nil {
			d.log.Warn("cannot stop the mesh's unit; it stays", "unit", meshUnit, "err", err)
			return
		}
		_ = os.Remove(filepath.Join("/etc/systemd/system", meshUnit))
		_, _ = d.systemctl(ctx, "systemctl", "daemon-reload")
		if hostsFile == "" {
			hostsFile = hostsfile.Path
		}
	}
	if hostsFile != "" {
		if _, err := hostsfile.Update(hostsFile, nil); err != nil {
			d.log.Warn("cannot remove the mesh's names from the hosts file", "file", hostsFile, "err", err)
		}
	}
	if err := os.RemoveAll(d.layout.Mesh); err != nil {
		d.log.Warn("cannot remove the mesh's files", "dir", d.layout.Mesh, "err", err)
		return
	}
	d.log.Info("removed the mesh", "dir", d.layout.Mesh)
}
