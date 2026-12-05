// Package config holds the files a Rookery server is configured by, and
// where they live. `rookery server install` writes them; `rookery hub`,
// `rookery serve` and the CLI read them.
//
//	/etc/rookery/server.json   rookery hub (its hub section) and rookery serve
//	/etc/rookery/ca.pem        the CA of the identity provider's certificate
//	/etc/rookery/mesh/         the control host's mesh, root's
//	/var/lib/rookery/          the data directory:
//	  hub/                     the hub's state, endpoints.json and web modules
//	  serve/                   rookery serve's files
//	  secrets/                 every generated secret, readable by rookery only
//	/run/rookery/rookery.sock  the local socket
//
// The CLI on the server needs no file of its own: it reads the hub's
// endpoints.json and ca.pem (LoadClient).
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/aiviarium/sparrow/go/names"
)

// Default paths.
const (
	EtcDir     = "/etc/rookery"
	DataDir    = "/var/lib/rookery"
	SocketPath = "/run/rookery/rookery.sock"
	ServerFile = EtcDir + "/server.json"
	CAFile     = EtcDir + "/ca.pem"
	Account    = "rookery"
	// MeshDir is the control host's (or a host's) mesh: the profile
	// (mesh.json), the CAs, the certificate and its key, all root's.
	MeshDir = EtcDir + "/mesh"
	// MeshOnlineCert and MeshOfflineCert are the mesh's CA certificates,
	// which rookery serve imports into the database the first time.
	MeshOnlineCert  = MeshDir + "/ca/online.crt"
	MeshOfflineCert = MeshDir + "/ca/offline.crt"
	// MeshStateDir is the rookery account's part of the mesh: the
	// blocklist rookery serve writes and the daemon reloads.
	MeshStateDir  = DataDir + "/mesh"
	BlocklistFile = MeshStateDir + "/blocklist"
)

