// Package hostadd enrols a host over SSH (`rookery host add`): first
// contact with the host's SSH, which is the only time Rookery uses it.
// It logs in with Rookery's own key, an agent's key, a key file or a
// password given once; records the host key on first use and refuses a
// changed one; installs Rookery's key for break-glass; copies this
// rookery binary over; and runs `rookery host join` there with a one-time
// invite on its standard input, so the invite never shows in a process
// list. After that the host dials in and SSH is not needed.
package hostadd

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// RemoteBinary is where the rookery binary goes on the host.
const RemoteBinary = "/usr/local/bin/rookery"

// Timeouts: dialing, one command, and the join.
const (
	DialTimeout    = 20 * time.Second
	CommandTimeout = 2 * time.Minute
	JoinTimeout    = 3 * time.Minute
)

// Options configure Add.
type Options struct {
	// Target is [USER@]HOST; the user is root by default.
	Target string
	Port   int
	// KeyFile is a private key to log in with, besides Rookery's own
	// and an agent's.
	KeyFile string
	// Password, if set, is tried once; Rookery's key is installed with
	// it, and it is not kept.
	Password []byte
	// Agent is the host's agent account; "" lets join pick (agent).
	Agent string
	// Name is the host's name in Rookery, for its certificate.
	Name string
	// Binary is the rookery binary for the host (default this one).
	Binary string
	// Dir keeps Rookery's SSH key and the hosts' keys (default
	// ~/.config/rookery/ssh).
	Dir string
	// HostKey, if set, is the SHA256 fingerprint of the host key someone
	// confirmed (from Probe). A host not recorded yet must answer with
	// it; without it the first key is trusted and recorded.
	HostKey string
	// NoAgent leaves ssh-agent out, for rookery serve, whose keys are
	// its own.
	NoAgent bool
	Out     io.Writer
}

// Paths in Dir.
const (
	KeyName        = "id_ed25519"
	KnownHostsName = "known_hosts"
)

func (o *Options) target() (user, addr string) {
	user, host, ok := strings.Cut(o.Target, "@")
	if !ok {
		user, host = "root", o.Target
	}
	port := o.Port
	if port == 0 {
		port = 22
	}
	if h, p, err := net.SplitHostPort(host); err == nil {
		host = h
		if n, err := strconv.Atoi(p); err == nil && o.Port == 0 {
			port = n
		}
	}
	return user, net.JoinHostPort(host, strconv.Itoa(port))
}

func (o *Options) dir() (string, error) {
	if o.Dir != "" {
		return o.Dir, nil
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfg, "rookery", "ssh"), nil
}

// Key returns Rookery's SSH key in dir, making it the first time.
func Key(dir string) (ssh.Signer, error) {
	p := filepath.Join(dir, KeyName)
	if b, err := os.ReadFile(p); err == nil {
		return ssh.ParsePrivateKey(b)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	blk, err := ssh.MarshalPrivateKey(priv, "rookery")
	if err != nil {
		return nil, err
	}
	b := pem.EncodeToMemory(blk)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return nil, err
	}
	s, err := ssh.ParsePrivateKey(b)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(p+".pub", ssh.MarshalAuthorizedKey(s.PublicKey()), 0o644); err != nil {
		return nil, err
	}
	return s, nil
}

