package install

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/mesh/daemon"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
)

// MinFreeBytes is the space the images and databases need.
const MinFreeBytes = 4 << 30

// Preflight lists every problem that would stop the install, each with
// its fix. It changes nothing.
func (i *Installer) Preflight(ctx context.Context) []Problem {
	if i.o.InsideDocker {
		return i.dockerPreflight()
	}
	var p []Problem
	add := func(what, fix string) { p = append(p, Problem{what, fix}) }
	if os.Geteuid() != 0 {
		add("the install runs as root: it makes a system account, systemd units and containers", "run it with sudo: sudo rookery server install …")
	}
	if id, ver := osRelease(); id != "ubuntu" || (ver != "24.04" && ver != "26.04") {
		add(fmt.Sprintf("this is %s %s; the install supports Ubuntu 24.04 and 26.04", id, ver), "install on Ubuntu 24.04 or 26.04")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		add("systemd is not running", "install on a machine (or container) booted with systemd")
	}
	if !localAddress(i.a.Address) {
		add(fmt.Sprintf("%s is not an address of this machine", i.a.Address), "pass --address with one of this machine's addresses (ip -br addr)")
	}
	if n := i.a.Network(); n.Edge != "" && n.Edge != i.a.Address && !n.EdgeOnMesh() && !n.Relayed() && !localAddress(n.Edge) {
		add(fmt.Sprintf("the edge address %s is not an address of this machine", n.Edge), "pass --edge-address with one of this machine's addresses (ip -br addr), such as its Tailscale address")
	}
	dir := "/var/lib"
	if free, ok := freeBytes(dir); ok {
		if free < MinFreeBytes {
			add(fmt.Sprintf("%s has %d MiB free; the images and databases need %d MiB", dir, free>>20, MinFreeBytes>>20), "free some space on "+dir)
		}
	}
	if _, err := exec.LookPath("docker"); err != nil {
		if _, err := exec.LookPath("apt-get"); err != nil {
			add("there is no docker and no apt-get to install it", "install Docker (docker.io), then run the install again")
		}
	}
	if i.a.Images != "" {
		if _, err := os.Stat(i.a.Images); err != nil {
			add(fmt.Sprintf("the images file %s: %v", i.a.Images, err), "pass --images with a file made by docker save, or leave it out to pull")
		}
	}
	if err := daemon.CheckTUN(); err != nil && i.a.Mesh {
		add(err.Error(), "load the tun module (modprobe tun), or give the container /dev/net/tun")
	}
	// Ports, unless Rookery's own services hold them (a second run). The
	// overlay address is not there before the mesh is, so only loopback
	// is checked for the hub and the sign-in pages.
	ours := i.running(ctx)
	n := i.a.Network()
	if i.a.Mesh && !ours[MeshUnit] {
		p = append(p, portFree("udp", net.JoinHostPort("0.0.0.0", strconv.Itoa(nebcfg.Port)), "nothing (Nebula's port is fixed)")...)
	}
	present := func(h string) bool { return h == "127.0.0.1" || localAddress(h) }
	if !ours[HubUnit] {
		for _, h := range n.Listen {
			if present(h) {
				a := net.JoinHostPort(h, strconv.Itoa(n.HubPort))
				p = append(p, portFree("tcp", a, "--hub-port")...)
				p = append(p, portFree("udp", a, "--hub-port")...)
			}
		}
	}
	if i.a.Zitadel() && !ours[ProxyName] {
		for _, h := range n.Listen {
			if present(h) {
				p = append(p, portFree("tcp", net.JoinHostPort(h, strconv.Itoa(i.a.IdentityPort)), "--identity-port")...)
			}
		}
	}
	if i.a.Zitadel() && !ours[PostgresName] {
		p = append(p, portFree("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(i.a.PostgresPort)), "--postgres-port")...)
	}
	return p
}

// dockerPreflight checks what a setup inside the server's own container
// needs: root, and room in the state volume. The outer CLI checks the host
// and the ports, and the image needs no systemd, tun device or apt.
func (i *Installer) dockerPreflight() []Problem {
	var p []Problem
	if os.Geteuid() != 0 {
		p = append(p, Problem{"the setup runs as root in its container", "run it as the container's root: docker compose run --rm setup server install --inside-docker …"})
	}
	if free, ok := freeBytes(config.DataDir); ok && free < MinFreeBytes {
		p = append(p, Problem{fmt.Sprintf("%s has %d MiB free; the state needs %d MiB", config.DataDir, free>>20, MinFreeBytes>>20), "give the project's state volume more space"})
	}
	return p
}

// running says which of Rookery's units and containers run now.
func (i *Installer) running(ctx context.Context) map[string]bool {
	m := map[string]bool{}
	for _, u := range []string{HubUnit, ServeUnit, MeshUnit} {
		if out, err := i.run(ctx, "systemctl", "is-active", u); err == nil && out == "active" {
			m[u] = true
		}
	}
	if _, err := exec.LookPath("docker"); err == nil {
		for _, c := range []string{PostgresName, ZitadelName, LoginName, ProxyName} {
			if out, err := i.run(ctx, "docker", "inspect", "-f", "{{.State.Running}}", c); err == nil && out == "true" {
				m[c] = true
			}
		}
	}
	return m
}

func portFree(network, addr, flag string) []Problem {
	var err error
	if network == "udp" {
		var c net.PacketConn
		if c, err = net.ListenPacket("udp", addr); err == nil {
			c.Close()
		}
	} else {
		var l net.Listener
		if l, err = net.Listen("tcp", addr); err == nil {
			l.Close()
		}
	}
	if err == nil {
		return nil
	}
	return []Problem{{fmt.Sprintf("%s %s is in use (%v)", strings.ToUpper(network), addr, err),
		fmt.Sprintf("stop what listens there (ss -lntup | grep %s) or choose another port with %s", addr, flag)}}
}

func osRelease() (id, version string) {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return "an unknown system", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"`)
		switch k {
		case "ID":
			id = v
		case "VERSION_ID":
			version = v
		}
	}
	return id, version
}

func localAddress(a string) bool {
	ip := net.ParseIP(a)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	addrs, _ := net.InterfaceAddrs()
	for _, x := range addrs {
		if n, ok := x.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}
