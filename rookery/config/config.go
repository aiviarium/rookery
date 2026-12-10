// Package config holds the files a Rookery server is configured by, and
// where they live. `rookery server install` writes them; `rookery hub-config`
// (for the sparrow hub), `rookery serve` and the CLI read them.
//
//	/etc/rookery/server.json   the hub (its hub section) and rookery serve
//	/etc/rookery/ca.pem        the CA of the identity provider's certificate
//	/var/lib/rookery/          the data directory:
//	  hub/                     the sparrow hub's config and state, addrs.json and web assets
//	  serve/                   rookery serve's files
//	  secrets/                 every generated secret, readable by rookery only
//	/run/rookery/rookery.sock  the local socket
//
// The CLI on the server needs no file of its own: it reads the hub's
// addrs.json and ca.pem (LoadClient).
package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/names"

	"github.com/aiviarium/rookery/rookery/platform/blobs/bytestore"
)

// Default paths.
const (
	EtcDir     = "/etc/rookery"
	DataDir    = "/var/lib/rookery"
	SocketPath = "/run/rookery/rookery.sock"
	ServerFile = EtcDir + "/server.json"
	CAFile     = EtcDir + "/ca.pem"
	Account    = "rookery"
	// MeshDir is where an earlier release kept the mesh on the server or
	// a host, which this release only takes away.
	MeshDir = EtcDir + "/mesh"
	// RelayFile is the server's pairing with its relay: the relay's
	// address, pin and credential, readable by the rookery account only.
	RelayFile = EtcDir + "/relay.json"
)

// RelayStatusFile is where the server's link to its relay says how it
// runs, for rookery serve.
func RelayStatusFile(dataDir string) string { return filepath.Join(dataDir, "relay-status.json") }

// The data directory's parts.
const (
	hubDir   = "hub"
	serveDir = "serve"
)

// UpgradeDir is where an upgrade of the server keeps its files, root's:
// the state it reached, its log and what it replaces. UpgradeRequestDir in
// it is the rookery account's, where rookery serve asks for one.
const (
	UpgradeDir        = DataDir + "/upgrade"
	UpgradeRequestDir = UpgradeDir + "/request"
)

// SecretsDir is where generated secrets live, one file each, mode 0600 or
// 0640 (group rookery), in a directory only root and rookery enter.
func SecretsDir(data string) string { return filepath.Join(data, "secrets") }

// HubKeyFile is the hub's TLS key in its directory. Its public key is
// the pin, so it stays across certificates.
const HubKeyFile = "selfsigned.key"

// HubDir is the hub's directory in a data directory.
func HubDir(data string) string { return filepath.Join(data, hubDir) }

// ServeDir is rookery serve's directory in a data directory: blobs and
// the plugins' folders.
func ServeDir(data string) string { return filepath.Join(data, serveDir) }

// StoreFile is the SQLite database of rookery serve's store, in its
// directory, when server.json names no Postgres database.
func StoreFile(data string) string { return filepath.Join(ServeDir(data), "store.db") }

// EarlierStoreFile is the store of a release before the one backend, on
// which rookery serve refuses to start (rookery.setup.upgrade.no_earlier_store).
func EarlierStoreFile(data string) string { return filepath.Join(ServeDir(data), "rookery.db") }

