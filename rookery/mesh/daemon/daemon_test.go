package daemon_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/slackhq/nebula"
	"github.com/slackhq/nebula/overlay"

	"github.com/aiviarium/rookery/rookery/internal/race"
	"github.com/aiviarium/rookery/rookery/mesh/daemon"
	"github.com/aiviarium/rookery/rookery/mesh/meshnet"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/mesh/usnet"
)

func TestReloadsTheBlocklist(t *testing.T) {
	race.SkipNebula(t)
	m := meshtest.New(t)
	dir := t.TempDir()
	_, files := m.Identity(m.Online, "web.mesh.internal", meshtest.ControlAddr.Next().Next(), []string{nebcfg.GroupHost})
	for name, b := range map[string][]byte{"ca.crt": files.CA, "host.crt": files.Cert, "host.key": files.Key} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hostsPath := filepath.Join(dir, "hosts")
	if err := os.WriteFile(hostsPath, []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := m.Profile("host")
	p.Blocklist = "blocklist"
	p.HostsFile = hostsPath
	b, _ := json.Marshal(p)
	path := filepath.Join(dir, nebcfg.FileName)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	ready := make(chan *usnet.Service, 1)
	done := make(chan error, 1)
	go func() {
		done <- daemon.Run(ctx, path, daemon.Options{Poll: 50 * time.Millisecond, Device: overlay.NewUserDeviceFromConfig, Log: slog.New(slog.DiscardHandler),
			Start: func(c *nebula.Control) error {
				svc, err := usnet.New(c)
				if err == nil {
					ready <- svc
				}
				return err
			}})
	}()
	var svc *usnet.Service
	select {
	case svc = <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(20 * time.Second):
		t.Fatal("the daemon did not start within 20 s")
	}
	eventually(t, "the names in the hosts file", func() bool {
		h, _ := os.ReadFile(hostsPath)
		return strings.Contains(string(h), "10.42.0.1\thub.mesh.internal")
	})
	echo(t, m.Control, meshtest.HubPort)
	hub := meshtest.ControlAddr.String() + ":7443"
	tunnel := func() bool { return reach(svc, hub) == nil }
	eventually(t, "the hub over the mesh", tunnel)

	// Blocking the control host's certificate drops the tunnel, and a new
	// one is refused.
	crt, _ := pki.ParseCertificate(m.ControlFiles.Cert)
	if err := os.WriteFile(filepath.Join(dir, "blocklist"), nebcfg.FormatBlocklist([]string{pki.Fingerprint(crt)}), 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the hub is out of reach", func() bool { return !tunnel() })
	time.Sleep(time.Second)
	if tunnel() {
		t.Fatal("a tunnel to a blocked certificate")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon did not stop")
	}
}

func echo(t *testing.T, n *meshnet.Net, port int) {
	ln, err := n.Listen(port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
}

func reach(s *usnet.Service, addr string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c, err := s.DialContext(ctx, "tcp4", addr)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(time.Second))
	if _, err := c.Write([]byte("x")); err != nil {
		return err
	}
	_, err = io.ReadFull(c, make([]byte, 1))
	return err
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("not within 15 s: %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
