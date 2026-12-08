package install

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostsfile"
)

// installedRoot lays out what a systemd install leaves, under a folder of
// its own; host adds rookeryd, a host on the same machine.
func installedRoot(t *testing.T, host bool) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		config.ServerFile:                  "{}",
		config.DataDir + "/serve/state.db": "x",
		SparrowPath:                        "bin",
		BinaryPath:                         "bin",
		hostsfile.Path:                     "127.0.0.1 localhost\n" + hostsfile.Begin + "\n192.0.2.2 hub.example.test\n" + hostsfile.End + "\n",
	}
	for _, u := range append(append([]string{}, serverUnits...), firewallUnits...) {
		files[filepath.Join(UnitDir, u)] = "[Unit]\n"
	}
	if host {
		files[filepath.Join(UnitDir, HostdUnit)] = "[Unit]\n"
	}
	for p, text := range files {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestUninstallKeepsTheData(t *testing.T) {
	root := installedRoot(t, true)
	sys := &fakeSystem{}
	var out strings.Builder
	if err := Uninstall(context.Background(), UninstallOptions{System: sys, Out: &out, Root: root}); err != nil {
		t.Fatal(err)
	}
	var stopped []string
	for _, c := range sys.calls {
		if len(c) == 4 && c[1] == "disable" {
			stopped = append(stopped, c[3])
		}
	}
	if strings.Join(stopped, " ") != strings.Join(serverUnits, " ") {
		t.Fatalf("stopped %v, want the server's units in order and not the firewall", stopped)
	}
	for _, gone := range []string{SparrowPath, filepath.Join(UnitDir, HubUnit), filepath.Join(UnitDir, UpgradePath)} {
		if exists(filepath.Join(root, gone)) {
			t.Errorf("%s is still there", gone)
		}
	}
	for _, kept := range []string{config.ServerFile, config.DataDir + "/serve/state.db", BinaryPath, filepath.Join(UnitDir, FirewallUnit)} {
		if !exists(filepath.Join(root, kept)) {
			t.Errorf("%s is gone", kept)
		}
	}
	hosts, _ := os.ReadFile(filepath.Join(root, hostsfile.Path))
	if strings.Contains(string(hosts), "hub.example.test") || !strings.Contains(string(hosts), "localhost") {
		t.Errorf("hosts file:\n%s", hosts)
	}
	if !strings.Contains(out.String(), "rookery server backup") || !strings.Contains(out.String(), "--purge` removes them") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestUninstallPurge(t *testing.T) {
	root := installedRoot(t, false)
	sys := &fakeSystem{}
	if err := Uninstall(context.Background(), UninstallOptions{System: sys, Purge: true, In: strings.NewReader("no\n"), Root: root}); err == nil {
		t.Fatal("removed without a yes")
	}
	if len(sys.calls) != 0 || !exists(filepath.Join(root, config.ServerFile)) {
		t.Fatalf("a refused purge changed things: %v", sys.calls)
	}
	if err := Uninstall(context.Background(), UninstallOptions{System: sys, Purge: true, In: strings.NewReader("yes\n"), Root: root}); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{config.EtcDir, config.DataDir, BinaryPath, filepath.Join(UnitDir, FirewallUnit)} {
		if exists(filepath.Join(root, gone)) {
			t.Errorf("%s is still there", gone)
		}
	}
	if err := Uninstall(context.Background(), UninstallOptions{System: sys, Root: root}); err == nil || !strings.Contains(err.Error(), "no server is installed") {
		t.Fatalf("again: %v", err)
	}
}
