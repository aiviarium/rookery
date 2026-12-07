package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
)

// `rookery server first-admin` asks on the local socket for another invite
// for the first administrator, prints its link to standard output only, and
// is refused while an administrator is active.
func TestServerFirstAdminOnTheLocalSocket(t *testing.T) {
	te := testenv.New(t)
	dir, err := os.MkdirTemp("", "rk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "rookery.sock")
	idp := &testenv.IdentityProvider{}
	o := te.ServeOptions()
	o.SocketPath, o.LocalUIDs, o.Identity = sock, []uint32{uint32(os.Getuid())}, idp
	te.Serve(o, true)
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "rookery"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Write(filepath.Join(dir, "rookery", "config.json"), config.Client{Socket: sock}, 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := run(t, &Env{Version: "test"}, "server", "first-admin")
	if code != 0 || strings.TrimSpace(out) != "https://id.example.test/first/1" {
		t.Fatalf("first-admin: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	if strings.Contains(errOut, "https://") || !strings.Contains(errOut, "works once") {
		t.Fatalf("the link must go to stdout only, and stderr says what it is:\n%s", errOut)
	}
	if code, out, _ = run(t, &Env{Version: "test"}, "server", "first-admin"); code != 0 || strings.TrimSpace(out) != "https://id.example.test/first/2" {
		t.Fatalf("a second one: exit %d, %s", code, out)
	}

	idp.People = append(idp.People, rk.Account{Subject: "s1", Login: "ada@example.test", Role: "admin", State: rk.AccountActive})
	code, out, errOut = run(t, &Env{Version: "test"}, "server", "first-admin")
	if code == 0 || out != "" || !strings.Contains(errOut, "administrator is active") {
		t.Fatalf("with an administrator active: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
}
