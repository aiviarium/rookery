package pluginmanager_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/aiviarium/sparrow/go/web"

	"github.com/aiviarium/rookery/rookery/pluginmanager"
)

// A client half is a lazily loaded web module in the plugin's namespace,
// named by the hash of its file.
func TestNewModule(t *testing.T) {
	file := []byte("export default 1")
	m, err := pluginmanager.NewModule("fixture", "1.2.0", file)
	if err != nil {
		t.Fatal(err)
	}
	e, err := web.DecodeEntry(m.Entry)
	if err != nil {
		t.Fatal(err)
	}
	if e.ID != "rookery.p.fixture.client" || e.Version != "1.2.0" || e.Load != "lazy" {
		t.Fatalf("the entry: %+v", e)
	}
	if !bytes.Equal(e.Hash, web.FileHash(file)) || e.URL != web.FileName(e.Hash, "js") {
		t.Fatalf("the entry's file: %x %s", e.Hash, e.URL)
	}
	dir := t.TempDir()
	if err := pluginmanager.WriteModule(dir, m); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, web.EncodeHash(m.Hash)+".js"))
	if err != nil || !bytes.Equal(got, file) {
		t.Fatalf("the written file: %q %v", got, err)
	}
}
