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
	"github.com/aiviarium/rookery/rookery/release"
)

// Layout is where an upgrade's files are.
type Layout struct {
	// Binary is the program the units run, and Previous the one it
	// replaced.
	Binary, Previous string
	// ReleaseDir holds the programs for other systems that hosts of those
	// systems fetch (release.Dir).
	ReleaseDir string
	// Dir is the upgrade's own directory, root's: its state and log, and
	// what the last upgrade replaced. RequestDir is where rookery serve
	// asks.
	Dir, RequestDir string
	// ServerFile is server.json, and UnitDir the systemd units.
	ServerFile, UnitDir string
	// Socket is rookery serve's local socket.
	Socket string
}

// DefaultLayout is where an installed server has them.
func DefaultLayout() Layout {
	return Layout{Binary: install.BinaryPath, Previous: install.BinaryPath + ".previous", ReleaseDir: release.Dir, Dir: config.UpgradeDir,
		RequestDir: config.UpgradeRequestDir, ServerFile: config.ServerFile, UnitDir: install.UnitDir, Socket: config.SocketPath}
}

// Files of the upgrade directory.
func (l Layout) requestFile() string { return filepath.Join(l.RequestDir, install.UpgradeRequestFile) }
func (l Layout) stateFile() string   { return filepath.Join(l.Dir, "status.json") }
func (l Layout) logFile() string     { return filepath.Join(l.Dir, "upgrade.log") }

// beforeDir holds what the upgrade is about to replace: server.json and
// the units, as they were.
func (l Layout) beforeDir() string { return filepath.Join(l.Dir, "before") }

// stateBefore is the copy of rookery serve's state an upgrade keeps.
func (l Layout) stateBefore() string { return filepath.Join(l.beforeDir(), "rookery.db") }

// statePath is rookery serve's state, in the data directory server.json
// names; "" when it names none or cannot be read.
func (l Layout) statePath() string {
	var c config.Server
	if err := config.Read(l.ServerFile, &c); err != nil || c.DataDir == "" {
		return ""
	}
	return config.StateFile(c.DataDir)
}

// UnitNames are the units whose files an upgrade keeps and puts back.
var unitFiles = []string{install.HubUnit, install.ServeUnit, install.UpgradeUnit, install.UpgradePath, install.HostdUnit}
