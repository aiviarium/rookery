package install

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
)

// The host firewall (plan section 6): everything Rookery serves is on
// the overlay, so from outside only SSH and Nebula's port are open. It is
// applied with an automatic revert: unless `rookery server firewall
// confirm` comes in time, from a new SSH connection, the table goes away
// by itself, so a mistake cannot lock the owner out.
const (
	FirewallTable  = "rookery_fw"
	FirewallFile   = config.EtcDir + "/firewall.nft"
	FirewallUnit   = "rookery-firewall.service"
	FirewallRevert = "rookery-firewall-revert"
	// RevertAfter is how long an unconfirmed firewall stays.
	RevertAfter = 3 * time.Minute
)

// FirewallRules is the nft script: it replaces the table whole.
func FirewallRules(control string, sshPort int) string {
	return fmt.Sprintf(`# Written by rookery server install. Only SSH and Nebula from outside;
# the hub and the sign-in pages are on the mesh (nebula1).
table inet %[1]s
delete table inet %[1]s
table inet %[1]s {
	chain input {
		type filter hook input priority filter; policy drop;
		iif "lo" accept
		ct state established,related accept
		ct state invalid drop
		meta l4proto { icmp, ipv6-icmp } accept
		tcp dport %[3]d accept
		udp dport %[4]d accept
		udp sport { 67, 547 } udp dport { 68, 546 } accept
		iifname "nebula1" accept
		iifname "docker0" accept
		iifname "br-*" accept
	}
	chain forward {
		type filter hook forward priority filter - 1; policy accept;
		iifname "nebula1" accept
		iifname "docker0" accept
		iifname "br-*" accept
		# A port Docker publishes on the control host's overlay address
		# answers only from the overlay.
		ct original ip daddr %[2]s drop
	}
}
`, FirewallTable, control, sshPort, nebcfg.Port)
}

func firewallUnit() string {
	return `[Unit]
Description=Rookery host firewall (nftables)
After=network-pre.target
Before=network.target ` + MeshUnit + `

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f ` + FirewallFile + `
ExecStop=/usr/sbin/nft delete table inet ` + FirewallTable + `

[Install]
WantedBy=multi-user.target
`
}

func (i *Installer) firewall(ctx context.Context) (string, error) {
	if _, err := i.run(ctx, "sh", "-c", "command -v nft"); err != nil {
		if _, err := i.run(ctx, "apt-get", "install", "-y", "-q", "nftables"); err != nil {
			return "", fmt.Errorf("install nftables: %w", err)
		}
	}
	rules := FirewallRules(i.a.ControlAddress().String(), 22)
	fileChanged, err := writeIfChanged(FirewallFile, []byte(rules), 0o644)
	if err != nil {
		return "", err
	}
	_, loadedErr := i.run(ctx, "nft", "list", "table", "inet", FirewallTable)
	enabled, _ := i.run(ctx, "systemctl", "is-enabled", FirewallUnit)
	if !fileChanged && loadedErr == nil && enabled == "enabled" && !i.revertPending(ctx) {
		return "in place", nil
	}
	if err := i.armFirewall(ctx); err != nil {
		return "", err
	}
	if i.a.NoFirewallConfirm {
		return fmt.Sprintf("applied; it reverts in %v unless `rookery server firewall confirm` comes from a new SSH connection", RevertAfter), nil
	}
	if err := ConfirmFirewall(ctx, i.sys); err != nil {
		return "", err
	}
	return "applied and kept: only SSH and UDP " + strconv.Itoa(nebcfg.Port) + " from outside", nil
}

func (i *Installer) revertPending(ctx context.Context) bool {
	out, err := i.run(ctx, "systemctl", "is-active", FirewallRevert+".timer")
	return err == nil && out == "active"
}

// armFirewall loads the rules with a revert timer.
func (i *Installer) armFirewall(ctx context.Context) error {
	_, _ = i.run(ctx, "systemctl", "stop", FirewallRevert+".timer")
	_, _ = i.run(ctx, "systemctl", "reset-failed", FirewallRevert+".service")
	if _, err := i.run(ctx, "systemd-run", "--unit", FirewallRevert, "--on-active", strconv.Itoa(int(RevertAfter.Seconds())),
		"--description", "Revert Rookery's host firewall unless confirmed", "/usr/sbin/nft", "delete", "table", "inet", FirewallTable); err != nil {
		return fmt.Errorf("arm the firewall's revert: %w", err)
	}
	if _, err := i.run(ctx, "nft", "-f", FirewallFile); err != nil {
		_, _ = i.run(ctx, "systemctl", "stop", FirewallRevert+".timer")
		return fmt.Errorf("load the firewall: %w", err)
	}
	return nil
}

// ConfirmFirewall keeps the firewall: it stops the revert and loads the
// rules at boot.
func ConfirmFirewall(ctx context.Context, sys System) error {
	if sys == nil {
		sys = Exec{}
	}
	i := &Installer{sys: sys}
	if _, err := i.run(ctx, "nft", "list", "table", "inet", FirewallTable); err != nil {
		return fmt.Errorf("the firewall is not loaded (it may have reverted already); run `rookery server install` again: %w", err)
	}
	_, _ = i.run(ctx, "systemctl", "stop", FirewallRevert+".timer")
	p := filepath.Join(UnitDir, FirewallUnit)
	if cur, err := os.ReadFile(p); err != nil || !bytes.Equal(cur, []byte(firewallUnit())) {
		if err := config.WriteFile(p, []byte(firewallUnit()), 0o644); err != nil {
			return err
		}
		if _, err := i.run(ctx, "systemctl", "daemon-reload"); err != nil {
			return err
		}
	}
	if _, err := i.run(ctx, "systemctl", "enable", FirewallUnit); err != nil {
		return err
	}
	return nil
}

// RevertFirewall takes the firewall away and keeps it from loading at
// boot.
func RevertFirewall(ctx context.Context, sys System) error {
	if sys == nil {
		sys = Exec{}
	}
	i := &Installer{sys: sys}
	_, _ = i.run(ctx, "systemctl", "stop", FirewallRevert+".timer")
	_, _ = i.run(ctx, "systemctl", "disable", FirewallUnit)
	if _, err := i.run(ctx, "nft", "delete", "table", "inet", FirewallTable); err != nil && !strings.Contains(err.Error(), "No such file") {
		return err
	}
	return nil
}
