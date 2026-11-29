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

// Phase 4's hosts start from an image with what an apply installs
// already there: ansible-core, the role's packages, Docker and Incus. The
// apply then checks more than it installs, which keeps the e2e short; it
// still runs every task, and Incus is set up by the apply itself. The
// image is made once (make apply-image) and kept, like images.tar.

const (
	applyImage = "rk4-ubuntu-2404-apply"
	// applyImageVersion changes when what goes into the image does.
	applyImageVersion = "1"
)

// applyPackages are what the image holds besides Ubuntu.
var applyPackages = []string{
	"ansible-core",
	// The role's base and workstation packages (roles/rookery/defaults).
	"sudo", "ca-certificates", "curl", "gnupg", "locales", "tzdata", "git", "jq", "rsync", "unzip", "xz-utils", "zstd",
	"iproute2", "unattended-upgrades", "python3", "openssh-client", "ripgrep", "fd-find", "zip", "wget", "python3-venv",
	"python3-pip", "build-essential", "pkg-config",
	// docker/engine and incus/server.
	"docker.io", "docker-buildx", "docker-compose-v2", "incus",
}

// hasApplyImage reports whether the image is there at this version.
func hasApplyImage(t *testing.T) bool {
	out, err := run(t, 30*time.Second, nil, "incus", "image", "show", applyImage)
	return err == nil && strings.Contains(out, "rookery.apply-image: \""+applyImageVersion+"\"") ||
		err == nil && strings.Contains(out, "rookery.apply-image: '"+applyImageVersion+"'") ||
		err == nil && strings.Contains(out, "rookery.apply-image: "+applyImageVersion+"\n")
}

// ensureApplyImage fails with what to run when the image is missing.
func ensureApplyImage(t *testing.T) {
	t.Helper()
	if !hasApplyImage(t) {
		t.Fatalf("the Incus image %s (version %s) is missing: run `make apply-image` first (a few minutes, once)", applyImage, applyImageVersion)
	}
}

// TestApplyImage makes the image: a container from Ubuntu's image, the
// packages through the apt proxy, then published.
func TestApplyImage(t *testing.T) {
	if hasApplyImage(t) {
		t.Logf("%s is there", applyImage)
		return
	}
	const box = "rk4-image"
	port := aptProxy(t)
	ensureBridge(t)
	_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", box)
	t.Cleanup(func() { _, _ = run(t, time.Minute, nil, "incus", "delete", "--force", box) })
	startBox(t, box, subnet+".40", port, false)
	script := "set -e; apt-get update -q; DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends " +
		strings.Join(applyPackages, " ") + " >/root/apply-image.log 2>&1 || { tail -30 /root/apply-image.log; exit 1; }; " +
		"systemctl disable docker.service docker.socket >/dev/null 2>&1 || true; rm -f /etc/apt/apt.conf.d/01rk-proxy; apt-get clean"
	timed(t, "the image's packages", func() {
		if o, err := run(t, 8*time.Minute, nil, "incus", "exec", box, "--", "sh", "-c", script); err != nil {
			t.Fatalf("%v\n%s", err, o)
		}
	})
	must(t, 2*time.Minute, "incus", "stop", box)
	_, _ = run(t, time.Minute, nil, "incus", "image", "delete", applyImage)
	timed(t, "publish the image", func() {
		must(t, 5*time.Minute, "incus", "publish", box, "--alias", applyImage, "rookery.apply-image="+applyImageVersion,
			"description=Ubuntu 24.04 with what a Rookery apply installs (phase 4's e2e)")
	})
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

// startBox starts a container on the bridge at addr, with a TUN device
// and apt through the host's proxy, from the apply image when fromApply
// (with nesting, for Docker and Incus in it), and waits for it to boot.
// proxyEnv is the environment of the boxes' applies: HTTPS through the
// test proxy (the bridge has no NAT), for the features that download.
const proxyEnv = "Environment=https_proxy=http://127.0.0.1:3142 no_proxy=localhost,127.0.0.1,.mesh.internal,10.42.0.0/16"

func startBox(t *testing.T, name, addr string, port int, fromApply bool) {
	t.Helper()
	if err := bootBox(t, name, addr, port, fromApply); err != nil {
		t.Fatal(err)
	}
}

// bootBox is startBox without t.Fatal, for a goroutine.
func bootBox(t *testing.T, name, addr string, port int, fromApply bool) error {
	img, cfg := image, []string{}
	if fromApply {
		img = applyImage
		cfg = []string{"-c", "security.nesting=true", "-c", "security.syscalls.intercept.mknod=true", "-c", "security.syscalls.intercept.setxattr=true"}
	}
	netplan := fmt.Sprintf("network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: false\n      dhcp6: false\n      addresses: [%s/24]\n      routes: [{to: default, via: %s.1}]\n", addr, subnet)
	f := filepath.Join(t.TempDir(), "netplan.yaml")
	if err := os.WriteFile(f, []byte(netplan), 0o600); err != nil {
		return err
	}
	for _, args := range [][]string{
		append([]string{"init", img, name, "-n", bridge}, cfg...),
		{"file", "push", "--mode", "0600", f, name + "/etc/netplan/10-lxc.yaml"},
		{"config", "device", "add", name, "tun", "unix-char", "source=/dev/net/tun", "path=/dev/net/tun"},
		{"start", name},
		// On every address of the box: phase 5a's machines in a node use
		// it too.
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
mkdir -p /etc/systemd/system/rookeryd.service.d
printf '[Service]\n%s\n' "`+proxyEnv+`" > /etc/systemd/system/rookeryd.service.d/rk-proxy.conf`); err != nil {
		return fmt.Errorf("%s: %v %s", name, err, o)
	}
	return nil
}
