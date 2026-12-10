//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	incusapi "github.com/aiviarium/rookery/rookery/machine/incus"
)

// The nest makes machines through its provisioners,
// and each joins the hub and is applied without SSH: the nest puts its
// own rookery binary and a host invite into the machine through the
// engine's API (Incus's REST API, Docker's Engine API) and runs rookery
// host join there. An Incus container and a Docker container are made in
// the nest; an Incus VM is made on this machine's Incus (KVM does not
// nest into a container), through its socket proxied into the nest, on
// the e2e's bridge. ROOKERY_E2E_VM=0 leaves the VM out, for a machine
// whose Incus cannot boot VMs; so does a machine without a /dev/kvm this
// user can open, or whose Incus has no VM driver.

// withVM says whether the e2e makes the Incus VM.
func withVM() bool { return noVM() == "" }

// noVM says why the e2e makes no Incus VM, or "".
func noVM() string {
	if os.Getenv("ROOKERY_E2E_VM") == "0" {
		return "ROOKERY_E2E_VM=0"
	}
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil {
		return fmt.Sprintf("no KVM here (%v)", err)
	}
	_ = f.Close()
	var server struct{ Environment struct{ Driver string } }
	if out, err := exec.Command("incus", "query", "/1.0").Output(); err == nil && json.Unmarshal(out, &server) == nil && !strings.Contains(server.Environment.Driver, "qemu") {
		return fmt.Sprintf("this machine's Incus runs no VMs (drivers %q)", server.Environment.Driver)
	}
	return ""
}

// machineImage is the machine image (make machine-images), by the name
// the Makefile gave it.
func machineImage() string {
	if s := os.Getenv("ROOKERY_MACHINE_IMAGE"); s != "" {
		return s
	}
	return "rookery-machine"
}

// vmAddress is the VM's address on the bridge.
var vmAddress = subnet + ".41"

// machineFiles are the machine images as files, for the nest to import.
type machineFiles struct {
	incusMeta, incusRoot, docker string
}

// exportMachineImages writes the machine images to files in the
// background, from the cache when they are current there.
func exportMachineImages(t *testing.T) <-chan machineFiles {
	done := make(chan machineFiles, 1)
	go func() {
		var f machineFiles
		defer func() { done <- f }()
		name := machineImage()
		// The alias itself: `incus image list NAME` also lists NAME-apply
		// and NAME-vm, whose fingerprint would key a stale export.
		out, err := run(t, 30*time.Second, nil, "incus", "query", "/1.0/images/aliases/"+name)
		var alias struct{ Target string }
		if err != nil || json.Unmarshal([]byte(out), &alias) != nil || len(alias.Target) < 16 {
			t.Logf("the Incus image %s is missing: run make machine-images", name)
			return
		}
		dir := filepath.Join(cacheDir(t), "machine-"+alias.Target[:16])
		if ents, _ := os.ReadDir(dir); len(ents) < 2 {
			// Only the current image's files stay in the cache.
			old, _ := filepath.Glob(filepath.Join(cacheDir(t), "machine-*"))
			for _, o := range old {
				_ = os.RemoveAll(o)
			}
			_ = os.MkdirAll(dir, 0o700)
			if _, err := run(t, 2*time.Minute, nil, "incus", "image", "export", name, dir+"/"); err != nil {
				t.Logf("export %s: %v", name, err)
				return
			}
		}
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			switch {
			case strings.HasPrefix(e.Name(), "meta-"):
				f.incusMeta = filepath.Join(dir, e.Name())
			case !strings.HasSuffix(e.Name(), ".docker.tar"):
				f.incusRoot = filepath.Join(dir, e.Name())
			}
		}
		id, err := run(t, 30*time.Second, nil, "docker", "image", "inspect", name+":latest", "--format", "{{.Id}}")
		if err != nil {
			t.Logf("the Docker image %s:latest is missing: run make machine-images", name)
			return
		}
		tarFile := filepath.Join(dir, strings.TrimPrefix(strings.TrimSpace(id), "sha256:")[:16]+".docker.tar")
		if _, err := os.Stat(tarFile); err != nil {
			if _, err := run(t, 2*time.Minute, nil, "docker", "save", "-o", tarFile, name+":latest"); err != nil {
				t.Logf("docker save: %v", err)
				return
			}
		}
		f.docker = tarFile
	}()
	return done
}

