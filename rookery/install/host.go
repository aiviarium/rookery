package install

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/aiviarium/rookery/rookery/config"
)

// HostdUnit runs rookeryd on an enrolled host; BoxPath is box, a link to
// the rookery binary.
const (
	HostdUnit = "rookeryd.service"
	BoxPath   = "/usr/local/bin/box"
)

func hostdUnit() string {
	return `[Unit]
Description=Rookery host daemon (rookeryd)
# Not the online target: rookeryd dials the hub again by itself, and waiting for a network manager's online check
# leaves the host offline after every restart where that check times out.
After=network.target

[Service]
ExecStart=` + BinaryPath + ` hostd
Restart=always
RestartSec=2
KillMode=mixed
# The kernel's out-of-memory killer ends the agent's work before the daemon.
OOMScoreAdjust=-900
TimeoutStopSec=15

[Install]
WantedBy=multi-user.target
`
}

// StartHost runs rookeryd on a host that just joined, with the binary in
// place.
func StartHost(ctx context.Context, sys System) error {
	if sys == nil {
		sys = Exec{}
	}
	if err := placeBinary(); err != nil {
		return err
	}
	// box is rookery under another name, for programs on the host.
	if _, err := os.Lstat(BoxPath); os.IsNotExist(err) {
		if err := os.Symlink(BinaryPath, BoxPath); err != nil {
			return err
		}
	}
	i := &Installer{sys: sys}
	if _, err := writeIfChanged(filepath.Join(UnitDir, HostdUnit), []byte(hostdUnit()), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", HostdUnit}, {"restart", HostdUnit}} {
		if _, err := i.run(ctx, "systemctl", args...); err != nil {
			return fmt.Errorf("systemctl %s: %w (journalctl -u %s)", args[0], err, HostdUnit)
		}
	}
	return nil
}

// placeBinary copies this binary to BinaryPath, unless it is there.
func placeBinary() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if fileHash(self) == fileHash(BinaryPath) {
		return nil
	}
	b, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	return config.WriteFile(BinaryPath, b, 0o755)
}
