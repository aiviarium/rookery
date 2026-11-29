// Package daemon is `rookery mesh daemon`: Nebula as a library with a TUN
// device, run by the rookery-mesh unit on the control host and on hosts
// (plan section 6). It reads the profile and its files, reloads Nebula
// when they change or on SIGHUP (the blocklist arrives that way), keeps
// the mesh's names in /etc/hosts, and tells systemd when the device is up.
package daemon

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/slackhq/nebula"
	"github.com/slackhq/nebula/config"
	"github.com/slackhq/nebula/overlay"

	"github.com/aiviarium/rookery/rookery/mesh/hostsfile"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
)

// Options configure Run.
type Options struct {
	Log     *slog.Logger
	Version string
	// Poll is how often the files are checked for changes; 2 s by default.
	Poll time.Duration
	// Device makes the device; nil is a TUN device (tests pass Nebula's
	// user-space device).
	Device overlay.DeviceFactory
	// Start starts Nebula; nil is Control.Start. Tests start it through
	// a user-space network stack instead.
	Start func(*nebula.Control) error
}

// Run runs Nebula for the profile at path until ctx ends.
func Run(ctx context.Context, path string, o Options) error {
	log := o.Log
	if log == nil {
		log = slog.Default()
	}
	if o.Poll == 0 {
		o.Poll = 2 * time.Second
	}
	dir := filepath.Dir(path)
	p, err := nebcfg.Load(path)
	if err != nil {
		return err
	}
	yml, digest, err := render(p, dir)
	if err != nil {
		return err
	}
	cfg := config.NewC(log)
	if err := cfg.LoadString(yml); err != nil {
		return fmt.Errorf("nebula's configuration: %w", err)
	}
	ctl, err := nebula.Main(cfg, false, o.Version, log, o.Device)
	if err != nil {
		return fmt.Errorf("start nebula: %w", err)
	}
	start := o.Start
	if start == nil {
		start = (*nebula.Control).Start
	}
	if err := start(ctl); err != nil {
		return fmt.Errorf("start nebula: %w", err)
	}
	defer ctl.Stop()
	hosts(p, log)
	log.Info("the mesh is up", "profile", path, "role", p.Role)
	notify("READY=1")
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	t := time.NewTicker(o.Poll)
	defer t.Stop()
	for {
		force := false
		select {
		case <-ctx.Done():
			notify("STOPPING=1")
			return nil
		case <-hup:
			force = true
		case <-t.C:
		}
		np, err := nebcfg.Load(path)
		if err != nil {
			log.Error("cannot read the profile; keeping the running one", "err", err)
			continue
		}
		y, d, err := render(np, dir)
		if err != nil {
			log.Error("cannot read the mesh's files; keeping the running configuration", "err", err)
			continue
		}
		if d == digest && !force {
			continue
		}
		r := cfg.ReloadConfigString(y)
		if r.Err != nil {
			log.Error("nebula refused the new configuration; keeping the running one", "err", r.Err)
			continue
		}
		digest, p = d, np
		hosts(p, log)
		log.Info("reloaded the mesh's configuration", "partial", r.Failed)
	}
}

// render reads the files and renders them, with a digest of all of it.
func render(p *nebcfg.Profile, dir string) (string, [32]byte, error) {
	f, err := p.Read(dir)
	if err != nil {
		return "", [32]byte{}, err
	}
	y, err := p.Render(f)
	if err != nil {
		return "", [32]byte{}, err
	}
	return y, sha256.Sum256([]byte(y)), nil
}

func hosts(p *nebcfg.Profile, log *slog.Logger) {
	if p.HostsFile == "" {
		return
	}
	if ch, err := hostsfile.Update(p.HostsFile, p.Names); err != nil {
		log.Error("cannot write the mesh's names", "file", p.HostsFile, "err", err)
	} else if ch {
		log.Info("wrote the mesh's names", "file", p.HostsFile)
	}
}

// notify tells systemd (sd_notify), when it is listening.
func notify(state string) {
	sock := os.Getenv("NOTIFY_SOCKET")
	if sock == "" {
		return
	}
	if sock[0] == '@' {
		sock = "\x00" + sock[1:]
	}
	c, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		return
	}
	defer c.Close()
	_ = c.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = c.Write([]byte(state))
}

// ErrNoTUN says the machine cannot make a TUN device.
var ErrNoTUN = errors.New("there is no /dev/net/tun; in a container, pass the device through (Incus: a unix-char device for /dev/net/tun)")

// CheckTUN reports whether a TUN device can be opened.
func CheckTUN() error {
	f, err := os.OpenFile("/dev/net/tun", os.O_RDWR, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrNoTUN
		}
		return fmt.Errorf("/dev/net/tun: %w", err)
	}
	return f.Close()
}
