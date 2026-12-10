//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// TestInVM runs the e2e inside an Incus VM (make e2e-vm), so that the whole
// system is in one VM as on a machine of its own: the server, its hosts and
// nests and their machines, a relay and a single machine. The VM gets Incus
// and Docker of its own, this machine's images and a test binary built
// here, and runs the tests ROOKERY_E2E_VM_RUN names: the install, the relay
// and the single machine unless it says otherwise. Nothing of Rookery runs
// on this machine. The VM's only way out is this test's proxy, through a
// container beside it, as for the e2e's containers.
func TestInVM(t *testing.T) {
	start := time.Now()
	vm, gw, br := prefix+"-vm", prefix+"-vmgw", prefix+"vbr0"
	vsub := envOr("ROOKERY_E2E_VM_SUBNET", "10.77.36")
	gwAddr, vmAddr := vsub+".2", vsub+".10"
	tests := envOr("ROOKERY_E2E_VM_RUN", "TestInstallOverSSH|TestServerRelay|TestSingleMachine")
	ensureApplyImage(t)
	vmImage := machineImage() + "-vm"
	if _, err := run(t, 30*time.Second, nil, "incus", "image", "show", vmImage); err != nil {
		t.Fatalf("the Incus VM image %s is missing: run make machine-images first", vmImage)
	}

	dir := t.TempDir()
	var bin string
	timed(t, "build", func() {
		bin = build(t)
		sparrowBinary(t, bin)
		cmd := exec.Command("go", "test", "-c", "-tags", "e2e", "-o", filepath.Join(dir, "e2e.test"), ".")
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build the e2e: %v\n%s", err, out)
		}
	})

	clean := func() {
		for _, n := range []string{vm, gw} {
			_, _ = run(t, 2*time.Minute, nil, "incus", "delete", "--force", n)
		}
		_, _ = run(t, time.Minute, nil, "incus", "network", "delete", br)
	}
	clean()
	if !keep() {
		t.Cleanup(clean)
	}
	timed(t, "the VM and its way out", func() {
		incus(t, "network", "create", br, "ipv4.address="+vsub+".1/24", "ipv4.nat=false", "ipv6.address=none")
		// The gateway is a container, as a VM takes no proxy device that
		// reaches out of it: it carries the proxy onto the VM's bridge.
		incus(t, "init", image, gw, "-n", br)
		push(t, gw, "/etc/netplan/10-lxc.yaml", netplan(gwAddr, vsub))
		incus(t, "start", gw)
		incus(t, "config", "device", "add", gw, "proxy", "proxy", "bind=container", "listen=tcp:0.0.0.0:3142", fmt.Sprintf("connect=tcp:127.0.0.1:%d", aptProxy(t)))
		cpus := max(4, runtime.NumCPU()/2)
		incus(t, "init", vmImage, vm, "--vm", "-n", br, "-c", fmt.Sprintf("limits.cpu=%d", cpus), "-c", "limits.memory=16GiB",
			"-c", "cloud-init.network-config="+netplan(vmAddr, vsub), "-d", "root,size=80GiB")
		incus(t, "start", vm)
		deadline := time.Now().Add(3 * time.Minute)
		for {
			out, _ := run(t, 15*time.Second, nil, "incus", "exec", vm, "--", "sh", "-c", "cloud-init status --wait >/dev/null 2>&1; ip -4 -br addr")
			if strings.Contains(out, vmAddr) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the VM did not boot with %s within 3 min: %s", vmAddr, out)
			}
			time.Sleep(2 * time.Second)
		}
	})
	in := func(timeout time.Duration, script string) {
		t.Helper()
		if o, err := run(t, timeout, nil, "incus", "exec", vm, "--", "sh", "-c", script); err != nil {
			t.Fatalf("in the VM: %v\n%s", err, o)
		}
	}
	timed(t, "Incus and Docker in the VM", func() {
		// The e2e's edges, by the names a CLI in the VM looks up, which
		// has no DNS.
		hosts := ""
		for _, a := range []string{subnet + ".10", subnet + ".30"} {
			s := strings.ReplaceAll(a, ".", "-") + ".sslip.io"
			hosts += a + " hub." + s + " id." + s + "\n"
		}
		push(t, vm, "/etc/hosts.rk", hosts)
		// Incus from its upstream packages, as CI installs it: the
		// distribution's is too old to run today's Docker in a container
		// (runc's sysctl writes), and has no VM driver.
		proxy := "http://" + gwAddr + ":3142"
		in(10*time.Minute, `set -e
cat /etc/hosts.rk >> /etc/hosts
printf 'Acquire::http::Proxy "%s";\nAcquire::https::Proxy "%s";\n' `+proxy+` `+proxy+` > /etc/apt/apt.conf.d/01rk-proxy
apt-get update -q >/root/apt.log 2>&1 || { tail -20 /root/apt.log; exit 1; }
DEBIAN_FRONTEND=noninteractive apt-get install -y -q curl ca-certificates >>/root/apt.log 2>&1 || { tail -20 /root/apt.log; exit 1; }
mkdir -p /etc/apt/keyrings
curl -fsSL --proxy `+proxy+` https://pkgs.zabbly.com/key.asc -o /etc/apt/keyrings/zabbly.asc
. /etc/os-release
printf 'Enabled: yes\nTypes: deb\nURIs: https://pkgs.zabbly.com/incus/stable\nSuites: %s\nComponents: main\nArchitectures: amd64\nSigned-By: /etc/apt/keyrings/zabbly.asc\n' "$VERSION_CODENAME" > /etc/apt/sources.list.d/zabbly-incus-stable.sources
apt-get update -q >/root/apt.log 2>&1 || { tail -20 /root/apt.log; exit 1; }
DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends incus qemu-system-x86 ovmf docker.io >>/root/apt.log 2>&1 || { tail -20 /root/apt.log; exit 1; }
incus admin init --minimal`)
	})
	timed(t, "the images into the VM", func() {
		for _, img := range []string{image, machineImage(), applyImage(), vmImage} {
			d := filepath.Join(dir, img)
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
			must(t, 5*time.Minute, "incus", "image", "export", img, d+"/")
			files, _ := filepath.Glob(filepath.Join(d, "*"))
			// The metadata first, when the image is split.
			sort.Slice(files, func(i, j int) bool { return strings.HasPrefix(filepath.Base(files[i]), "meta-") })
			var args []string
			for _, f := range files {
				incus(t, "file", "push", f, vm+"/root/")
				args = append(args, "/root/"+filepath.Base(f))
			}
			in(5*time.Minute, "incus image import "+strings.Join(args, " ")+" --alias "+img+" && rm -f "+strings.Join(args, " "))
			_ = os.RemoveAll(d)
		}
		tar := filepath.Join(dir, "machine.docker.tar")
		must(t, 5*time.Minute, "docker", "save", "-o", tar, machineImage()+":latest")
		incus(t, "file", "push", tar, vm+"/root/machine.docker.tar")
		in(5*time.Minute, "docker load -q -i /root/machine.docker.tar && rm -f /root/machine.docker.tar")
		for _, f := range []string{filepath.Join(dir, "e2e.test"), bin, filepath.Join(filepath.Dir(bin), "sparrow")} {
			incus(t, "file", "push", "--create-dirs", "--mode", "0755", f, vm+"/root/e2e/")
		}
	})

	// The tests' own output goes straight to this one's.
	t.Logf("in the VM: go test -run '%s'", tests)
	env := []string{"ROOKERY_E2E_BINARY=/root/e2e/rookery", "ROOKERY_E2E_UPSTREAM=http://" + gwAddr + ":3142", "ROOKERY_MACHINE_IMAGE=" + machineImage()}
	if v := os.Getenv("ROOKERY_E2E_VM"); v != "" {
		env = append(env, "ROOKERY_E2E_VM="+v)
	}
	args := []string{"exec", vm, "--cwd", "/root/e2e"}
	for _, e := range env {
		args = append(args, "--env", e)
	}
	args = append(args, "--", "/root/e2e/e2e.test", "-test.v", "-test.count=1", "-test.timeout", envOr("ROOKERY_E2E_VM_TIMEOUT", "50m"), "-test.run", "^("+tests+")$")
	cmd := exec.Command("incus", args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the e2e in the VM: %v", err)
	}
	t.Logf("end to end: %.1f s", time.Since(start).Seconds())
}

// netplan is the static address of a box with no DHCP on the bridge.
func netplan(addr, sub string) string {
	return fmt.Sprintf("network:\n  version: 2\n  ethernets:\n    eth0:\n      match: {name: \"e*\"}\n      dhcp4: false\n      dhcp6: false\n      addresses: [%s/24]\n      routes: [{to: default, via: %s.1}]\n", addr, sub)
}

// push writes content to path in a box.
func push(t *testing.T, box, path, content string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), filepath.Base(path))
	if err := os.WriteFile(f, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	incus(t, "file", "push", "--mode", "0600", f, box+path)
}
