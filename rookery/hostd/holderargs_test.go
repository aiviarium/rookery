package hostd

import (
	"slices"
	"testing"
)

func TestHolderRunArgsSlice(t *testing.T) {
	agent := holderRunArgs("rookery-holder-agent", &Account{Name: "agent", UID: 1001, GID: 1001, Home: "/home/agent"})
	if !slices.Contains(agent, "--slice=user-1001.slice") || agent[len(agent)-1] != "--" {
		t.Fatalf("agent's holder: %v", agent)
	}
	root := holderRunArgs("rookery-holder-root", &Account{Name: "root", Home: "/root"})
	for _, a := range root {
		if len(a) > 8 && a[:8] == "--slice=" {
			t.Fatalf("root's holder is in a slice: %v", root)
		}
	}
}
