package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/aiviarium/sparrow/go/assets"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostassets"
)

// `rookery hub-config` makes the folder of code assets the sparrow hub serves
// and names it in the hub's config, so that the facets that bring them
// (rookery.hosts.host_clients.assets_served) find their bytes there.
func TestHubConfigWritesTheCodeAssetsTheHubServes(t *testing.T) {
	dir := t.TempDir()
	server := filepath.Join(dir, "server.json")
	credential := filepath.Join(dir, "bootstrap")
	if err := os.WriteFile(credential, []byte("made-up-bootstrap-credential\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := config.Server{DataDir: dir, Hub: config.Hub{Listen: []string{"127.0.0.1:0"}, Bootstrap: config.Bootstrap{Principal: "user:bootstrap", CredentialFile: credential}}}
	if err := config.Write(server, c, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(t, &Env{Version: "test"}, "hub-config", "--config", server); code != 0 {
		t.Fatalf("hub-config exited %d: %s", code, errOut)
	}
	b, err := os.ReadFile(filepath.Join(config.HubDir(dir), config.SparrowConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	var s config.SparrowHub
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(config.HubDir(dir), config.AssetsDirName); s.AssetsDir != want {
		t.Fatalf("assetsDir = %q, want %q", s.AssetsDir, want)
	}
	d := &assets.Dir{Path: s.AssetsDir}
	for name, b := range hostassets.Files() {
		if got, ok := d.Open(context.Background(), assets.Hash(b)); !ok || string(got) != string(b) {
			t.Errorf("the hub's assets folder does not serve %s", name)
		}
	}
}
