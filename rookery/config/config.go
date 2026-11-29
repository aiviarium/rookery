// Package config holds the files a Rookery server is configured by, and
// where they live. `rookery server install` writes them; `rookery hub`,
// `rookery serve` and the CLI read them.
//
//	/etc/rookery/server.json   rookery serve (Server)
//	/etc/rookery/hub.json      rookery hub (hubserver.Config)
//	/etc/rookery/client.json   the CLI on the server itself (Client); no secrets
//	/etc/rookery/ca.pem        the CA of the identity provider's certificate
//	/var/lib/rookery/          the data directory; secrets/ holds every
//	                           generated secret, readable by rookery only
//	/run/rookery/rookery.sock  the local socket
//
// The addresses are kept apart from what listens on them, so the mesh
// (phase 2a) puts the overlay address and the names hub.mesh.internal and
// id.mesh.internal in Network without changing anything else.
package config

import (
	"encoding/json"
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
	HubFile    = EtcDir + "/hub.json"
	ClientFile = EtcDir + "/client.json"
	CAFile     = EtcDir + "/ca.pem"
	Account    = "rookery"
	// MeshDir is the control host's (or a host's) mesh: the profile
	// (mesh.json), the CAs, the certificate and its key, all root's.
	MeshDir = EtcDir + "/mesh"
	// MeshStateDir is the rookery account's part of the mesh: the
	// blocklist rookery serve writes and the daemon reloads.
	MeshStateDir  = DataDir + "/mesh"
	BlocklistFile = MeshStateDir + "/blocklist"
)

// SecretsDir is where generated secrets live, one file each, mode 0600 or
// 0640 (group rookery), in a directory only root and rookery enter.
func SecretsDir(data string) string { return filepath.Join(data, "secrets") }

// Network is where the server's services are reached. Phase 1 has no
// mesh: the hub and the identity provider listen on loopback and on the
// server's own address, and are named by that address.
type Network struct {
	// Address is the server's own address, which clients use, such as
	// 10.0.0.5. The mesh replaces it with the overlay address.
	Address string `json:"address"`
	// Listen are the addresses services bind, such as 127.0.0.1 and
	// Address.
	Listen []string `json:"listen"`
	// HubName and IdentityName name the hub and the identity provider in
	// URLs and certificates. Phase 1 uses Address for both; the mesh uses
	// hub.mesh.internal and id.mesh.internal.
	HubName      string `json:"hubName"`
	IdentityName string `json:"identityName"`
	HubPort      int    `json:"hubPort"`
	IdentityPort int    `json:"identityPort"`
	// Public is the server's own address, where the lighthouse is
	// reached from outside the mesh, once Address is the overlay's.
	Public string `json:"public,omitempty"`
}

// HubListen returns host:port for every listen address of the hub.
func (n Network) HubListen() []string {
	var out []string
	for _, a := range n.Listen {
		out = append(out, joinHostPort(a, n.HubPort))
	}
	return out
}

// HubWeb is the hub's base URL, for /sparrow/connect.
func (n Network) HubWeb() string { return "https://" + joinHostPort(n.HubName, n.HubPort) }

// Issuer is the identity provider's issuer URL.
func (n Network) Issuer() string {
	if n.IdentityPort == 443 {
		return "https://" + hostOnly(n.IdentityName)
	}
	return "https://" + joinHostPort(n.IdentityName, n.IdentityPort)
}

func hostOnly(h string) string {
	if strings.Contains(h, ":") {
		return "[" + h + "]"
	}
	return h
}

func joinHostPort(h string, p int) string { return fmt.Sprintf("%s:%d", hostOnly(h), p) }

// Server is server.json, read by `rookery serve`.
type Server struct {
	DataDir string `json:"dataDir"`
	// StateDir is rookery serve's own writable directory: blobs and the
	// extension host's state. The default is DataDir/serve.
	StateDir string `json:"stateDir,omitempty"`
	// DatabaseURLFile holds the database URL with its password.
	DatabaseURLFile string `json:"databaseUrlFile"`
	// SecretKeyFile holds the key that seals secrets in the database.
	SecretKeyFile string `json:"secretKeyFile"`
	// HubConfig is the hub's static file: the bootstrap credential file
	// and the hub's data directory, whose endpoints.json says where to
	// dial.
	HubConfig string `json:"hubConfig"`
	// Socket is the local socket.
	Socket  string  `json:"socket"`
	Network Network `json:"network"`
	// Mesh runs the mesh's certificate authority (phase 2a).
	Mesh *ServerMesh `json:"mesh,omitempty"`
	// Hooks is the address of the /hooks listener for plugins' webhooks,
	// such as ":8444". Empty leaves it off: it is the one public port
	// beside Nebula's, so it is on only when asked for.
	Hooks string `json:"hooks,omitempty"`
	Log   string `json:"log,omitempty"`
}

// State is rookery serve's writable directory.
func (c *Server) State() string {
	if c.StateDir != "" {
		return c.StateDir
	}
	return filepath.Join(c.DataDir, ServeStateDir)
}

// ServeStateDir is the name of rookery serve's directory in DataDir.
const ServeStateDir = "serve"

// ServerMesh is what rookery serve needs of the mesh.
type ServerMesh struct {
	// Network is the overlay, such as 10.42.0.0/16.
	Network     string           `json:"network"`
	Lighthouses []MeshLighthouse `json:"lighthouses"`
	HubPort     int              `json:"hubPort"`
	MTU         int              `json:"mtu,omitempty"`
	// The CA files the first start imports into the database.
	OnlineCert  string `json:"onlineCert"`
	OnlineKey   string `json:"onlineKey"`
	OfflineCert string `json:"offlineCert"`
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

// Client is client.json and the CLI's own config file: which hub to reach
// and how to trust it.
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
// `rookery login --hub`, else the server's client.json.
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
	var c Client
	if err := Read(ClientFile, &c); err == nil {
		return &c, ClientFile, nil
	} else if !os.IsNotExist(err) {
		return nil, ClientFile, err
	}
	tried = append(tried, ClientFile)
	return nil, "", fmt.Errorf("no hub configured (looked in %s); run `rookery login --hub https://HOST:PORT --pin PIN`", strings.Join(tried, " and "))
}
