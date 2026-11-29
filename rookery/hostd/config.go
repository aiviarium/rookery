// Package hostd is rookeryd, the controller on every managed host (plan
// sections 3 and 8). It is node host.<id> of the hub: it dials in over the
// mesh with the link credential it got at enrolment and publishes the
// facet host.<id>, which implements rookery.host@1, and a facet
// host.<id>.svc.<plugin>-<name> for each service a plugin runs on the
// host. Box and those services reach it over the pipe binding on a unix
// socket, where the peer's credentials say who they are; they never reach
// the hub themselves.
//
// It runs as root. Methods at "use" act as the host's agent account,
// methods at "manage" as root or another account; the hub checks the
// level, and on the local socket rookeryd checks it from the peer.
package hostd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
)

// Paths of a host in system mode.
const (
	EtcDir         = config.EtcDir
	IdentityFile   = EtcDir + "/host.json"
	CredentialFile = EtcDir + "/host.credential"
	SettingsFile   = EtcDir + "/rookeryd.json"
	ActionsFile    = EtcDir + "/actions.json"
	ServicesFile   = EtcDir + "/services.json"
	StateDir       = "/var/lib/rookeryd"
	SocketDir      = "/run/rookeryd"
	SocketPath     = SocketDir + "/rookeryd.sock"
	// MeshDir is the host's Nebula: its profile, CAs, certificate and
	// key, which `rookery mesh daemon` runs.
	MeshDir = config.MeshDir
	// AgentEnv, when it exists, wraps every program run as the agent.
	AgentEnv = "/usr/local/bin/agent-env"
)

// Identity is host.json: who the host is and how it reaches the hub. It
// is written by `rookery host join`.
type Identity struct {
	// ID is the host's id, 32 hex digits; its node is host.<id>.
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// Type is managed, node or workstation.
	Type string `json:"type"`
	// Hub is the hub's base URL on the mesh, such as
	// https://hub.mesh.internal:7443.
	Hub string `json:"hub"`
	// Pin is the hex SHA-256 of the hub certificate's public key.
	Pin string `json:"pin"`
	// CredentialFile holds the link credential (default CredentialFile).
	CredentialFile string `json:"credentialFile,omitempty"`
	// Features are the plugin features the host was enrolled with.
	Features []string `json:"features,omitempty"`
}

// Node is the host's node at the hub.
func (i *Identity) Node() string { return "host." + i.ID }

// Settings is rookeryd.json: how rookeryd treats the host. Every key is
// optional.
type Settings struct {
	// Agent is the account use-level methods act as (default agent).
	Agent string `json:"agent,omitempty"`
	// Operator is the account people log in as over SSH, if any.
	Operator string `json:"operator,omitempty"`
	// Roots are the folders the file methods reach (default: the agent's
	// home).
	Roots []string `json:"roots,omitempty"`
	// ReadOnly lists roots that may only be read; every other root is
	// writable.
	ReadOnly []string `json:"readOnly,omitempty"`
	// Workspaces is where git checkouts go, inside a root.
	Workspaces string `json:"workspaces,omitempty"`
	// Units are the systemd units Units.list shows; empty: every unit.
	Units []string `json:"units,omitempty"`
	// Systemd says whether systemd is there to ask (default: in system
	// mode).
	Systemd *bool `json:"systemd,omitempty"`
	// AgentEnv wraps programs run as the agent (default AgentEnv).
	AgentEnv string `json:"agentEnv,omitempty"`
}

// Layout says where a rookeryd keeps everything.
type Layout struct {
	// Single runs everything as the user rookeryd runs as, with every
	// account mapped to it: for development and tests.
	Single     bool
	Identity   string
	Settings   string
	Actions    string
	Services   string
	State      string
	Socket     string
	Mesh       string
	Credential string
	// Home, in single mode, is every account's home instead of the
	// user's own.
	Home string
}

// SystemLayout is a host's layout.
func SystemLayout() Layout {
	return Layout{Identity: IdentityFile, Settings: SettingsFile, Actions: ActionsFile, Services: ServicesFile, State: StateDir,
		Socket: SocketPath, Mesh: MeshDir, Credential: CredentialFile}
}

// SingleLayout keeps everything in dir, for a rookeryd that runs as its
// user (`rookery hostd --single DIR`).
func SingleLayout(dir string) Layout {
	etc := filepath.Join(dir, "etc")
	return Layout{Single: true, Identity: filepath.Join(etc, "host.json"), Settings: filepath.Join(etc, "rookeryd.json"),
		Actions: filepath.Join(etc, "actions.json"), Services: filepath.Join(etc, "services.json"), State: filepath.Join(dir, "state"),
		Socket: filepath.Join(dir, "rookeryd.sock"), Mesh: filepath.Join(etc, "mesh"), Credential: filepath.Join(etc, "host.credential"),
		Home: filepath.Join(dir, "home")}
}

// readJSON reads a JSON file into v; a missing file leaves v alone.
func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// LoadIdentity reads host.json.
func LoadIdentity(path string) (*Identity, error) {
	var id Identity
	if err := config.Read(path, &id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s is missing: this machine is not enrolled; run `rookery host join INVITE`", path)
		}
		return nil, err
	}
	if len(id.ID) != 32 || strings.Trim(id.ID, "0123456789abcdef") != "" {
		return nil, fmt.Errorf("%s: the host id %q is not 32 hex digits", path, id.ID)
	}
	return &id, nil
}

// LoadSettings reads rookeryd.json, with defaults.
func LoadSettings(path string) (Settings, error) {
	var s Settings
	if err := readJSON(path, &s); err != nil {
		return s, err
	}
	if s.Agent == "" {
		s.Agent = "agent"
	}
	if s.AgentEnv == "" {
		s.AgentEnv = AgentEnv
	}
	return s, nil
}
