//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/cli"
)

// Two more containers become managed hosts, one with `rookery host add`
// over SSH and one with `rookery host join` in its own shell; then everything a managed host does goes over the hub,
// with SSH stopped.

type hostBox struct {
	name, addr string
}

var hostBoxes = []hostBox{{prefix + "-add", subnet + ".21"}, {prefix + "-join", subnet + ".22"}}

// prepareHosts makes the containers in the background, while the server
// installs: Ubuntu 24.04 with a TUN device and an agent account, and on
// the first an SSH server that lets the test's key in as root. Each has the
// edge's names in its hosts file. It runs no
// t.Fatal: the error comes back on the channel.
func prepareHosts(t *testing.T, key string) <-chan error {
	done := make(chan error, 1)
	port := aptProxy(t)
	if !keep() {
		t.Cleanup(func() {
			for _, h := range hostBoxes {
				_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", h.name)
			}
		})
	}
	go func() {
		done <- func() error {
			for _, h := range hostBoxes {
				_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", h.name)
				if _, err := run(t, 2*time.Minute, nil, "incus", "init", image, h.name, "-n", bridge); err != nil {
					return err
				}
				netplan := fmt.Sprintf("network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: false\n      dhcp6: false\n      addresses: [%s/24]\n      routes: [{to: default, via: %s.1}]\n", h.addr, subnet)
				f := filepath.Join(t.TempDir(), "netplan.yaml")
				if err := os.WriteFile(f, []byte(netplan), 0o600); err != nil {
					return err
				}
				for _, args := range [][]string{
					{"file", "push", "--mode", "0600", f, h.name + "/etc/netplan/10-lxc.yaml"},
					{"config", "device", "add", h.name, "tun", "unix-char", "source=/dev/net/tun", "path=/dev/net/tun"},
					{"start", h.name},
					{"config", "device", "add", h.name, "aptproxy", "proxy", "bind=container", "listen=tcp:127.0.0.1:3142", fmt.Sprintf("connect=tcp:127.0.0.1:%d", port)},
				} {
					if _, err := run(t, 2*time.Minute, nil, "incus", args...); err != nil {
						return err
					}
				}
			}
			for _, h := range hostBoxes {
				deadline := time.Now().Add(2 * time.Minute)
				for {
					out, _ := run(t, 10*time.Second, nil, "incus", "exec", h.name, "--", "sh", "-c", "systemctl is-system-running; ip -4 -br addr show eth0")
					if (strings.Contains(out, "running") || strings.Contains(out, "degraded")) && strings.Contains(out, h.addr) {
						break
					}
					if time.Now().After(deadline) {
						return fmt.Errorf("%s did not boot with %s within 2 min: %s", h.name, h.addr, out)
					}
					time.Sleep(time.Second)
				}
				if o, err := run(t, 30*time.Second, nil, "incus", "exec", h.name, "--", "sh", "-c",
					`useradd -m -s /bin/bash agent && echo 'Acquire::http::Proxy "http://127.0.0.1:3142";' > /etc/apt/apt.conf.d/01rk-proxy && echo '`+edgeNames()+`' >> /etc/hosts`); err != nil {
					return fmt.Errorf("%s: %v %s", h.name, err, o)
				}
			}
			add := hostBoxes[0].name
			if o, err := run(t, 3*time.Minute, nil, "incus", "exec", add, "--", "sh", "-c",
				"command -v sshd >/dev/null || (apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q openssh-server) >/root/ssh-install.log 2>&1 || { tail -20 /root/ssh-install.log; exit 1; }"); err != nil {
				return fmt.Errorf("openssh-server on %s: %v %s", add, err, o)
			}
			if _, err := run(t, time.Minute, nil, "incus", "file", "push", "--create-dirs", "--mode", "0600", key+".pub", add+"/root/.ssh/authorized_keys"); err != nil {
				return err
			}
			if o, err := run(t, 30*time.Second, nil, "incus", "exec", add, "--", "sh", "-c",
				"chmod 700 /root/.ssh && (systemctl enable --now ssh >/dev/null 2>&1 || systemctl enable --now ssh.socket)"); err != nil {
				return fmt.Errorf("sshd on %s: %v %s", add, err, o)
			}
			return nil
		}()
	}()
	return done
}

// linkHub is the hub URL on the edge that the hosts' links reach.
var linkHub string

// checkLink checks the host's own report of its link (rookery.network.links.link_status):
// it reached the edge's hub, over QUIC or WebSocket.
func checkLink(t *testing.T, ctx context.Context, name string) {
	t.Helper()
	var st struct {
		Status struct {
			Link *struct{ Hub, Transport string }
		}
	}
	out := rkMust(t, ctx, "host", "status", name, "--json")
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.Status.Link == nil {
		t.Fatalf("%s reports no link: %v\n%s", name, err, out)
	}
	if l := st.Status.Link; !strings.HasPrefix(l.Hub, linkHub) || (l.Transport != "quic" && l.Transport != "websocket") {
		t.Fatalf("%s's link: %+v, want the hub %s over quic or websocket", name, *l, linkHub)
	}
}

