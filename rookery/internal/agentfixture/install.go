package agentfixture

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed fake-agent.yaml
var profile []byte

// Install puts the profile in profileDir and the program in binDir, as a link to exe, which runs it
// when the process is started under that name (see Main). It returns the program's path.
func Install(profileDir, binDir, exe string) (string, error) {
	for _, d := range []string{profileDir, binDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(profileDir, Name+".yaml"), profile, 0o644); err != nil {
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
