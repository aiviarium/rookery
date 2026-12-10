package upgrade

import (
	"github.com/aiviarium/rookery/rookery/platform/config"
	sparrowupgrade "github.com/aiviarium/sparrow/upgrade"
)

// The upgrader's units: UpgradePath starts UpgradeUnit when magpie serve
// writes RequestFile into the request directory.
const (
	UpgradeUnit = "magpie-upgrade.service"
	UpgradePath = "magpie-upgrade.path"
	RequestFile = sparrowupgrade.RequestName
)

// Layout is where an upgrade finds and keeps things: Binary and Previous,
// the upgrade's Dir and the RequestDir magpie serve writes into, the
// ServerFile, the UnitDir and magpie serve's local Socket.
type Layout = sparrowupgrade.Layout

// DefaultLayout is a server's, as install.DefaultLayout lays it out.
func DefaultLayout() Layout {
	return Layout{Binary: "/usr/local/bin/magpie", Previous: "/usr/local/bin/magpie.previous", Dir: "/var/lib/magpie-upgrade",
		RequestDir: "/var/lib/magpie/upgrade-request", ServerFile: config.ServerFile, UnitDir: "/etc/systemd/system", Socket: config.SocketPath}
}
