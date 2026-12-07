package relay

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
)

// TokenLife is how long a pairing token works.
const TokenLife = 24 * time.Hour

// Options configure the relay.
type Options struct {
	// Dir keeps the relay's key and state, readable by its account only.
	Dir string
	// Address is the relay's public address, which its link names.
	Address string
	// LinkPort is the server's link port (default DefaultLinkPort), and
	// HubPort the hub's (default 7443).
	LinkPort, HubPort int
	// TCPPorts are the TCP ports forwarded (default 80, 443 and HubPort).
	TCPPorts []int
	// Host is the address the relay listens on ("" for all).
	Host string
	// Version is this program's, and Program its path, which an update
	// replaces.
	Version, Program string
	// Restart runs after an update replaced the program (default: exit,
	// for the service manager to start it again).
	Restart func()
	Log     *slog.Logger
}

func (o *Options) defaults() {
	if o.LinkPort == 0 {
		o.LinkPort = DefaultLinkPort
	}
	if o.HubPort == 0 {
		o.HubPort = 7443
	}
	if len(o.TCPPorts) == 0 {
		o.TCPPorts = []int{80, 443, o.HubPort}
	}
	// The hub port may be 80 or 443, forwarded already: each TCP port is
	// listened on once.
	ports := make([]int, 0, len(o.TCPPorts))
	seen := map[int]bool{}
	for _, p := range o.TCPPorts {
		if !seen[p] {
			seen[p] = true
			ports = append(ports, p)
		}
	}
	o.TCPPorts = ports
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Restart == nil {
		o.Restart = func() { os.Exit(0) }
	}
}

// state is what the relay keeps of its secrets: digests only.
type state struct {
	TokenDigest      string    `json:"tokenDigest,omitempty"`
	TokenExpires     time.Time `json:"tokenExpires,omitzero"`
	CredentialDigest string    `json:"credentialDigest,omitempty"`
}

// Relay forwards the edge's ports to its one paired server.
type Relay struct {
	o    Options
	cert tls.Certificate
	pin  []byte
	mu   sync.Mutex
	cur  session
	udp  net.PacketConn
	// stmu orders reads and writes of the state file in this process.
	stmu sync.Mutex
}

// New loads the relay's key from Dir, making it the first time.
func New(o Options) (*Relay, error) {
	o.defaults()
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return nil, err
	}
	key, err := loadKey(filepath.Join(o.Dir, "relay.key"))
	if err != nil {
		return nil, err
	}
	cert, err := selfSigned(key)
	if err != nil {
		return nil, err
	}
	leaf, _ := x509.ParseCertificate(cert.Certificate[0])
	return &Relay{o: o, cert: cert, pin: tlspin.Of(leaf)}, nil
}

// loadKey reads the relay's key, or makes it: it never changes, and with
// it the relay's pin.
func loadKey(path string) (*ecdsa.PrivateKey, error) {
	if b, err := os.ReadFile(path); err == nil {
		blk, _ := pem.Decode(b)
		if blk == nil {
			return nil, fmt.Errorf("%s holds no key", path)
		}
		return x509.ParseECPrivateKey(blk.Bytes)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	return key, config.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600)
}

