//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestServerNest is a Rookery on one machine (make e2e-nest): `rookery
// server install root@ADDRESS --nest` makes the server a nest of its own,
// whose rookeryd runs beside the hub on the server's own Nebula. The
// server is a container from the apply image, so Docker and Incus are
// there before the install, as on a server that had them. Its Incus makes
// a container machine, which gets its address from the bridge through the
// server's firewall, reaches the lighthouse at the server's own address
// and joins. The server's services stay healthy throughout, an apply
// again does not restart Docker, and a plain install again keeps the
// nest.
func TestServerNest(t *testing.T) {
	start := time.Now()
	ensureApplyImage(t)
	var bin, imgs string
	timed(t, "build and images", func() { bin, imgs = build(t), imagesFile(t) })
	timed(t, "the server, from the apply image", func() { freshFrom(t, applyImage()) })
	var key, knownHosts string
	timed(t, "openssh-server and a key", func() { key, knownHosts = sshInto(t) })
	images := exportMachineImages(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	si := installSignedIn(t, ctx, bin, imgs, key, knownHosts, "--private", "--edge-address", address, "--nest", "--nest-name", container)
	if out := si.stderr.String(); !strings.Contains(out, "enrolled as "+container+", applied (job ") {
		t.Fatalf("the install did not make the server a nest:\n%s", out)
	}
	healthy := func(when string) {
		t.Helper()
		o, err := inside(t, time.Minute, "rookery server status")
		if err != nil || !strings.Contains(o, "rookeryd.service") {
			t.Fatalf("server status %s: %v\n%s\n%s", when, err, o, journal(t, container))
		}
	}
	healthy("after the install")
	// When Docker and Rookery's containers started.
	started := func() string {
		o, err := inside(t, 30*time.Second, "systemctl show -p ActiveEnterTimestampMonotonic --value docker; docker inspect -f '{{.Name}} {{.State.StartedAt}}' rookery-postgres rookery-zitadel rookery-login rookery-proxy")
		if err != nil {
			t.Fatalf("%v %s", err, o)
		}
		return o
	}
	before := started()

	var hosts []struct{ Name, Type, State, Facet string }
	if err := json.Unmarshal([]byte(rkMust(t, ctx, "host", "list", "--json")), &hosts); err != nil {
		t.Fatal(err)
	}
	var self string
	for _, h := range hosts {
		if h.Name == container {
			if h.Type != "nest" || h.State != "online" {
				t.Fatalf("the server's host: %+v", h)
			}
			self = h.Facet
		}
	}
	if self == "" {
		t.Fatalf("the server is no host: %+v", hosts)
	}

	// Its engines' provisioners, on the server's own node.
	var provs []provJSON
	deadline := time.Now().Add(time.Minute)
	for {
		if err := json.Unmarshal([]byte(rkMust(t, ctx, "provisioner", "list", "--json")), &provs); err != nil {
			t.Fatal(err)
		}
		if len(provs) >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Second)
	}
	types := map[string]provJSON{}
	for _, p := range provs {
		if strings.HasPrefix(p.Facet, self+".prov.") {
			types[p.Type] = p
		}
	}
	ct := types["incus/container"]
	if ct.Facet == "" || types["docker/container"].Facet == "" {
		t.Fatalf("the server's provisioners: %+v", provs)
	}

	// The firewall lets the bridge's DHCP and DNS in, and nothing else of it.
	if o, err := inside(t, 10*time.Second, "nft list table inet rookery_fw"); err != nil || !strings.Contains(o, `iifname "incusbr*" udp dport { 53, 67, 547 } accept`) {
		t.Fatalf("the firewall: %v\n%s", err, o)
	}

	// An apply again changes nothing that runs: Docker and Rookery's
	// containers keep running from when they started.
	timed(t, "apply the server again", func() { rkMust(t, ctx, "apply", container) })
	if after := started(); after != before {
		t.Fatalf("the apply restarted Docker or a container:\nbefore %s\nafter  %s", before, after)
	}
	healthy("after the apply")

	timed(t, "the machine images into the server", func() {
		select {
		case f := <-images:
			loadMachineImages(t, container, f)
		case <-ctx.Done():
			t.Fatal("the machine images were not exported in time")
		}
	})
	m := prefix + "-mct"
	timed(t, "machine create on the server", func() {
		rkMust(t, ctx, "machine", "create", m, "--provisioner", ct.Facet, "--type", "managed", "image="+machineImage())
	})
	if out := rkMust(t, ctx, "host", "status", m, "--json"); !strings.Contains(out, m) {
		t.Fatalf("%s's status:\n%s", m, out)
	}
	// Its address came from the bridge's DHCP, through the firewall.
	if out := rkMust(t, ctx, "exec", m, "--", "sh", "-c", "ip -4 -br addr show eth0; systemctl is-active rookeryd"); !strings.Contains(out, "10.77.0.") || !strings.Contains(out, "active") {
		t.Fatalf("%s: %s", m, out)
	}
	healthy("with a machine")
	if after := started(); after != before {
		t.Fatalf("the machine restarted Docker or a container:\nbefore %s\nafter  %s", before, after)
	}
	timed(t, "machine delete", func() { rkMust(t, ctx, "machine", "delete", m) })

	// The install again from the server's shell, without --nest: the
	// server stays a nest, its rookeryd online.
	timed(t, "the install again, without --nest", func() {
		o, err := inside(t, 3*time.Minute, "/root/.rookery-install/rookery server install --yes --private --address "+address+" --admin-email "+adminMail+
			" --offline-ca /root/.rookery-install/offline-ca.crt --control-cert /root/.rookery-install/control.crt --no-firewall-confirm --no-invite --images /root/.rookery-install/images.tar --sparrow /root/.rookery-install/sparrow 2>&1")
		if err != nil || !strings.Contains(o, container+", online") {
			t.Fatalf("%v\n%s", err, o)
		}
		if c, err := inside(t, 30*time.Second, "rookery server firewall confirm"); err != nil {
			t.Fatalf("firewall confirm: %v\n%s", err, c)
		}
	})
	healthy("after the install again")
	if out := rkMust(t, ctx, "host", "status", container); !strings.Contains(out, "nest") {
		t.Fatalf("the server's host after the install again:\n%s", out)
	}
	t.Logf("end to end: %.1f s", time.Since(start).Seconds())
}
