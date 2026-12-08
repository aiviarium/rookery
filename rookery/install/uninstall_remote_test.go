package install

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// uninstallServer answers the commands UninstallRemote runs over SSH.
type uninstallServer struct {
	cmds    []string
	notRoot bool
}

func (f *uninstallServer) ssh(_ context.Context, stdin io.Reader, out io.Writer, args ...string) ([]byte, error) {
	cmd := args[len(args)-1]
	f.cmds = append(f.cmds, cmd)
	switch {
	case strings.Contains(cmd, "id -u") && f.notRoot:
		return nil, errors.New("exit status 1")
	case strings.Contains(cmd, "cat > "):
		_, _ = io.ReadAll(stdin)
	case strings.Contains(cmd, "server uninstall") && out != nil:
		_, _ = io.WriteString(out, "stopped and removed rookery-hub.service\n")
	}
	return nil, nil
}

func binary(t *testing.T) string {
	bin := filepath.Join(t.TempDir(), "rookery")
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// Without --purge, this machine's rookery uninstalls on the server, keeping
// its data, and the install's copies on the server go.
func TestUninstallRemoteKeepsData(t *testing.T) {
	f := &uninstallServer{}
	dir := t.TempDir()
	var out bytes.Buffer
	err := UninstallRemote(context.Background(), RemoteOptions{Target: "root@192.0.2.7", Binary: binary(t), Dir: dir, SSH: f.ssh, Out: &out}, RemoteUninstall{})
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	all := strings.Join(f.cmds, "\n")
	if !strings.Contains(all, "'/root/.rookery-install/rookery' server uninstall 2>&1") || strings.Contains(all, "--purge") {
		t.Errorf("commands:\n%s", all)
	}
	if last := f.cmds[len(f.cmds)-1]; last != "rm -rf '/root/.rookery-install'" {
		t.Errorf("last command %q", last)
	}
	if !strings.Contains(out.String(), "  | stopped and removed rookery-hub.service") {
		t.Errorf("the server's output:\n%s", out.String())
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("the server's folder here went without --purge: %v", err)
	}
}

// A purge is confirmed here before anything changes on the server, and
// takes what this machine keeps of the server too.
func TestUninstallRemotePurge(t *testing.T) {
	f := &uninstallServer{}
	dir := filepath.Join(t.TempDir(), "192.0.2.7")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	o := RemoteOptions{Target: "root@192.0.2.7", Binary: binary(t), Dir: dir, SSH: f.ssh}
	err := UninstallRemote(context.Background(), o, RemoteUninstall{Purge: true, In: strings.NewReader("no\n")})
	if err == nil || !strings.Contains(err.Error(), "nothing was removed") {
		t.Fatalf("an unconfirmed purge: %v", err)
	}
	if len(f.cmds) != 1 {
		t.Fatalf("an unconfirmed purge ran %q", f.cmds)
	}
	if err := UninstallRemote(context.Background(), o, RemoteUninstall{Purge: true, In: strings.NewReader("yes\n")}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(f.cmds, "\n"), "server uninstall --purge --yes 2>&1") {
		t.Errorf("commands:\n%s", strings.Join(f.cmds, "\n"))
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the server's folder here stayed after a purge: %v", err)
	}
}

// Uninstalling needs root on the server, and says so.
func TestUninstallRemoteNeedsRoot(t *testing.T) {
	f := &uninstallServer{notRoot: true}
	err := UninstallRemote(context.Background(), RemoteOptions{Target: "ada@192.0.2.7", Binary: binary(t), SSH: f.ssh}, RemoteUninstall{})
	if err == nil || !strings.Contains(err.Error(), "needs root") || len(f.cmds) != 1 {
		t.Fatalf("err %v after %q", err, f.cmds)
	}
}
