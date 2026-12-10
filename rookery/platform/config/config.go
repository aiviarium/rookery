// Package config reads Magpie's server config, server.json, which
// `magpie server install` writes and `magpie serve` reads.
package config

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/blobs/bytestore"
	"github.com/aiviarium/sparrow/go/client"
	"github.com/aiviarium/sparrow/go/names"
	"github.com/aiviarium/sparrow/go/node"
)

// Paths of an installed server.
const (
	// Account is the system account magpie serve runs as.
	Account = "magpie"
	// ServerFile is server.json.
	ServerFile = "/etc/magpie/server.json"
	// SocketPath is the local socket, for root and the magpie account.
	SocketPath = "/run/magpie/local.sock"
	// DefaultSlice is the slice of the hub's document Magpie controls.
	DefaultSlice = "magpie"
	// LinkSecret is the name of the slice secret node magpie's link
	// credential is kept under at the hub.
	LinkSecret = "magpie-link"
)

// Server is server.json.
type Server struct {
	// DataDir holds blob staging, the filesystem byte store and, under
	// secrets/, the files Magpie makes.
	DataDir string `json:"dataDir"`
	// SecretKeyFile is the sealing key.
	SecretKeyFile string    `json:"secretKeyFile"`
	Database      Database  `json:"database"`
	Blobs         BlobStore `json:"blobs"`
	Hub           Hub       `json:"hub"`
	Access        Access    `json:"access"`
	Documents     Docs      `json:"documents"`
	Release       Release   `json:"release"`
	Settings      Settings  `json:"settings"`
	SignIn        SignIn    `json:"signIn"`
}

// Database says where the store is.
type Database struct {
	// Kind is postgres (default) or sqlite.
	Kind string `json:"kind,omitempty"`
	// URLFile holds the postgres:// URL, which is a secret.
	URLFile string `json:"urlFile,omitempty"`
	// Path is the SQLite file (default <dataDir>/magpie.db).
	Path string `json:"path,omitempty"`
}

// KindName is the database's kind, postgres when it names none.
func (d Database) KindName() string {
	if d.Kind == "" {
		return "postgres"
	}
	return d.Kind
}

// BlobStore says where blob bytes are kept. Every server that shares a
// database must share one byte store: the filesystem kind serves one
// instance, and an S3-compatible store serves many.
type BlobStore struct {
	// Kind is fs (default), a directory under the data directory, or s3,
	// an S3-compatible bucket.
	Kind string `json:"kind,omitempty"`
	// S3 configures an S3-compatible store.
	S3 S3Store `json:"s3,omitempty"`
}

