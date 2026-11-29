package hostadd_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/aiviarium/rookery/rookery/hostadd"
)

// server is an SSH server that answers the commands Add runs, as a fresh
// host would.
type server struct {
	t        *testing.T
	addr     string
	mu       sync.Mutex
	keys     [][]byte // authorized
	binary   []byte
	joined   string
	commands []string
}

func newServer(t *testing.T, hostKey ssh.Signer) *server {
	s := &server{t: t}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if string(pw) == "once" {
				return nil, nil
			}
			return nil, io.EOF
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, a := range s.keys {
				if bytes.Equal(a, k.Marshal()) {
					return nil, nil
				}
			}
			return nil, io.EOF
		},
	}
	cfg.AddHostKey(hostKey)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	s.addr = ln.Addr().String()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c, cfg)
		}
	}()
	return s
}

func (s *server) serve(c net.Conn, cfg *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer ch.Close()
			for r := range creqs {
				if r.Type != "exec" {
					_ = r.Reply(false, nil)
					continue
				}
				cmd := string(r.Payload[4:])
				_ = r.Reply(true, nil)
				code := s.exec(cmd, ch)
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ C uint32 }{code}))
				return
			}
		}()
	}
}

func (s *server) exec(cmd string, ch ssh.Channel) uint32 {
	s.mu.Lock()
	s.commands = append(s.commands, cmd)
	s.mu.Unlock()
	switch {
	case cmd == "id -u":
		_, _ = io.WriteString(ch, "0\n")
	case cmd == "uname -m":
		m := "x86_64"
		if runtime.GOARCH == "arm64" {
			m = "aarch64"
		}
		_, _ = io.WriteString(ch, m+"\n")
	case strings.HasPrefix(cmd, "umask 077"):
		line := strings.SplitN(cmd, "'", 3)[1]
		k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil {
			s.t.Errorf("the key to install: %v", err)
			return 1
		}
		s.mu.Lock()
		s.keys = append(s.keys, k.Marshal())
		s.mu.Unlock()
	case strings.HasPrefix(cmd, "sha256sum"):
	case strings.HasPrefix(cmd, "t=$(mktemp)"):
		b, _ := io.ReadAll(ch)
		s.mu.Lock()
		s.binary = b
		s.mu.Unlock()
		_, _ = io.WriteString(ch, "/tmp/rookery.x\n")
	case strings.HasPrefix(cmd, "install -m 0755"):
	case strings.HasPrefix(cmd, hostadd.RemoteBinary+" host join"):
		b := make([]byte, 64)
		n, _ := ch.Read(b)
		s.mu.Lock()
		s.joined = cmd + " < " + strings.TrimSpace(string(b[:n]))
		s.mu.Unlock()
		_, _ = io.WriteString(ch, "Enrolled.\n")
	default:
		_, _ = io.WriteString(ch.Stderr(), "unknown command")
		return 127
	}
	return 0
}

func signer(t *testing.T) ssh.Signer {
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAdd(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "")
	hk := signer(t)
	srv := newServer(t, hk)
	dir := t.TempDir()
	bin := filepath.Join(dir, "rookery")
	if err := os.WriteFile(bin, []byte("the binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out bytes.Buffer
	o := hostadd.Options{Target: "root@" + srv.addr, Password: []byte("once"), Agent: "ada", Name: "web-1", Binary: bin,
		Dir: filepath.Join(dir, "ssh"), Out: &out}
	if err := hostadd.Add(ctx, "rk-invite-token", o); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	srv.mu.Lock()
	joined, binary, nkeys := srv.joined, srv.binary, len(srv.keys)
	srv.mu.Unlock()
	if joined != hostadd.RemoteBinary+" host join --agent 'ada' --name 'web-1' - < rk-invite-token" {
		t.Fatalf("joined: %q", joined)
	}
	if string(binary) != "the binary" || nkeys != 1 {
		t.Fatalf("binary %q, keys %d", binary, nkeys)
	}
	if !strings.Contains(out.String(), "Recorded") || !strings.Contains(out.String(), "Installed Rookery's SSH key") {
		t.Fatalf("output:\n%s", out.String())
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
	c.Close()

	// A host that answers with another key is refused.
	other := newServer(t, signer(t))
	_, port, _ := net.SplitHostPort(other.addr)
	kh, _ := os.ReadFile(filepath.Join(dir, "ssh", hostadd.KnownHostsName))
	_, oldPort, _ := net.SplitHostPort(srv.addr)
	if err := os.WriteFile(filepath.Join(dir, "ssh", hostadd.KnownHostsName), []byte(strings.ReplaceAll(string(kh), "]:"+oldPort, "]:"+port)), 0o600); err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	keys := srv.keys
	srv.mu.Unlock()
	other.mu.Lock()
	other.keys = keys
	other.mu.Unlock()
	if _, err := hostadd.Dial(ctx, hostadd.Options{Target: "root@" + other.addr, Dir: filepath.Join(dir, "ssh")}); err == nil || !strings.Contains(err.Error(), "not the one recorded") {
		t.Fatalf("a changed host key: %v", err)
	}
}
