//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"
)

// TestServerRelay is a server with no route in, behind a relay (make
// e2e-relay; rookery.network.relay): `rookery relay install root@RELAY`
// over SSH sets the relay up on a container with an address this machine
// reaches, and `rookery server install root@SERVER --relay`, given the
// relay link on standard input, pairs the server with it. The server then
// answers nothing from outside but SSH, and everything else comes through
// the relay: this machine's sign-in, the server's status, and a host that
// joins and runs a command over the hub.
func TestServerRelay(t *testing.T) {
	start := time.Now()
	rl, host := hostBox{prefix + "-relay", subnet + ".30"}, hostBox{prefix + "-rhost", subnet + ".23"}
	setEdge(t, rl.addr)
	var bin string
	timed(t, "build", func() { bin = build(t) })
	timed(t, "the server, the relay and a host", func() {
		fresh(t)
		freshBox(t, rl.name, rl.addr, image)
		freshBox(t, host.name, host.addr, image)
	})
	var key, knownHosts string
	timed(t, "openssh-server and a key", func() { key, knownHosts = sshInto(t, container, rl.name) })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// The relay link holds a pairing token: it stays in memory, never
	// logged.
	var link string
	timed(t, "rookery relay install root@RELAY", func() {
		out, errOut, code := rk(t, ctx, nil, "relay", "install", "root@"+rl.addr, "--address", rl.addr,
			"--ssh-key", key, "--ssh-option", "UserKnownHostsFile="+knownHosts, "--binary", bin)
		if code != 0 || !strings.Contains(errOut, "not a public address") {
			t.Fatalf("relay install exited %d:\n%s", code, errOut)
		}
		link = strings.TrimSpace(out)
	})
	installSignedIn(t, ctx, bin, key, knownHosts, strings.NewReader(link+"\n"), "--relay")
	linkHub = edgeHub

	timed(t, "nothing open on the server but SSH", func() {
		for _, port := range []string{"7443", "443", "80"} {
			if c, err := net.DialTimeout("tcp", net.JoinHostPort(address, port), 2*time.Second); err == nil {
				c.Close()
				t.Errorf("port %s answers on the server itself", port)
			}
			if port == "80" {
				continue
			}
			c, err := net.DialTimeout("tcp", net.JoinHostPort(rl.addr, port), 5*time.Second)
			if err != nil {
				t.Errorf("port %s does not answer on the relay: %v", port, err)
				continue
			}
			c.Close()
		}
	})
	timed(t, "the server's link to the relay", func() {
		var st struct {
			Network struct {
				Relay *struct {
					Address, Transport string
					Up                 bool
				}
			}
		}
		out := rkMust(t, ctx, "server", "status", "--json")
		if err := json.Unmarshal([]byte(out), &st); err != nil || st.Network.Relay == nil {
			t.Fatalf("server status names no relay: %v\n%s", err, out)
		}
		if r := st.Network.Relay; !r.Up || r.Address != rl.addr || r.Transport == "" {
			t.Fatalf("the relay link: %+v", *r)
		}
	})

	timed(t, "a host joins through the relay", func() {
		if o, err := insideBox(t, host.name, 30*time.Second, "useradd -m -s /bin/bash agent && echo '"+edgeNames()+"' >> /etc/hosts"); err != nil {
			t.Fatalf("%v %s", err, o)
		}
		var inv struct{ Invite struct{ Token string } }
		if err := json.Unmarshal([]byte(rkMust(t, ctx, "host", "invite", host.name, "--json")), &inv); err != nil || inv.Invite.Token == "" {
			t.Fatalf("host invite: %v", err)
		}
		incus(t, "file", "push", "--mode", "0755", bin, host.name+"/usr/local/bin/rookery")
		if o, err := run(t, 2*time.Minute, []byte(inv.Invite.Token+"\n"), "incus", "exec", host.name, "--", "/usr/local/bin/rookery", "host", "join", "-", "--agent", "agent", "--name", host.name); err != nil {
			t.Fatalf("host join: %v\n%s", err, o)
		}
		deadline := time.Now().Add(2 * time.Minute)
		for {
			out, errOut, code := rk(t, ctx, nil, "exec", host.name, "--", "hostname")
			if code == 0 && strings.TrimSpace(out) == host.name {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s does not answer through the relay within 2 min: %s%s", host.name, out, errOut)
			}
			time.Sleep(time.Second)
		}
		checkLink(t, ctx, host.name)
	})
	t.Logf("end to end: %.1f s", time.Since(start).Seconds())
}

// setEdge moves the edge to addr for one test, as a relay carries it.
func setEdge(t *testing.T, addr string) {
	was := [4]string{edge, sslip, edgeHub, edgeIssuer}
	t.Cleanup(func() { edge, sslip, edgeHub, edgeIssuer = was[0], was[1], was[2], was[3] })
	edge = addr
	sslip = strings.ReplaceAll(edge, ".", "-") + ".sslip.io"
	edgeHub, edgeIssuer = "https://hub."+sslip+":7443", "https://id."+sslip
}