// S3Store configures an S3-compatible byte store.
type S3Store struct {
	Endpoint  string `json:"endpoint,omitempty"`
	Bucket    string `json:"bucket,omitempty"`
	Region    string `json:"region,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
	Insecure  bool   `json:"insecure,omitempty"`
	PathStyle bool   `json:"pathStyle,omitempty"`
	// AccessKeyFile and SecretKeyFile hold the keys, which are secrets.
	// Empty uses the environment or the instance's IAM role.
	AccessKeyFile string `json:"accessKeyFile,omitempty"`
	SecretKeyFile string `json:"secretKeyFile,omitempty"`
}

// KindName is the store's kind for a backup manifest.
func (b BlobStore) KindName() string {
	if b.Kind == "" {
		return "fs"
	}
	return b.Kind
}

// Open opens the byte store this config names. dataDir holds the filesystem
// store and every store's staging files.
func (b BlobStore) Open(ctx context.Context, dataDir string) (bytestore.Store, error) {
	switch b.KindName() {
	case "fs":
		return bytestore.NewFS(filepath.Join(dataDir, "blobs"))
	case "s3":
		var access, secret string
		var err error
		if b.S3.AccessKeyFile != "" {
			if access, err = ReadSecret(b.S3.AccessKeyFile); err != nil {
				return nil, fmt.Errorf("blobs.s3.accessKeyFile: %w", err)
			}
		}
		if b.S3.SecretKeyFile != "" {
			if secret, err = ReadSecret(b.S3.SecretKeyFile); err != nil {
				return nil, fmt.Errorf("blobs.s3.secretKeyFile: %w", err)
			}
		}
		return bytestore.NewS3(ctx, bytestore.S3Options{
			Endpoint: b.S3.Endpoint, Bucket: b.S3.Bucket, Region: b.S3.Region, Prefix: b.S3.Prefix,
			Insecure: b.S3.Insecure, PathStyle: b.S3.PathStyle,
			AccessKey: access, SecretKey: secret,
		})
	default:
		return nil, fmt.Errorf("blobs.kind: %q is not fs or s3", b.Kind)
	}
}

// Hub says how Magpie reaches its hub.
type Hub struct {
	// Link is the hub's node link, sparrow://node?url=…&id=magpie&pin=….
	Link string `json:"link"`
	// KeyFile is the controller's Ed25519 key, made on first start: the
	// hub knows it as key:<fingerprint>, which holds manage on the
	// slice's facet.
	KeyFile string `json:"keyFile"`
	// Slice is the slice Magpie controls (default magpie).
	Slice string `json:"slice,omitempty"`
	// LinkCredentialFile is node magpie's link credential, made on first
	// start (default DataDir/secrets/link-credential).
	LinkCredentialFile string `json:"linkCredentialFile,omitempty"`
	// TLSPin is the hex SHA-256 of the hub's SubjectPublicKeyInfo, which
	// replaces the check of its certificate chain: the hub of --own-hub
	// with its self-signed certificate, whose key stays.
	TLSPin string `json:"tlsPin,omitempty"`
	// Address is where to dial the link's host, such as 127.0.0.1:4443
	// for the hub of --own-hub, whose name may not resolve on the server
	// itself. The link's host still names the hub to it.
	Address string `json:"address,omitempty"`
}

// DialOptions are the options to dial the hub of link with.
func (h Hub) DialOptions(link *client.NodeLink) node.DialOptions {
	o := link.DialOptions()
	t := &http.Transport{}
	if pin, err := hex.DecodeString(h.TLSPin); err == nil && len(pin) == 32 {
		o.TLSConfig = client.PinnedTLS(pin)
		t.TLSClientConfig = client.PinnedTLS(pin)
	}
	if h.Address != "" {
		addr := h.Address
		t.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}
	}
	if t.TLSClientConfig != nil || t.DialContext != nil {
		o.HTTPClient = &http.Client{Transport: t}
	}
	return o
}

// Access names the hub's groups that use and manage Magpie.
type Access struct {
	// Admins manage every magpie.* facet and administer Magpie.
	Admins []string `json:"admins"`
	// Members use every magpie.* facet.
	Members []string `json:"members"`
}

// Docs configures live documents.
type Docs struct {
	// Bun is the Bun that runs the replica; without it the live methods
	// answer unavailable.
	Bun string `json:"bun,omitempty"`
}

// Release says where newer releases come from.
type Release struct {
	Repo string `json:"repo,omitempty"`
	URL  string `json:"url,omitempty"`
}

// Settings are the server's values of settings: defaults just above the
// declared ones, and values fixed over every layer.
type Settings struct {
	Defaults map[string]json.RawMessage `json:"defaults,omitempty"`
	Fixed    map[string]json.RawMessage `json:"fixed,omitempty"`
}

// SignIn configures Magpie's own sign-in: an OpenID Connect issuer the
// hub trusts.
type SignIn struct {
	Enabled bool `json:"enabled"`
	// Issuer is its https URL, such as https://hub.example.test:8443.
	Issuer string `json:"issuer,omitempty"`
	// IssuerID is the name the hub's issuers entry gives it (default the
	// issuer's host name): a person is user:<account id>@<IssuerID>.
	IssuerID string `json:"issuerId,omitempty"`
	// Listen is the HTTPS listener's address (default :8443).
	Listen string `json:"listen,omitempty"`
	// Passwords allows passwords besides passkeys (default true).
	Passwords *bool `json:"passwords,omitempty"`
	// Redirects are redirects besides loopback ones magpie-client may
	// use, such as web clients the hub serves.
	Redirects []string `json:"redirects,omitempty"`
	// TrustedProxies are the addresses or prefixes that may set
	// X-Forwarded-For.
	TrustedProxies []string `json:"trustedProxies,omitempty"`
	// TLSCert and TLSKey are the operator's certificate and key. Without
	// them Magpie keeps a CA of its own, whose certificate CAFile the hub
	// trusts for this issuer, and renews the listener's certificate
	// itself.
	TLSCert string `json:"tlsCert,omitempty"`
	TLSKey  string `json:"tlsKey,omitempty"`
}

// CAFile is the certificate of the sign-in's own CA, which the hub's
// issuers entry names as caFile when there is no operator certificate.
func (c *Server) CAFile() string { return filepath.Join(c.DataDir, "signin-ca.crt") }

// CAKeyFile is its key.
func (c *Server) CAKeyFile() string { return filepath.Join(c.DataDir, "secrets", "signin-ca.key") }

// Read reads a JSON file into v, refusing unknown fields.
func Read(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// ReadServer reads and checks server.json, and fills in its defaults.
func ReadServer(path string) (*Server, error) {
	var c Server
	if err := Read(path, &c); err != nil {
		return nil, err
	}
	if err := c.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

func (c *Server) check() error {
	switch {
	case c.DataDir == "":
		return errors.New("dataDir is required")
	case c.SecretKeyFile == "":
		return errors.New("secretKeyFile is required")
	case c.Hub.Link == "":
		return errors.New("hub.link is required: the hub's sparrow://node link")
	case c.Hub.KeyFile == "":
		return errors.New("hub.keyFile is required")
	}
	if err := c.checkDatabase(); err != nil {
		return err
	}
	if err := c.checkBlobs(); err != nil {
		return err
	}
	if c.Hub.Slice == "" {
		c.Hub.Slice = DefaultSlice
	}
	if !names.IsNodeID(c.Hub.Slice) || strings.Contains(c.Hub.Slice, ".") {
		return fmt.Errorf("hub.slice: %q is not a slice ID", c.Hub.Slice)
	}
	if c.Hub.LinkCredentialFile == "" {
		c.Hub.LinkCredentialFile = filepath.Join(c.DataDir, "secrets", "link-credential")
	}
	if err := c.checkSignIn(); err != nil {
		return err
	}
	for _, g := range append(append([]string{}, c.Access.Admins...), c.Access.Members...) {
		if !strings.HasPrefix(g, "group:") || !names.IsPrincipal(g) {
			return fmt.Errorf("access: %q is not a group (group:<name>@<issuer>)", g)
		}
	}
	return nil
}

func (c *Server) checkDatabase() error {
	switch c.Database.KindName() {
	case "postgres":
		if c.Database.URLFile == "" {
			return errors.New("database.urlFile is required for postgres")
		}
		if c.Database.Path != "" {
			return errors.New("database.path is for sqlite")
		}
	case "sqlite":
		if c.Database.Path == "" {
			c.Database.Path = filepath.Join(c.DataDir, "magpie.db")
		}
		if c.Database.URLFile != "" {
			return errors.New("database.urlFile is for postgres")
		}
	default:
		return fmt.Errorf("database.kind: %q is not postgres or sqlite", c.Database.Kind)
	}
	return nil
}

func (c *Server) checkBlobs() error {
	switch c.Blobs.KindName() {
	case "fs":
		return nil
	case "s3":
		switch {
		case c.Blobs.S3.Endpoint == "":
			return errors.New("blobs.s3.endpoint is required for s3")
		case c.Blobs.S3.Bucket == "":
			return errors.New("blobs.s3.bucket is required for s3")
		case (c.Blobs.S3.AccessKeyFile == "") != (c.Blobs.S3.SecretKeyFile == ""):
			return errors.New("blobs.s3.accessKeyFile and blobs.s3.secretKeyFile go together")
		}
		return nil
	default:
		return fmt.Errorf("blobs.kind: %q is not fs or s3", c.Blobs.Kind)
	}
}

func (c *Server) checkSignIn() error {
	s := &c.SignIn
	if !s.Enabled {
		return nil
	}
	u, err := url.Parse(s.Issuer)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || strings.Trim(u.Path, "/") != "" {
		return fmt.Errorf("signIn.issuer: %q is not an https URL without a path", s.Issuer)
	}
	if s.IssuerID == "" {
		s.IssuerID = u.Hostname()
	}
	if !names.IsNodeID(s.IssuerID) {
		return fmt.Errorf("signIn.issuerId: %q is not a node ID", s.IssuerID)
	}
	if s.Listen == "" {
		s.Listen = ":8443"
	}
	if s.Passwords == nil {
		yes := true
		s.Passwords = &yes
	}
	if (s.TLSCert == "") != (s.TLSKey == "") {
		return errors.New("signIn: tlsCert and tlsKey go together")
	}
	for _, p := range s.TrustedProxies {
		if _, err := ParsePrefix(p); err != nil {
			return fmt.Errorf("signIn.trustedProxies: %w", err)
		}
	}
	// The issuer's own groups are the default access.
	if len(c.Access.Admins) == 0 && len(c.Access.Members) == 0 {
		c.Access.Admins = []string{names.IssuerGroup(s.IssuerID, "admin")}
		c.Access.Members = []string{names.IssuerGroup(s.IssuerID, "member")}
	}
	return nil
}

// ParsePrefix reads an address or a prefix, such as 10.0.0.1 or
// 10.0.0.0/8.
func ParsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		return netip.ParsePrefix(s)
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// ReadSecret reads a secret file, trimmed.
func ReadSecret(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return v, nil
}
