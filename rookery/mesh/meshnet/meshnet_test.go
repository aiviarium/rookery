package meshnet_test

import (
	"context"
	"fmt"
	"io"
	"net/netip"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/internal/race"
	"github.com/aiviarium/rookery/rookery/mesh/meshnet"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
)

// echo serves TCP echo on the overlay at port.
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

// reach reports whether from can echo through addr within limit.
func reach(from *meshnet.Net, addr string, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c, err := from.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(limit))
	if _, err := c.Write([]byte("ping")); err != nil {
		return err
	}
	b := make([]byte, 4)
	if _, err := io.ReadFull(c, b); err != nil {
		return err
	}
	if string(b) != "ping" {
		return fmt.Errorf("echoed %q", b)
	}
	return nil
}

func TestFirewallAndRevocation(t *testing.T) {
	race.SkipNebula(t)
	m := meshtest.New(t)
	echo(t, m.Control, meshtest.HubPort)
	echo(t, m.Control, 22)
	host := m.Member("host", m.Online, "web.mesh.internal", netip.MustParseAddr("10.42.1.1"), nebcfg.GroupHost)
	hub := fmt.Sprintf("%s:%d", nebcfg.HubName, meshtest.HubPort)

	start := time.Now()
	if err := reach(host, hub, 10*time.Second); err != nil {
		t.Fatalf("a host does not reach the hub by name: %v", err)
	}
	t.Logf("first dial through the lighthouse: %v", time.Since(start).Round(time.Millisecond))
	if err := reach(host, meshtest.ControlAddr.String()+":22", time.Second); err == nil {
		t.Fatal("a host reaches the control host's SSH; only ops may")
	}
	ops := m.Member("ops", m.Offline, "ops-ada", netip.MustParseAddr("10.42.0.20"), nebcfg.GroupOps)
	if err := reach(ops, meshtest.ControlAddr.String()+":22", 10*time.Second); err != nil {
		t.Fatalf("ops does not reach SSH: %v", err)
	}

	// Someone with the online CA's key makes a hub certificate. It names
	// the real CA, but no peer takes it: the CA may not sign hub.
	kp, err := pki.NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	forged, err := m.Online.Forge(pki.Request{Name: "impostor", Network: netip.MustParsePrefix("10.42.0.9/16"),
		Groups: []string{nebcfg.GroupHub}, PublicKey: kp.Public, Life: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	imp := m.Start(m.Profile("control"), &nebcfg.Files{CA: m.CABundle(), Cert: pki.MustPEM(forged), Key: kp.PrivatePEM()})
	echo(t, imp, meshtest.HubPort)
	if err := reach(host, "10.42.0.9:7443", 2*time.Second); err == nil {
		t.Fatal("a host reaches an impostor hub from the online CA")
	}

	// Revoking the host on the control host drops it there.
	_, files := m.Identity(m.Online, "db.mesh.internal", netip.MustParseAddr("10.42.1.2"), []string{nebcfg.GroupHost})
	db := m.Start(m.Profile("host"), files)
	if err := reach(db, hub, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	crt, err := pki.ParseCertificate(files.Cert)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Control.Reload(nil, []string{pki.Fingerprint(crt)}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for reach(db, hub, time.Second) == nil {
		if time.Now().After(deadline) {
			t.Fatal("a revoked host still reaches the hub 10 s after the blocklist reloaded")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := reach(host, hub, 5*time.Second); err != nil {
		t.Fatalf("another host lost the hub: %v", err)
	}
}
