// Package meshclient is a person's machine on the mesh (plan section 6):
// joining with an invite, the files that keeps, Nebula in user space for
// the CLI, and renewal at half-life with a key pair made here.
//
// The machine's directory (~/.config/rookery/mesh by default) holds the
// profile (mesh.json), the CAs, the certificate and its key, and the CA of
// TLS on the mesh. The key never leaves it.
package meshclient

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/meshnet"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
)

// Facet is the mesh's facet.
const Facet = "rookery.mesh"

// The machine's files in its directory.
const (
	CAFile    = "ca.crt"
	CertFile  = "host.crt"
	KeyFile   = "host.key"
	TLSCAFile = "tls-ca.pem"
	// BlocklistFile, on a host, holds the fingerprints the hub blocks.
	BlocklistFile = "blocklist"
	// unclaimedFile marks a machine that joined and has not renewed
	// yet: its certificate is the person's only after that renewal.
	unclaimedFile = "unclaimed"
)

// Claimed reports whether the machine in dir renewed since it joined,
// which claims it for the person signed in.
func Claimed(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, unclaimedFile))
	return errors.Is(err, os.ErrNotExist)
}

// JoinTimeout bounds getting onto the mesh with the invite and joining.
const JoinTimeout = 90 * time.Second

// DefaultDir is the machine's mesh directory for this user.
func DefaultDir() (string, error) {
	d, err := config.UserDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "mesh"), nil
}

// Joined is what joining left.
type Joined struct {
	Dir     string
	Client  config.Client
	Address string
	Issuer  string
	// Host and Credential are a host's id (32 hex digits) and its hub
	// link credential, for a host invite.
	Host       string
	Credential []byte
}

// JoinOptions configure Join.
type JoinOptions struct {
	Hostname string
	Log      *slog.Logger
	Out      io.Writer
	// Listen is Nebula's UDP address; "" is any.
	Listen string
	// Timers, for tests, shortens Nebula's timers.
	Timers int
	// HostsFile, for system Nebula, is where the mesh's names go.
	HostsFile string
	// Role is the profile's role: user (the default) for a person's
	// machine, host for a host, whose firewall lets ops reach SSH and
	// whose blocklist the hub pushes.
	Role string
}

