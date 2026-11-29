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
	"os"
	"path/filepath"
	"strings"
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

// Server is server.json.
type Server struct {
	// DataDir is the data directory; HubDir, ServeDir and SecretsDir are
	// in it.
	DataDir string `json:"dataDir"`
	// DatabaseURLFile holds the database URL with its password.
	DatabaseURLFile string `json:"databaseUrlFile"`
	// SecretKeyFile holds the key that seals secrets in the database.
	SecretKeyFile string `json:"secretKeyFile"`
	// Hub is `rookery hub`'s part.
	Hub Hub `json:"hub"`
	// Mesh runs the mesh's certificate authority.
	Mesh *ServerMesh `json:"mesh,omitempty"`
	// Hooks is the address of the /hooks listener for plugins' webhooks,
	// such as ":8444". Empty leaves it off: it is the one public port
	// beside Nebula's, so it is on only when asked for.
	Hooks string `json:"hooks,omitempty"`
	// Log is debug, info, warn or error, for the hub and rookery serve.
	Log string `json:"log,omitempty"`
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
	// Anonymous lets a client with no credential in: it is user:anonymous,
	// which the grants let only join the mesh (rookery.mesh Join.join).
	// The hub listens only on loopback and the overlay, where the invite's
	// certificate is what got the machine this far.
	Anonymous bool `json:"anonymous,omitempty"`
}

// Bootstrap is the bootstrap administrator.
type Bootstrap struct {
	Principal string `json:"principal"`
	// CredentialFile holds the bearer credential. Only the rookery
	// account may read it.
	CredentialFile string `json:"credentialFile"`
}

// OIDC configures sign-in through an OpenID provider.
type OIDC struct {
	Issuer   string `json:"issuer"`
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

// ReadServer reads and checks server.json.
func ReadServer(path string) (*Server, error) {
	var c Server
	if err := Read(path, &c); err != nil {
		return nil, err
	}
	switch {
	case c.DataDir == "":
		return nil, fmt.Errorf("%s: dataDir is required", path)
	case len(c.Hub.Listen) == 0:
		return nil, fmt.Errorf("%s: hub.listen needs at least one address", path)
	case c.Hub.Bootstrap.Principal == "" || c.Hub.Bootstrap.CredentialFile == "":
		return nil, fmt.Errorf("%s: hub.bootstrap needs a principal and a credentialFile", path)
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