func selfSigned(key *ecdsa.PrivateKey) (tls.Certificate, error) {
	t := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "rookery-relay"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(20, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// Pin is the relay's pin, hex.
func (r *Relay) Pin() string { return hex.EncodeToString(r.pin) }

func (r *Relay) statePath() string { return filepath.Join(r.o.Dir, "relay.json") }

func (r *Relay) readState() (state, error) {
	var s state
	b, err := os.ReadFile(r.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

func (r *Relay) writeState(s state) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFile(r.statePath(), append(b, '\n'), 0o600)
}

// NewLink makes a pairing token that works once and for a day, and
// answers the relay link that carries it.
func (r *Relay) NewLink() (Link, error) {
	r.stmu.Lock()
	defer r.stmu.Unlock()
	s, err := r.readState()
	if err != nil {
		return Link{}, err
	}
	tok := secret()
	s.TokenDigest, s.TokenExpires = digest(tok), time.Now().Add(TokenLife).UTC()
	if err := r.writeState(s); err != nil {
		return Link{}, err
	}
	return Link{Address: r.o.Address, Port: r.o.LinkPort, Pin: r.Pin(), Token: tok}, nil
}

// admit checks a hello: the paired server's credential, or a pairing
// token, which it redeems for a new credential that replaces the server
// paired before.
func (r *Relay) admit(h hello) (credential string, err error) {
	r.stmu.Lock()
	defer r.stmu.Unlock()
	s, err := r.readState()
	if err != nil {
		return "", err
	}
	switch {
	case h.Credential != "" && sameDigest(digest(h.Credential), s.CredentialDigest):
		return "", nil
	case h.Token != "" && sameDigest(digest(h.Token), s.TokenDigest):
		if time.Now().After(s.TokenExpires) {
			return "", errors.New("the pairing token has ended: run `rookery relay token` on the relay for a new link")
		}
		cred := secret()
		s.CredentialDigest, s.TokenDigest, s.TokenExpires = digest(cred), "", time.Time{}
		if err := r.writeState(s); err != nil {
			return "", err
		}
		return cred, nil
	case h.Token != "":
		return "", errors.New("the pairing token is not this relay's, or was used already: run `rookery relay token` on the relay for a new link")
	default:
		return "", errors.New("the credential is not the paired server's: pair again with a new relay link")
	}
}

func (r *Relay) current() session {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cur
}

// Run serves the link port and the forwarded ports until ctx ends.
func (r *Relay) Run(ctx context.Context) error {
	tc := &tls.Config{Certificates: []tls.Certificate{r.cert}, NextProtos: []string{ALPN}, MinVersion: tls.VersionTLS13}
	linkAddr := net.JoinHostPort(r.o.Host, strconv.Itoa(r.o.LinkPort))
	ql, err := quic.ListenAddr(linkAddr, tc, quicConfig())
	if err != nil {
		return fmt.Errorf("the link port, UDP: %w", err)
	}
	defer ql.Close()
	tl, err := tls.Listen("tcp", linkAddr, tc)
	if err != nil {
		return fmt.Errorf("the link port, TCP: %w", err)
	}
	defer tl.Close()
	var lns []net.Listener
	for _, p := range r.o.TCPPorts {
		ln, err := net.Listen("tcp", net.JoinHostPort(r.o.Host, strconv.Itoa(p)))
		if err != nil {
			return fmt.Errorf("TCP port %d: %w", p, err)
		}
		defer ln.Close()
		lns = append(lns, ln)
	}
	pc, err := net.ListenPacket("udp", net.JoinHostPort(r.o.Host, strconv.Itoa(r.o.HubPort)))
	if err != nil {
		return fmt.Errorf("the hub port, UDP: %w", err)
	}
	defer pc.Close()
	go func() { <-ctx.Done(); _ = ql.Close(); _ = tl.Close(); _ = pc.Close(); r.drop(nil) }()
	go func() {
		for {
			c, err := ql.Accept(ctx)
			if err != nil {
				return
			}
			go r.link(ctx, quicSession{c})
		}
	}()
	go func() {
		for {
			c, err := tl.Accept()
			if err != nil {
				return
			}
			go r.link(ctx, newMux(c, false))
		}
	}()
	for i, ln := range lns {
		go r.forwardTCP(ctx, ln, r.o.TCPPorts[i])
	}
	go r.forwardUDP(ctx, pc)
	r.o.Log.Info("the relay runs", "link", linkAddr, "tcp", r.o.TCPPorts, "udp", r.o.HubPort, "pin", r.Pin())
	<-ctx.Done()
	return nil
}

// drop ends the current link, if it is s (or any, for nil).
func (r *Relay) drop(s session) {
	r.mu.Lock()
	cur := r.cur
	if s == nil || cur == s {
		r.cur = nil
	}
	r.mu.Unlock()
	if cur != nil && (s == nil || cur == s) {
		_ = cur.Close()
	}
}

// link admits a server's link and keeps it as the current one.
func (r *Relay) link(ctx context.Context, s session) {
	actx, cancel := context.WithTimeout(ctx, 15*time.Second)
	ctl, err := s.AcceptStream(actx)
	cancel()
	if err != nil {
		_ = s.Close()
		return
	}
	var h hello
	if err := readJSON(ctl, &h); err != nil {
		_ = s.Close()
		return
	}
	cred, err := r.admit(h)
	w := welcome{Version: r.o.Version, OS: runtime.GOOS, Arch: runtime.GOARCH, SHA256: fileSHA256(r.o.Program)}
	if err != nil {
		r.o.Log.Warn("refused a link", "err", err)
		_ = writeJSON(ctl, welcome{Error: err.Error()})
		time.Sleep(100 * time.Millisecond)
		_ = s.Close()
		return
	}
	w.Credential = cred
	if err := writeJSON(ctl, w); err != nil {
		_ = s.Close()
		return
	}
	if cred != "" {
		r.o.Log.Info("paired with a server; the server paired before is replaced")
	}
	r.mu.Lock()
	old := r.cur
	r.cur = s
	r.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	r.o.Log.Info("the server linked", "transport", s.Transport())
	go r.datagrams(s)
	go r.control(ctx, s, ctl)
	<-s.Done()
	r.drop(s)
	r.o.Log.Info("the server's link ended")
}

// control reads the server's offers of another build.
func (r *Relay) control(ctx context.Context, s session, ctl io.Reader) {
	for {
		var of offer
		if err := readJSON(ctl, &of); err != nil {
			return
		}
		if of.SHA256 == "" || of.SHA256 == fileSHA256(r.o.Program) {
			continue
		}
		if err := r.update(ctx, s, of); err != nil {
			r.o.Log.Warn("cannot update to the server's build", "version", of.Version, "err", err)
			continue
		}
		r.o.Log.Info("updated to the server's build; restarting", "version", of.Version)
		r.o.Restart()
		return
	}
}

// update fetches an offered build over the link, checks its size, its
// SHA-256 and that it runs, and puts it in place of the program.
func (r *Relay) update(ctx context.Context, s session, of offer) error {
	if r.o.Program == "" {
		return errors.New("this relay does not know its own program")
	}
	st, err := s.OpenStream(ctx)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := writeJSON(st, header{Kind: kindBuild}); err != nil {
		return err
	}
	tmp := r.o.Program + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(st, of.Size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if n != of.Size || hex.EncodeToString(h.Sum(nil)) != of.SHA256 {
		_ = os.Remove(tmp)
		return fmt.Errorf("the build came with %d bytes and another SHA-256 than offered", n)
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(cctx, tmp, "version").CombinedOutput(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("the build does not run: %v: %s", err, out)
	}
	return os.Rename(tmp, r.o.Program)
}

// forwardTCP forwards every connection on a relay port over the link, or
// ends it at once while the server's link is down.
func (r *Relay) forwardTCP(ctx context.Context, ln net.Listener, port int) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		s := r.current()
		if s == nil {
			if tc, ok := c.(*net.TCPConn); ok {
				_ = tc.SetLinger(0) // a reset: the client retries at once
			}
			_ = c.Close()
			continue
		}
		go func() {
			defer c.Close()
			octx, cancel := context.WithTimeout(ctx, 10*time.Second)
			st, err := s.OpenStream(octx)
			cancel()
			if err != nil {
				return
			}
			defer st.Close()
			if err := writeJSON(st, header{Kind: kindTCP, Port: port, Client: c.RemoteAddr().String()}); err != nil {
				return
			}
			pipe(c, st)
		}()
	}
}

// forwardUDP sends every datagram on the hub port over the link with its
// client's address, and drops them while the link is down.
func (r *Relay) forwardUDP(ctx context.Context, pc net.PacketConn) {
	r.mu.Lock()
	r.udp = pc
	r.mu.Unlock()
	buf := make([]byte, 64<<10)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		s := r.current()
		if s == nil {
			continue
		}
		ap, err := netip.ParseAddrPort(from.String())
		if err != nil {
			continue
		}
		_ = s.SendDatagram(encodeDatagram(ap, buf[:n]))
	}
}

// datagrams sends the server's answers to their clients.
func (r *Relay) datagrams(s session) {
	for {
		p, err := s.ReceiveDatagram(context.Background())
		if err != nil {
			return
		}
		ap, payload, err := decodeDatagram(p)
		if err != nil {
			continue
		}
		r.mu.Lock()
		pc := r.udp
		r.mu.Unlock()
		if pc != nil {
			_, _ = pc.WriteTo(payload, net.UDPAddrFromAddrPort(ap))
		}
	}
}

// encodeDatagram puts a client's address before a datagram's payload.
func encodeDatagram(ap netip.AddrPort, p []byte) []byte {
	a := ap.String()
	return append(append([]byte{byte(len(a))}, a...), p...)
}

func decodeDatagram(b []byte) (netip.AddrPort, []byte, error) {
	if len(b) < 1 || len(b) < 1+int(b[0]) {
		return netip.AddrPort{}, nil, errors.New("a short datagram")
	}
	ap, err := netip.ParseAddrPort(string(b[1 : 1+int(b[0])]))
	return ap, b[1+int(b[0]):], err
}

// pipe copies both ways until either side ends.
func pipe(a io.ReadWriteCloser, b io.ReadWriteCloser) {
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(a, b); done <- struct{}{} }()
	go func() { _, _ = io.Copy(b, a); done <- struct{}{} }()
	<-done
	_ = a.Close()
	_ = b.Close()
	<-done
}

// fileSHA256 is a file's SHA-256, hex, "" when it cannot be read.
func fileSHA256(path string) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}
