package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"

	"github.com/slackhq/nebula/cert"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/mesh/daemon"
	"github.com/aiviarium/rookery/rookery/mesh/hostsfile"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
)

// The mesh on the control host.
const (
	MeshUnit       = "rookery-mesh.service"
	DefaultOverlay = "10.42.0.0/16"
	OnlineCALife   = 365 * 24 * time.Hour
	OfflineCALife  = 10 * 365 * 24 * time.Hour
	InfraCertLife  = 365 * 24 * time.Hour
	dockerDropIn   = "/etc/systemd/system/docker.service.d/10-rookery-mesh.conf"
	// OfflineCAKeyFile holds the offline CA's key with --single only.
	OfflineCAKeyFile = "mesh-offline-ca.key"
)

// Files in the mesh's directory.
var (
	meshCADir       = filepath.Dir(config.MeshOnlineCert)
	meshOnlineCert  = config.MeshOnlineCert
	meshOfflineCert = config.MeshOfflineCert
	// meshOnlineKey is where rookery serve finds the online CA's key to
	// import; it removes the file once the key is in the database.
	meshOnlineKey    = filepath.Join(config.ServeDir(config.DataDir), config.MeshOnlineKeyFile)
	meshBundle       = filepath.Join(config.MeshDir, "ca.crt")
	meshHostCert     = filepath.Join(config.MeshDir, "host.crt")
	meshHostKey      = filepath.Join(config.MeshDir, "host.key")
	meshProfile      = filepath.Join(config.MeshDir, nebcfg.FileName)
	meshControlNames = []string{nebcfg.GroupHub, nebcfg.GroupRookery, nebcfg.GroupLighthouse}
)

// Overlay is the overlay network.
func (a *Answers) overlay() netip.Prefix {
	p, err := netip.ParsePrefix(a.Overlay)
	if err != nil {
		return netip.MustParsePrefix(DefaultOverlay)
	}
	return p.Masked()
}

// ControlAddress is the control host's overlay address: the overlay's
// first.
func (a *Answers) ControlAddress() netip.Addr { return a.overlay().Addr().Next() }

// ControlRequest is the control host's certificate for its key.
func ControlRequest(overlay netip.Prefix, pub []byte) pki.Request {
	return pki.Request{Name: nebcfg.HubName, Network: netip.PrefixFrom(overlay.Masked().Addr().Next(), overlay.Bits()),
		Groups: meshControlNames, PublicKey: pub, Life: InfraCertLife}
}

// NewOfflineCA makes the offline CA for an overlay.
func NewOfflineCA(overlay netip.Prefix) (*pki.CA, error) {
	return pki.NewCA("rookery-offline", nebcfg.OfflineGroups, []netip.Prefix{overlay.Masked()}, OfflineCALife)
}

// EnsureHostKey keeps the control host's Nebula key, making it once, and
// returns its public key as PEM. `rookery mesh keygen` runs it on the
// server for an install from another machine.
func EnsureHostKey(path string) ([]byte, bool, error) {
	if b, err := os.ReadFile(path); err == nil {
		kp, err := pki.ParsePrivateKey(b)
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", path, err)
		}
		return kp.PublicPEM(), false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false, err
	}
	kp, err := pki.NewKeyPair()
	if err != nil {
		return nil, false, err
	}
	if err := config.WriteFile(path, kp.PrivatePEM(), 0o600); err != nil {
		return nil, false, err
	}
	return kp.PublicPEM(), true, nil
}

// HostKeyPath is the control host's Nebula key.
func HostKeyPath() string { return meshHostKey }

func writeIfChanged(path string, b []byte, mode os.FileMode) (bool, error) {
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, b) {
		return false, os.Chmod(path, mode)
	}
	return true, config.WriteFile(path, b, mode)
}

// OfflineCAKeyPath is where a single-machine install keeps the offline
// CA's key.
func OfflineCAKeyPath(dataDir string) string {
	return filepath.Join(config.SecretsDir(dataDir), OfflineCAKeyFile)
}

// ShareOfflineCAKey lets the rookery account read the offline CA's key,
// which `server backup` runs as: with --single the key is on the machine
// already, and rookery serve builds the backups. Docker mode's services
// run as root, so there the key stays root's alone.
func ShareOfflineCAKey(dataDir string) error {
	path := OfflineCAKeyPath(dataDir)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	g, err := user.LookupGroup(config.Account)
	if err != nil {
		return nil // no rookery group here: root alone reads it, as in a container
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return err
	}
	if err := os.Chown(path, 0, gid); err != nil {
		return err
	}
	return os.Chmod(path, 0o640)
}

