package install

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
)

// The host firewall: from outside only SSH, Nebula's port and the client
// edge are open. The edge is the hub's port (TCP and UDP) on the edge's
// address, and the TCP ports of rookery serve's sign-in and of Let's
// Encrypt's challenge there. A private install has no edge. It is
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

// The relay host's firewall: it is a public machine, so from outside only
// SSH, the web ports and the ports the relay serves are open.
const (
	RelayFirewallTable = "rookery-relay"
	RelayFirewallFile  = config.EtcDir + "/relay-firewall.nft"
	RelayFirewallUnit  = "rookery-relay-firewall.service"
)

// FirewallRules is the nft script: it replaces the table whole. control
// is the control host's overlay address on a server that keeps a mesh, ""
// without one: then Nebula's port and nebula1 are not let in. edge, if
// set, is the edge's address, where the hub's port is open, and edgeTCP
// are its further TCP ports.
// bridges, on a server that is a nest of its own, are the Incus bridges
// its machines are on (names may end in *): they get DHCP and DNS from
// the bridge's dnsmasq here. Everything else of theirs passes forward, and
// they reach the lighthouse on Nebula's port, which is open, and the hub
// over the mesh.
func FirewallRules(control string, sshPort int, edge string, hubPort int, edgeTCP []int, bridges []string) string {
	head := "# Written by rookery server install. Only SSH and Nebula from outside;\n# the hub and the sign-in are on the mesh (nebula1).\n"
	if control == "" {
		head = "# Written by rookery server install. Only SSH from outside.\n"
	}
	edgeRules := ""
	if edge != "" {
		fam := "ip"
		if ip, err := netip.ParseAddr(edge); err == nil && !ip.Unmap().Is4() {
			fam = "ip6"
		}
		head = "# Written by rookery server install. From outside: SSH, Nebula, and the\n# client edge at " + edge + " (the hub and the sign-in here).\n"
		if control == "" {
			head = "# Written by rookery server install. From outside: SSH and the edge at\n# " + edge + " (the hub and the sign-in here).\n"
		}
		edgeRules = fmt.Sprintf("\t\t%[1]s daddr %[2]s tcp dport %[3]d accept\n\t\t%[1]s daddr %[2]s udp dport %[3]d accept\n", fam, edge, hubPort)
		for _, p := range edgeTCP {
			edgeRules += fmt.Sprintf("\t\t%s daddr %s tcp dport %d accept\n", fam, edge, p)
		}
	}
	if control == "" {
		return head + fmt.Sprintf(`table inet %[1]s
delete table inet %[1]s
table inet %[1]s {
	chain input {
		type filter hook input priority filter; policy drop;
		iif "lo" accept
		ct state established,related accept
		ct state invalid drop
		meta l4proto { icmp, ipv6-icmp } accept
		tcp dport %[2]d accept
%[3]s		udp sport { 67, 547 } udp dport { 68, 546 } accept
%[4]s		iifname "docker0" accept
		iifname "br-*" accept
	}
	chain forward {
		type filter hook forward priority filter - 1; policy accept;
		iifname "docker0" accept
		iifname "br-*" accept
	}
}
`, FirewallTable, sshPort, edgeRules, guestRules(bridges))
	}
	guests := guestRules(bridges)
	return head + fmt.Sprintf(`table inet %[1]s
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
%[5]s		udp sport { 67, 547 } udp dport { 68, 546 } accept
%[6]s		iifname "nebula1" accept
		iifname "docker0" accept
		iifname "br-*" accept
	}
	chain forward {
		type filter hook forward priority filter - 1; policy accept;
		iifname "nebula1" accept
		iifname "docker0" accept
		iifname "br-*" accept
		# A port a container publishes on the control host's overlay
		# address answers only from the overlay.
		ct original ip daddr %[2]s drop
	}
}
`, FirewallTable, control, sshPort, nebcfg.Port, edgeRules, guests)
}