// hub, if set, is how the CLI reaches the server (TestMachines's
// fixture); else it is signed in as the person.
var hub cli.Connector

// rk runs the CLI in this process, as the person signed in.
func rk(t *testing.T, ctx context.Context, stdin []byte, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	e := &cli.Env{Version: "e2e", Stdout: &out, Stderr: &errb, Hub: hub}
	if stdin != nil {
		e.Stdin = bytes.NewReader(stdin)
	}
	code := cli.Run(ctx, e, args)
	return out.String(), errb.String(), code
}

func rkMust(t *testing.T, ctx context.Context, args ...string) string {
	t.Helper()
	out, errOut, code := rk(t, ctx, nil, args...)
	if code != 0 {
		t.Fatalf("rookery %s exited %d:\n%s%s", strings.Join(args, " "), code, out, errOut)
	}
	return out
}

func enrolHosts(t *testing.T, ready <-chan error, bin, key string) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	timed(t, "the host containers", func() {
		select {
		case err := <-ready:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("the host containers were not ready within 4 min")
		}
	})
	add, join := hostBoxes[0], hostBoxes[1]

	timed(t, "rookery host add (over SSH)", func() {
		out, errOut, code := rk(t, ctx, nil, "host", "add", add.name, "root@"+add.addr, "--key", key, "--binary", bin, "--agent", "agent")
		if code != 0 {
			t.Fatalf("host add exited %d:\n%s%s", code, out, errOut)
		}
		t.Log("\n" + errOut + out)
	})
	timed(t, "rookery host join (in the host's shell)", func() {
		var inv struct{ Invite struct{ Token string } }
		if err := json.Unmarshal([]byte(rkMust(t, ctx, "host", "invite", join.name, "--json")), &inv); err != nil || inv.Invite.Token == "" {
			t.Fatalf("host invite: %v", err)
		}
		if _, err := run(t, time.Minute, nil, "incus", "file", "push", "--mode", "0755", bin, join.name+"/usr/local/bin/rookery"); err != nil {
			t.Fatal(err)
		}
		o, err := run(t, 2*time.Minute, []byte(inv.Invite.Token+"\n"), "incus", "exec", join.name, "--", "/usr/local/bin/rookery", "host", "join", "-", "--agent", "agent", "--name", join.name)
		if err != nil {
			t.Fatalf("host join: %v\n%s", err, o)
		}
		t.Log("\n" + o)
	})

	// No SSH from here on: the first host's server stops, the second never had one.
	if o, err := run(t, 30*time.Second, nil, "incus", "exec", add.name, "--", "sh", "-c", "systemctl stop ssh.socket ssh.service; ! systemctl is-active -q ssh"); err != nil {
		t.Fatalf("stop sshd: %v %s", err, o)
	}
	for _, h := range hostBoxes {
		h := h
		timed(t, "a managed host over the hub: "+h.name, func() {
			deadline := time.Now().Add(2 * time.Minute)
			for {
				out, errOut, code := rk(t, ctx, nil, "host", "status", h.name)
				if code == 0 {
					if !strings.Contains(out, "Type") || !strings.Contains(out, "managed") || !strings.Contains(out, "Disk") {
						t.Fatalf("host status:\n%s", out)
					}
					break
				}
				if time.Now().After(deadline) {
					o, _ := run(t, 30*time.Second, nil, "incus", "exec", h.name, "--", "sh", "-c", "journalctl -n 40 --no-pager -u rookeryd")
					t.Fatalf("%s is not online within 2 min: %s\n%s", h.name, errOut, o)
				}
				time.Sleep(time.Second)
			}
			checkLink(t, ctx, h.name)
			if out := rkMust(t, ctx, "exec", h.name, "--", "id", "-un"); strings.TrimSpace(out) != "agent" {
				t.Fatalf("exec runs as %q, not the agent", out)
			}
			if _, _, code := rk(t, ctx, nil, "exec", h.name, "--", "sh", "-c", "exit 7"); code != 7 {
				t.Fatalf("an exit status of 7 came back as %d", code)
			}

			// A terminal session: type into it and read its screen.
			id := strings.TrimSpace(rkMust(t, ctx, "session", "open", h.name, "--terminal", "--", "/bin/bash"))
			rkMust(t, ctx, "session", "write", h.name, id, "echo rk-$((6*7)) $(whoami)\n")
			for end := time.Now().Add(20 * time.Second); ; {
				if out := rkMust(t, ctx, "session", "screen", h.name, id); strings.Contains(out, "rk-42 agent") {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("the terminal shows:\n%s", rkMust(t, ctx, "session", "screen", h.name, id))
				}
				time.Sleep(100 * time.Millisecond)
			}
			rkMust(t, ctx, "session", "close", h.name, id)

			// A file there and back, owned by the agent; a second put
			// without --overwrite is refused; outside the roots too.
			local := filepath.Join(t.TempDir(), "e2e.txt")
			data := bytes.Repeat([]byte("rookery e2e\n"), 100_000)
			if err := os.WriteFile(local, data, 0o600); err != nil {
				t.Fatal(err)
			}
			rkMust(t, ctx, "file", "put", h.name, local, "/home/agent/e2e/e2e.txt")
			if _, errOut, code := rk(t, ctx, nil, "file", "put", h.name, local, "/home/agent/e2e/e2e.txt"); code == 0 || !strings.Contains(errOut, "exists") {
				t.Fatalf("a second put: %d %s", code, errOut)
			}
			if _, _, code := rk(t, ctx, nil, "file", "put", h.name, local, "/etc/e2e.txt"); code == 0 {
				t.Fatal("a put outside the roots worked")
			}
			back := filepath.Join(t.TempDir(), "back.txt")
			rkMust(t, ctx, "file", "get", h.name, "/home/agent/e2e/e2e.txt", back)
			if b, _ := os.ReadFile(back); !bytes.Equal(b, data) {
				t.Fatalf("got %d bytes back of %d", len(b), len(data))
			}
			if o, err := run(t, 10*time.Second, nil, "incus", "exec", h.name, "--", "stat", "-c", "%U %a", "/home/agent/e2e/e2e.txt"); err != nil || strings.TrimSpace(o) != "agent 600" {
				t.Fatalf("the file is %q: %v", o, err)
			}

			// A unit and its logs.
			if out := rkMust(t, ctx, "unit", "list", h.name); !strings.Contains(out, "rookeryd.service") {
				t.Fatalf("units:\n%s", out)
			}
			if out := rkMust(t, ctx, "unit", "show", h.name, "rookeryd"); !strings.Contains(out, "rookeryd.service: active (running)") {
				t.Fatalf("unit show:\n%s", out)
			}
			rkMust(t, ctx, "unit", "restart", h.name, "cron")
			if out := rkMust(t, ctx, "logs", h.name, "--unit", "cron", "-n", "20"); !strings.Contains(out, "cron") {
				t.Fatalf("logs:\n%s", out)
			}
		})
	}
	if out := rkMust(t, ctx, "host", "list"); !strings.Contains(out, add.name) || !strings.Contains(out, join.name) || strings.Count(out, "online") < 2 {
		t.Fatalf("host list:\n%s", out)
	}
	rctx, rcancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer rcancel()
	relinks(t, rctx, join)
}