// offlineKey is the offline CA's key when this install holds it: with
// --single, or with --offline-ca-out on its first run.
func (i *Installer) offlineKey(ca cert.Certificate) (*pki.CA, error) {
	var path string
	switch {
	case i.a.Single:
		path = secretPath(OfflineCAKeyFile)
	case i.a.OfflineCAOut != "":
		path = i.a.OfflineCAOut + ".key"
	default:
		return nil, nil
	}
	k, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return pki.ParseCA(pki.MustPEM(ca), k)
}

// meshFiles makes the mesh's files without touching the Linux host: its
// CAs, the control host's key and certificate, and the profile. Docker
// mode's mesh container mounts them, and the setup makes them in the
// project's state volume.
func (i *Installer) meshFiles(ctx context.Context) ([]string, error) {
	overlay := i.a.overlay()
	ctl := i.a.ControlAddress()
	uid, gid, err := i.ids()
	if err != nil {
		return nil, err
	}
	var did []string
	if _, err := ensureDir(config.MeshDir, 0o755, 0, 0); err != nil {
		return nil, err
	}
	if _, err := ensureDir(meshCADir, 0o755, 0, 0); err != nil {
		return nil, err
	}
	if _, err := ensureDir(config.MeshStateDir, 0o755, uid, gid); err != nil {
		return nil, err
	}

	// The online CA: Rookery's. Its key is left for rookery serve, which
	// imports it into the database, sealed, and removes the file.
	if _, err := os.Stat(meshOnlineCert); errors.Is(err, os.ErrNotExist) {
		ca, err := pki.NewCA("rookery-online", nebcfg.OnlineGroups, []netip.Prefix{overlay}, OnlineCALife)
		if err != nil {
			return nil, err
		}
		if err := config.WriteFile(meshOnlineKey, ca.KeyPEM(), 0o600); err != nil {
			return nil, err
		}
		if err := os.Chown(meshOnlineKey, uid, gid); err != nil {
			return nil, err
		}
		if err := config.WriteFile(meshOnlineCert, ca.CertPEM(), 0o644); err != nil {
			return nil, err
		}
		did = append(did, "the online CA")
	}

	// The offline CA's certificate. Its key is the owner's.
	if _, err := os.Stat(meshOfflineCert); errors.Is(err, os.ErrNotExist) {
		var pemBytes []byte
		switch {
		case i.a.OfflineCA != "":
			if pemBytes, err = os.ReadFile(i.a.OfflineCA); err != nil {
				return nil, fmt.Errorf("--offline-ca: %w", err)
			}
			if _, err := pki.ParseCA(pemBytes, nil); err != nil {
				return nil, fmt.Errorf("--offline-ca: %w", err)
			}
		case i.a.Single || i.a.OfflineCAOut != "":
			ca, err := NewOfflineCA(overlay)
			if err != nil {
				return nil, err
			}
			keyPath := secretPath(OfflineCAKeyFile)
			if !i.a.Single {
				keyPath = i.a.OfflineCAOut + ".key"
				if err := config.WriteFile(i.a.OfflineCAOut+".crt", ca.CertPEM(), 0o644); err != nil {
					return nil, err
				}
			}
			if err := config.WriteFile(keyPath, ca.KeyPEM(), 0o600); err != nil {
				return nil, err
			}
			pemBytes = ca.CertPEM()
		default:
			return nil, errors.New("there is no offline CA; pass --single, --offline-ca-out PATH, or install from your own machine with `rookery server install root@ADDRESS`")
		}
		if err := config.WriteFile(meshOfflineCert, pemBytes, 0o644); err != nil {
			return nil, err
		}
		did = append(did, "the offline CA's certificate")
	} else if i.a.OfflineCA != "" {
		have, _ := os.ReadFile(meshOfflineCert)
		got, err := os.ReadFile(i.a.OfflineCA)
		if err != nil {
			return nil, fmt.Errorf("--offline-ca: %w", err)
		}
		if !bytes.Equal(bytes.TrimSpace(have), bytes.TrimSpace(got)) {
			return nil, fmt.Errorf("this server trusts another offline CA (%s); remove %s to start the mesh over", meshOfflineCert, config.MeshDir)
		}
	}
	// The single-machine key is the rookery account's to read as well,
	// so that a backup can take it along. Docker mode's services are root.
	if i.a.Single && !i.o.InsideDocker {
		if err := ShareOfflineCAKey(config.DataDir); err != nil {
			return nil, err
		}
	}
	online, err := pki.LoadCA(meshOnlineCert, "")
	if err != nil {
		return nil, err
	}
	offline, err := pki.LoadCA(meshOfflineCert, "")
	if err != nil {
		return nil, err
	}
	bundle := pki.Bundle(online.Cert, offline.Cert)
	if ch, err := writeIfChanged(meshBundle, bundle, 0o644); err != nil {
		return nil, err
	} else if ch {
		i.meshChanged = true
	}

	// The control host's key and certificate, from the offline CA.
	pubPEM, madeKey, err := EnsureHostKey(meshHostKey)
	if err != nil {
		return nil, err
	}
	if madeKey {
		did = append(did, "the control host's key")
	}
	pub, _ := pki.ParsePublicKey(pubPEM)
	if !controlCertOK(meshHostCert, pub, offline.Cert, ctl) {
		var crt []byte
		switch {
		case i.a.ControlCert != "":
			if crt, err = os.ReadFile(i.a.ControlCert); err != nil {
				return nil, fmt.Errorf("--control-cert: %w", err)
			}
			if err := config.WriteFile(meshHostCert+".new", crt, 0o644); err != nil {
				return nil, err
			}
			if !controlCertOK(meshHostCert+".new", pub, offline.Cert, ctl) {
				_ = os.Remove(meshHostCert + ".new")
				return nil, fmt.Errorf("--control-cert is not the control host's: it must be for %s's key, at %s, from the offline CA", meshHostKey, ctl)
			}
			_ = os.Remove(meshHostCert + ".new")
		default:
			ca, err := i.offlineKey(offline.Cert)
			if err != nil {
				return nil, err
			}
			if ca == nil {
				return nil, errors.New("the control host's certificate is missing or ends within 30 days, and the offline CA's key is not here; run `rookery server install root@ADDRESS` from the machine that holds it")
			}
			c, err := ca.Sign(ControlRequest(overlay, pub))
			if err != nil {
				return nil, err
			}
			crt = pki.MustPEM(c)
		}
		if err := config.WriteFile(meshHostCert, crt, 0o644); err != nil {
			return nil, err
		}
		i.meshChanged = true
		did = append(did, "the control host's certificate")
	}

	// The profile the mesh container runs.
	p := i.controlProfile()
	b, _ := jsonIndent(p)
	if ch, err := writeIfChanged(meshProfile, b, 0o644); err != nil {
		return nil, err
	} else if ch {
		i.meshChanged = true
	}
	return did, nil
}

