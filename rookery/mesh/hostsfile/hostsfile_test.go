package hostsfile_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/mesh/hostsfile"
)

func TestUpdate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "hosts")
	orig := "127.0.0.1\tlocalhost\n::1\tlocalhost"
	if err := os.WriteFile(p, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{"id.mesh.internal": "10.42.0.1", "hub.mesh.internal": "10.42.0.1"}
	if ch, err := hostsfile.Update(p, names); err != nil || !ch {
		t.Fatal(ch, err)
	}
	if ch, err := hostsfile.Update(p, names); err != nil || ch {
		t.Fatalf("a second update changed the file: %v %v", ch, err)
	}
	b, _ := os.ReadFile(p)
	want := orig + "\n" + hostsfile.Begin + "\n10.42.0.1\thub.mesh.internal\n10.42.0.1\tid.mesh.internal\n" + hostsfile.End + "\n"
	if !strings.Contains(string(b), "10.42.0.1\thub.mesh.internal") || !strings.HasPrefix(string(b), orig) {
		t.Fatalf("hosts:\n%s\nwant like:\n%s", b, want)
	}
	if _, err := hostsfile.Update(p, map[string]string{"hub.mesh.internal": "10.42.0.9"}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	if strings.Count(string(b), hostsfile.Begin) != 1 || strings.Contains(string(b), "id.mesh.internal") || !strings.Contains(string(b), "10.42.0.9") {
		t.Fatalf("hosts after a change:\n%s", b)
	}
	if _, err := hostsfile.Update(p, nil); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	if string(b) != orig+"\n" {
		t.Fatalf("hosts after removal: %q", b)
	}
	if _, err := hostsfile.Update(p, map[string]string{"bad name": "10.0.0.1"}); err == nil {
		t.Fatal("a name with a space")
	}
}
