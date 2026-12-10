package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/relay"
)

// The relay's machine: its account, folder, unit and the program it runs,
// which its updates replace.
const (
	RelayAccount = "rookery-relay"
	RelayDir     = "/var/lib/rookery-relay"
	RelayUnit    = "rookery-relay.service"
	RelayProgram = RelayDir + "/rookery"
	// RelayConfigFile keeps the relay's address and ports.
	RelayConfigFile = RelayDir + "/config.json"
)

// The server's side: its link to the relay, which runs as the rookery
// account apart from rookery serve, so the edge stays up while serve
// restarts.
const (
	RelayLinkUnit = "rookery-relay-link.service"
	// RelayBind is the local address the edge's listeners are on when a
	// relay carries the edge: no public listener, and the firewall lets
	// in only SSH.
	RelayBind = "127.0.0.2"
)

// RelayConfig is what `rookery relay serve` reads.
type RelayConfig struct {
	Address  string `json:"address"`
	LinkPort int    `json:"linkPort,omitempty"`
	HubPort  int    `json:"hubPort,omitempty"`
}

// ReadRelayConfig reads the relay's config.
func ReadRelayConfig(path string) (RelayConfig, error) {
	var c RelayConfig
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

func relayUnit() string {
	return `[Unit]
Description=Rookery relay: forwards a server's edge ports to it
After=network-online.target
Wants=network-online.target

[Service]
User=` + RelayAccount + `
ExecStart=` + RelayProgram + ` relay serve --dir ` + RelayDir + `
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
ReadWritePaths=` + RelayDir + `
PrivateTmp=yes
Restart=always
RestartSec=1

[Install]
WantedBy=multi-user.target
`
}

// relayFirewall writes the relay host's firewall rules and unit and starts
// it. file and unitDir are the install's paths, taken as arguments so a test
// can keep them in a temporary directory.
func (i *Installer) relayFirewall(ctx context.Context, c RelayConfig, file, unitDir string) error {
	if _, err := i.run(ctx, "sh", "-c", "command -v nft"); err != nil {
		if _, err := i.run(ctx, "apt-get", "install", "-y", "-q", "nftables"); err != nil {
			return fmt.Errorf("install nftables: %w", err)
		}
	}
	hub, link := c.HubPort, c.LinkPort
	if hub == 0 {
		hub = 7443 // relay.Options's default
	}
	if link == 0 {
		link = relay.DefaultLinkPort
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if _, err := writeIfChanged(file, []byte(RelayFirewallRules(22, hub, link)), 0o644); err != nil {
		return err
	}
	if _, err := writeIfChanged(filepath.Join(unitDir, RelayFirewallUnit), []byte(relayFirewallUnit(file)), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", RelayFirewallUnit}, {"restart", RelayFirewallUnit}} {
		if _, err := i.run(ctx, "systemctl", args...); err != nil {
			return fmt.Errorf("systemctl %s: %w (journalctl -u %s)", args[0], err, RelayFirewallUnit)
		}
	}
	return nil
}

// RelayInstall installs the relay on this machine as a service that
// starts at boot, and answers its relay link with a fresh pairing token.
// The relay's key is made here and stays here.
func RelayInstall(ctx context.Context, sys System, c RelayConfig, version string) (relay.Link, error) {
	if sys == nil {
		sys = Exec{}
	}
	i := &Installer{sys: sys}
	if os.Geteuid() != 0 {
		return relay.Link{}, errors.New("installing a relay needs root: run it with sudo")
	}
	// An address given may be a private one, which only clients on its
	// network reach (rookery.network.relay.relay_address).
	if c.Address == "" {
		if c.Address = DefaultAddress(); !GloballyRoutable(c.Address) {
			return relay.Link{}, fmt.Errorf("%s is not a public address: pass --address with the address of this machine that clients reach", c.Address)
		}
	}
	if _, err := user.Lookup(RelayAccount); err != nil {
		if _, err := i.run(ctx, "useradd", "--system", "--home-dir", RelayDir, "--no-create-home", "--shell", "/usr/sbin/nologin", "--user-group", RelayAccount); err != nil {
			return relay.Link{}, err
		}
	}
	u, err := user.Lookup(RelayAccount)
	if err != nil {
		return relay.Link{}, err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	if _, err := ensureDir(RelayDir, 0o700, uid, gid); err != nil {
		return relay.Link{}, err
	}
	self, err := os.Executable()
	if err != nil {
		return relay.Link{}, err
	}
	if fileHash(self) != fileHash(RelayProgram) {
		b, err := os.ReadFile(self)
		if err != nil {
			return relay.Link{}, err
		}
		if err := config.WriteFile(RelayProgram, b, 0o755); err != nil {
			return relay.Link{}, err
		}
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := config.WriteFile(RelayConfigFile, append(b, '\n'), 0o644); err != nil {
		return relay.Link{}, err
	}
	link, err := RelayToken(RelayDir, version)
	if err != nil {
		return relay.Link{}, err
	}
	if _, err := writeIfChanged(filepath.Join(UnitDir, RelayUnit), []byte(relayUnit()), 0o644); err != nil {
		return relay.Link{}, err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", RelayUnit}, {"restart", RelayUnit}} {
		if _, err := i.run(ctx, "systemctl", args...); err != nil {
			return relay.Link{}, fmt.Errorf("systemctl %s: %w (journalctl -u %s)", args[0], err, RelayUnit)
		}
	}
	if err := i.relayFirewall(ctx, c, RelayFirewallFile, UnitDir); err != nil {
		return relay.Link{}, err
	}
	return link, nil
}

// RelayToken makes a fresh pairing token for the relay whose folder is
// dir, answering its relay link. Run as root, it leaves the relay's files
// its account's: the key stays readable by it only.
func RelayToken(dir, version string) (relay.Link, error) {
	c, err := ReadRelayConfig(filepath.Join(dir, "config.json"))
	if err != nil {
		return relay.Link{}, fmt.Errorf("the relay's config: %w (is this the relay's machine? rookery relay install sets one up)", err)
	}
	r, err := relay.New(relay.Options{Dir: dir, Address: c.Address, LinkPort: c.LinkPort, HubPort: c.HubPort, Version: version})
	if err != nil {
		return relay.Link{}, err
	}
	link, err := r.NewLink()
	if err != nil {
		return relay.Link{}, err
	}
	if os.Geteuid() == 0 {
		u, err := user.Lookup(RelayAccount)
		if err != nil {
			return relay.Link{}, err
		}
		uid, _ := strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		if err := filepath.Walk(dir, func(p string, _ os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			return os.Lchown(p, uid, gid)
		}); err != nil {
			return relay.Link{}, err
		}
	}
	return link, nil
}

// RelayInstallRemote copies this program to a relay's machine over SSH
// and runs the local install there, answering the relay link it printed.
// The relay's address is --address, or the SSH target's first globally
// routable address: a raw target may be a name or a private address that
// clients cannot reach.
func RelayInstallRemote(ctx context.Context, o RemoteOptions, c RelayConfig) (relay.Link, error) {
	if c.Address == "" {
		addr, err := relayTargetAddress(ctx, o.Target)
		if err != nil {
			return relay.Link{}, err
		}
		c.Address = addr
	}
	bin := o.Binary
	if bin == "" {
		var err error
		if bin, err = os.Executable(); err != nil {
			return relay.Link{}, err
		}
	}
	remote := RemoteDir + "/rookery"
	if _, err := o.ssh(ctx, sshTimeout, nil, nil, "test \"$(id -u)\" = 0"); err != nil {
		return relay.Link{}, fmt.Errorf("%w; installing a relay needs root on its machine (ssh root@ADDRESS)", err)
	}
	if _, err := o.upload(ctx, bin, remote, 0o755); err != nil {
		return relay.Link{}, err
	}
	args := []string{remote, "relay", "install", "--address", c.Address}
	if c.LinkPort != 0 {
		args = append(args, "--link-port", strconv.Itoa(c.LinkPort))
	}
	if c.HubPort != 0 {
		args = append(args, "--hub-port", strconv.Itoa(c.HubPort))
	}
	var q []string
	for _, a := range args {
		q = append(q, shellQuote(a))
	}
	out, err := o.ssh(ctx, installTimeout, nil, nil, strings.Join(q, " "))
	if err != nil {
		return relay.Link{}, fmt.Errorf("the relay's install failed: %w", err)
	}
	for _, l := range strings.Fields(string(out)) {
		if strings.HasPrefix(l, relay.LinkPrefix) {
			return relay.ParseLink(l)
		}
	}
	return relay.Link{}, errors.New("the relay's install printed no relay link")
}

// lookupHost resolves an SSH target's host name; tests replace it.
var lookupHost = net.DefaultResolver.LookupHost

// relayTargetAddress is the first globally routable address of an SSH
// target's host.
func relayTargetAddress(ctx context.Context, target string) (string, error) {
	host := target
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	host = strings.Trim(host, "[]")
	ips, err := lookupHost(ctx, host)
	if err != nil {
		return "", fmt.Errorf("cannot resolve %q for the relay's address: %w; pass --address with the relay's public address", host, err)
	}
	for _, ip := range ips {
		if GloballyRoutable(ip) {
			return ip, nil
		}
	}
	return "", fmt.Errorf("%q has no globally routable address; pass --address with the relay's public address", host)
}

// relayLinkUnit runs the server's link to its relay as the rookery
// account. It runs before server.json is written on a first install, so
// it takes the hub's port as a flag.
func relayLinkUnit(hubPort int) string {
	return `[Unit]
Description=Rookery server's link to its relay
After=network-online.target
Wants=network-online.target

[Service]
User=` + config.Account + `
ExecStart=` + BinaryPath + ` relay link --hub-port ` + strconv.Itoa(hubPort) + `
NoNewPrivileges=yes
Restart=always
RestartSec=1

[Install]
WantedBy=multi-user.target
`
}

// relayStep pairs the server with its relay when given the relay's link,
// keeping what the pairing gave in config.RelayFile, then runs the link
// unit and waits until the link is up.
func (i *Installer) relayStep(ctx context.Context) (string, error) {
	uid, gid, err := i.ids()
	if err != nil {
		return "", err
	}
	did := ""
	if i.a.RelayLink != "" {
		l, err := relay.ParseLink(i.a.RelayLink)
		if err != nil {
			return "", err
		}
		p, err := relay.Pair(ctx, l)
		if err != nil {
			return "", err
		}
		if err := WritePaired(p, uid, gid); err != nil {
			return "", err
		}
		did = "paired, "
	} else if _, err := os.Stat(config.RelayFile); err != nil {
		return "", fmt.Errorf("this server is not paired with its relay (%s): pass --relay with the relay's link on standard input", config.RelayFile)
	}
	if _, err := writeIfChanged(filepath.Join(UnitDir, RelayLinkUnit), []byte(relayLinkUnit(i.a.HubPort)), 0o644); err != nil {
		return "", err
	}
	status := config.RelayStatusFile(config.DataDir)
	_ = os.Remove(status)
	for _, args := range [][]string{{"daemon-reload"}, {"enable", RelayLinkUnit}, {"restart", RelayLinkUnit}} {
		if _, err := i.run(ctx, "systemctl", args...); err != nil {
			return "", fmt.Errorf("systemctl %s: %w (journalctl -u %s)", args[0], err, RelayLinkUnit)
		}
	}
	// Let's Encrypt reaches the edge through the link, so it is up
	// before rookery serve and the hub ask for certificates.
	deadline := time.Now().Add(60 * time.Second)
	last := "no status yet"
	for {
		if st, err := relay.ReadStatus(status); err == nil {
			if st.Up {
				return did + "linked over " + st.Transport, nil
			}
			if st.Error != "" {
				last = st.Error
			}
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("the link to the relay is not up after a minute: %s (journalctl -u %s)", last, RelayLinkUnit)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// WritePaired keeps a pairing in config.RelayFile, which only the rookery
// account reads: it holds the relay credential, and backups include it.
func WritePaired(p relay.Paired, uid, gid int) error {
	b, _ := json.MarshalIndent(p, "", "  ")
	if err := config.WriteFile(config.RelayFile, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Chown(config.RelayFile, uid, gid)
}

// ReadPaired reads the server's pairing with its relay.
func ReadPaired(path string) (relay.Paired, error) {
	var p relay.Paired
	b, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("%s: %w", path, err)
	}
	if p.Credential == "" || p.Pin == "" {
		return p, fmt.Errorf("%s holds no pairing", path)
	}
	return p, nil
}

// relayLinked says the server runs a link to a relay.
func relayLinked() bool {
	_, err := os.Stat(filepath.Join(UnitDir, RelayLinkUnit))
	return err == nil
}

// ServerUnits are the server's units an upgrade or a restore restarts, in
// order: the hub, rookery serve, and the link to its relay when it has
// one, so that the link runs the new program and offers it to the relay.
func ServerUnits() []string {
	u := []string{HubUnit, ServeUnit}
	if relayLinked() {
		u = append(u, RelayLinkUnit)
	}
	return u
}

// noRelayStep stops the link to a relay on a server whose edge is no
// longer relayed, and forgets the pairing.
func (i *Installer) noRelayStep(ctx context.Context) (string, error) {
	if _, err := i.run(ctx, "systemctl", "disable", "--now", RelayLinkUnit); err != nil {
		return "", err
	}
	for _, f := range []string{filepath.Join(UnitDir, RelayLinkUnit), config.RelayFile, config.RelayStatusFile(config.DataDir)} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	if _, err := i.run(ctx, "systemctl", "daemon-reload"); err != nil {
		return "", err
	}
	return "stopped and removed", nil
}
