//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The applied hosts start from the machine image's apply variant (make
// machine-images): what an apply installs is already there (ansible-core,
// the role's packages, Docker and Incus), so the apply checks more than it
// installs, which keeps the e2e short. It still runs every task, and
// Incus is set up by the apply itself.

// applyImage is the apply variant, by the name the Makefile gave it.
func applyImage() string { return machineImage() + "-apply" }

// hasApplyImage reports whether the image is there.
func hasApplyImage(t *testing.T) bool {
	_, err := run(t, 30*time.Second, nil, "incus", "image", "show", applyImage())
	return err == nil
}

// ensureApplyImage fails with what to run when the image is missing.
func ensureApplyImage(t *testing.T) {
	t.Helper()
	if !hasApplyImage(t) {
		t.Fatalf("the Incus image %s is missing: run `make machine-images` first (a few minutes, once)", applyImage())
	}
}

// ensureBridge makes the e2e's bridge when it is not there.
func ensureBridge(t *testing.T) {
	if _, err := run(t, 30*time.Second, nil, "incus", "network", "show", bridge); err != nil {
		incus(t, "network", "create", bridge, "ipv4.address="+subnet+".1/24", "ipv4.nat=false", "ipv6.address=none")
	}
	if _, err := run(t, 30*time.Second, nil, "incus", "image", "show", image); err != nil {
		incus(t, "image", "copy", "images:ubuntu/24.04", "local:", "--alias", image)
	}
}

// proxyEnv is the environment of the boxes' applies: HTTPS through the
// test proxy (the bridge has no NAT), for the features that download.
var proxyEnv = "Environment=https_proxy=http://127.0.0.1:3142 no_proxy=localhost,127.0.0.1,.sslip.io," + subnet + ".0/24"

// edgeNames is the hosts-file line that gives the edge's hub and sign-in
// names to a container, which has no DNS of its own here.
func edgeNames() string { return address + " hub." + sslip + " id." + sslip }

// startBox starts a container from the apply image on the bridge at
// addr, with nesting for Docker and Incus in it, a TUN device, apt
// through the host's proxy and the edge's names, and waits for it to boot.
func startBox(t *testing.T, name, addr string, port int) {
	t.Helper()
	if err := bootBox(t, name, addr, port); err != nil {
		t.Fatal(err)
	}
}

// bootBox is startBox without t.Fatal, for a goroutine.
func bootBox(t *testing.T, name, addr string, port int) error {
	netplan := fmt.Sprintf("network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: false\n      dhcp6: false\n      addresses: [%s/24]\n      routes: [{to: default, via: %s.1}]\n", addr, subnet)
	f := filepath.Join(t.TempDir(), "netplan.yaml")
	if err := os.WriteFile(f, []byte(netplan), 0o600); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"init", applyImage(), name, "-n", bridge, "-c", "security.nesting=true", "-c", "security.syscalls.intercept.mknod=true", "-c", "security.syscalls.intercept.setxattr=true"},
		{"file", "push", "--mode", "0600", f, name + "/etc/netplan/10-lxc.yaml"},
		{"config", "device", "add", name, "tun", "unix-char", "source=/dev/net/tun", "path=/dev/net/tun"},
		{"start", name},
		// On every address of the box: the machines in a nest use it too.
		{"config", "device", "add", name, "aptproxy", "proxy", "bind=container", "listen=tcp:0.0.0.0:3142", fmt.Sprintf("connect=tcp:127.0.0.1:%d", port)},
	} {
		if _, err := run(t, 2*time.Minute, nil, "incus", args...); err != nil {
			return err
		}
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		out, _ := run(t, 10*time.Second, nil, "incus", "exec", name, "--", "sh", "-c", "systemctl is-system-running; ip -4 -br addr show eth0")
		if (strings.Contains(out, "running") || strings.Contains(out, "degraded")) && strings.Contains(out, addr) {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not boot with %s within 2 min: %s", name, addr, out)
		}
		time.Sleep(time.Second)
	}
	if o, err := run(t, 30*time.Second, nil, "incus", "exec", name, "--", "sh", "-c",
		`echo 'Acquire::http::Proxy "http://127.0.0.1:3142";' > /etc/apt/apt.conf.d/01rk-proxy; id agent >/dev/null 2>&1 || useradd -m -s /bin/bash agent
echo '`+edgeNames()+`' >> /etc/hosts
mkdir -p /etc/systemd/system/rookeryd.service.d
printf '[Service]\n%s\n' "`+proxyEnv+`" > /etc/systemd/system/rookeryd.service.d/rk-proxy.conf`); err != nil {
		return fmt.Errorf("%s: %v %s", name, err, o)
	}
	return nil
}
