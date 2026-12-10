package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// A config file the CLI can't read, such as one an older rookery wrote,
// is named with how to replace it.
func TestUnreadableClientSaysSignInAgain(t *testing.T) {
	d := t.TempDir()
	t.Setenv(ConfigDirEnv, d)
	p := filepath.Join(d, "config.json")
	if err := os.WriteFile(p, []byte(`{"hub": "https://hub.example.test:7443", "pin": "00", "mesh": {}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := LoadClient()
	if err == nil || !strings.Contains(err.Error(), "rookery login --hub") || !strings.Contains(err.Error(), p) || !strings.Contains(err.Error(), `"mesh"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestStateFileIsInTheServeDirectory(t *testing.T) {
	if got, want := StoreFile("/srv/rookery"), filepath.Join(ServeDir("/srv/rookery"), "store.db"); got != want {
		t.Fatalf("StoreFile = %s, want %s", got, want)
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

// Fields server.json has none of are refused.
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

// The built-in issuer needs the URL the hub trusts and somewhere to listen
// with a certificate, and Let's Encrypt needs something to certify.
func TestReadServerChecksTheIssuerAndACME(t *testing.T) {
	const withOIDC = `"dataDir": "/srv/rookery", "hub": {"listen": ["192.0.2.10:8443"], "bootstrap": {"principal": "node:bootstrap", "credentialFile": "/srv/rookery/bootstrap"},
		"oidc": {"issuer": "https://id.example.test", "clientId": "rookery-client"}}`
	for _, tc := range []struct{ name, body, want string }{
		{"an issuer without hub.oidc", minimalServer + `, "issuer": {"listen": ["127.0.0.1:8443"], "certFile": "/c.pem", "keyFile": "/k.pem"}`, "needs hub.oidc"},
		{"an issuer without a certificate", withOIDC + `, "issuer": {"listen": ["127.0.0.1:8443"]}`, "needs listen, certFile and keyFile"},
		{"acme with nothing to certify", minimalServer + `, "acme": {"listen": "192.0.2.1:80", "dir": "/acme"}`, "nothing to certify"},
		{"acme without a place to keep", withOIDC + `, "issuer": {"listen": ["127.0.0.1:8443"], "certFile": "/c.pem", "keyFile": "/k.pem"}, "acme": {"listen": "192.0.2.1:80"}`, "needs listen and dir"},
	} {
		if _, err := ReadServer(writeServer(t, tc.body)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	good := withOIDC + `, "issuer": {"listen": ["127.0.0.1:8443"], "certFile": "/c.pem", "keyFile": "/k.pem", "admin": {"email": "ada@example.test", "name": "ada"}},
		"acme": {"listen": "192.0.2.1:80", "dir": "/srv/rookery/acme"}`
	c, err := ReadServer(writeServer(t, good))
	if err != nil || c.Issuer == nil || c.Issuer.Admin == nil || c.Issuer.Admin.Email != "ada@example.test" || c.ACME == nil {
		t.Fatalf("a good issuer and acme: %+v, %v", c, err)
	}
}

// The first administrator's link is a file serve keeps: its URL is empty
// once that account is active.
func TestReadAdminLink(t *testing.T) {
	p := filepath.Join(t.TempDir(), "link.json")
	until := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	if err := Write(p, AdminLink{URL: "https://id.example.test/invite#abc", Expires: until}, 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := ReadAdminLink(p)
	if err != nil || l.URL != "https://id.example.test/invite#abc" || !l.Expires.Equal(until) {
		t.Fatalf("the link: %+v, %v", l, err)
	}
	if err := Write(p, AdminLink{}, 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err = ReadAdminLink(p); err != nil || l.URL != "" {
		t.Fatalf("the empty link: %+v, %v", l, err)
	}
	if _, err := ReadAdminLink(filepath.Join(t.TempDir(), "none.json")); err == nil {
		t.Fatal("a missing file reads")
	}
}

// TestReadLocalHub reads the descriptor Sparrow's local hub keeps, and says
// how to start a hub when there is none.
func TestReadLocalHub(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadLocalHub(dir); !errors.Is(err, ErrNoLocalHub) {
		t.Fatalf("no descriptor: %v, want ErrNoLocalHub", err)
	}
	pin := strings.Repeat("ab", 32)
	d := `{"webtransport":"https://127.0.0.1:7443/sparrow/wt","websocket":"wss://127.0.0.1:7443/sparrow/ws","web":"https://127.0.0.1:7443",
		"certHash":"` + pin + `","pin":"` + pin + `","key":"/state/admin.key","credential":"/state/admin.token",
		"listeners":[{"webtransport":"https://127.0.0.1:7443/sparrow/wt","websocket":"wss://127.0.0.1:7443/sparrow/ws","web":"https://127.0.0.1:7443"}]}`
	if err := os.WriteFile(filepath.Join(dir, RunningFile), []byte(d), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := ReadLocalHub(dir)
	if err != nil {
		t.Fatal(err)
	}
	if h.KeyFile != "/state/admin.key" || h.Pin != pin || h.Web[0] != "https://127.0.0.1:7443" || h.WebSocketURL != "wss://127.0.0.1:7443/sparrow/ws" {
		t.Fatalf("local hub %+v", h)
	}
}

// TestSingleKeepsItsFilesInItsDirectory: a single machine's state is
// rookery.db, blobs/ and seal.key in one directory, not under serve/.
func TestSingleKeepsItsFilesInItsDirectory(t *testing.T) {
	c := Single("/state/rookery")
	if c.StoreFile() != "/state/rookery/rookery.db" || c.ServeDir() != "/state/rookery" || c.SecretKeyFile != "/state/rookery/seal.key" {
		t.Fatalf("single machine: store %s, serve %s, key %s", c.StoreFile(), c.ServeDir(), c.SecretKeyFile)
	}
	s := &Server{DataDir: "/var/lib/rookery"}
	if s.StoreFile() != StoreFile(s.DataDir) || s.ServeDir() != ServeDir(s.DataDir) {
		t.Fatalf("a server install's files moved: %s, %s", s.StoreFile(), s.ServeDir())
	}
}
