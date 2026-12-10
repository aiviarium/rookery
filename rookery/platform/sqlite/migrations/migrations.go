// Package migrations holds the SQLite schema, numbered, and reads it in
// order. Each backend embeds its own list (storage.backend.migrations_in_order).
package migrations

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
)

//go:embed *.sql
var files embed.FS

// Migration is one numbered migration.
type Migration struct {
	Version int
	Name    string
	SQL     string
}

// All reads the embedded migrations, in order.
func All() ([]Migration, error) {
	entries, err := files.ReadDir(".")
	if err != nil {
		return nil, err
	}
	var out []Migration
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		version, name, ok := strings.Cut(strings.TrimSuffix(e.Name(), ".sql"), "_")
		if !ok {
			return nil, fmt.Errorf("migrations: %s is not numbered", e.Name())
		}
		n, err := strconv.Atoi(version)
		if err != nil {
			return nil, fmt.Errorf("migrations: %s: %w", e.Name(), err)
		}
		b, err := files.ReadFile(path.Join(".", e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, Migration{Version: n, Name: name, SQL: string(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	for i := 1; i < len(out); i++ {
		if out[i].Version == out[i-1].Version {
			return nil, fmt.Errorf("migrations: two numbered %d", out[i].Version)
		}
	}
	return out, nil
}

// Hash identifies the list, for the name of a test template.
func Hash() string {
	ms, err := All()
	if err != nil {
		return "bad"
	}
	h := sha256.New()
	for _, m := range ms {
		fmt.Fprintf(h, "%d %s\n%s\n", m.Version, m.Name, m.SQL)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}
