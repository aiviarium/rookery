package install

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/meshleftover"
)

// What an earlier release's mesh left on the server
// (rookery.network.mesh_leftovers.server_leftovers).
const (
	// MeshUnit is the unit an earlier release ran the server's Nebula as.
	MeshUnit = meshleftover.Unit
	// dockerDropIn started Docker after the mesh.
	dockerDropIn = "/etc/systemd/system/docker.service.d/10-rookery-mesh.conf"
	// offlineCAKeyFile held a single-machine install's offline CA key.
	offlineCAKeyFile = "mesh-offline-ca.key"
)

// The mesh's directories and the files of it outside them.
var (
	meshDir      = config.MeshDir
	meshStateDir = filepath.Join(config.DataDir, "mesh")
	// meshOnlineKey is where rookery serve found the online CA's key.
	meshOnlineKey = filepath.Join(config.ServeDir(config.DataDir), "mesh-online-ca.key")
)

// RemoveMesh takes away the mesh an earlier release set up on the
// server: it stops and removes its unit, and removes its certificate
// authorities, certificates, keys, state, names in /etc/hosts and the
// Docker drop-in that started Docker after it. server.json's mesh is the
// caller's to drop, and the firewall's rules go with the next install.
func RemoveMesh(ctx context.Context, sys System) error {
	if sys == nil {
		sys = Exec{}
	}
	i := &Installer{sys: sys}
	_, _ = i.run(ctx, "systemctl", "disable", "--now", MeshUnit)
	for _, p := range []string{filepath.Join(UnitDir, MeshUnit), dockerDropIn, meshOnlineKey, filepath.Join(config.SecretsDir(config.DataDir), offlineCAKeyFile)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, d := range []string{meshDir, meshStateDir} {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	if err := meshleftover.DropNames(meshleftover.HostsPath); err != nil {
		return err
	}
	_, err := i.run(ctx, "systemctl", "daemon-reload")
	return err
}

// meshDaemon is an earlier release's mesh container command after its
// address step, and nebulaPort the port it published for Nebula.
var (
	meshDaemon = regexp.MustCompile(`exec rookery mesh daemon[^"]*`)
	nebulaPort = regexp.MustCompile(`^\s+- "[^"]*:4242:4242/udp"$`)
)

// EdgeFromMesh rewrites a Compose project an earlier release wrote, whose
// mesh service held the network namespace hub and serve share: the
// service becomes edge, which holds the namespace and runs no Nebula, and
// loses the tun device and the Nebula port. It reports whether anything
// changed; a project without a mesh service comes back as it was. An up
// that follows passes --remove-orphans, so the old mesh container goes.
func EdgeFromMesh(project string) (string, bool) {
	lines := strings.Split(project, "\n")
	out := make([]string, 0, len(lines))
	changed, inMesh := false, false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if strings.HasPrefix(l, "  ") && !strings.HasPrefix(l, "   ") {
			inMesh = l == "  mesh:"
		}
		switch {
		case l == "  mesh:":
			l = "  edge:"
		case inMesh && l == "        aliases:" && (i+1 >= len(lines) || lines[i+1] != "          - hub"):
			// The hub's 0.0.0.0 listener is named hub, which the other
			// containers reach through the edge.
			out = append(out, l, "          - hub")
			changed = true
			continue
		case meshDaemon.MatchString(l):
			l = meshDaemon.ReplaceAllString(l, "exec sleep infinity")
		case strings.TrimSpace(l) == "devices:" && i+1 < len(lines) && strings.TrimSpace(lines[i+1]) == "- /dev/net/tun":
			i++
			changed = true
			continue
		case nebulaPort.MatchString(l):
			changed = true
			continue
		case strings.TrimSpace(l) == "network_mode: service:mesh":
			l = strings.Replace(l, "service:mesh", "service:edge", 1)
		case l == "      - mesh":
			l = "      - edge"
		}
		changed = changed || l != lines[i]
		out = append(out, l)
	}
	if !changed {
		return project, false
	}
	return strings.Join(out, "\n"), true
}
