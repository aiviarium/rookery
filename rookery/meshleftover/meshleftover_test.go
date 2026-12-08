package meshleftover

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDropNamesKeepsOtherLines(t *testing.T) {
	p := filepath.Join(t.TempDir(), "hosts")
	in := "127.0.0.1\tlocalhost\n" + begin + "\n10.42.0.1\thub.mesh.internal\n" + end + "\n::1\tlocalhost\n"
	if err := os.WriteFile(p, []byte(in), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := DropNames(p); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if got, want := string(b), "127.0.0.1\tlocalhost\n::1\tlocalhost\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if err := DropNames(filepath.Join(t.TempDir(), "none")); err != nil {
		t.Fatalf("a missing file: %v", err)
	}
}

func TestPresentAndHostsFile(t *testing.T) {
	dir := t.TempDir()
	if Present(dir) || Present("") {
		t.Fatal("an empty directory has no mesh")
	}
	if err := os.WriteFile(filepath.Join(dir, ProfileName), []byte(`{"role":"host","hostsFile":"/x/hosts"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !Present(dir) || HostsFile(dir) != "/x/hosts" || Control(dir) {
		t.Fatalf("Present %v, HostsFile %q", Present(dir), HostsFile(dir))
	}
}
