package boxdesktop

import (
	"context"
	"time"
)

// WindowEvent is a window that opened on the desktop and what the policy
// did with it, as rookery.host Desktop reports it.
type WindowEvent struct {
	Window  string    `json:"window"`
	Class   string    `json:"class"`
	Title   string    `json:"title"`
	Program string    `json:"program,omitempty"`
	PID     uint32    `json:"pid,omitempty"`
	Rule    string    `json:"rule,omitempty"`
	Action  string    `json:"action"`
	At      time.Time `json:"at"`
}

// Reporter takes one window event to rookeryd. A watcher that cannot report
// one says so and goes on.
type Reporter func(ctx context.Context, ev WindowEvent) error

// The window policy's files. A plugin installs its rules in the folder,
// sorted by name; the profile writes the setting to the file.
const (
	RulesFile = "/etc/rookery/window-rules.json"
	RulesDir  = "/etc/rookery/window-rules.d"
)