// Join redeems an invite: it gets onto the mesh with the invite's
// certificate, joins over an anonymous hub session with a key pair made
// here, and writes the machine's files to dir.
func Join(ctx context.Context, token, dir string, o JoinOptions) (*Joined, error) {
	tok, err := authority.ParseToken(token)
	if err != nil {
		return nil, err
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	ctx, cancel := context.WithTimeout(ctx, JoinTimeout)
	defer cancel()
	p := tok.Profile()
	p.Listen, p.Timers, p.Log = o.Listen, o.Timers, "error"
	boot, err := meshnet.Start(p, "", meshnet.Options{Files: tok.Files(), Log: o.Log})
	if err != nil {
		return nil, fmt.Errorf("start Nebula with the invite: %w", err)
	}
	defer boot.Close()
	hu, err := url.Parse(tok.Hub.URL)
	if err != nil {
		return nil, fmt.Errorf("the invite's hub URL: %w", err)
	}
	fmt.Fprintf(o.Out, "Reaching %s over the mesh (lighthouse %s)...\n", hu.Host, lighthouses(tok.Lighthouses))
	if err := boot.WaitReachable(ctx, hu.Host, 60*time.Second); err != nil {
		return nil, err
	}
	base := "https://" + hu.Host
	conn, err := hubclient.Dial(ctx, base, tok.Hub.Pin, boot)
	if err != nil {
		return nil, err
	}
	n := node.New(node.Options{Logger: o.Log})
	if err := n.Connect(ctx, conn, false); err != nil {
		return nil, fmt.Errorf("an anonymous session at the hub: %w", err)
	}
	defer n.Close()
	f := n.Session().PeerFacet(Facet)
	if f == nil {
		return nil, errors.New("the hub lists no rookery.mesh; is rookery serve running on the server?")
	}
	t := sval.New(f)
	kp, err := pki.NewKeyPair()
	if err != nil {
		return nil, err
	}
	host := o.Hostname
	if host == "" {
		host, _ = os.Hostname()
	}
	in, err := t.Struct("JoinRequest", map[string]any{"invite": token, "publicKey": kp.Public, "hostname": host})
	if err != nil {
		return nil, err
	}
	res, err := n.Call(ctx, Facet, "Join.join", in)
	if err != nil {
		return nil, fmt.Errorf("join: %w", err)
	}
	j, err := t.Fields("Joined", res)
	if err != nil {
		return nil, err
	}
	crt, err := t.Fields("Certificate", j["certificate"])
	if err != nil {
		return nil, err
	}
	hub, _ := t.Fields("HubAccess", j["hub"])
	var cas []byte
	for _, c := range sval.List(crt, "caCertificates") {
		b, _ := c.([]byte)
		cas = append(cas, b...)
	}
	var lhs []nebcfg.Lighthouse
	for _, l := range sval.List(j, "lighthouses") {
		lf, _ := t.Fields("Lighthouse", l)
		lh := nebcfg.Lighthouse{Overlay: sval.String(lf, "overlay")}
		for _, p := range sval.List(lf, "public") {
			lh.Public = append(lh.Public, p.(string))
		}
		lhs = append(lhs, lh)
	}
	role := o.Role
	if role == "" {
		role = "user"
	}
	prof := &nebcfg.Profile{Role: role, CA: CAFile, Cert: CertFile, Key: KeyFile, Lighthouses: lhs, Names: sval.StringMap(j["names"]),
		MTU: tok.MTU, Firewall: nebcfg.Policy(role, tok.HubPort), Listen: o.Listen, Timers: o.Timers, HostsFile: o.HostsFile}
	if role == "host" {
		prof.Blocklist = BlocklistFile
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	tlsCA, _ := j["tlsCa"].([]byte)
	for _, w := range []struct {
		name string
		b    []byte
		mode os.FileMode
	}{{CAFile, cas, 0o644}, {CertFile, crt["certificate"].([]byte), 0o644}, {KeyFile, kp.PrivatePEM(), 0o600}, {TLSCAFile, tlsCA, 0o644}, {unclaimedFile, nil, 0o600}} {
		if err := config.WriteFile(filepath.Join(dir, w.name), w.b, w.mode); err != nil {
			return nil, err
		}
	}
	if err := config.Write(filepath.Join(dir, nebcfg.FileName), prof, 0o644); err != nil {
		return nil, err
	}
	pin, _ := hub["pin"].([]byte)
	out := &Joined{Dir: dir, Address: sval.String(crt, "address"),
		Client: config.Client{Hub: base, Pin: hex.EncodeToString(pin), CAFile: filepath.Join(dir, TLSCAFile), Mesh: dir}}
	if h, ok := j["host"]; ok && h != nil {
		hf, err := t.Fields("JoinedHost", h)
		if err != nil {
			return nil, err
		}
		id, _ := hf["id"].(value.UUID)
		out.Host = hex.EncodeToString(id[:])
		out.Credential, _ = hf["credential"].([]byte)
	}
	if id, ok := j["identity"]; ok && id != nil {
		idf, _ := t.Fields("Identity", id)
		out.Issuer = sval.String(idf, "issuer")
	}
	return out, nil
}

func lighthouses(ls []nebcfg.Lighthouse) string {
	var out []string
	for _, l := range ls {
		out = append(out, strings.Join(l.Public, ","))
	}
	return strings.Join(out, "; ")
}

// Open starts Nebula in user space from a machine's directory.
func Open(dir string, log *slog.Logger) (*meshnet.Net, error) {
	p, err := nebcfg.Load(filepath.Join(dir, nebcfg.FileName))
	if err != nil {
		return nil, fmt.Errorf("this machine's mesh profile: %w; run `rookery mesh join` with an invite", err)
	}
	if p.Log == "" {
		p.Log = "error"
	}
	return meshnet.Start(p, dir, meshnet.Options{Log: log})
}

// Due reports whether the machine's certificate is past half its life.
func Due(dir string, now time.Time) (bool, error) {
	b, err := os.ReadFile(filepath.Join(dir, CertFile))
	if err != nil {
		return false, err
	}
	c, err := pki.ParseCertificate(b)
	if err != nil {
		return false, err
	}
	half := c.NotBefore().Add(c.NotAfter().Sub(c.NotBefore()) / 2)
	return !now.Before(half), nil
}

// Renew gets a new certificate for a new key pair over n's session, which
// is the person's: the first renewal after joining claims the machine for
// them. It writes the files and reloads net, if given.
func Renew(ctx context.Context, n *node.Node, dir string, mn *meshnet.Net) (string, error) {
	cur, err := os.ReadFile(filepath.Join(dir, CertFile))
	if err != nil {
		return "", err
	}
	c, err := pki.ParseCertificate(cur)
	if err != nil {
		return "", err
	}
	fp, _ := hex.DecodeString(pki.Fingerprint(c))
	f := n.Session().PeerFacet(Facet)
	if f == nil {
		return "", errors.New("the hub lists no rookery.mesh for you")
	}
	t := sval.New(f)
	kp, err := pki.NewKeyPair()
	if err != nil {
		return "", err
	}
	in, err := t.Struct("RenewRequest", map[string]any{"publicKey": kp.Public, "current": fp})
	if err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := n.Call(cctx, Facet, "Join.renew", in)
	if err != nil {
		return "", fmt.Errorf("renew the machine's certificate: %w", err)
	}
	crt, err := t.Fields("Certificate", res)
	if err != nil {
		return "", err
	}
	nc, _ := crt["certificate"].([]byte)
	if _, err := pki.ParseCertificate(nc); err != nil {
		return "", err
	}
	// The key first: a certificate without its key is useless, a key
	// without its certificate is only unused.
	if err := config.WriteFile(filepath.Join(dir, KeyFile+".new"), kp.PrivatePEM(), 0o600); err != nil {
		return "", err
	}
	if err := config.WriteFile(filepath.Join(dir, CertFile+".new"), nc, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(filepath.Join(dir, KeyFile+".new"), filepath.Join(dir, KeyFile)); err != nil {
		return "", err
	}
	if err := os.Rename(filepath.Join(dir, CertFile+".new"), filepath.Join(dir, CertFile)); err != nil {
		return "", err
	}
	if err := os.Remove(filepath.Join(dir, unclaimedFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if mn != nil {
		p, err := nebcfg.Load(filepath.Join(dir, nebcfg.FileName))
		if err != nil {
			return "", err
		}
		files, err := p.Read(dir)
		if err != nil {
			return "", err
		}
		if err := mn.Reload(files, nil); err != nil {
			return "", fmt.Errorf("reload Nebula with the new certificate: %w", err)
		}
	}
	nfp, _ := crt["fingerprint"].([]byte)
	return hex.EncodeToString(nfp), nil
}
