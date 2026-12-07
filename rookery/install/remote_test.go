package install

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/relay"
)

// fakeServer answers the commands InstallRemote runs over SSH.
type fakeServer struct {
	files map[string][]byte
	cmds  []string
	// installIn is what the install read on standard input.
	installIn string
}

func (f *fakeServer) ssh(_ context.Context, stdin io.Reader, out io.Writer, args ...string) ([]byte, error) {
	cmd := args[len(args)-1]
	f.cmds = append(f.cmds, cmd)
	switch {
	case strings.HasPrefix(cmd, "sha256sum"):
		return nil, nil
	case strings.HasPrefix(cmd, "cat ") && strings.HasSuffix(cmd, "ca.pem'"):
		return []byte("-----BEGIN CERTIFICATE-----\n"), nil
	case strings.Contains(cmd, "cat > "):
		b, _ := io.ReadAll(stdin)
		path := strings.ReplaceAll(strings.Fields(cmd[strings.Index(cmd, "cat > ")+6:])[0], "'", "")
		f.files[strings.TrimSuffix(path, ".new")] = b
		return nil, nil
	case strings.Contains(cmd, "'server' 'install'"):
		if stdin != nil {
			b, _ := io.ReadAll(stdin)
			f.installIn = string(b)
		}
		if out != nil {
			_, _ = io.WriteString(out, "Rookery is installed.\n")
		}
		return nil, nil
	case strings.HasPrefix(cmd, "cat ") && strings.HasSuffix(cmd, "addrs.json'"):
		return []byte(`{"websocket": "wss://hub.example.com:7443/sparrow/ws", "webtransport": "https://hub.example.com:7443/sparrow/wt", "pin": "00", "listeners": [{"websocket": "wss://localhost:7443/sparrow/ws", "webtransport": "https://localhost:7443/sparrow/wt"}]}`), nil
	}
	return nil, nil
}

// A server gets no mesh: no offline CA, no control host's certificate and
// no invite, and the result is the edge and its pin.
func TestInstallRemoteWithoutMesh(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := &fakeServer{files: map[string][]byte{}}
	bin := filepath.Join(t.TempDir(), "rookery")
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r, err := InstallRemote(context.Background(), RemoteOptions{Target: "root@203.0.113.7", Binary: bin, SSH: f.ssh, Out: &out,
		Answers: Answers{AdminEmail: "ada@example.com"}})
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if r.Edge != "https://hub.example.com:7443" || r.Pin != "00" || r.CAFile != "" {
		t.Fatalf("remote %+v", r)
	}
	all := strings.Join(f.cmds, "\n")
	for _, no := range []string{"mesh keygen", "mesh invite", "--offline-ca", "--overlay"} {
		if strings.Contains(all, no) {
			t.Errorf("a server without a mesh got %s:\n%s", no, all)
		}
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "offline-ca.key")); err == nil {
		t.Error("an offline CA was made for a server without a mesh")
	}
	// A relay's link goes on the install's standard input, never in its
	// arguments, and the relay's address is the edge.
	link := relay.Link{Address: "198.51.100.7", Port: relay.DefaultLinkPort, Pin: strings.Repeat("ab", 32), Token: "made-up-pairing-token"}.String()
	f.cmds = nil
	if _, err := InstallRemote(context.Background(), RemoteOptions{Target: "root@203.0.113.7", Binary: bin, SSH: f.ssh,
		Answers: Answers{AdminEmail: "ada@example.com", RelayLink: link}}); err != nil {
		t.Fatal(err)
	}
	all = strings.Join(f.cmds, "\n")
	if strings.Contains(all, "made-up-pairing-token") || strings.Contains(all, link) || !strings.Contains(all, "'--relay'") {
		t.Errorf("the relay link went in the arguments, or --relay is missing:\n%s", all)
	}
	if strings.TrimSpace(f.installIn) != link {
		t.Errorf("the install read %q on standard input", f.installIn)
	}
	// A private edge brings Rookery's CA home.
	r, err = InstallRemote(context.Background(), RemoteOptions{Target: "root@203.0.113.7", Binary: bin, SSH: f.ssh,
		Answers: Answers{AdminEmail: "ada@example.com", Private: true, EdgeAddress: "10.8.0.1"}})
	if err != nil || r.CAFile == "" {
		t.Fatalf("private: %v %+v", err, r)
	}
}

func TestInstallRemote(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := &fakeServer{files: map[string][]byte{}}
	bin := filepath.Join(t.TempDir(), "rookery")
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r, err := InstallRemote(context.Background(), RemoteOptions{Target: "root@203.0.113.7", Binary: bin, SSH: f.ssh, Out: &out,
		Answers: Answers{AdminEmail: "ada@example.com"}})
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if r.Address != "203.0.113.7" || r.Edge != "https://hub.example.com:7443" {
		t.Fatalf("remote %+v", r)
	}
	if !bytes.Equal(f.files[RemoteDir+"/rookery"], []byte("binary")) {
		t.Fatal("the binary did not go to the server")
	}
	var install string
	for _, c := range f.cmds {
		if strings.Contains(c, "'server' 'install'") {
			install = c
		}
	}
	for _, want := range []string{"'--no-firewall-confirm'", "'--address' '203.0.113.7'", "'--admin-email' 'ada@example.com'"} {
		if !strings.Contains(install, want) {
			t.Errorf("the install lacks %s: %s", want, install)
		}
	}
	if strings.Contains(install, "--hub-port") {
		t.Errorf("a default port was passed: %s", install)
	}
	if last := f.cmds[len(f.cmds)-2]; !strings.Contains(last, "server firewall confirm") {
		t.Fatalf("the last commands: %q", f.cmds)
	}
	// --nest and its name and features go on to the server's install; the
	// name's default is the server's host name, so it is not passed.
	f.cmds = nil
	if _, err := InstallRemote(context.Background(), RemoteOptions{Target: "root@203.0.113.7", Binary: bin, SSH: f.ssh,
		Answers: Answers{AdminEmail: "ada@example.com", Nest: true, NestFeatures: []string{"incus/server"}}}); err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(f.cmds, "\n"); !strings.Contains(all, "'--nest' '--nest-feature' 'incus/server'") || strings.Contains(all, "--nest-name") {
		t.Fatalf("--nest was not passed on as it was given:\n%s", all)
	}
}
