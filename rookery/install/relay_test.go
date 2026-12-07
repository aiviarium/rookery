package install

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/relay"
)

// The relay host's firewall admits exactly the ports the relay serves, the
// web ports and SSH, with loopback, established connections and DHCP, and
// nothing else.
func TestRelayFirewallRules(t *testing.T) {
	r := RelayFirewallRules(22, 7443, 7445)
	for _, want := range []string{
		"table inet " + RelayFirewallTable,
		"delete table inet " + RelayFirewallTable,
		"policy drop",
		`iif "lo" accept`,
		"ct state established,related accept",
		"meta l4proto { icmp, ipv6-icmp } accept",
		"tcp dport 22 accept",
		"tcp dport 80 accept",
		"tcp dport 443 accept",
		"tcp dport 7443 accept",
		"udp dport 7443 accept",
		"tcp dport 7445 accept",
		"udp dport 7445 accept",
		"udp sport { 67, 547 } udp dport { 68, 546 } accept",
	} {
		if !strings.Contains(r, want) {
			t.Errorf("the rules lack %q:\n%s", want, r)
		}
	}
	for _, no := range []string{"4242", "nebula1", "docker0", "br-*", "incusbr"} {
		if strings.Contains(r, no) {
			t.Errorf("the relay's rules have %q:\n%s", no, r)
		}
	}
	want := []int{22, 68, 80, 443, 546, 7443, 7445}
	got := dports(r)
	for _, p := range want {
		if !got[p] {
			t.Errorf("the rules do not admit port %d:\n%s", p, r)
		}
	}
	if len(got) != len(want) {
		t.Errorf("the rules admit %v, want %v", got, want)
	}
	if r := RelayFirewallRules(2222, 8443, 9445); !strings.Contains(r, "tcp dport 2222 accept") || !strings.Contains(r, "udp dport 9445 accept") || !strings.Contains(r, "tcp dport 8443 accept") {
		t.Errorf("the given ports are not the ones admitted:\n%s", r)
	}
}

// dports reads every destination port a script names, after "dport".
func dports(script string) map[int]bool {
	got := map[int]bool{}
	for _, line := range strings.Split(script, "\n") {
		k := strings.Index(line, "dport")
		if k < 0 {
			continue
		}
		for _, f := range strings.Fields(line[k+len("dport"):]) {
			for _, n := range strings.Split(strings.Trim(f, "{}, "), ",") {
				if p, err := strconv.Atoi(n); err == nil {
					got[p] = true
				}
			}
		}
	}
	return got
}

// The relay's install writes its firewall rules and unit and enables them;
// a second run leaves the file in place.
func TestRelayFirewallInstall(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "relay-firewall.nft")
	units := filepath.Join(dir, "systemd")
	if err := os.MkdirAll(units, 0o755); err != nil {
		t.Fatal(err)
	}
	sys := &fakeSystem{}
	i := &Installer{sys: sys}
	c := RelayConfig{HubPort: 7443, LinkPort: 7445}
	if err := i.relayFirewall(context.Background(), c, file, units); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "tcp dport 7445 accept") || !strings.Contains(string(b), "tcp dport 7443 accept") {
		t.Fatalf("the rules lack the relay's ports:\n%s", b)
	}
	unit := filepath.Join(units, RelayFirewallUnit)
	if _, err := os.Stat(unit); err != nil {
		t.Fatalf("the unit was not written: %v", err)
	}
	for _, want := range [][]string{{"systemctl", "daemon-reload"}, {"systemctl", "enable", RelayFirewallUnit}, {"systemctl", "restart", RelayFirewallUnit}} {
		if !slices.ContainsFunc(sys.calls, func(c []string) bool { return slices.Equal(c, want) }) {
			t.Errorf("the install ran no %v: %v", want, sys.calls)
		}
	}
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := i.relayFirewall(context.Background(), c, file, units); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("a second install rewrote the unchanged rules file")
	}
}

// The relay's address is --address when given, else the SSH target's first
// globally routable address, and an error asks for --address when there is
// none: the raw target is never the address.
func TestRelayRemoteAddress(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "rookery")
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := relay.Link{Address: "198.51.100.7", Port: relay.DefaultLinkPort, Pin: strings.Repeat("ab", 32), Token: "made-up-token"}.String()
	for _, c := range []struct {
		name  string
		given string
		ips   []string
		want  string
		err   string
	}{
		{name: "given", given: "203.0.113.9", ips: []string{"192.0.2.10"}, want: "203.0.113.9"},
		{name: "resolved", ips: []string{"127.0.0.1", "192.0.2.10", "203.0.113.4"}, want: "192.0.2.10"},
		{name: "none", ips: []string{"127.0.0.1", "10.0.0.5"}, err: "no globally routable address"},
	} {
		t.Run(c.name, func(t *testing.T) {
			lookupHost = func(_ context.Context, host string) ([]string, error) {
				if host != "relay.example.test" {
					t.Errorf("resolved %q, want the SSH target's host name", host)
				}
				return c.ips, nil
			}
			t.Cleanup(func() { lookupHost = net.DefaultResolver.LookupHost })
			var cmds []string
			ssh := func(_ context.Context, _ io.Reader, _ io.Writer, args ...string) ([]byte, error) {
				cmd := args[len(args)-1]
				cmds = append(cmds, cmd)
				if strings.Contains(cmd, "'relay' 'install'") {
					return []byte(link + "\n"), nil
				}
				return nil, nil
			}
			_, err := RelayInstallRemote(context.Background(), RemoteOptions{Target: "root@relay.example.test", Binary: bin, SSH: ssh},
				RelayConfig{Address: c.given})
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) || !strings.Contains(err.Error(), "--address") {
					t.Fatalf("err = %v, want one asking for --address", err)
				}
				if len(cmds) != 0 {
					t.Fatalf("ssh ran %v", cmds)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			install := cmds[len(cmds)-1]
			if !strings.Contains(install, "'--address' '"+c.want+"'") || strings.Contains(install, "relay.example.test") {
				t.Fatalf("the install ran with another address: %s", install)
			}
		})
	}
}
