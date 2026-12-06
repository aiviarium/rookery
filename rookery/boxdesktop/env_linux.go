//go:build linux

package boxdesktop

import (
	"os"
	"syscall"
)

// AgentEnv has the display, its Xauthority and the session bus.
const AgentEnv = "/usr/local/bin/agent-env"

// EnterEnvironment starts this program again through agent-env, once, so
// the desktop commands work from any shell of the agent. args are the
// program's arguments after its name. It returns only when it could not
// or need not: the command then runs as it is.
func EnterEnvironment(args []string) {
	if os.Getenv("BOX_DESKTOP_ENV") != "" {
		return
	}
	if _, err := os.Stat(AgentEnv); err != nil {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	argv := append([]string{AgentEnv, exe}, args...)
	_ = syscall.Exec(AgentEnv, argv, append(os.Environ(), "BOX_DESKTOP_ENV=1"))
}