// Server is server.json.
type Server struct {
	// DataDir is the data directory; HubDir, ServeDir and SecretsDir are
	// in it.
	DataDir string `json:"dataDir"`
	// SecretKeyFile holds the key that seals secrets in the store.
	SecretKeyFile string `json:"secretKeyFile"`
	// Database is the server's Postgres database; nil keeps the store in
	// SQLite, StoreFile.
	Database *Database `json:"database,omitempty"`
	// Blobs says where the bytes of blobs are kept; nil is a folder in
	// rookery serve's directory.
	Blobs *BlobStore `json:"blobs,omitempty"`
	// Settings are this installation's values of declared settings:
	// Defaults people may override and Fixed ones they may not.
	Settings *Settings `json:"settings,omitempty"`
	// Hub is the hub's part, which `rookery hub-config` turns into the
	// sparrow hub's config.
	Hub Hub `json:"hub"`
	// Mesh is the mesh an earlier release ran. This release runs none:
	// it only reads it, as the sign that the mesh's leftovers are still
	// to take away (rookery.network.mesh_leftovers.server_leftovers).
	Mesh *ServerMesh `json:"mesh,omitempty"`
	// Issuer is the built-in issuer rookery serve runs: it is hub.oidc's
	// issuer. Nil when people sign in at another OpenID provider.
	Issuer *Issuer `json:"issuer,omitempty"`
	// HubFront has rookery serve carry the hub's WebSocket endpoint on the
	// edge's TCP port 443, beside the issuer. Nil serves none.
	HubFront *HubFront `json:"hubFront,omitempty"`
	// ACME has rookery serve fetch publicly trusted certificates for the
	// hub's edge name and the issuer's name from Let's Encrypt. Nil keeps
	// the certificates the install made, from Rookery's CA.
	ACME *ACME `json:"acme,omitempty"`
	// Log is debug, info, warn or error, for the hub and rookery serve.
	Log string `json:"log,omitempty"`
	// Release is where newer releases of rookery come from; nil is
	// Rookery's own repository on GitHub.
	Release *ReleaseSource `json:"release,omitempty"`
	// Install is what `rookery server install` was given, so that an
	// upgrade or an install again needs no flags. Nothing reads it but
	// the install.
	Install *Install `json:"install,omitempty"`

	// Ignored are the fields of an older server.json that ReadServer
	// read past: databaseUrlFile, hooks, plugins and the Zitadel stack's.
	Ignored []string `json:"-"`
	// Zitadel is what an earlier release's server.json recorded of the
	// Zitadel it set up, which migrate-identity reads people from; nil
	// without it. Writing server.json leaves it out.
	Zitadel *LegacyZitadel `json:"-"`
}

// LegacyZitadel is the Zitadel of an earlier release, as its server.json
// named it: the organisation and project the people are in, and the
// machine key, readable by the rookery account, that manages them.
type LegacyZitadel struct {
	OrgID     string `json:"orgId"`
	ProjectID string `json:"projectId"`
	KeyFile   string `json:"keyFile"`
}

// legacyServer reads server.json with the fields of older releases that
// Rookery no longer has, so that an existing file still reads: the
// database's URL of a stack before the one store, the
// address of a webhooks listener that is gone, the plugins' settings, whose one switch ran plugin code on the server,
// and the identity stack of an install that predates the built-in issuer,
// which keeps running at hub.oidc's issuer as an external provider.
type legacyServer struct {
	Server
	DatabaseURLFile json.RawMessage `json:"databaseUrlFile"`
	Hooks           json.RawMessage `json:"hooks"`
	LegacyIdentity  json.RawMessage `json:"zitadel"`
	Plugins         json.RawMessage `json:"plugins"`
}

// Database names a Postgres database by a file that holds its URL, which
// may carry a password, so it stays out of server.json.
type Database struct {
	URLFile string `json:"urlFile"`
}

// Settings are an installation's values of settings, by key.
type Settings struct {
	Defaults map[string]json.RawMessage `json:"defaults,omitempty"`
	Fixed    map[string]json.RawMessage `json:"fixed,omitempty"`
}

