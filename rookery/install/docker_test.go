package install

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSystem records the commands a helper runs.
type fakeSystem struct{ calls [][]string }

func (f *fakeSystem) Run(_ context.Context, _ io.Reader, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	return nil, nil
}

func composeFor(t *testing.T, local bool) string {
	t.Helper()
	out, err := Compose(DockerCompose{Tag: "0.9.0", HubName: "hub.example.com", IdentityName: "id.example.com", IdentityPort: 443, LocalHost: local})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestComposeServices(t *testing.T) {
	out := composeFor(t, false)
	for _, want := range []string{
		"image: " + PostgresImage,
		"image: " + ZitadelImage,
		"image: " + LoginImage,
		"image: " + ProxyImage,
		"image: " + DockerImageRepo + ":0.9.0",
		"cap_add:", "NET_ADMIN",
		"/dev/net/tun",
		`"4242:4242/udp"`,
		`"80:80"`, `"443:443"`,
		"/var/run/docker.sock",
		"/project",
		"state:", "etc:",
		"POSTGRES_PASSWORD_FILE",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the project lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\n  host:") {
		t.Errorf("the project has a host without --local-host:\n%s", out)
	}
	// Secrets are files Compose mounts, never values in the project.
	if strings.Contains(out, "POSTGRES_PASSWORD:") || strings.Contains(out, "Rk-") {
		t.Errorf("the project holds a secret value:\n%s", out)
	}
}

func TestComposeLocalHost(t *testing.T) {
	out := composeFor(t, true)
	for _, want := range []string{"\n  host:", "image: " + DockerMachineImageRepo + ":0.9.0", "privileged: true", "cgroup: host", "local-host.invite"} {
		if !strings.Contains(out, want) {
			t.Errorf("the project lacks %q:\n%s", want, out)
		}
	}
}

func TestInsideDockerSteps(t *testing.T) {
	a := Answers{Address: "192.0.2.5", AdminEmail: "ada@example.com"}
	a.Defaults()
	i := &Installer{o: Options{InsideDocker: true}, a: a}
	got := stepNames(i)
	has := func(name string) bool {
		for _, n := range got {
			if n == name {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"directories", "secrets", "databases", "certificates", "zitadel setup", "server config", "invite"} {
		if !has(want) {
			t.Errorf("inside Docker lacks the step %q: %v", want, got)
		}
	}
	for _, skip := range []string{"account", "binary", "sparrow", "bun", "bubblewrap", "mesh", "docker", "images", "docker network", "postgres", "zitadel", "login pages", "proxy", "systemd units", "hub and serve", "firewall"} {
		if has(skip) {
			t.Errorf("inside Docker keeps the host step %q: %v", skip, got)
		}
	}
}

func TestDockerBackupSequence(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "server.tar.gz")
	sys := &fakeSystem{}
	if err := DockerBackup(context.Background(), sys, dir, out); err != nil {
		t.Fatal(err)
	}
	if len(sys.calls) != 3 {
		t.Fatalf("calls = %v, want backup, copy and remove", sys.calls)
	}
	project := filepath.Join(dir, dockerCompose)
	backup := sys.calls[0]
	if !containsAll(backup, "docker", "compose", "-f", project, "exec", "-T", "serve", "rookery", "server", "backup", "--local", "--out") {
		t.Fatalf("the backup call is %v", backup)
	}
	if inside := backup[len(backup)-1]; !strings.HasPrefix(inside, "/var/lib/rookery/backup-") {
		t.Fatalf("the backup is not written in the state volume: %v", backup)
	}
	copied := sys.calls[1]
	if !containsAll(copied, "docker", "compose", "-f", project, "cp") || copied[len(copied)-1] != out ||
		!strings.HasPrefix(copied[len(copied)-2], "serve:/var/lib/rookery/backup-") {
		t.Fatalf("the copy call is %v", copied)
	}
	if !containsAll(sys.calls[2], "docker", "compose", "-f", project, "exec", "-T", "serve", "rm", "-f") {
		t.Fatalf("the remove call is %v", sys.calls[2])
	}
}

func containsAll(got []string, want ...string) bool {
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func TestDockerBackupNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "server.tar.gz")
	if err := os.WriteFile(out, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := DockerBackup(context.Background(), &fakeSystem{}, dir, out); err == nil {
		t.Fatal("a backup wrote over a file")
	}
}