// loadMachineImages imports the machine images into the nest's Incus and
// Docker.
func loadMachineImages(t *testing.T, node string, f machineFiles) {
	t.Helper()
	if f.incusMeta == "" || f.incusRoot == "" || f.docker == "" {
		t.Fatalf("the machine image %s is missing: run make machine-images (a few minutes, once)", machineImage())
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		for _, p := range []string{f.incusMeta, f.incusRoot} {
			if _, err := run(t, 2*time.Minute, nil, "incus", "file", "push", p, node+"/root/"+filepath.Base(p)); err != nil {
				errs <- err
				return
			}
		}
		if o, err := run(t, 2*time.Minute, nil, "incus", "exec", node, "--", "sh", "-c", fmt.Sprintf("incus image import /root/%s /root/%s --alias %s && rm -f /root/%s /root/%s",
			filepath.Base(f.incusMeta), filepath.Base(f.incusRoot), machineImage(), filepath.Base(f.incusMeta), filepath.Base(f.incusRoot))); err != nil {
			errs <- fmt.Errorf("%v %s", err, o)
		}
	}()
	go func() {
		defer wg.Done()
		if _, err := run(t, 2*time.Minute, nil, "incus", "file", "push", f.docker, node+"/root/machine.docker.tar"); err != nil {
			errs <- err
			return
		}
		if o, err := run(t, 2*time.Minute, nil, "incus", "exec", node, "--", "sh", "-c", "docker load -q -i /root/machine.docker.tar && rm -f /root/machine.docker.tar"); err != nil {
			errs <- fmt.Errorf("%v %s", err, o)
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

type machineJSON struct {
	Name, State, Provisioner, Host, ExternalID, Address string
	Problem                                             *struct{ Message string }
}

type provJSON struct {
	Facet, Type, Node, Label string
	Machines                 int
}

// provisionMachines makes the three machines, checks they are applied
// hosts, and destroys them. applied says the nest was applied with
// docker/engine and incus/server without virtual machines already, and
// names that the host invites name the hub by the edge's sslip.io names,
// which the machines have no DNS to resolve.
func provisionMachines(t *testing.T, images <-chan machineFiles, applied, names bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	node := applyBoxes[0].name
	// With a VM the nest offers Incus VMs too; its own Incus cannot run
	// them in a container, but this machine's can, and the VM provisioner
	// of the nest reaches it through a socket.
	incusServer := "incus/server"
	if !withVM() {
		t.Logf("%s: no Incus VM; the containers are made all the same", noVM())
		incusServer += ":virtual_machines=false"
	}
	if withVM() {
		hostIncusInNode(t, ctx, node)
	}
	if withVM() || !applied {
		timed(t, "apply the nest: "+incusServer, func() {
			rkMust(t, ctx, "profile", "set", node, "--type", "nest", "--feature", "docker/engine", "--feature", incusServer, "--setting", "timezone=Europe/Berlin")
			showSlowest(t, "the nest's apply", rkMust(t, ctx, "apply", node))
		})
	}
	if names {
		vmDNS := ""
		if withVM() {
			vmDNS = applyBoxes[0].addr
		}
		nestNames(t, node, vmDNS)
	}
	timed(t, "the machine images into the nest", func() {
		var f machineFiles
		select {
		case f = <-images:
		case <-ctx.Done():
			t.Fatal("the machine images were not exported within 4 min")
		}
		loadMachineImages(t, node, f)
	})

	want := 2
	if withVM() {
		want = 3
	}

	var provs []provJSON
	deadline := time.Now().Add(time.Minute)
	for {
		if err := json.Unmarshal([]byte(rkMust(t, ctx, "provisioner", "list", "--json")), &provs); err != nil {
			t.Fatal(err)
		}
		if len(provs) >= want || time.Now().After(deadline) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	types := map[string]provJSON{}
	for _, p := range provs {
		types[p.Type] = p
	}
	ct, dk, vm := types["incus/container"], types["docker/container"], types["incus/vm"]
	if ct.Facet == "" || dk.Facet == "" || (withVM() && vm.Facet == "") {
		t.Fatalf("the nest's provisioners: %+v", provs)
	}
	checks := []string{ct.Facet, dk.Facet}
	if withVM() {
		checks = append(checks, vm.Facet)
	}
	for _, p := range checks {
		if out, errOut, code := rk(t, ctx, nil, "provisioner", "check", p); code != 0 {
			t.Fatalf("provisioner check %s: %s%s", p, out, errOut)
		} else {
			t.Logf("%s", strings.TrimSpace(out))
		}
	}

	// Each machine joins as a managed host first; then the e2e points its
	// apt at the nest's proxy (the machines have no internet), and an
	// apply makes it a node.
	netcfg := fmt.Sprintf("network:\n  version: 2\n  ethernets:\n    lan:\n      match: {name: \"en*\"}\n      dhcp4: false\n      addresses: [%s/24]\n      routes: [{to: default, via: %s.1}]\n",
		vmAddress, subnet)
	if names {
		netcfg += fmt.Sprintf("      nameservers: {addresses: [%s]}\n", applyBoxes[0].addr)
	}
	machines := []struct {
		name, prov, proxy string
		args              []string
	}{
		{prefix + "-mct", ct.Facet, "", []string{"image=" + machineImage()}},
		{prefix + "-mdk", dk.Facet, "", []string{"image=" + machineImage() + ":latest"}},
		{prefix + "-mvm", vm.Facet, applyBoxes[0].addr, []string{"image=" + machineImage() + "-vm", "network=" + bridge, "memory=2GiB", "network_config=" + netcfg}},
	}
	if withVM() && !keep() {
		t.Cleanup(func() {
			_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", prefix+"-mvm")
		})
	}
	if !withVM() {
		machines = machines[:2]
	}
	// The jobs run side by side on the server.
	start := time.Now()
	jobs := make([]string, len(machines))
	for i, m := range machines {
		args := append([]string{"machine", "create", m.name, "--provisioner", m.prov, "--type", "managed", "--no-follow"}, m.args...)
		out := rkMust(t, ctx, args...)
		f := strings.Fields(out)
		if len(f) < 2 || f[0] != "job" {
			t.Fatalf("machine create %s printed %q", m.name, out)
		}
		jobs[i] = f[1]
	}
	for i, m := range machines {
		if out, errOut, code := rk(t, ctx, nil, "job", "watch", jobs[i]); code != 0 {
			t.Errorf("machine create %s: job watch exited %d:\n%s%s", m.name, code, out, errOut)
			continue
		}
		t.Logf("%-34s %6.1f s", "machine create "+m.name+" (all at once)", time.Since(start).Seconds())
	}
	if t.Failed() {
		t.FailNow()
	}

	// Each is a host linked to the hub, made without SSH.
	for _, m := range machines {
		if out := rkMust(t, ctx, "host", "status", m.name, "--json"); !strings.Contains(out, m.name) {
			t.Fatalf("%s's status:\n%s", m.name, out)
		}
		checkLink(t, ctx, m.name)
		if out := rkMust(t, ctx, "exec", m.name, "--", "sh", "-c", "test ! -e /usr/sbin/sshd && echo no-ssh; systemctl is-active rookeryd"); !strings.Contains(out, "no-ssh") || !strings.Contains(out, "active") {
			t.Fatalf("%s: %s", m.name, out)
		}
	}

	// Applied as nests, apt through the nest's proxy.
	timed(t, "apply the machines", func() {
		for _, m := range machines {
			gw := m.proxy
			if gw == "" {
				gw = "$(ip route | awk '/^default/ {print $3; exit}')"
			}
			rkMust(t, ctx, "machine", "exec", m.name, "--", "sh", "-c",
				`echo "Acquire::http::Proxy \"http://`+gw+`:3142\";" > /etc/apt/apt.conf.d/01rk-proxy`)
			rkMust(t, ctx, "profile", "set", m.name, "--type", "nest")
		}
		ids := []string{}
		for _, m := range machines {
			ids = append(ids, "--host", m.name)
		}
		if out, errOut, code := rk(t, ctx, nil, append([]string{"rollout", "--batch", "3"}, ids...)...); code != 0 {
			t.Fatalf("rollout of the machines exited %d:\n%s%s", code, out, errOut)
		} else {
			showSlowest(t, "the machines' roll-out", out+errOut)
		}
	})
	for _, m := range machines {
		if out := rkMust(t, ctx, "machine", "exec", m.name, "--", "cat", "/var/lib/rookeryd/record.json"); !strings.Contains(out, `"nest"`) {
			t.Fatalf("%s's record.json: %s", m.name, out)
		}
	}

	var ms []machineJSON
	if err := json.Unmarshal([]byte(rkMust(t, ctx, "machine", "list", "--json")), &ms); err != nil {
		t.Fatal(err)
	}
	if len(ms) != len(machines) {
		t.Fatalf("machines: %+v", ms)
	}
	for _, m := range ms {
		if m.State != "running" || m.Problem != nil || m.Host == "" {
			t.Fatalf("machine %+v", m)
		}
	}
	// The engines answer through Rookery too.
	if out := rkMust(t, ctx, "machine", "exec", prefix+"-mdk", "--", "cat", "/etc/hostname"); !strings.Contains(out, prefix+"-mdk") {
		t.Fatalf("%s-mdk's hostname: %q", prefix, out)
	}
	if out, errOut, code := rk(t, ctx, nil, "provisioner", "list"); code != 0 || !strings.Contains(out, ct.Facet) {
		t.Fatalf("provisioner list: %s%s", out, errOut)
	}

	timed(t, "machine stop and start (the container)", func() {
		rkMust(t, ctx, "machine", "stop", prefix+"-mct")
		rkMust(t, ctx, "machine", "start", prefix+"-mct")
	})
	timed(t, "machine delete (all of them)", func() {
		for _, m := range machines {
			rkMust(t, ctx, "machine", "delete", m.name)
		}
	})
	if out := rkMust(t, ctx, "machine", "list"); !strings.Contains(out, "No machines") {
		t.Fatalf("machines left:\n%s", out)
	}
	if o, _ := run(t, 30*time.Second, nil, "incus", "list", prefix+"-m", "--format", "csv", "-c", "n"); strings.TrimSpace(o) != "" {
		t.Fatalf("Incus instances left: %s", o)
	}
}

// nestNames makes the machines of a nest resolve the edge's names: the
// nest's Incus bridge answers them, its Docker machines take that bridge as
// their DNS through systemd-resolved, and, given the nest's address on the
// e2e bridge as vmDNS, the same dnsmasq listens there too, for the VM (a
// proxy device could not carry it: it connects on this machine, not in the
// nest).
func nestNames(t *testing.T, node, vmDNS string) {
	t.Helper()
	raw := fmt.Sprintf("address=/%s/%s", sslip, edge)
	if vmDNS != "" {
		raw += "\nlisten-address=" + vmDNS
	}
	script := fmt.Sprintf(`set -e
incus network set incusbr0 raw.dnsmasq '%s'
mkdir -p /etc/systemd/resolved.conf.d
printf '[Resolve]\nDNS=10.77.0.1\n' > /etc/systemd/resolved.conf.d/rk-edge.conf
systemctl restart systemd-resolved`, raw)
	if o, err := run(t, time.Minute, nil, "incus", "exec", node, "--", "sh", "-c", script); err != nil {
		t.Fatalf("the edge's names in the nest: %v %s", err, o)
	}
}

// hostIncusInNode proxies this machine's Incus socket into the nest and
// points the nest's incus/vm provisioner at it, then restarts rookeryd.
func hostIncusInNode(t *testing.T, ctx context.Context, node string) {
	t.Helper()
	const hostSocket = "/run/rk-host-incus.socket"
	_, _ = run(t, 30*time.Second, nil, "incus", "config", "device", "remove", node, "hostincus")
	incus(t, "config", "device", "add", node, "hostincus", "proxy", "bind=container", "listen=unix:"+hostSocket, "connect=unix:"+incusapi.LocalSocket(),
		"uid=0", "gid=0", "mode=0600")
	unit := fmt.Sprintf("[Service]\nEnvironment=%s=%s\n", incusapi.VMSocketEnv, hostSocket)
	if o, err := run(t, time.Minute, []byte(unit), "incus", "exec", node, "--", "sh", "-c",
		"mkdir -p /etc/systemd/system/rookeryd.service.d && cat > /etc/systemd/system/rookeryd.service.d/rk-host-incus.conf && systemctl daemon-reload && systemctl restart rookeryd"); err != nil {
		t.Fatalf("point the nest at this machine's Incus: %v %s", err, o)
	}
	// The old session takes a moment to drop; then host status answers
	// only once the new one is up.
	time.Sleep(3 * time.Second)
	deadline := time.Now().Add(time.Minute)
	for {
		if _, _, code := rk(t, ctx, nil, "host", "status", node); code == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s is not back online within a minute of restarting rookeryd", node)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// TestMachines is the machines alone, from a ready server: the server is
// in this process (fixture_test.go), and one container from the apply
// image joins it as the nest that makes the machines (make e2e-machines).
func TestMachines(t *testing.T) {
	start := time.Now()
	ensureApplyImage(t)
	ensureBridge(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	box := applyBoxes[0]
	f := startFixture(t, box.addr, 15*time.Minute)
	hub, linkHub = f, f.url
	t.Cleanup(func() { hub, linkHub = nil, "" })
	images := exportMachineImages(t)
	port := aptProxy(t)
	if !keep() {
		t.Cleanup(func() { _, _ = run(t, time.Minute, nil, "incus", "delete", "--force", box.name) })
	}
	var bin string
	timed(t, "build and the nest's container", func() {
		_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", box.name)
		booted := make(chan error, 1)
		go func() { booted <- bootBox(t, box.name, box.addr, port) }()
		bin = build(t)
		if err := <-booted; err != nil {
			t.Fatal(err)
		}
		f.carryHub(t, box.name)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	timed(t, "join the nest", func() {
		var inv struct{ Invite struct{ Token string } }
		out := rkMust(t, ctx, "host", "invite", box.name, "--type", "nest", "--json")
		if err := json.Unmarshal([]byte(out), &inv); err != nil || inv.Invite.Token == "" {
			t.Fatalf("host invite: %v %s", err, out)
		}
		incus(t, "file", "push", "--mode", "0755", bin, box.name+"/usr/local/bin/rookery")
		if o, err := run(t, 2*time.Minute, []byte(inv.Invite.Token+"\n"), "incus", "exec", box.name, "--", "/usr/local/bin/rookery", "host", "join", "-",
			"--agent", "agent", "--name", box.name); err != nil {
			t.Fatalf("host join: %v\n%s", err, o)
		}
		deadline := time.Now().Add(2 * time.Minute)
		for {
			if _, _, code := rk(t, ctx, nil, "host", "status", box.name); code == 0 {
				break
			}
			if time.Now().After(deadline) {
				o, _ := run(t, 30*time.Second, nil, "incus", "exec", box.name, "--", "sh", "-c", "journalctl -n 40 --no-pager -u rookeryd")
				t.Fatalf("%s is not online within 2 min:\n%s", box.name, o)
			}
			time.Sleep(500 * time.Millisecond)
		}
	})
	machinesAt := time.Now()
	provisionMachines(t, images, false, false)
	t.Logf("the machines: %.1f s; end to end: %.1f s", time.Since(machinesAt).Seconds(), time.Since(start).Seconds())
}
