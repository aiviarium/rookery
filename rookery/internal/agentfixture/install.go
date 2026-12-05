package agentfixture

import (
	"fmt"
	"os"
	"path/filepath"
)

// Install puts the program in binDir, as a link to exe, which runs it when the process is started
// under that name (see Main). It returns the program's path.
func Install(binDir, exe string) (string, error) {
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(binDir, Name)
	_ = os.Remove(p)
	if err := os.Symlink(exe, p); err != nil {
		return "", fmt.Errorf("link %s: %w", p, err)
	}
	return p, nil
}

// Main runs the agent and exits when the process was started as the program Install made, and returns
// otherwise. A program that installs the fixture calls it first thing.
func Main() {
	if filepath.Base(os.Args[0]) == Name {
		os.Exit(Run())
	}
}
