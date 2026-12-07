package state

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestMigrationsUnchanged holds every migration that ran to its checksum: a
// state that applied one is never brought forward by editing it.
func TestMigrationsUnchanged(t *testing.T) {
	raw, err := os.ReadFile("testdata/migrations.sha256")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "  ", 2)
		if len(parts) != 2 {
			t.Fatalf("testdata/migrations.sha256: %q is not <sha>  <file>", line)
		}
		listed[parts[1]] = parts[0]
	}
	ents, err := os.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		b, err := os.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		got := hex.EncodeToString(sum[:])
		want, ok := listed[name]
		if !ok {
			t.Errorf("migration %s is not in testdata/migrations.sha256; append this line:\n%s  %s", name, got, name)
			continue
		}
		if got != want {
			t.Errorf("a migration that ran is never edited: add a new numbered file (%s changed)", name)
		}
		delete(listed, name)
	}
	for name := range listed {
		t.Errorf("a migration that ran is never edited: add a new numbered file (%s is missing)", name)
	}
}
