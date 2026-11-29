//go:build unix

package provision

import (
	"os/exec"
	"syscall"
)

// ownGroup runs cmd in a process group of its own, so cancelling it stops
// its children too.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
}