// The data directory's parts.
const (
	hubDir   = "hub"
	serveDir = "serve"
	// MeshOnlineKeyFile, in rookery serve's directory, is the online CA's
	// key as the install leaves it. rookery serve imports it into the
	// database, sealed, and removes the file.
	MeshOnlineKeyFile = "mesh-online-ca.key"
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

// WebRootFile is the web root's public key in hex, in rookery serve's
// directory: clients that embed it accept Rookery's web modules.
const WebRootFile = "web-root.pub"

// HubKeyFile is the hub's TLS key in its directory. Its public key is
// the pin, so it stays across certificates.
const HubKeyFile = "selfsigned.key"

// HubDir is the hub's directory in a data directory.
func HubDir(data string) string { return filepath.Join(data, hubDir) }

// ServeDir is rookery serve's directory in a data directory: blobs, the
// extension host's state, the plugins' folders.
func ServeDir(data string) string { return filepath.Join(data, serveDir) }

// StateFile is Rookery's own state, the SQLite database of rookery serve, in
// its directory.
func StateFile(data string) string { return filepath.Join(ServeDir(data), "rookery.db") }

// Server is server.json.
type Server struct {
	// DataDir is the data directory; HubDir, ServeDir and SecretsDir are
	// in it.
	DataDir string `json:"dataDir"`
	// SecretKeyFile holds the key that seals secrets in the state.
	SecretKeyFile string `json:"secretKeyFile"`
	// Hub is `rookery hub`'s part.
	Hub Hub `json:"hub"`
	// Mesh runs the mesh's certificate authority.
	Mesh *ServerMesh `json:"mesh,omitempty"`
	// Zitadel names the Zitadel the install set up, at hub.oidc's issuer;
	// nil with another OIDC provider. rookery serve ignores it: it no
	// longer manages people.
	Zitadel *Zitadel `json:"zitadel,omitempty"`
	// Plugins configures rookery serve's plugins. Nil is the default.
	Plugins *ServerPlugins `json:"plugins,omitempty"`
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
	// read past: databaseUrlFile, hooks and settings.
	Ignored []string `json:"-"`
}

// legacyServer reads server.json with the fields of older releases that
// Rookery no longer has, so that an existing file still reads: the
// database's URL (Rookery's state is a SQLite file, StateFile), the
// address of a webhooks listener that is gone, and the platform's
// settings.
type legacyServer struct {
	Server
	DatabaseURLFile json.RawMessage `json:"databaseUrlFile"`
	Hooks           json.RawMessage `json:"hooks"`
	Settings        json.RawMessage `json:"settings"`
}

// ServerPlugins is the plugins' part of server.json.
type ServerPlugins struct {
	// ServerRuntime runs plugins' server halves in the extension host, on
	// Bun. It is experimental and off by default: off, rookery serve starts
	// no extension host, and a plugin with a server half is refused.
	ServerRuntime bool `json:"serverRuntime,omitempty"`
}

// ServerRuntime reports whether the server-side plugin runtime is on.
func (c *Server) ServerRuntime() bool { return c.Plugins != nil && c.Plugins.ServerRuntime }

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
	Address      string   `json:"address"`
	AdminEmail   string   `json:"adminEmail,omitempty"`
	HubPort      int      `json:"hubPort,omitempty"`
	IdentityPort int      `json:"identityPort,omitempty"`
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
	// addresses: it is user:anonymous, which the grants let only join the
	// mesh (rookery.mesh Join.join). Those are loopback and the overlay,
	// where the invite's certificate is what got the machine this far. On
	// the edge a client always signs in.
	Anonymous bool `json:"anonymous,omitempty"`
	// Edge is where people reach the hub without the mesh; nil keeps it
	// on loopback and the overlay only.
	Edge *HubEdge `json:"edge,omitempty"`
	// Enroll lets programs that sign in with a key ask to become nodes
	// (sparrow.hub.enroll); an administrator adopts them, or they bring an
	// enrollment token one minted.
	Enroll bool `json:"enroll,omitempty"`
	// WebRootFile is where rookery serve keeps the web root's public key
	// (WebRootFile in its directory). The hub names it in GET /sparrow/auth
	// as the publisher of its web modules, so the desktop app can ask to
	// trust it when someone links the hub. Set by the hub command, not in
	// server.json.
	WebRootFile string `json:"-"`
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
	// Audience is what access tokens must carry; for Zitadel the
	// project's ID.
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

// Zitadel is how rookery serve reaches Zitadel's user management.
type Zitadel struct {
	// OrgID is the organisation Rookery's people are in.
	OrgID string `json:"orgId"`
	// ProjectID is Rookery's project, whose role member invited people
	// get.
	ProjectID string `json:"projectId"`
	// KeyFile is the machine key of the account that manages them, which
	// holds only ORG_USER_MANAGER; readable by the rookery account.
	KeyFile string `json:"keyFile"`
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
	}{{l.DatabaseURLFile, "databaseUrlFile"}, {l.Hooks, "hooks"}, {l.Settings, "settings"}} {
		if f.v != nil {
			c.Ignored = append(c.Ignored, f.name)
		}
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

// ServerMesh is what rookery serve needs of the mesh.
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
	// Mesh is this machine's mesh directory (`rookery mesh join`). The
	// CLI runs Nebula in user space from it to reach the hub, unless
	// SystemMesh says the system's Nebula (rookery-mesh) carries it.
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

// UserDir is the CLI's directory in the user's config directory.
func UserDir() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("no config directory: %w (set XDG_CONFIG_HOME or HOME)", err)
	}
	return filepath.Join(d, "rookery"), nil
}

// LoadClient finds the CLI's config: the user's own, written by
// `rookery login --hub` or `rookery mesh join`, else, on the server, what
// the hub's endpoints.json and ca.pem say.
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
	eps := filepath.Join(HubDir(DataDir), EndpointsFile)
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
// data: the hub's advertised address and pin from its endpoints.json, the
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

// Endpoints is what the hub writes to endpoints.json once it listens, for
// Rookery and the CLI: where to reach it and the pin of its certificate.
// The advertised endpoint is first in each list.
type Endpoints struct {
	WebSocket    []string `json:"websocket"`
	WebTransport []string `json:"webtransport"`
	// Web is the base URL of /sparrow/connect and /sparrow/auth.
	Web []string `json:"web"`
	// Edge is the base URL of the hub's client edge, when it has one. Its
	// endpoints are last in the lists above.
	Edge string `json:"edge,omitempty"`
	// Pin is the hex SHA-256 of the certificate's SubjectPublicKeyInfo. It
	// stays the same across restarts.
	Pin string `json:"pin"`
}

// EndpointsFile is the name of the endpoints file in the hub's directory.
const EndpointsFile = "endpoints.json"

// ReadEndpoints reads the endpoints file of a hub's directory.
func ReadEndpoints(hubDir string) (*Endpoints, error) {
	b, err := os.ReadFile(filepath.Join(hubDir, EndpointsFile))
	if err != nil {
		return nil, err
	}
	var e Endpoints
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, fmt.Errorf("%s: %w", EndpointsFile, err)
	}
	if len(e.WebSocket) == 0 || len(e.Web) == 0 || e.Pin == "" {
		return nil, fmt.Errorf("%s lists no endpoint", EndpointsFile)
	}
	return &e, nil
}
