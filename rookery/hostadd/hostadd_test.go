package hostadd_test

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/aiviarium/rookery/rookery/hostadd"
	"github.com/aiviarium/rookery/rookery/hostadd/hostaddtest"
)

func TestAdd(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	hk := hostaddtest.Signer(t)
	srv := hostaddtest.New(t, hk, "once")
	dir := t.TempDir()
	bin := filepath.Join(dir, "rookery")
	if err := os.WriteFile(bin, []byte("the binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out bytes.Buffer
	o := hostadd.Options{Target: "root@" + srv.Addr, Password: []byte("once"), Agent: "ada", Name: "web-1", Binary: bin,
		Dir: filepath.Join(dir, "ssh"), Out: &out}
	if err := hostadd.Add(ctx, "rk-invite-token", o); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if j := srv.Joined(); j != hostadd.RemoteBinary+" host join --agent 'ada' --name 'web-1' - < rk-invite-token" {
		t.Fatalf("joined: %q", j)
	}
	if string(srv.Binary()) != "the binary" || len(srv.Keys()) != 1 {
		t.Fatalf("binary %q, keys %d", srv.Binary(), len(srv.Keys()))
	}
	if !strings.Contains(out.String(), "Recorded") || !strings.Contains(out.String(), "Installed Rookery's SSH key") {
		t.Fatalf("output:\n%s", out.String())
	}
	if strings.Contains(out.String(), "post-quantum") {
		t.Fatalf("a warning about the key exchange with a host that has a hybrid one:\n%s", out.String())
	}
	for _, c := range srv.Commands() {
		if strings.Contains(c, "once") {
			t.Fatalf("the password is in a command: %q", c)
		}
	}
	if strings.Contains(out.String(), "once") {
		t.Fatalf("the password is in the output:\n%s", out.String())
	}

	// From now on Rookery's own key logs in; no password.
	o.Password = nil
	c, err := hostadd.Dial(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if !c.ByOwnKey {
		t.Fatal("Rookery's key did not log in")
	}
	if c.KeyExchange != ssh.KeyExchangeMLKEM768X25519 {
		t.Fatalf("negotiated %s, want %s", c.KeyExchange, ssh.KeyExchangeMLKEM768X25519)
	}
	c.Close()

	// A host that answers with another key is refused.
	other := hostaddtest.New(t, hostaddtest.Signer(t), "")
	_, port, _ := net.SplitHostPort(other.Addr)
	kh, _ := os.ReadFile(filepath.Join(dir, "ssh", hostadd.KnownHostsName))
	_, oldPort, _ := net.SplitHostPort(srv.Addr)
	if err := os.WriteFile(filepath.Join(dir, "ssh", hostadd.KnownHostsName), []byte(strings.ReplaceAll(string(kh), "]:"+oldPort, "]:"+port)), 0o600); err != nil {
		t.Fatal(err)
	}
	other.SetKeys(srv.Keys())
	if _, err := hostadd.Dial(ctx, hostadd.Options{Target: "root@" + other.Addr, Dir: filepath.Join(dir, "ssh")}); err == nil || !strings.Contains(err.Error(), "not the one recorded") {
		t.Fatalf("a changed host key: %v", err)
	}
	// Probe says so, without logging in.
	hk2, err := hostadd.Probe(ctx, hostadd.Options{Target: other.Addr, Dir: filepath.Join(dir, "ssh")})
	if err != nil {
		t.Fatal(err)
	}
	if !hk2.Changed || hk2.Known || hk2.Fingerprint != ssh.FingerprintSHA256(other.HostKey.PublicKey()) {
		t.Fatalf("probe of a changed key: %+v", hk2)
	}
}

// A host whose OpenSSH has no post-quantum key exchange still enrols, with
// a warning that the login carrying the invite was classical.
func TestClassicalKeyExchangeWarns(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	srv := hostaddtest.New(t, hostaddtest.Signer(t), "once", ssh.KeyExchangeCurve25519)
	dir := t.TempDir()
	bin := filepath.Join(dir, "rookery")
	if err := os.WriteFile(bin, []byte("the binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out bytes.Buffer
	o := hostadd.Options{Target: "root@" + srv.Addr, Password: []byte("once"), Name: "web-2", Binary: bin,
		Dir: filepath.Join(dir, "ssh"), Out: &out}
	if err := hostadd.Add(ctx, "rk-invite-token", o); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if srv.Joined() == "" {
		t.Fatal("the host did not join")
	}
	if !strings.Contains(out.String(), "Warning: "+srv.Addr+" offers no post-quantum key exchange (it negotiated curve25519-sha256") {
		t.Fatalf("no warning about the classical key exchange:\n%s", out.String())
	}
}

// TestConfirmedHostKey: Probe reads the key of a host not recorded; Dial
// with the fingerprint confirmed records it, and another one is refused
// without recording anything.
func TestConfirmedHostKey(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir := filepath.Join(t.TempDir(), "ssh")
	srv := hostaddtest.New(t, hostaddtest.Signer(t), "pw")
	want := ssh.FingerprintSHA256(srv.HostKey.PublicKey())
	hk, err := hostadd.Probe(ctx, hostadd.Options{Target: srv.Addr, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if hk.Known || hk.Changed || hk.Fingerprint != want || hk.Algorithm != "ssh-ed25519" || hk.Address != srv.Addr {
		t.Fatalf("probe: %+v", hk)
	}
	if len(srv.Passwords()) != 0 {
		t.Fatal("the probe tried to log in")
	}

	wrong := ssh.FingerprintSHA256(hostaddtest.Signer(t).PublicKey())
	o := hostadd.Options{Target: srv.Addr, Dir: dir, Password: []byte("pw"), HostKey: wrong, NoAgent: true}
	if _, err := hostadd.Dial(ctx, o); err == nil || !strings.Contains(err.Error(), "not the "+wrong+" confirmed") {
		t.Fatalf("a key not confirmed: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, hostadd.KnownHostsName)); len(b) != 0 {
		t.Fatalf("a key not confirmed was recorded: %s", b)
	}
	o.HostKey = want
	c, err := hostadd.Dial(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if hk, err := hostadd.Probe(ctx, hostadd.Options{Target: srv.Addr, Dir: dir}); err != nil || !hk.Known {
		t.Fatalf("after: %+v %v", hk, err)
	}
	line, fp, err := hostadd.PublicKey(dir)
	if err != nil || !strings.HasPrefix(line, "ssh-ed25519 ") || !strings.HasPrefix(fp, "SHA256:") {
		t.Fatalf("public key: %q %q %v", line, fp, err)
	}
}
