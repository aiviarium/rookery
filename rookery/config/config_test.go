package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ROOKERY_CONFIG_DIR is the config folder, made 0700, ahead of the
// user's own.
func TestUserDirHonoursTheOverride(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	d := filepath.Join(t.TempDir(), "envs", "local", "rookery")
	t.Setenv(ConfigDirEnv, d)
	got, err := UserDir()
	if err != nil || got != d {
		t.Fatalf("UserDir = %q, %v; want %q", got, err, d)
	}
	fi, err := os.Stat(d)
	if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("the config folder: %v, %v", fi, err)
	}
}

func TestStateFileIsInTheServeDirectory(t *testing.T) {
	if got, want := StateFile("/srv/rookery"), filepath.Join(ServeDir("/srv/rookery"), "rookery.db"); got != want {
		t.Fatalf("StateFile = %s, want %s", got, want)
	}
}

const minimalServer = `"dataDir": "/srv/rookery", "hub": {"listen": ["192.0.2.10:8443"], "bootstrap": {"principal": "node:bootstrap", "credentialFile": "/srv/rookery/bootstrap"}}`

func writeServer(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(p, []byte("{"+body+"}"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// A server.json an older release wrote still reads: the fields Rookery no
// longer has are named in Ignored, for rookery serve to warn about.
func TestReadServerReadsPastRemovedFields(t *testing.T) {
	c, err := ReadServer(writeServer(t, minimalServer+`, "databaseUrlFile": "/srv/rookery/secrets/database-url", "hooks": ":8444",
		"settings": {"defaults": {"rookery.timezone": "\"Europe/Berlin\""}}, "plugins": {}, "log": "debug"`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"databaseUrlFile", "hooks", "settings", "plugins"}; !slices.Equal(c.Ignored, want) {
		t.Fatalf("Ignored = %v, want %v", c.Ignored, want)
	}
	if c.DataDir != "/srv/rookery" || c.Log != "debug" {
		t.Fatalf("the other fields: %+v", c)
	}

	c, err = ReadServer(writeServer(t, minimalServer))
	if err != nil || len(c.Ignored) != 0 {
		t.Fatalf("a current server.json: %v, Ignored %v", err, c.Ignored)
	}
}

// Fields no release ever had are refused as before.
func TestReadServerRefusesUnknownFields(t *testing.T) {
	if _, err := ReadServer(writeServer(t, minimalServer+`, "databaseUrl": "postgres://example.test/rookery"`)); err == nil || !strings.Contains(err.Error(), "databaseUrl") {
		t.Fatalf("err = %v", err)
	}
}

// A Docker project serves the edge on an internal port and publishes it at
// the public hub port, so the edge's URL takes PublicPort.
func TestPublicPortInTheEdgeURL(t *testing.T) {
	h := &Hub{Listen: []string{"10.42.0.1:7443"},
		Edge: &HubEdge{Name: "hub.localhost", Listen: []string{"0.0.0.0:7444"}, PublicPort: 7443}}
	s, err := h.Sparrow("/srv/rookery/hub")
	if err != nil {
		t.Fatal(err)
	}
	if s.PublicURL != "https://hub.localhost:7443" {
		t.Fatalf("PublicURL = %q", s.PublicURL)
	}
	h.Edge.PublicPort = 0
	if s, _ = h.Sparrow("/srv/rookery/hub"); s.PublicURL != "https://hub.localhost:7444" {
		t.Fatalf("without PublicPort, PublicURL = %q", s.PublicURL)
	}
}
