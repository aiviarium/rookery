package upgrade

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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

// Actions a request asks for.
const (
	ActionUpgrade = "upgrade"
	ActionBackup  = "backup"
	ActionRestore = "restore"
)

// State is how the last operation is. It is written by the root side, in a
// directory the magpie account cannot write, so magpie serve only reports
// it.
type State = sparrowupgrade.State

// Backup is one backup archive.
type Backup = sparrowupgrade.Backup

// Line is a line of the upgrade's log.
type Line = sparrowupgrade.Line

// Request is what magpie serve asks of the unit that runs as root.
type Request struct {
	ID string `json:"id"`
	// Action is what to do: ActionUpgrade when empty.
	Action string `json:"action,omitempty"`
	// Version is a release's version; "" is the newest.
	Version string `json:"version,omitempty"`
	Job     string `json:"job,omitempty"`
	By      string `json:"by,omitempty"`
	// Backup names the archive a restore puts back, in the backups folder.
	Backup string `json:"backup,omitempty"`
	// Force restores over an install that holds data.
	Force bool `json:"force,omitempty"`
}

// What is the action, with an old request's empty one read as an upgrade.
func (r Request) What() string {
	if r.Action == "" {
		return ActionUpgrade
	}
	return r.Action
}

// NewID makes a request's id.
func NewID() string { return sparrowupgrade.NewID() }

// ValidVersion reports whether s can name a release: v0.9.1, 0.9.1,
// 0.9.1-rc.1. The unit takes no other text from the request, so a
// request can only ask for a release of the release source.
func ValidVersion(s string) bool { return sparrowupgrade.ValidVersion(s) }

// Channel is magpie serve's side: asking, and reading how it went.
type Channel struct{ L Layout }

// DefaultChannel is the installed server's.
func DefaultChannel() Channel { return Channel{L: DefaultLayout()} }

// Installed reports whether the server has the upgrade unit, which the
// install of a release that has this puts in place.
func (c Channel) Installed() bool {
	_, err := os.Stat(filepath.Join(c.L.UnitDir, UpgradePath))
	return err == nil
}

// ErrAsked is Ask's error when a request is waiting already.
var ErrAsked = sparrowupgrade.ErrAsked

// Ask puts a request where the upgrade unit finds it.
func (c Channel) Ask(r Request) error {
	if err := r.check(); err != nil {
		return err
	}
	return c.L.Ask(r)
}

// check refuses a request that does not fit its action.
func (r Request) check() error {
	switch r.What() {
	case ActionUpgrade:
		if r.Version != "" && !ValidVersion(r.Version) {
			return fmt.Errorf("%q is not a release's version, such as 0.9.1", r.Version)
		}
		if r.Backup != "" || r.Force {
			return errors.New("an upgrade names no backup")
		}
	case ActionBackup:
		if r.Version != "" || r.Backup != "" || r.Force {
			return errors.New("a backup names no release, backup or force")
		}
	case ActionRestore:
		if r.Version != "" {
			return errors.New("a restore names no release")
		}
		if !validBackupName(r.Backup) {
			return fmt.Errorf("%q is not a backup's name", r.Backup)
		}
	default:
		return fmt.Errorf("%q is not an action: upgrade, backup or restore", r.Action)
	}
	return nil
}

// validBackupName reports whether s names a file in the backups folder,
// with no path in it.
func validBackupName(s string) bool {
	return s != "" && filepath.Base(s) == s && !strings.Contains(s, "..") && strings.HasSuffix(s, ".tar.gz")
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
	if err := r.check(); err != nil {
		return Request{}, err
	}
	return r, nil
}

// ReadRequest takes the request the unit was started for, in the
// installed server's layout.
func ReadRequest() (Request, error) { return DefaultChannel().Take() }