// PublicKey is Rookery's public SSH key in dir, as an authorized_keys
// line, with its fingerprint; it is made the first time.
func PublicKey(dir string) (line, fingerprint string, err error) {
	s, err := Key(dir)
	if err != nil {
		return "", "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey()))), ssh.FingerprintSHA256(s.PublicKey()), nil
}

// HostKey is a host's SSH host key as Probe read it.
type HostKey struct {
	// Address is host:port.
	Address     string
	Algorithm   string
	Fingerprint string
	// Known says this key is the one recorded for the address.
	Known bool
	// Changed says another key is recorded for the address.
	Changed bool
}

// errProbed ends a probe's handshake once the host key is read.
var errProbed = errors.New("host key read")

// Probe reads the host key of o.Target's SSH server without logging in,
// and says whether it is the one recorded in o.Dir.
func Probe(ctx context.Context, o Options) (HostKey, error) {
	_, addr := o.target()
	hk := HostKey{Address: addr}
	dir, err := o.dir()
	if err != nil {
		return hk, err
	}
	path := filepath.Join(dir, KnownHostsName)
	var check ssh.HostKeyCallback
	if _, err := os.Stat(path); err == nil {
		if check, err = knownhosts.New(path); err != nil {
			return hk, err
		}
	}
	cfg := &ssh.ClientConfig{User: "rookery", Timeout: DialTimeout,
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			hk.Algorithm, hk.Fingerprint = key.Type(), ssh.FingerprintSHA256(key)
			if check != nil {
				err := check(hostname, remote, key)
				var ke *knownhosts.KeyError
				switch {
				case err == nil:
					hk.Known = true
				case errors.As(err, &ke) && len(ke.Want) > 0:
					hk.Changed = true
				}
			}
			return errProbed
		}}
	d := net.Dialer{Timeout: DialTimeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return hk, fmt.Errorf("ssh %s: %w", addr, err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(DialTimeout))
	}
	_, _, _, err = ssh.NewClientConn(conn, addr, cfg)
	if hk.Fingerprint == "" {
		if err == nil {
			err = errors.New("no host key")
		}
		return hk, fmt.Errorf("ssh %s: %w", addr, err)
	}
	return hk, nil
}

// hostKeys checks a host's key against those recorded, and records it
// the first time: any key, or only want when it is set.
func hostKeys(path, want string, out io.Writer) (ssh.HostKeyCallback, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDONLY, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	check, err := knownhosts.New(path)
	if err != nil {
		return nil, err
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := check(hostname, remote, key)
		var ke *knownhosts.KeyError
		if errors.As(err, &ke) && len(ke.Want) == 0 {
			if fp := ssh.FingerprintSHA256(key); want != "" && fp != want {
				return fmt.Errorf("%s answered with the host key %s, not the %s confirmed: refusing to log in", hostname, fp, want)
			}
			line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
			f, ferr := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
			if ferr != nil {
				return ferr
			}
			defer f.Close()
			if _, ferr := f.WriteString(line + "\n"); ferr != nil {
				return ferr
			}
			fmt.Fprintf(out, "Recorded %s's host key %s in %s.\n", hostname, ssh.FingerprintSHA256(key), path)
			return nil
		}
		if errors.As(err, &ke) {
			return fmt.Errorf("%s's host key %s is not the one recorded in %s: refusing to log in (if the host was reinstalled, remove its line there)",
				hostname, ssh.FingerprintSHA256(key), path)
		}
		return err
	}, nil
}

// Client is an SSH connection to a host being enrolled.
type Client struct {
	c    *ssh.Client
	user string
	// ByOwnKey says whether Rookery's own key logged in.
	ByOwnKey bool
	// KeyExchange is the key exchange the login negotiated, such as
	// mlkem768x25519-sha256.
	KeyExchange string
	key         ssh.Signer
	out         io.Writer
}