// meshFilesStep is the Docker setup's files stage for the mesh.
func (i *Installer) meshFilesStep(ctx context.Context) (string, error) {
	did, err := i.meshFiles(ctx)
	if err != nil {
		return "", err
	}
	if len(did) == 0 {
		return "exist", nil
	}
	return "made " + joinAnd(did), nil
}

func (i *Installer) meshStep(ctx context.Context) (string, error) {
	ctl := i.a.ControlAddress()
	did, err := i.meshFiles(ctx)
	if err != nil {
		return "", err
	}
	// The unit.
	p := i.controlProfile()
	unitChanged, err := writeIfChanged(filepath.Join(UnitDir, MeshUnit), []byte(meshUnit()), 0o644)
	if err != nil {
		return "", err
	}
	dropChanged, err := i.dockerDropIn()
	if err != nil {
		return "", err
	}
	if unitChanged || dropChanged {
		if _, err := i.run(ctx, "systemctl", "daemon-reload"); err != nil {
			return "", err
		}
	}
	if _, err := i.run(ctx, "systemctl", "enable", MeshUnit); err != nil {
		return "", err
	}
	verb := "start"
	if unitChanged || i.binaryChanged || i.meshChanged {
		verb = "restart"
	}
	if _, err := i.run(ctx, "systemctl", verb, MeshUnit); err != nil {
		return "", fmt.Errorf("%w; see journalctl -u %s", err, MeshUnit)
	}
	if err := poll(ctx, "the overlay address "+ctl.String(), ReadyTimeout, 200*time.Millisecond, func(context.Context) error {
		if !localAddress(ctl.String()) {
			return errors.New("not on an interface yet")
		}
		return nil
	}); err != nil {
		return "", fmt.Errorf("%w; see journalctl -u %s", err, MeshUnit)
	}
	// The daemon keeps /etc/hosts too; this run needs the names now.
	if _, err := hostsfile.Update(hostsfile.Path, p.Names); err != nil {
		return "", err
	}
	if len(did) == 0 {
		return fmt.Sprintf("up at %s", ctl), nil
	}
	return fmt.Sprintf("made %s; up at %s", joinAnd(did), ctl), nil
}

func joinAnd(s []string) string {
	switch len(s) {
	case 0:
		return ""
	case 1:
		return s[0]
	}
	out := ""
	for i, x := range s {
		switch {
		case i == 0:
			out = x
		case i == len(s)-1:
			out += " and " + x
		default:
			out += ", " + x
		}
	}
	return out
}

