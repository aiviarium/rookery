package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/aiviarium/rookery/rookery/exthost"
	"github.com/aiviarium/rookery/rookery/pluginmanager"

	"github.com/aiviarium/rookery/rookery/install"
	builtin "github.com/aiviarium/rookery/rookery/plugins"
)

// TestBuiltinDefinitionsAreCurrent evaluates each built-in plugin.ts and
// compares it with the definition rookery/plugins keeps;
// ROOKERY_UPDATE_DEFINITIONS=1 writes them.
func TestBuiltinDefinitionsAreCurrent(t *testing.T) {
	update := os.Getenv("ROOKERY_UPDATE_DEFINITIONS") == "1"
	bun, err := exthost.FindBun()
	if err != nil {
		if update {
			// make plugin-definitions asked for them: a skip would leave them stale unnoticed.
			t.Fatalf("can't write the definitions: %v (set ROOKERY_BUN to a Bun the host supports)", err)
		}
		t.Skip(err)
	}
	s := pluginmanager.Sandbox{Bun: bun, Dir: t.TempDir()}
	for _, id := range builtin.IDs() {
		dir, err := filepath.Abs(filepath.Join("..", "..", "plugins", id))
		if err != nil {
			t.Fatal(err)
		}
		_, d, err := s.Read(context.Background(), dir)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if update {
			if err := os.WriteFile(filepath.Join("..", "..", "plugins", builtin.DefinitionFile(id)), d.Encoded, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		have, _ := builtin.Definition(id)
		if !bytes.Equal(have, d.Encoded) {
			t.Errorf("%s: %s is stale; run make plugin-definitions", id, builtin.DefinitionFile(id))
		}
	}
}

// The Bun the install puts in place is the one the extension host needs.
func TestBunVersionsAgree(t *testing.T) {
	if install.BunVersion != exthost.BunVersion {
		t.Fatalf("install.BunVersion %s, exthost.BunVersion %s", install.BunVersion, exthost.BunVersion)
	}
}
