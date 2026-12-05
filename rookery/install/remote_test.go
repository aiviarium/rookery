package install

import (
	"bytes"
	"context"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/mesh/pki"
)

// fakeServer answers the commands InstallRemote runs over SSH.
type fakeServer struct {
	files map[string][]byte
	cmds  []string
	key   pki.KeyPair
}

func (f *fakeServer) ssh(_ context.Context, stdin io.Reader, out io.Writer, args ...string) ([]byte, error) {
	cmd := args[len(args)-1]
	f.cmds = append(f.cmds, cmd)
	switch {
	case strings.HasPrefix(cmd, "sha256sum"):
		return nil, nil
	case strings.Contains(cmd, "cat > "):
		b, _ := io.ReadAll(stdin)
		path := strings.ReplaceAll(strings.Fields(cmd[strings.Index(cmd, "cat > ")+6:])[0], "'", "")
		f.files[strings.TrimSuffix(path, ".new")] = b
		return nil, nil
	case strings.HasSuffix(cmd, "mesh keygen"):
		return f.key.PublicPEM(), nil
	case strings.Contains(cmd, "'server' 'install'"):
		if out != nil {
			_, _ = io.WriteString(out, "Rookery is installed.\n")
		}
		return nil, nil
	case strings.Contains(cmd, "mesh invite"):
		return []byte(`{"token": "rkinv1.x", "expiresAt": "2026-11-30T00:00:00Z", "uses": 1}`), nil
	case strings.HasPrefix(cmd, "cat ") && strings.HasSuffix(cmd, "addrs.json'"):
		return []byte(`{"websocket": "wss://hub.example.com:7443/sparrow/ws", "webtransport": "https://hub.example.com:7443/sparrow/wt", "pin": "00", "listeners": [{"websocket": "wss://hub.mesh.internal:7443/sparrow/ws", "webtransport": "https://hub.mesh.internal:7443/sparrow/wt"}]}`), nil
	}
	return nil, nil
}

func TestInstallRemote(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	kp, err := pki.NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeServer{files: map[string][]byte{}, key: kp}
	bin := filepath.Join(t.TempDir(), "rookery")
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r, err := InstallRemote(context.Background(), RemoteOptions{Target: "root@203.0.113.7", Binary: bin, SSH: f.ssh, Out: &out,
		Answers: Answers{AdminEmail: "ada@example.com"}, InviteName: "laptop"})
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if r.Invite.Token != "rkinv1.x" || r.Address != "203.0.113.7" || r.Edge != "https://hub.example.com:7443" {
		t.Fatalf("remote %+v", r)
	}
	// Only certificates go to the server, never the offline key.
	ca, err := pki.LoadCA(filepath.Join(r.Dir, "offline-ca.crt"), filepath.Join(r.Dir, "offline-ca.key"))
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range f.files {
		if bytes.Contains(b, ca.KeyPEM()) || bytes.Contains(b, []byte("PRIVATE KEY")) {
			t.Fatalf("%s on the server holds a private key", p)
		}
	}
	crt, err := pki.ParseCertificate(f.files[RemoteDir+"/control.crt"])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(crt.PublicKey(), kp.Public) || crt.Networks()[0].Addr() != netip.MustParseAddr("10.42.0.1") {
		t.Fatalf("control certificate %v %v", crt.Networks(), crt.Groups())
	}
	if err := pki.Verify(crt, nil, nil, crt.NotBefore()); err == nil {
		t.Fatal("a certificate verifies without its CA")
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
	for _, want := range []string{"'--offline-ca' '" + RemoteDir + "/offline-ca.crt'", "'--control-cert'", "'--no-firewall-confirm'", "'--no-invite'", "'--address' '203.0.113.7'", "'--admin-email' 'ada@example.com'"} {
		if !strings.Contains(install, want) {
			t.Errorf("the install lacks %s: %s", want, install)
		}
	}
	if strings.Contains(install, "--hub-port") {
		t.Errorf("a default port was passed: %s", install)
	}
	last := f.cmds[len(f.cmds)-3 : len(f.cmds)-1]
	if !strings.Contains(last[0], "server firewall confirm") || !strings.Contains(last[1], "mesh invite --local --json --name 'laptop'") {
		t.Fatalf("the last commands: %q", last)
	}
	// A second run keeps the same offline CA; a private one has no edge.
	if r, err := InstallRemote(context.Background(), RemoteOptions{Target: "root@203.0.113.7", Binary: bin, SSH: f.ssh, Answers: Answers{Private: true}}); err != nil || r.Edge != "" {
		t.Fatal(err)
	}
	if !strings.Contains(f.cmds[len(f.cmds)-2], "'--private'") && !strings.Contains(strings.Join(f.cmds, "\n"), "'--private'") {
		t.Fatal("--private was not passed on")
	}
	again, err := pki.LoadCA(filepath.Join(r.Dir, "offline-ca.crt"), filepath.Join(r.Dir, "offline-ca.key"))
	if err != nil || again.Fingerprint() != ca.Fingerprint() {
		t.Fatalf("the offline CA changed: %v", err)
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
	if _, err := InstallRemote(context.Background(), RemoteOptions{Target: "root@203.0.113.7", SSH: f.ssh, Answers: Answers{Single: true}}); !IsUsage(err) {
		t.Fatalf("--single over SSH: %v", err)
	}
}
