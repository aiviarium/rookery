package install

import (
	"context"
	"errors"
	"os"
	"path/filepath"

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