func controlCertOK(path string, pub []byte, offline cert.Certificate, ctl netip.Addr) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	c, err := pki.ParseCertificate(b)
	if err != nil {
		return false
	}
	if err := pki.Verify(c, []cert.Certificate{offline}, nil, time.Now()); err != nil {
		return false
	}
	if !bytes.Equal(c.PublicKey(), pub) || len(c.Networks()) != 1 || c.Networks()[0].Addr() != ctl {
		return false
	}
	return time.Until(c.NotAfter()) > 30*24*time.Hour
}

// controlProfile is the control host's mesh.json: the lighthouse and
// relay, with the lighthouse's DNS on the overlay address.
//
// Its names, which the daemon keeps in /etc/hosts, include the edge's: on
// the server, the hub and the identity provider are reached at the
// control host's own overlay address, never through the edge's DNS (which
// may point at a proxy such as Cloudflare's).
func (i *Installer) controlProfile() *nebcfg.Profile {
	ctl := i.a.ControlAddress().String()
	names := map[string]string{nebcfg.HubName: ctl, nebcfg.IdentityName: ctl}
	fw := nebcfg.Policy(nebcfg.RoleControl, i.a.HubPort)
	if n := i.a.Network(); n.Edge != "" {
		names[n.HubName], names[n.IdentityName] = ctl, ctl
		if n.Relay != "" {
			fw.Inbound = append(fw.Inbound, nebcfg.RelayRules(n.Relay)...)
		}
	}
	return &nebcfg.Profile{Role: nebcfg.RoleControl, CA: "ca.crt", Cert: "host.crt", Key: "host.key", Blocklist: config.BlocklistFile,
		Lighthouse: true, DNS: net.JoinHostPort(ctl, "53"), Listen: "0.0.0.0:" + strconv.Itoa(nebcfg.Port),
		Names: names, Firewall: fw,
		HostsFile: hostsfile.Path}
}

func meshUnit() string {
	return `[Unit]
Description=Rookery mesh (Nebula)
After=network-online.target
Wants=network-online.target
Before=docker.service ` + HubUnit + `

[Service]
Type=notify
NotifyAccess=main
ExecStart=` + BinaryPath + ` mesh daemon --config ` + meshProfile + `
ExecReload=/bin/kill -HUP $MAINPID
Restart=always
RestartSec=2
TimeoutStartSec=60

[Install]
WantedBy=multi-user.target
`
}

// dockerDropIn starts Docker after the mesh, so a container published on
// the overlay address finds it.
func (i *Installer) dockerDropIn() (bool, error) {
	if err := os.MkdirAll(filepath.Dir(dockerDropIn), 0o755); err != nil {
		return false, err
	}
	return writeIfChanged(dockerDropIn, []byte("[Unit]\nAfter="+MeshUnit+"\nWants="+MeshUnit+"\n"), 0o644)
}

// serverMesh is server.json's mesh.
func (i *Installer) serverMesh() *config.ServerMesh {
	n := i.a.Network()
	return &config.ServerMesh{Network: i.a.overlay().String(),
		Lighthouses:   []config.MeshLighthouse{{Overlay: i.a.ControlAddress().String(), Public: []string{net.JoinHostPort(n.Public, strconv.Itoa(nebcfg.Port))}}},
		HubPort:       i.a.HubPort,
		BlocklistFile: config.BlocklistFile, TLSCAFile: config.CAFile}
}

// StartMeshUnit runs system Nebula on a person's machine that joined
// with `rookery mesh join --system`: the rookery-mesh unit, from this
// binary installed as BinaryPath.
func StartMeshUnit(ctx context.Context, sys System) error {
	if sys == nil {
		sys = Exec{}
	}
	i := &Installer{sys: sys}
	if err := daemon.CheckTUN(); err != nil {
		return err
	}
	if err := placeBinary(); err != nil {
		return err
	}
	if _, err := writeIfChanged(filepath.Join(UnitDir, MeshUnit), []byte(meshUnit()), 0o644); err != nil {
		return err
	}
	if _, err := i.run(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if _, err := i.run(ctx, "systemctl", "enable", MeshUnit); err != nil {
		return err
	}
	if _, err := i.run(ctx, "systemctl", "restart", MeshUnit); err != nil {
		return fmt.Errorf("start %s: %w (journalctl -u %s)", MeshUnit, err, MeshUnit)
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
	for _, p := range []string{filepath.Join(UnitDir, MeshUnit), dockerDropIn, meshOnlineKey, OfflineCAKeyPath(config.DataDir)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, d := range []string{config.MeshDir, config.MeshStateDir} {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	if _, err := hostsfile.Update(hostsfile.Path, nil); err != nil {
		return err
	}
	_, err := i.run(ctx, "systemctl", "daemon-reload")
	return err
}
