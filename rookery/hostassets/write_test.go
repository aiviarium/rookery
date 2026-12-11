package hostassets

import (
	"context"
	"os"
	"testing"

	"github.com/aiviarium/sparrow/go/assets"
)

// A server of another build writes files with the same names and other
// content: the folder still serves the files of the first by their hashes
// (rookery.hosts.host_clients.assets_kept).
func TestWriteFilesKeepsEarlierBuilds(t *testing.T) {
	dir := t.TempDir()
	first := map[string][]byte{"host.js": []byte("module 1"), "host.manifest.cbor": []byte("manifest 1")}
	second := map[string][]byte{"host.js": []byte("module 2"), "host.manifest.cbor": []byte("manifest 2")}
	for _, files := range []map[string][]byte{first, second, first} {
		if err := writeFiles(dir, files); err != nil {
			t.Fatal(err)
		}
	}
	d := &assets.Dir{Path: dir}
	for _, files := range []map[string][]byte{first, second} {
		for name, b := range files {
			if got, ok := d.Open(context.Background(), assets.Hash(b)); !ok || string(got) != string(b) {
				t.Errorf("the folder does not serve %s of %q by its hash", name, files["host.js"])
			}
		}
	}
	if es, err := os.ReadDir(dir); err != nil || len(es) != 4 {
		t.Errorf("the folder holds %d files (%v), want one for each distinct content, and no leftover", len(es), err)
	}
}
