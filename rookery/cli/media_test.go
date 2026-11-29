package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The media commands' guards; the build and the boot itself are tested in
// rookery/media and its boot test.
func TestMediaCommands(t *testing.T) {
	dir := t.TempDir()
	img, dev := filepath.Join(dir, "media.iso"), filepath.Join(dir, "stick.img")
	if err := os.WriteFile(img, bytes.Repeat([]byte("rk"), 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dev, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	// No --device: nothing is written.
	if code, _, stderr := run(t, &Env{}, "media", "flash", img); code != 2 || !strings.Contains(stderr, "--device") {
		t.Fatalf("flash without a device: %d %s", code, stderr)
	}
	// Not confirmed: nothing is written.
	if code, _, _ := run(t, &Env{Stdin: strings.NewReader("no\n")}, "media", "flash", img, "--device", dev); code != 1 {
		t.Fatalf("flash, not confirmed: %d", code)
	}
	if b, _ := os.ReadFile(dev); string(b) != "before" {
		t.Fatal("written without confirmation")
	}
	if code, out, stderr := run(t, &Env{}, "media", "flash", img, "--device", dev, "--yes"); code != 0 || !strings.Contains(out, "Wrote and checked") {
		t.Fatalf("flash: %d %s %s", code, out, stderr)
	}
	// The build lists every problem at once, and reads no secret it is
	// not given.
	code, _, stderr := run(t, &Env{}, "media", "build", "--source", filepath.Join(dir, "none.iso"), "--hostname", "Bad", "--disk", "serial:")
	if code == 0 || !strings.Contains(stderr, "serial:") {
		t.Fatalf("build: %d %s", code, stderr)
	}
	code, _, stderr = run(t, &Env{}, "media", "build", "--out", filepath.Join(dir, "o.iso"), "--hostname", "Bad")
	if code == 0 || !strings.Contains(stderr, "--source") || !strings.Contains(stderr, "hostname") {
		t.Fatalf("build: %d %s", code, stderr)
	}
}
