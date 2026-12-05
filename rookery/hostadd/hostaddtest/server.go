// Package hostaddtest is an SSH server for tests of enrolling over SSH: it
// answers the commands hostadd.Add runs as a fresh host would, and records
// them.
package hostaddtest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/aiviarium/rookery/rookery/hostadd"
)

// Server is a fake host's SSH server on 127.0.0.1.
type Server struct {
	t    testing.TB
	Addr string
	// HostKey is its host key.
	HostKey ssh.Signer
	// Password is the one password it takes, "" for none.
	Password string
	// OnJoin runs for rookery host join with the invite it read, and
	// returns its output; nil answers "Enrolled.".
	OnJoin func(cmd, token string) (string, uint32)

	mu       sync.Mutex
	keys     [][]byte // authorized
	binary   []byte
	joined   string
	commands []string
	// passwords are the passwords clients tried.
	passwords []string
}

// Signer makes an ed25519 key.
func Signer(t testing.TB) ssh.Signer {
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// New starts a server with the host key hostKey that takes password. With
// kex it offers only those key exchanges, such as an OpenSSH before 9.9
// that has no post-quantum one.
func New(t testing.TB, hostKey ssh.Signer, password string, kex ...string) *Server {
	s := &Server{t: t, HostKey: hostKey, Password: password}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			s.mu.Lock()
			s.passwords = append(s.passwords, string(pw))
			s.mu.Unlock()
			if s.Password != "" && string(pw) == s.Password {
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
	if len(kex) > 0 {
		cfg.KeyExchanges = kex
	}
	cfg.AddHostKey(hostKey)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	s.Addr = ln.Addr().String()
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

// Authorize lets key log in.
func (s *Server) Authorize(key ssh.PublicKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = append(s.keys, key.Marshal())
}

// Keys are the keys that may log in, marshalled.
func (s *Server) Keys() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte{}, s.keys...)
}

// SetKeys replaces the keys that may log in.
func (s *Server) SetKeys(k [][]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = k
}

// Binary is what was copied to the host.
func (s *Server) Binary() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.binary
}

// Joined is the join command with the invite it read, as "CMD < TOKEN".
func (s *Server) Joined() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.joined
}

// Commands are the commands run, in order.
func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.commands...)
}

// Passwords are the passwords clients tried.
func (s *Server) Passwords() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.passwords...)
}

func (s *Server) serve(c net.Conn, cfg *ssh.ServerConfig) {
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

func (s *Server) exec(cmd string, ch ssh.Channel) uint32 {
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
		s.Authorize(k)
	case strings.HasPrefix(cmd, "sha256sum"):
	case strings.HasPrefix(cmd, "t=$(mktemp)"):
		b, _ := io.ReadAll(ch)
		s.mu.Lock()
		s.binary = b
		s.mu.Unlock()
		_, _ = io.WriteString(ch, "/tmp/rookery.x\n")
	case strings.HasPrefix(cmd, "install -m 0755"):
	case strings.HasPrefix(cmd, hostadd.RemoteBinary+" host join"):
		b := make([]byte, 512)
		n, _ := ch.Read(b)
		token := strings.TrimSpace(string(b[:n]))
		s.mu.Lock()
		s.joined = cmd + " < " + token
		join := s.OnJoin
		s.mu.Unlock()
		if join == nil {
			_, _ = io.WriteString(ch, "Enrolled.\n")
			return 0
		}
		out, code := join(cmd, token)
		_, _ = io.WriteString(ch, out)
		return code
	default:
		_, _ = io.WriteString(ch.Stderr(), "unknown command")
		return 127
	}
	return 0
}