// Dial logs in to the host.
func Dial(ctx context.Context, o Options) (*Client, error) {
	if o.Out == nil {
		o.Out = io.Discard
	}
	dir, err := o.dir()
	if err != nil {
		return nil, err
	}
	own, err := Key(dir)
	if err != nil {
		return nil, fmt.Errorf("the SSH key of Rookery: %w", err)
	}
	cb, err := hostKeys(filepath.Join(dir, KnownHostsName), o.HostKey, o.Out)
	if err != nil {
		return nil, err
	}
	user, addr := o.target()
	signers := []ssh.Signer{own}
	if o.KeyFile != "" {
		b, err := os.ReadFile(o.KeyFile)
		if err != nil {
			return nil, err
		}
		s, err := ssh.ParsePrivateKey(b)
		if err != nil {
			return nil, fmt.Errorf("the key %s: %w (a key with a passphrase goes through ssh-agent)", o.KeyFile, err)
		}
		signers = append(signers, s)
	}
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" && !o.NoAgent {
		if c, err := net.Dial("unix", sock); err == nil {
			defer c.Close()
			if more, err := agent.NewClient(c).Signers(); err == nil {
				signers = append(signers, more...)
			}
		}
	}
	var used ssh.PublicKey
	methods := []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
		var out []ssh.Signer
		for _, s := range signers {
			out = append(out, recording{s, &used})
		}
		return out, nil
	})}
	if len(o.Password) > 0 {
		pw := string(o.Password)
		methods = append(methods, ssh.Password(pw), ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
			// A server that asks for the password this way: the password
			// answers its one question, and nothing else is guessed.
			if len(qs) > 1 {
				return nil, errors.New("the host asks more than a password")
			}
			out := make([]string, len(qs))
			for i := range qs {
				out[i] = pw
			}
			return out, nil
		}))
	}
	cfg := &ssh.ClientConfig{User: user, Auth: methods, HostKeyCallback: cb, Timeout: DialTimeout}
	d := net.Dialer{Timeout: DialTimeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("ssh %s: %w", addr, err)
	}
	sc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("ssh %s@%s: %w", user, addr, err)
	}
	c := &Client{c: ssh.NewClient(sc, chans, reqs), user: user, key: own, out: o.Out}
	if a, ok := sc.(ssh.AlgorithmsConnMetadata); ok {
		c.KeyExchange = a.Algorithms().KeyExchange
	}
	if c.KeyExchange != ssh.KeyExchangeMLKEM768X25519 {
		// It still goes on: hosts on OpenSSH before 9.9, such as Ubuntu
		// 24.04, offer no hybrid key exchange (mono#153).
		fmt.Fprintf(o.Out, "Warning: %s offers no post-quantum key exchange (it negotiated %s; OpenSSH has one from 9.9), so this login, which carries the invite, could be decrypted later from a recording.\n", addr, c.KeyExchange)
	}
	c.ByOwnKey = used != nil && bytes.Equal(used.Marshal(), own.PublicKey().Marshal())
	return c, nil
}

// recording is a signer that notes the key the server took.
type recording struct {
	ssh.Signer
	used *ssh.PublicKey
}

func (r recording) Sign(rand io.Reader, data []byte) (*ssh.Signature, error) {
	*r.used = r.PublicKey()
	return r.Signer.Sign(rand, data)
}

// Close ends the connection.
func (c *Client) Close() error { return c.c.Close() }

// Run runs a command and returns its standard output.
func (c *Client) Run(ctx context.Context, timeout time.Duration, stdin io.Reader, cmd string) (string, error) {
	s, err := c.c.NewSession()
	if err != nil {
		return "", err
	}
	defer s.Close()
	var stdout, stderr bytes.Buffer
	s.Stdin, s.Stdout, s.Stderr = stdin, &stdout, &stderr
	done := make(chan error, 1)
	go func() { done <- s.Run(cmd) }()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = s.Signal(ssh.SIGKILL)
		_ = s.Close()
		<-done
		return stdout.String(), fmt.Errorf("%q did not finish within %v", cmd, timeout)
	}
	if err != nil {
		return stdout.String(), fmt.Errorf("%q: %w: %s", cmd, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// stream runs a command with its output going to w.
func (c *Client) stream(ctx context.Context, timeout time.Duration, stdin io.Reader, w io.Writer, cmd string) error {
	s, err := c.c.NewSession()
	if err != nil {
		return err
	}
	defer s.Close()
	lw := &locked{w: w}
	s.Stdin, s.Stdout, s.Stderr = stdin, lw, lw
	done := make(chan error, 1)
	go func() { done <- s.Run(cmd) }()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = s.Signal(ssh.SIGKILL)
		return fmt.Errorf("%q did not finish within %v", cmd, timeout)
	}
}

// locked lets standard output and error share a writer.
type locked struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *locked) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// Quote quotes a word for the remote shell.
func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// archOf maps uname -m to Go's names.
func archOf(m string) string {
	switch strings.TrimSpace(m) {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	}
	return strings.TrimSpace(m)
}

