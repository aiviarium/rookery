package relay

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/internal/tlspin"
)

// LinkPrefix starts a relay link.
const LinkPrefix = "rkrelay1."

// DefaultLinkPort is the relay's link port unless it is given another.
const DefaultLinkPort = 7445

// Link is what a new relay prints for its server to pair with: the
// relay's public address and link port, the SHA-256 pin of its key and a
// one-time pairing token. It holds a secret.
type Link struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
	Pin     string `json:"pin"`
	Token   string `json:"token"`
}

// String is the link as the relay prints it.
func (l Link) String() string {
	b, _ := json.Marshal(l)
	return LinkPrefix + base64.RawURLEncoding.EncodeToString(b)
}

// ParseLink reads a relay link.
func ParseLink(s string) (Link, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(s), LinkPrefix)
	if !ok {
		return Link{}, fmt.Errorf("this is not a relay link (one starts with %s): run `rookery relay token` on the relay's machine for one", LinkPrefix)
	}
	b, err := base64.RawURLEncoding.DecodeString(rest)
	if err != nil {
		return Link{}, errors.New("the relay link is damaged: copy it again")
	}
	var l Link
	if err := json.Unmarshal(b, &l); err != nil {
		return Link{}, errors.New("the relay link is damaged: copy it again")
	}
	if _, err := netip.ParseAddr(l.Address); err != nil {
		return Link{}, fmt.Errorf("the relay link's address %q is not an IP address", l.Address)
	}
	if l.Port <= 0 || l.Port > 65535 {
		return Link{}, fmt.Errorf("the relay link's port %d is not a port", l.Port)
	}
	if _, err := tlspin.Parse(l.Pin); err != nil {
		return Link{}, fmt.Errorf("the relay link's pin: %w", err)
	}
	if l.Token == "" {
		return Link{}, errors.New("the relay link holds no pairing token")
	}
	return l, nil
}

// Addr is the relay's link address, host:port.
func (l Link) Addr() string { return net.JoinHostPort(l.Address, strconv.Itoa(l.Port)) }

// Paired is what a server keeps of its relay, in a file only the rookery
// account reads: the relay's address, link port, pin and the lasting
// credential the pairing gave.
type Paired struct {
	Address    string `json:"address"`
	Port       int    `json:"port"`
	Pin        string `json:"pin"`
	Credential string `json:"credential"`
}

// Addr is the relay's link address, host:port.
func (p Paired) Addr() string { return net.JoinHostPort(p.Address, strconv.Itoa(p.Port)) }

// hello is the first message on a link's control stream, from the
// server: a credential, or a pairing token to redeem for one.
type hello struct {
	Credential string `json:"credential,omitempty"`
	Token      string `json:"token,omitempty"`
}

// welcome is the relay's answer to hello.
type welcome struct {
	Error string `json:"error,omitempty"`
	// Credential is the lasting credential a pairing gives.
	Credential string `json:"credential,omitempty"`
	// The relay's program: its version, system and SHA-256.
	Version string `json:"version,omitempty"`
	OS      string `json:"os,omitempty"`
	Arch    string `json:"arch,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
}

// offer is the server's build for the relay's system, on the control
// stream after welcome, when the relay runs another.
type offer struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

// header starts each stream after the control stream: the relay's
// forwarded connections (kind tcp) and its fetch of an offered build
// (kind build).
type header struct {
	Kind   string `json:"kind"`
	Port   int    `json:"port,omitempty"`
	Client string `json:"client,omitempty"`
}

const (
	kindTCP   = "tcp"
	kindBuild = "build"
)

func writeJSON(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// readJSON reads one line of JSON, at most 64 KiB, byte by byte, so that
// nothing after it is read ahead.
func readJSON(r io.Reader, v any) error {
	var line []byte
	var b [1]byte
	for {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return err
		}
		if b[0] == '\n' {
			break
		}
		line = append(line, b[0])
		if len(line) > 64<<10 {
			return errors.New("a link message is too long")
		}
	}
	return json.Unmarshal(line, v)
}

// secret makes a random secret, hex.
func secret() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// digest is a secret's SHA-256, hex: what the relay keeps of it.
func digest(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func sameDigest(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Pair dials the relay a link names, checks its pin, and redeems the
// link's pairing token for a lasting credential.
func Pair(ctx context.Context, l Link) (Paired, error) {
	pin, err := tlspin.Parse(l.Pin)
	if err != nil {
		return Paired{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s, err := dialSession(ctx, l.Addr(), tlspin.Config(pin, ALPN), 5*time.Second)
	if err != nil {
		return Paired{}, fmt.Errorf("reaching the relay at %s: %w; check that its link port is open (UDP and TCP)", l.Addr(), err)
	}
	defer s.Close()
	ctl, err := s.OpenStream(ctx)
	if err != nil {
		return Paired{}, err
	}
	if err := writeJSON(ctl, hello{Token: l.Token}); err != nil {
		return Paired{}, err
	}
	var w welcome
	if err := readJSON(ctl, &w); err != nil {
		return Paired{}, fmt.Errorf("the relay's answer: %w", err)
	}
	if w.Error != "" {
		return Paired{}, fmt.Errorf("the relay refused the pairing: %s", w.Error)
	}
	if w.Credential == "" {
		return Paired{}, errors.New("the relay gave no credential")
	}
	return Paired{Address: l.Address, Port: l.Port, Pin: l.Pin, Credential: w.Credential}, nil
}
