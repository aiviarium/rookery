package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostd"
)

func hubUnit() string {
	return `[Unit]
Description=Rookery hub (Sparrow)
After=network-online.target ` + MeshUnit + `
Wants=network-online.target ` + MeshUnit + `

[Service]
User=` + config.Account + `
Group=` + config.Account + `
ExecStartPre=` + BinaryPath + ` hub-config --config ` + config.ServerFile + `
ExecStart=` + SparrowPath + ` hub -config ` + filepath.Join(config.HubDir(config.DataDir), config.SparrowConfigFile) + ` -addr-file ` + filepath.Join(config.HubDir(config.DataDir), config.AddrsFile) + `
Restart=always
RestartSec=2
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=` + config.HubDir(config.DataDir) + `

[Install]
WantedBy=multi-user.target
`
}

func serveUnit() string {
	return `[Unit]
Description=Rookery (rookery serve, node rookery)
After=network-online.target ` + HubUnit + `
Wants=network-online.target ` + HubUnit + `

[Service]
User=` + config.Account + `
Group=` + config.Account + `
ExecStart=` + BinaryPath + ` serve --config ` + config.ServerFile + `
Restart=always
RestartSec=2
RuntimeDirectory=rookery
RuntimeDirectoryMode=0755
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
# The mesh's state exists only on a server still on the mesh; "-" lets
# systemd skip it when it's missing.
ReadWritePaths=-` + config.MeshStateDir + ` ` + config.ServeDir(config.DataDir) + ` ` + config.ModulesDir(config.HubDir(config.DataDir)) + ` ` + config.UpgradeRequestDir + ` ` + config.WebBuildsDir(config.HubDir(config.DataDir)) + ` ` + acmeDir() + `

[Install]
WantedBy=multi-user.target
`
}

func (i *Installer) units(ctx context.Context) (string, error) {
	changed := false
	for _, u := range []struct{ name, text string }{{HubUnit, hubUnit()}, {ServeUnit, serveUnit()}, {UpgradeUnit, upgradeUnit()}, {UpgradePath, upgradePath()}} {
		p := filepath.Join(UnitDir, u.name)
		if cur, err := os.ReadFile(p); err == nil && bytes.Equal(cur, []byte(u.text)) {
			continue
		}
		if err := config.WriteFile(p, []byte(u.text), 0o644); err != nil {
			return "", err
		}
		changed = true
	}
	if changed {
		if _, err := i.run(ctx, "systemctl", "daemon-reload"); err != nil {
			return "", err
		}
	}
	if _, err := i.run(ctx, "systemctl", "enable", HubUnit, ServeUnit); err != nil {
		return "", err
	}
	if _, err := i.run(ctx, "systemctl", "enable", "--now", UpgradePath); err != nil {
		return "", err
	}
	if changed || i.binaryChanged || i.unitsChanged {
		if _, err := i.run(ctx, "systemctl", "restart", HubUnit, ServeUnit); err != nil {
			return "", err
		}
		return "started", nil
	}
	if _, err := i.run(ctx, "systemctl", "start", HubUnit, ServeUnit); err != nil {
		return "", err
	}
	return "running", nil
}

// The upgrade of the server: rookery serve runs as the rookery account
// and cannot replace the program, so it asks for an upgrade by putting a
// request in a directory that only it and root enter, and root's
// rookery-upgrade.path starts rookery-upgrade.service, which does it.
const (
	UpgradeUnit = "rookery-upgrade.service"
	UpgradePath = "rookery-upgrade.path"
	// UpgradeRequestFile is the request's name in config.UpgradeRequestDir.
	UpgradeRequestFile = "request.json"
)

func upgradeUnit() string {
	return `[Unit]
Description=Upgrade Rookery to the release rookery serve asked for
After=network-online.target

[Service]
Type=oneshot
ExecStart=` + BinaryPath + ` server upgrade-apply
TimeoutStartSec=30min
`
}

func upgradePath() string {
	return `[Unit]
Description=Upgrade Rookery when rookery serve asks

[Path]
PathExists=` + config.UpgradeRequestDir + `/` + UpgradeRequestFile + `
Unit=` + UpgradeUnit + `

[Install]
WantedBy=multi-user.target
`
}

// oldBunPath is where releases before plugin API 1.6 installed Bun, which
// ran plugin code on the server.
const oldBunPath = "/usr/lib/rookery/bun"

// Refresh brings the files that go with the program in step with it
// after an upgrade replaced it, for the program that was just put in
// place: the units and the hub's sparrow program. It also removes the
// Bun that releases before 1.6 installed for plugin code. It restarts
// nothing.
func Refresh(ctx context.Context, sys System, out io.Writer) error {
	if sys == nil {
		sys = Exec{}
	}
	if out == nil {
		out = io.Discard
	}
	i := &Installer{sys: sys, out: out}
	units := []struct{ name, text string }{{HubUnit, hubUnit()}, {ServeUnit, serveUnit()}, {UpgradeUnit, upgradeUnit()}, {UpgradePath, upgradePath()}}
	// A server that is a nest of its own runs rookeryd too.
	if _, err := os.Stat(hostd.IdentityFile); err == nil {
		units = append(units, struct{ name, text string }{HostdUnit, hostdUnit()})
	}
	changed := false
	for _, u := range units {
		c, err := writeIfChanged(filepath.Join(UnitDir, u.name), []byte(u.text), 0o644)
		if err != nil {
			return err
		}
		if c {
			fmt.Fprintf(out, "the unit %s is new\n", u.name)
		}
		changed = changed || c
	}
	if err := i.upgradeDirs(); err != nil {
		return err
	}
	if changed {
		if _, err := i.run(ctx, "systemctl", "daemon-reload"); err != nil {
			return err
		}
	}
	if _, err := i.run(ctx, "systemctl", "enable", "--now", UpgradePath); err != nil {
		return err
	}
	if err := os.Remove(oldBunPath); err == nil {
		fmt.Fprintf(out, "removed %s, which no plugin uses now\n", oldBunPath)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	detail, err := i.sparrowStep(ctx)
	if err != nil {
		return fmt.Errorf("sparrow: %w", err)
	}
	fmt.Fprintf(out, "sparrow: %s\n", detail)
	return nil
}

// upgradeDirs makes the directories a release adds to a server: the
// upgrade's (root's, and the one where rookery serve asks) and the web
// builds'. The install and the refresh after an upgrade both make them.
func (i *Installer) upgradeDirs() error {
	uid, gid, err := i.ids()
	if err != nil {
		return err
	}
	for _, d := range []struct {
		path     string
		mode     os.FileMode
		uid, gid int
	}{{config.UpgradeDir, 0o755, 0, 0}, {config.UpgradeRequestDir, 0o750, uid, gid},
		{config.WebBuildsDir(config.HubDir(config.DataDir)), 0o750, uid, gid}} {
		if _, err := ensureDir(d.path, d.mode, d.uid, d.gid); err != nil {
			return err
		}
	}
	return nil
}
