package upgrade

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/install"
	sparrowupgrade "github.com/aiviarium/sparrow/upgrade"
)

// States of an upgrade.
const (
	Running    = sparrowupgrade.Running
	Restarting = sparrowupgrade.Restarting
	Done       = sparrowupgrade.Done
	RolledBack = sparrowupgrade.RolledBack
	Failed     = sparrowupgrade.Failed
)

// State is how the last upgrade is. It is written by Apply as root, in a
// directory the rookery account cannot write, so rookery serve only
// reports it.
type State = sparrowupgrade.State

// Line is a line of the upgrade's log.
type Line = sparrowupgrade.Line

// ActionRestore makes the upgrade unit restore a backup instead of
// upgrading.
const ActionRestore = "restore"

// ActionEdge makes the upgrade unit install the server again with the
// edge address EdgeAddress; ActionRemoveMesh removes the mesh an earlier
// release set up and installs the server again without it.
const (
	ActionEdge       = "edge"
	ActionRemoveMesh = "remove-mesh"
)

// ActionMigrateIdentity makes the upgrade unit move the server from the
// identity stack of an earlier release to the built-in issuer, and
// ActionRemoveIdentityStack remove the stack that move left stopped.
const (
	ActionMigrateIdentity     = "migrate-identity"
	ActionRemoveIdentityStack = "remove-identity-stack"
)

// Request is what rookery serve asks of the upgrade unit.
type Request struct {
	ID string `json:"id"`
	// Version is a release's version; "" is the newest.
	Version string `json:"version,omitempty"`
	Job     string `json:"job,omitempty"`
	By      string `json:"by,omitempty"`
	// Action is what to do: "" upgrades, ActionRestore restores the
	// backup Backup, and the identity actions move to the built-in
	// issuer or remove what that left.
	Action string `json:"action,omitempty"`
	// Backup is a backup's file name in the server's backups folder.
	Backup      string `json:"backup,omitempty"`
	Force       bool   `json:"force,omitempty"`
	KeepAddress bool   `json:"keepAddress,omitempty"`
	// EdgeAddress is the edge's new address, for ActionEdge.
	EdgeAddress string `json:"edgeAddress,omitempty"`
}

// NewID makes a request's id.
func NewID() string { return sparrowupgrade.NewID() }

// ValidVersion reports whether s can name a release: v0.9.1, 0.9.1,
// 0.9.1-rc.1. The unit takes no other text from the request, so a
// request can only ask for a release of the release source.
func ValidVersion(s string) bool { return sparrowupgrade.ValidVersion(s) }

// Channel is rookery serve's side: asking, and reading how it went.
type Channel struct{ L Layout }

// DefaultChannel is the installed server's.
func DefaultChannel() Channel { return Channel{L: DefaultLayout()} }

// Installed reports whether the server can upgrade itself: it has the
// upgrade path unit, or a Docker upgrader that said it is alive.
func (c Channel) Installed() bool {
	if _, err := os.Stat(filepath.Join(c.L.UnitDir, install.UpgradePath)); err == nil {
		return true
	}
	return c.UpgraderAlive()
}

// UpgraderAlive reports whether a Docker upgrader wrote its heartbeat
// recently.
func (c Channel) UpgraderAlive() bool {
	if c.L.Dir == "" {
		return false
	}
	fi, err := os.Stat(filepath.Join(c.L.Dir, DockerHeartbeat))
	return err == nil && time.Since(fi.ModTime()) < 2*HeartbeatEvery
}

// ErrAsked is Ask's error when a request is waiting already.
var ErrAsked = sparrowupgrade.ErrAsked

// Ask puts a request where the upgrade unit finds it.
func (c Channel) Ask(r Request) error {
	if r.Version != "" && !ValidVersion(r.Version) {
		return fmt.Errorf("%q is not a release's version, such as 0.9.1", r.Version)
	}
	return c.L.Ask(r)
}

// Withdraw removes a request that the unit did not take.
func (c Channel) Withdraw() { c.L.Withdraw() }

// State is the last upgrade's; nil when there was none.
func (c Channel) State() (*State, error) { return c.L.State() }

// Lines reads the log from byte offset from, and answers the lines and
// where to go on. A partly written line is left for the next time.
func (c Channel) Lines(from int64) ([]Line, int64, error) { return c.L.Lines(from) }

// Take is the unit's side: it reads the request and removes it, so that
// the path unit does not start the unit again.
func (c Channel) Take() (Request, error) { return readRequest(c.L) }

func readRequest(l Layout) (Request, error) {
	var r Request
	if err := l.Take(&r); err != nil {
		return Request{}, err
	}
	switch r.Action {
	case "", ActionRestore, ActionRemoveMesh:
	case ActionEdge:
		if _, err := netip.ParseAddr(r.EdgeAddress); err != nil {
			return Request{}, fmt.Errorf("the request names %q, which is not an IP address", r.EdgeAddress)
		}
		return r, nil
	case ActionMigrateIdentity, ActionRemoveIdentityStack:
		return r, nil
	default:
		return Request{}, fmt.Errorf("the request names the action %q, which is not one rookery knows", r.Action)
	}
	if r.Action == ActionRemoveMesh {
		return r, nil
	}
	if r.Action == ActionRestore {
		if !backup.Valid(r.Backup) {
			return Request{}, fmt.Errorf("the request names %q, which is not a backup in the server's folder", r.Backup)
		}
		return r, nil
	}
	if r.Version != "" && !ValidVersion(r.Version) {
		return Request{}, fmt.Errorf("the request names %q, which is not a release's version", r.Version)
	}
	return r, nil
}

// ReadRequest takes the request the unit was started for, in the
// installed server's layout.
func ReadRequest() (Request, error) { return DefaultChannel().Take() }
