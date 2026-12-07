// rookeryd, the host agent, runs on Linux only: every file here but this one is
// built for Linux. The layout and identity below are what the CLI needs elsewhere.

// Package hostd is rookeryd, the controller on every managed host (spec:
// rookery.topology and rookery.hosts). It is node host.<id> of the hub: it dials in over the
// hub's edge with the link credential it got at enrolment and publishes the
// facet host.<id>, which implements rookery.host@1. Box reaches it over
// the pipe binding on a unix socket, where the peer's credentials say who
// it is; it never reaches the hub itself.
//
// It runs as root. Methods at "use" act as the host's agent account,
// methods at "manage" as root or another account; the hub checks the
// level, and on the local socket rookeryd checks it from the peer.
package hostd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/dockerhost"
)

// Paths of a host in system mode.
const (
	EtcDir         = config.EtcDir
	IdentityFile   = EtcDir + "/host.json"
	CredentialFile = EtcDir + "/host.credential"
	// KeyFile is the host's own key, mldsa65-ed25519, which it enrolled
	// with; only root reads it.
	KeyFile = EtcDir + "/host.key"
	// StateDir is rookeryd's own: its record (record.go), the mesh
	// revision and the applies' working folders.
	StateDir   = "/var/lib/rookeryd"
	SocketDir  = "/run/rookeryd"
	SocketPath = SocketDir + "/rookeryd.sock"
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
	// Hub is the hub's base URL on its edge, such as
	// https://hub.example.com:7443.
	Hub string `json:"hub"`
	// HubFallbacks are addresses rookeryd tries, in order, when Hub does
	// not answer: the server before a move.
	HubFallbacks []string `json:"hubFallbacks,omitempty"`
	// Pin is the hex SHA-256 of the hub certificate's public key.
	Pin string `json:"pin"`
}

// Node is the host's node at the hub.
func (i *Identity) Node() string { return "host." + i.ID }

// Layout says where a rookeryd keeps everything.
type Layout struct {
	// Single runs everything as the user rookeryd runs as, with every
	// account mapped to it: for development and tests.
	Single     bool
	Identity   string
	State      string
	Socket     string
	Mesh       string
	Credential string
	// Key is the host's key, which it enrolled with.
	Key string
	// Home, in single mode, is every account's home instead of the
	// user's own.
	Home string
	// Browse is a folder the file methods may read anywhere in, as the
	// agent, besides its home: / on a host. Its home folders and the
	// mounts inside it are offered as roots too. Empty: only the home.
	Browse string
	// Services holds rookery.services' Compose projects;
	// dockerhost.Dir by default.
	Services string
	// Queue is the file that sets the tiers of the queue for heavy
	// commands; without it the defaults apply.
	Queue string
	// OpenRules is the file that says where a browser URL a program asks
	// to open goes; without it the defaults apply.
	OpenRules string
}

// SystemLayout is a host's layout.
func SystemLayout() Layout {
	return Layout{Identity: IdentityFile, State: StateDir, Socket: SocketPath, Mesh: MeshDir, Credential: CredentialFile, Key: KeyFile, Browse: "/", Services: dockerhost.Dir, Queue: "/etc/rookery/queue.json", OpenRules: "/etc/rookery/open-rules.json"}
}

// SingleLayout keeps everything in dir, for a rookeryd that runs as its
// user (`rookery hostd --single DIR`).
func SingleLayout(dir string) Layout {
	etc := filepath.Join(dir, "etc")
	return Layout{Single: true, Identity: filepath.Join(etc, "host.json"), State: filepath.Join(dir, "state"),
		Socket: filepath.Join(dir, "rookeryd.sock"), Mesh: filepath.Join(etc, "mesh"), Credential: filepath.Join(etc, "host.credential"), Key: filepath.Join(etc, "host.key"),
		Home: filepath.Join(dir, "home"), Services: filepath.Join(dir, "services"), Queue: filepath.Join(etc, "queue.json"),
		OpenRules: filepath.Join(etc, "open-rules.json")}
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
