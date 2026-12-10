// Package upgrade upgrades the server to a release without a shell on it.
//
// rookery serve runs as the rookery account and cannot replace the
// program, so an admin's call (rookery.server Server.upgrade) has it put a
// request in a directory only it and root enter. root's
// rookery-upgrade.path sees the request and starts
// rookery-upgrade.service, which runs Apply. Apply fetches the release
// itself, from the release source in server.json, so what root installs
// never depends on what the rookery account wrote besides which version.
// It checks the program against the release's SHA256SUMS, keeps the one it
// replaces, restarts the units and puts the old program back if the new
// one does not come up healthy. The same Apply runs from the command line
// as root, with no hub, for a server whose hub is the thing that is broken.
package upgrade

import (
	"path/filepath"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	sparrowupgrade "github.com/aiviarium/sparrow/upgrade"
)

// Layout is where an upgrade's files are: Binary and Previous, the
// upgrade's Dir and the RequestDir rookery serve asks in, the ServerFile
// and the UnitDir, and rookery serve's local Socket.
type Layout = sparrowupgrade.Layout

// DefaultLayout is where an installed server has them.
func DefaultLayout() Layout {
	return Layout{Binary: install.BinaryPath, Previous: install.BinaryPath + ".previous", Dir: config.UpgradeDir,
		RequestDir: config.UpgradeRequestDir, ServerFile: config.ServerFile, UnitDir: install.UnitDir, Socket: config.SocketPath}
}

// stateBefore is the copy of rookery serve's SQLite store an upgrade
// keeps, and dumpBefore the dump of its Postgres database.
func stateBefore(l Layout) string { return filepath.Join(l.BeforeDir(), "store.db") }
func dumpBefore(l Layout) string  { return filepath.Join(l.BeforeDir(), "store.dump") }

// storeOf is the server's configuration, when it can be read and names a
// data directory: what an upgrade keeps and puts back is the store it names.
func storeOf(l Layout) *config.Server {
	var c config.Server
	if err := config.Read(l.ServerFile, &c); err != nil || c.DataDir == "" {
		return nil
	}
	return &c
}

// unitFiles are the units whose files an upgrade keeps and puts back.
var unitFiles = []string{install.HubUnit, install.ServeUnit, install.UpgradeUnit, install.UpgradePath, install.HostdUnit}
