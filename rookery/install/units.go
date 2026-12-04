package install

import (
	"bytes"
	"context"
	"os"
	"path/filepath"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubserver"
)

func hubUnit() string {
	return `[Unit]
Description=Rookery hub (Sparrow)
After=network-online.target ` + MeshUnit + `
Wants=network-online.target ` + MeshUnit + `

[Service]
User=` + config.Account + `
Group=` + config.Account + `
ExecStart=` + BinaryPath + ` hub --config ` + config.ServerFile + `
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
After=network-online.target docker.service ` + HubUnit + `
Wants=network-online.target ` + HubUnit + `

[Service]
User=` + config.Account + `
Group=` + config.Account + `
ExecStart=` + BinaryPath + ` serve --config ` + config.ServerFile + `
Restart=always
RestartSec=2
RuntimeDirectory=rookery
RuntimeDirectoryMode=0755
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=` + config.MeshStateDir + ` ` + config.ServeDir(config.DataDir) + ` ` + hubserver.ModulesDir(config.HubDir(config.DataDir)) + ` ` + hubserver.WebBuildsDir(config.HubDir(config.DataDir)) + `

[Install]
WantedBy=multi-user.target
`
}

func (i *Installer) units(ctx context.Context) (string, error) {
	changed := false
	for _, u := range []struct{ name, text string }{{HubUnit, hubUnit()}, {ServeUnit, serveUnit()}} {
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
