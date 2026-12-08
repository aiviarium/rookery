//go:build !unix

package supervise

import "os/exec"

// Docker installs run on Linux; elsewhere a part is only killed.
func ownGroup(*exec.Cmd) {}

func terminate(cmd *exec.Cmd) { _ = cmd.Process.Kill() }

func kill(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