// RelayFirewallRules is the relay host's nft script: it replaces the table
// whole. From outside only SSH, the web ports, and the hub's and the link's
// ports, which the relay serves, are open.
func RelayFirewallRules(sshPort, hubPort, linkPort int) string {
	return fmt.Sprintf(`# Written by rookery relay install. From outside: SSH, 80 and 443, and the
# hub's and link's ports, which the relay serves.
table inet %[1]s
delete table inet %[1]s
table inet %[1]s {
	chain input {
		type filter hook input priority filter; policy drop;
		iif "lo" accept
		ct state established,related accept
		ct state invalid drop
		meta l4proto { icmp, ipv6-icmp } accept
		tcp dport %[2]d accept
		tcp dport 80 accept
		tcp dport 443 accept
		tcp dport %[3]d accept
		udp dport %[3]d accept
		tcp dport %[4]d accept
		udp dport %[4]d accept
		udp sport { 67, 547 } udp dport { 68, 546 } accept
	}
}
`, RelayFirewallTable, sshPort, hubPort, linkPort)
}

// guestRules let a nest's machines on bridges reach DHCP and DNS here.
func guestRules(bridges []string) string {
	guests := ""
	for _, b := range bridges {
		guests += fmt.Sprintf("\t\tiifname %[1]q udp dport { 53, 67, 547 } accept\n\t\tiifname %[1]q tcp dport 53 accept\n", b)
	}
	return guests
}

// incusBridges are the bridges a self-nest's machines may be on: Incus's
// default name, incusbr*, and every bridge Incus manages here.
func (i *Installer) incusBridges(ctx context.Context) []string {
	out := []string{"incusbr*"}
	csv, err := i.run(ctx, "incus", "network", "list", "--format", "csv")
	if err != nil {
		return out
	}
	return append(out, managedBridges(csv)...)
}

// managedBridges reads `incus network list --format csv`: NAME, TYPE,
// MANAGED first. A name incusbr* covers already is left out.
func managedBridges(csv string) []string {
	var out []string
	for _, l := range strings.Split(csv, "\n") {
		f := strings.Split(strings.TrimSpace(l), ",")
		if len(f) < 3 || f[1] != "bridge" || !strings.EqualFold(f[2], "YES") || strings.HasPrefix(f[0], "incusbr") {
			continue
		}
		if validHostName(f[0]) && !slices.Contains(out, f[0]) {
			out = append(out, f[0])
		}
	}
	return out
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

// relayFirewallUnit loads the relay host's firewall at boot. It has no mesh
// unit to run before: a relay keeps no overlay.
func relayFirewallUnit(file string) string {
	return `[Unit]
Description=Rookery relay host firewall (nftables)
After=network-pre.target
Before=network.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/sbin/nft -f ` + file + `
ExecStop=/usr/sbin/nft delete table inet ` + RelayFirewallTable + `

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
	n := i.a.Network()
	edge := n.Edge
	if n.EdgeOnMesh() || n.Relayed() {
		// A relay reaches it over nebula1, which the rules let in, or
		// over the link this server dials out.
		edge = ""
	}
	var bridges []string
	if i.nest() {
		bridges = i.incusBridges(ctx)
	}
	var edgeTCP []int
	if edge != "" {
		edgeTCP = i.edgeTCP()
	}
	if edge != "" && n.EdgeTLS == EdgeACME {
		edgeTCP = append(edgeTCP, 80)
	}
	rules := FirewallRules(n.Address, 22, edge, n.HubPort, edgeTCP, bridges)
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
	mesh := ""
	if n.Address != "" {
		mesh = ", UDP " + strconv.Itoa(nebcfg.Port)
	}
	if edge != "" {
		return "applied and kept: from outside only SSH" + mesh + " and the edge at " + n.Edge, nil
	}
	return "applied and kept: only SSH" + mesh + " from outside", nil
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