// Add enrols the host at o.Target with a host invite.
func Add(ctx context.Context, token string, o Options) error {
	if o.Out == nil {
		o.Out = io.Discard
	}
	c, err := Dial(ctx, o)
	if err != nil {
		return err
	}
	defer c.Close()
	uid, err := c.Run(ctx, CommandTimeout, nil, "id -u")
	if err != nil {
		return err
	}
	sudo := ""
	if strings.TrimSpace(uid) != "0" {
		sudo = "sudo -n "
		if _, err := c.Run(ctx, CommandTimeout, nil, "sudo -n true"); err != nil {
			return fmt.Errorf("%s is not root and cannot sudo without a password: %w", c.user, err)
		}
	}
	if !c.ByOwnKey {
		pub := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(c.key.PublicKey())))
		cmd := "umask 077 && mkdir -p ~/.ssh && touch ~/.ssh/authorized_keys && (grep -qxF " + Quote(pub) + " ~/.ssh/authorized_keys || echo " +
			Quote(pub) + " >> ~/.ssh/authorized_keys)"
		if _, err := c.Run(ctx, CommandTimeout, nil, cmd); err != nil {
			return fmt.Errorf("install Rookery's SSH key: %w", err)
		}
		fmt.Fprintf(o.Out, "Installed Rookery's SSH key for %s, for break-glass.\n", c.user)
	}
	m, err := c.Run(ctx, CommandTimeout, nil, "uname -m")
	if err != nil {
		return err
	}
	if a := archOf(m); a != runtime.GOARCH {
		return fmt.Errorf("the host is %s and this rookery is %s: give a rookery for %s with --binary", a, runtime.GOARCH, a)
	}
	bin := o.Binary
	if bin == "" {
		if bin, err = os.Executable(); err != nil {
			return err
		}
	}
	b, err := os.ReadFile(bin)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	cur, _ := c.Run(ctx, CommandTimeout, nil, "sha256sum "+RemoteBinary+" 2>/dev/null || true")
	if !strings.HasPrefix(cur, hex.EncodeToString(sum[:])+" ") {
		fmt.Fprintf(o.Out, "Copying rookery (%d MB) to %s...\n", len(b)>>20, RemoteBinary)
		tmp, err := c.Run(ctx, CommandTimeout, bytes.NewReader(b), `t=$(mktemp) && cat > "$t" && echo "$t"`)
		if err != nil {
			return fmt.Errorf("copy rookery: %w", err)
		}
		tmp = strings.TrimSpace(tmp)
		if _, err := c.Run(ctx, CommandTimeout, nil, sudo+"install -m 0755 "+Quote(tmp)+" "+RemoteBinary+" && rm -f "+Quote(tmp)); err != nil {
			return fmt.Errorf("install rookery: %w", err)
		}
	}
	cmd := sudo + RemoteBinary + " host join"
	if o.Agent != "" {
		cmd += " --agent " + Quote(o.Agent)
	}
	if o.Name != "" {
		cmd += " --name " + Quote(o.Name)
	}
	cmd += " -"
	fmt.Fprintf(o.Out, "Running rookery host join on the host...\n")
	if err := c.stream(ctx, JoinTimeout, strings.NewReader(token+"\n"), o.Out, cmd); err != nil {
		return fmt.Errorf("rookery host join on the host: %w", err)
	}
	return nil
}
