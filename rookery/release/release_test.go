package release_test

import (
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/aiviarium/rookery/rookery/release"
)

func TestBuildsAndBehind(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(t.TempDir(), "rookery")
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(own, "own")
	other := "arm64"
	if runtime.GOARCH == "arm64" {
		other = "amd64"
	}
	write(filepath.Join(dir, "rookery-linux-"+other), "other")
	write(filepath.Join(dir, "rookery-linux-"+runtime.GOARCH), "ignored: the server's own program wins")
	write(filepath.Join(dir, "README"), "not a program")
	r := release.New("2.0.0", own, dir)
	bs, err := r.Builds()
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 2 || bs[0].Arch != runtime.GOARCH || bs[1].Arch != other || bs[0].Size != 3 {
		t.Fatalf("builds: %+v", bs)
	}
	sum := sha256.Sum256([]byte("own"))
	b, rc, err := r.Open(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != "own" || string(b.SHA256) != string(sum[:]) {
		t.Fatalf("open: %q %x", got, b.SHA256)
	}
	if _, _, err := r.Open("linux", "riscv64"); err == nil {
		t.Fatal("a system without a program opens")
	}
	for _, c := range []struct {
		a      release.Agent
		behind bool
	}{
		{release.Agent{Arch: runtime.GOARCH, Build: sum[:]}, false},
		{release.Agent{Arch: runtime.GOARCH, Build: []byte{1}}, true},
		{release.Agent{Arch: runtime.GOARCH, Version: "2.0.0"}, true}, // no build: older than updates
		{release.Agent{Arch: "riscv64", Build: []byte{1}}, false},     // nothing to update it to
	} {
		if got := r.Behind(c.a); got != c.behind {
			t.Errorf("Behind(%+v) = %v", c.a, got)
		}
	}
	// A changed program is hashed again.
	write(own, "own, rebuilt")
	if b, _, _ := r.For(runtime.GOOS, runtime.GOARCH); b.Size != uint64(len("own, rebuilt")) {
		t.Fatalf("after a rebuild: %+v", b)
	}
}
