package install

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/relay"
)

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