// relinks checks the links' fallback and redial (rookery.network.links):
// a host whose packets to the hub's port the server drops links with
// WebSocket on TCP port 443, and every host links again after the hub
// restarts.
func relinks(t *testing.T, ctx context.Context, h hostBox) {
	link := func(name string) (string, error) {
		var st struct {
			Status struct{ Link *struct{ Transport string } }
		}
		out, errOut, code := rk(t, ctx, nil, "host", "status", name, "--json")
		if code != 0 || json.Unmarshal([]byte(out), &st) != nil || st.Status.Link == nil {
			return "", fmt.Errorf("host status %s: %s%s", name, out, errOut)
		}
		return st.Status.Link.Transport, nil
	}
	waitFor := func(what string, ok func() error) {
		t.Helper()
		deadline := time.Now().Add(time.Minute)
		for {
			err := ok()
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				o, _ := run(t, 30*time.Second, nil, "incus", "exec", h.name, "--", "sh", "-c", "journalctl -n 20 --no-pager -u rookeryd")
				t.Fatalf("%s within 1 min: %v\n%s", what, err, o)
			}
			time.Sleep(time.Second)
		}
	}
	timed(t, "a link over WebSocket on 443, with the hub's port dropped", func() {
		if tr, err := link(h.name); err != nil || tr != "quic" {
			t.Fatalf("%s links over %q, not quic: %v", h.name, tr, err)
		}
		drop := fmt.Sprintf("nft add table inet rke2e && nft add chain inet rke2e in '{ type filter hook input priority -10; }' && "+
			"nft add rule inet rke2e in ip saddr %s udp dport 7443 drop && nft add rule inet rke2e in ip saddr %s tcp dport 7443 drop", h.addr, h.addr)
		if o, err := inside(t, 10*time.Second, drop); err != nil {
			t.Fatalf("dropping %s's packets to the hub's port: %v %s", h.name, err, o)
		}
		defer func() { _, _ = inside(t, 10*time.Second, "nft delete table inet rke2e") }()
		if o, err := run(t, 30*time.Second, nil, "incus", "exec", h.name, "--", "systemctl", "restart", "rookeryd"); err != nil {
			t.Fatalf("restart rookeryd: %v %s", err, o)
		}
		waitFor(h.name+" links over websocket", func() error {
			if tr, err := link(h.name); err != nil || tr != "websocket" {
				return fmt.Errorf("transport %q: %v", tr, err)
			}
			return nil
		})
	})
	timed(t, "every host links again after the hub restarts", func() {
		if o, err := inside(t, time.Minute, "systemctl restart rookery-hub"); err != nil {
			t.Fatalf("restart the hub: %v %s", err, o)
		}
		for _, b := range hostBoxes {
			waitFor(b.name+" answers again", func() error {
				if out, errOut, code := rk(t, ctx, nil, "exec", b.name, "--", "true"); code != 0 {
					return fmt.Errorf("exec: %s%s", out, errOut)
				}
				return nil
			})
		}
	})
}
