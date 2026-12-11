package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/assets"

	"github.com/aiviarium/rookery/rookery/hostassets"
)

// hubJSON is the hub.json of a local hub that was made with no assetsDir, as
// Sparrow writes it, and the hub directory it is in.
func hubJSON(t *testing.T, extra string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	b := `{"keys": true, "listen": [{"addr": "127.0.0.1:7443"}], "web": true` + extra + `}`
	if err := os.WriteFile(filepath.Join(dir, "hub.json"), []byte(b), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func hubConfig(t *testing.T, dir string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "hub.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// holdsHostAssets checks that a hub with dir as its assetsDir serves each asset by its hash.
func holdsHostAssets(t *testing.T, dir string) {
	t.Helper()
	d := &assets.Dir{Path: dir}
	for name, want := range hostassets.Files() {
		if got, ok := d.Open(context.Background(), assets.Hash(want)); !ok || !bytes.Equal(got, want) {
			t.Errorf("a hub with the assetsDir %s does not serve %s", dir, name)
		}
	}
}

// TestLocalHubServesHostAssets gives a single-machine install's hub the code
// assets of its hosts (rookery.hosts.host_clients.assets_served_single).
func TestLocalHubServesHostAssets(t *testing.T) {
	var logs strings.Builder
	log := slog.New(slog.NewTextHandler(&logs, nil))

	// A hub that Sparrow made names no assetsDir: the server names its assets folder and
	// says the hub serves them from its next start.
	dir := hubJSON(t, "")
	l := &localHub{dir: dir}
	if err := l.serveHostAssets(log); err != nil {
		t.Fatal(err)
	}
	holdsHostAssets(t, filepath.Join(dir, "assets"))
	c := hubConfig(t, dir)
	if c["assetsDir"] != filepath.Join(dir, "assets") || c["web"] != true || c["keys"] != true || len(c) != 4 {
		t.Fatalf("hub.json after the server named the folder: %v", c)
	}
	if fi, err := os.Stat(filepath.Join(dir, "hub.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("hub.json's mode: %v %v", fi, err)
	}
	if !strings.Contains(logs.String(), "from its next start") {
		t.Fatalf("the log does not say the hub needs a restart: %q", logs.String())
	}

	// At the next start there is nothing to change or say.
	logs.Reset()
	before, _ := os.ReadFile(filepath.Join(dir, "hub.json"))
	if err := l.serveHostAssets(log); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "hub.json")); !bytes.Equal(before, after) || logs.Len() != 0 {
		t.Fatalf("a second start changed hub.json or said %q", logs.String())
	}

	// The folder a person chose gets the files, and the file stays as it is.
	chosen := filepath.Join(t.TempDir(), "mine")
	dir = hubJSON(t, `, "assetsDir": "`+chosen+`"`)
	before, _ = os.ReadFile(filepath.Join(dir, "hub.json"))
	if err := (&localHub{dir: dir}).serveHostAssets(log); err != nil {
		t.Fatal(err)
	}
	holdsHostAssets(t, chosen)
	if after, _ := os.ReadFile(filepath.Join(dir, "hub.json")); !bytes.Equal(before, after) {
		t.Fatalf("hub.json changed: %s", after)
	}

	// A relative path has a base only the hub knows: nothing is written.
	dir = hubJSON(t, `, "assetsDir": "assets"`)
	if err := (&localHub{dir: dir}).serveHostAssets(log); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "assets")); !os.IsNotExist(err) || !strings.Contains(logs.String(), "relative") {
		t.Fatalf("a relative assetsDir was written to (%v) or not said: %q", err, logs.String())
	}
}