// BlobStore says where the bytes of blobs are kept. Every server that
// shares a database must share one: the filesystem kind serves one
// instance, and an S3-compatible store serves many.
type BlobStore struct {
	// Kind is fs (default), a folder in rookery serve's directory, or s3,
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

// OpenBlobs opens the byte store server.json names; dir holds the
// filesystem store and every store's staging files.
func (c *Server) OpenBlobs(ctx context.Context, dir string) (bytestore.Store, error) {
	b := c.Blobs
	if b == nil || b.Kind == "" || b.Kind == "fs" {
		return bytestore.NewFS(filepath.Join(dir, "blobs"))
	}
	if b.Kind != "s3" {
		return nil, fmt.Errorf("blobs.kind: %q is not fs or s3", b.Kind)
	}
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
	return bytestore.NewS3(ctx, bytestore.S3Options{Endpoint: b.S3.Endpoint, Bucket: b.S3.Bucket, Region: b.S3.Region, Prefix: b.S3.Prefix,
		Insecure: b.S3.Insecure, PathStyle: b.S3.PathStyle, AccessKey: access, SecretKey: secret})
}

// DatabaseURL is the Postgres URL server.json names, or "" for SQLite.
func (c *Server) DatabaseURL() (string, error) {
	if c.Database == nil {
		return "", nil
	}
	u, err := ReadSecret(c.Database.URLFile)
	if err != nil {
		return "", fmt.Errorf("the database's URL: %w", err)
	}
	return u, nil
}

// LegacyIdentity says server.json is an earlier release's, whose identity
// stack (containers made then) still runs at hub.oidc's issuer.
func (c *Server) LegacyIdentity() bool { return slices.Contains(c.Ignored, "zitadel") }

// ReleaseSource names where releases come from: a GitHub repository, or a
// mirror (see release.Source).
type ReleaseSource struct {
	Repo string `json:"repo,omitempty"`
	URL  string `json:"url,omitempty"`
}

// Install is the answers of an install that it repeats: its flags,
// without those that only matter the first time (the offline CA, files to
// load from, the firewall's confirmation) and without secrets. A flag
// left out is a default that may change with the program; Address and
// Overlay are always kept as they were resolved, because a server's
// address is not something to change by accident.
type Install struct {
	Address      string `json:"address"`
	AdminEmail   string `json:"adminEmail,omitempty"`
	HubPort      int    `json:"hubPort,omitempty"`
	IdentityPort int    `json:"identityPort,omitempty"`
	// PostgresPort is an older install's; it is read and never set.
	PostgresPort int      `json:"postgresPort,omitempty"`
	OIDCIssuer   string   `json:"oidcIssuer,omitempty"`
	OIDCClient   string   `json:"oidcClient,omitempty"`
	OIDCAudience string   `json:"oidcAudience,omitempty"`
	Overlay      string   `json:"overlay"`
	Private      bool     `json:"private,omitempty"`
	EdgeAddress  string   `json:"edgeAddress,omitempty"`
	Domain       string   `json:"domain,omitempty"`
	HubName      string   `json:"hubName,omitempty"`
	IdentityName string   `json:"identityName,omitempty"`
	Relay        string   `json:"relay,omitempty"`
	Nest         bool     `json:"nest,omitempty"`
	NestName     string   `json:"nestName,omitempty"`
	NestFeatures []string `json:"nestFeatures,omitempty"`
	// Docker says the server runs as a Compose project whose mesh
	// container's network namespace is the host.
	Docker bool `json:"docker,omitempty"`
	// NoPasswords turns passwords off at the built-in issuer.
	NoPasswords bool `json:"noPasswords,omitempty"`
}

// Socket is rookery serve's local socket: SocketPath for the installed
// server's data directory, else rookery.sock in the data directory, for a
// server run by hand or in a test.
func (c *Server) Socket() string {
	if filepath.Clean(c.DataDir) == DataDir {
		return SocketPath
	}
	return filepath.Join(c.DataDir, "rookery.sock")
}

// Hub is what the hub needs that cannot come through sparrow.hub.admin:
// its listeners, its certificate's names, sign-in and the bootstrap
// administrator. Everything else is the document Rookery commits.
type Hub struct {
	// Listen are the addresses the hub listens on, each as host:port on
	// TCP (WebSocket over TLS, and the Web Profile) and UDP
	// (WebTransport): loopback and the overlay address.
	Listen []string `json:"listen"`
	// Names are the certificate's names and addresses. The first names
	// the hub in the URLs of every listen address that is not loopback,
	// such as hub.mesh.internal for the overlay address.
	Names []string `json:"names,omitempty"`
	// CertFile is a certificate for the hub's key (HubKeyFile in its
	// directory) signed by Rookery's CA, which browsers and the desktop
	// app can trust. Without it, or when it does not match the key or has
	// ended, the hub signs its own; clients that pin it work either way.
	CertFile string `json:"certFile,omitempty"`
	// Bootstrap is the administrator who can always reach
	// sparrow.hub.admin.
	Bootstrap Bootstrap `json:"bootstrap"`
	// OIDC is how people sign in; nil turns sign-in off.
	OIDC *OIDC `json:"oidc,omitempty"`
	// Anonymous lets a client with no credential in on the Listen
	// addresses, loopback and a Docker project's own address, as
	// anon:public. On the edge a client always signs in.
	Anonymous bool `json:"anonymous,omitempty"`
	// Edge is where people reach the hub; nil keeps it on loopback only.
	Edge *HubEdge `json:"edge,omitempty"`
	// Enroll lets programs that sign in with a key ask to become nodes
	// (sparrow.hub.enroll); an administrator adopts them, or they bring an
	// enrollment token one minted.
	Enroll bool `json:"enroll,omitempty"`
	// WebDir is a directory the hub serves at its root when sign-in is
	// on, for people who open the hub in a browser: a client's web build.
	// Rookery has none of its own; "" serves nothing there.
	WebDir string `json:"webDir,omitempty"`
	// Gateway serves Sparrow's HTTP gateway (POST /sparrow/call/…) for
	// callers with a bearer token; default on when sign-in is.
	Gateway *bool `json:"gateway,omitempty"`
	// ClassicalKeys is "accept" (the default) or "refuse": whether a
	// program may sign in with an Ed25519 key, or only with a hybrid
	// mldsa65-ed25519 one. The hub logs the classical sign-ins that are
	// left, so an administrator sees what to rotate before refusing.
	ClassicalKeys string `json:"classicalKeys,omitempty"`
}

// HubEdge is the hub's client edge: the listeners people reach it on
// without the mesh, such as the server's public address or its address on
// another tunnel. Clients there sign in; nobody is anonymous.
type HubEdge struct {
	// Listen are host:port addresses on TCP and UDP, as Listen's. Empty
	// when the edge is the overlay address a relay forwards to: then the
	// edge's URLs have the overlay listener's port.
	Listen []string `json:"listen,omitempty"`
	// Relays are the overlay addresses of relay hosts, which forward
	// clients from their public addresses to the overlay listener. A
	// session from one is the edge's: it signs in.
	Relays []string `json:"relays,omitempty"`
	// Name names the hub in the edge's URLs, such as hub.example.com. The
	// Web Profile advertises the edge's endpoints.
	Name string `json:"name"`
	// CertFile, if set, is a certificate for Name and the hub's key (a
	// publicly trusted one, which the proxy fetches and renews), served
	// to clients that ask for Name. The hub reads it again when it
	// changes. Without it, CertFile of the hub names Name too.
	CertFile string `json:"certFile,omitempty"`
	// PublicPort is the port clients reach the edge on when it differs
	// from the listener's, as in a Docker project, which publishes the
	// edge's internal port at the hub's public one.
	PublicPort int `json:"publicPort,omitempty"`
}

// UnmarshalJSON reads the edge, ignoring proxyProtocol: an older
// server.json stored it, and a relayed edge's loopback listeners take
// PROXY headers by their address now
// (rookery.network.relay.relayed_proxy_header).
func (e *HubEdge) UnmarshalJSON(b []byte) error {
	type edge HubEdge
	var v struct {
		edge
		ProxyProtocol json.RawMessage `json:"proxyProtocol"`
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return err
	}
	*e = HubEdge(v.edge)
	return nil
}

// Bootstrap is the bootstrap administrator.
type Bootstrap struct {
	Principal string `json:"principal"`
	// CredentialFile holds the bearer credential. Only the rookery
	// account may read it.
	CredentialFile string `json:"credentialFile"`
	// Keys are further administrators who sign in with a key (package
	// keyauth of Sparrow) instead of a credential: key:<fingerprint>, or
	// the fingerprint alone. A key is Ed25519 or the hybrid
	// mldsa65-ed25519; the fingerprint names which.
	Keys []string `json:"keys,omitempty"`
}

// OIDC configures sign-in through an OpenID provider.
type OIDC struct {
	Issuer string `json:"issuer"`
	// ID is the name the hub gives the issuer: people it signs in are
	// user:<subject>@<ID> and their groups group:<name>@<ID>. It follows
	// the node-ID grammar and is the issuer URL's host by default.
	ID       string `json:"id,omitempty"`
	ClientID string `json:"clientId"`
	// Audience is what access tokens must carry: the client's ID for the
	// built-in issuer, the project's ID at some other providers.
	Audience string   `json:"audience,omitempty"`
	Scopes   []string `json:"scopes,omitempty"`
	// Introspection checks opaque tokens (personal access tokens).
	IntrospectionURL              string `json:"introspectionUrl,omitempty"`
	IntrospectionClientID         string `json:"introspectionClientId,omitempty"`
	IntrospectionClientSecretFile string `json:"introspectionClientSecretFile,omitempty"`
	// CAFile is the CA that signs the provider's certificate, when it is
	// not in the system's trust store.
	CAFile string `json:"caFile,omitempty"`
}

// IssuerID is the issuer's ID at the hub: ID, else the lowercased host
// name of Issuer.
func (o *OIDC) IssuerID() (string, error) {
	id := o.ID
	if id == "" {
		u, err := url.Parse(o.Issuer)
		if err != nil || u.Hostname() == "" {
			return "", fmt.Errorf("oidc.issuer %q has no host to name the issuer by: set oidc.id", o.Issuer)
		}
		id = strings.ToLower(u.Hostname())
	}
	if !names.IsNodeID(id) {
		return "", fmt.Errorf("oidc.id %q is not an issuer ID: lowercase letters, digits, - and . only: set oidc.id", id)
	}
	return id, nil
}

// Issuer is the built-in issuer: Sparrow's sign-in module, which rookery
// serve runs on its own SQLite state. hub.oidc names it for the hub.
type Issuer struct {
	// Listen are the host:port addresses it serves HTTPS on: the control
	// host's overlay address, loopback and, on an edge, the edge's.
	Listen []string `json:"listen"`
	// CertFile and KeyFile are the certificate and key for the name of
	// hub.oidc's issuer.
	CertFile string `json:"certFile"`
	KeyFile  string `json:"keyFile"`
	// Redirects are the web addresses besides loopback that clients sign
	// in from, such as the hub's root.
	Redirects []string `json:"redirects,omitempty"`
	// Admin is the person to invite as the first administrator while no
	// administrator is active.
	Admin *IssuerAdmin `json:"admin,omitempty"`
	// AdminLinkFile is where rookery serve keeps the first administrator's
	// invite link (mode 0600) until that account is active, when the file
	// holds no link.
	AdminLinkFile string `json:"adminLinkFile,omitempty"`
	// NoPasswords turns passwords off, so that only passkeys sign in.
	// Passwords are on unless it is set.
	NoPasswords bool `json:"noPasswords,omitempty"`
}

// HubFront is how rookery serve carries the hub's WebSocket endpoint on the
// edge's port 443 under the hub's name (rookery.network.edge.edge_ports):
// a connection that asks for Name goes on, unopened, to the hub's own
// listener at Target.
type HubFront struct {
	// Name is the hub's name on the edge.
	Name string `json:"name"`
	// Target is the hub's listener on the edge, host:port.
	Target string `json:"target"`
	// Listen are the addresses, host:port, that rookery serve listens on
	// for the hub's connections alone, besides the issuer's own, which
	// carry them too.
	Listen []string `json:"listen,omitempty"`
}

// IssuerAdmin is the first administrator.
type IssuerAdmin struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

// AdminLink is the content of Issuer.AdminLinkFile: the first
// administrator's invite.
type AdminLink struct {
	URL     string    `json:"url"`
	Expires time.Time `json:"expires"`
}

// ReadAdminLink reads the first administrator's invite link, whose URL is
// empty once that account is active.
func ReadAdminLink(path string) (*AdminLink, error) {
	var l AdminLink
	if err := Read(path, &l); err != nil {
		return nil, err
	}
	return &l, nil
}

// ACME is how rookery serve gets certificates from Let's Encrypt, over
// HTTP-01.
type ACME struct {
	Email string `json:"email,omitempty"`
	// Listen is the edge's host:80, where Let's Encrypt asks.
	Listen string `json:"listen"`
	// Dir is where the account's key and the certificates are kept.
	Dir string `json:"dir"`
}

// ReadServer reads and checks server.json.
func ReadServer(path string) (*Server, error) {
	var l legacyServer
	if err := Read(path, &l); err != nil {
		return nil, err
	}
	c := l.Server
	for _, f := range []struct {
		v    json.RawMessage
		name string
	}{{l.DatabaseURLFile, "databaseUrlFile"}, {l.Hooks, "hooks"}, {l.LegacyIdentity, "zitadel"}, {l.Plugins, "plugins"}} {
		if f.v != nil {
			c.Ignored = append(c.Ignored, f.name)
		}
	}
	if l.LegacyIdentity != nil {
		// A file that does not read still marks the stack, and the
		// migration says what is missing from it.
		c.Zitadel = new(LegacyZitadel)
		_ = json.Unmarshal(l.LegacyIdentity, c.Zitadel)
	}
	switch {
	case c.DataDir == "":
		return nil, fmt.Errorf("%s: dataDir is required", path)
	case len(c.Hub.Listen) == 0:
		return nil, fmt.Errorf("%s: hub.listen needs at least one address", path)
	case c.Hub.Bootstrap.Principal == "" || c.Hub.Bootstrap.CredentialFile == "":
		return nil, fmt.Errorf("%s: hub.bootstrap needs a principal and a credentialFile", path)
	}
	switch c.Hub.ClassicalKeys {
	case "", "accept", "refuse":
	default:
		return nil, fmt.Errorf("%s: hub.classicalKeys is \"accept\" or \"refuse\", not %q", path, c.Hub.ClassicalKeys)
	}
	if o := c.Hub.OIDC; o != nil {
		if _, err := o.IssuerID(); err != nil {
			return nil, fmt.Errorf("%s: hub.%w", path, err)
		}
	}
	if i := c.Issuer; i != nil {
		switch {
		case c.Hub.OIDC == nil:
			return nil, fmt.Errorf("%s: issuer needs hub.oidc, which names its URL", path)
		case len(i.Listen) == 0 || i.CertFile == "" || i.KeyFile == "":
			return nil, fmt.Errorf("%s: issuer needs listen, certFile and keyFile", path)
		}
	}
	if h := c.HubFront; h != nil && (h.Name == "" || h.Target == "") {
		return nil, fmt.Errorf("%s: hubFront needs a name and a target", path)
	}
	if a := c.ACME; a != nil {
		switch {
		case c.Issuer == nil && (c.Hub.Edge == nil || c.Hub.Edge.CertFile == ""):
			return nil, fmt.Errorf("%s: acme has nothing to certify: it needs issuer or hub.edge.certFile", path)
		case a.Listen == "" || a.Dir == "":
			return nil, fmt.Errorf("%s: acme needs listen and dir", path)
		}
	}
	return &c, nil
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

// ServerMesh is server.json's mesh of an earlier release, kept so that
// such a server.json still reads.
type ServerMesh struct {
	// Network is the overlay, such as 10.42.0.0/16.
	Network     string           `json:"network"`
	Lighthouses []MeshLighthouse `json:"lighthouses"`
	HubPort     int              `json:"hubPort"`
	MTU         int              `json:"mtu,omitempty"`
	// BlocklistFile is the control host's blocklist, which serve writes.
	BlocklistFile string `json:"blocklistFile"`
	// TLSCAFile is the CA of TLS on the mesh, handed to joining machines.
	TLSCAFile string `json:"tlsCaFile"`
}

// MeshLighthouse is a lighthouse.
type MeshLighthouse struct {
	Overlay string   `json:"overlay"`
	Public  []string `json:"public"`
}

// Client is the CLI's own config file: which hub to reach and how to
// trust it. On the server, LoadClient derives it from the hub's files.
type Client struct {
	// Hub is the hub's base URL (https://host:port).
	Hub string `json:"hub"`
	// Pin is the hex SHA-256 of the hub certificate's public key.
	Pin string `json:"pin"`
	// CAFile is the CA of the identity provider's TLS certificate, when
	// the system does not trust it.
	CAFile string `json:"caFile,omitempty"`
	// Socket is the local socket, on the server itself.
	Socket string `json:"socket,omitempty"`
	// RedirectPort is the loopback port of the sign-in redirect.
	RedirectPort int `json:"redirectPort,omitempty"`
	// Mesh and SystemMesh are an earlier release's mesh on this machine,
	// which the CLI takes away (rookery.network.mesh_leftovers).
	Mesh       string `json:"mesh,omitempty"`
	SystemMesh bool   `json:"systemMesh,omitempty"`
}

// Read reads a JSON file into v, refusing unknown fields.
func Read(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// Write writes v as JSON atomically with the given mode.
func Write(path string, v any, mode os.FileMode) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(path, append(b, '\n'), mode)
}

// WriteFile writes a file atomically: a temporary file with the mode, then
// a rename.
func WriteFile(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// DefaultRedirectPort is the loopback port registered for the CLI's
// sign-in redirect.
const DefaultRedirectPort = 47999

// ConfigDirEnv names the config folder when it is not the user's own, so
// a client can keep one sign-in per environment.
const ConfigDirEnv = "ROOKERY_CONFIG_DIR"

// UserDir is the CLI's directory in the user's config directory, or the
// folder ROOKERY_CONFIG_DIR names.
func UserDir() (string, error) {
	if d := os.Getenv(ConfigDirEnv); d != "" {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", fmt.Errorf("cannot make the config folder %s: %w", d, err)
		}
		return d, nil
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("no config directory: %w (set XDG_CONFIG_HOME or HOME)", err)
	}
	return filepath.Join(d, "rookery"), nil
}

// LoadClient finds the CLI's config: the user's own, written by
// `rookery login --hub`, else, on the server, what
// the hub's addrs.json and ca.pem say.
func LoadClient() (*Client, string, error) {
	var tried []string
	if d, err := UserDir(); err == nil {
		p := filepath.Join(d, "config.json")
		var c Client
		if err := Read(p, &c); err == nil {
			return &c, p, nil
		} else if !os.IsNotExist(err) {
			return nil, p, err
		}
		tried = append(tried, p)
	}
	eps := filepath.Join(HubDir(DataDir), AddrsFile)
	c, err := ServerClient(DataDir)
	if err == nil {
		return c, eps, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, eps, err
	}
	tried = append(tried, eps)
	return nil, "", fmt.Errorf("no hub configured (looked in %s); run `rookery login --hub https://HOST:PORT --pin PIN`", strings.Join(tried, " and "))
}

// ServerClient is the CLI's config on the server whose data directory is
// data: the hub's advertised address and pin from its addrs file, the
// identity provider's CA when there is ca.pem, and the local socket.
func ServerClient(data string) (*Client, error) {
	e, err := ReadEndpoints(HubDir(data))
	if err != nil {
		return nil, err
	}
	c := &Client{Hub: e.Web[0], Pin: e.Pin, Socket: SocketPath}
	if _, err := os.Stat(CAFile); err == nil {
		c.CAFile = CAFile
	}
	return c, nil
}
