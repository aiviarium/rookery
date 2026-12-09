// Package deprule checks the dependency rules: Rookery depends on no other
// Aiviarium project but Sparrow, and never reaches Postgres.
package deprule

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

// others are the module paths of the Aiviarium projects Rookery must not
// depend on: those that depend on it, and those beside it on Sparrow.
var others = []string{"github.com/aiviarium/aiviarium/crow", "github.com/aiviarium/aiviarium/parrot", "github.com/aiviarium/rookery/magpie"}

// Rookery, its commands and its tests included, depends on no other project's
// module, directly or not, and never on Postgres: its state is SQLite.
func TestNoOtherProjectOrPostgres(t *testing.T) {
	c := exec.Command("go", "list", "-test", "-deps", "-f", "{{.ImportPath}}", "./rookery/...")
	c.Dir = "../../.."
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		t.Fatalf("go list: %v\n%s", err, errb.String())
	}
	for _, p := range strings.Fields(out.String()) {
		switch {
		case other(p) != "":
			t.Errorf("Rookery depends on %s: it depends on no other project but Sparrow", p)
		case strings.HasPrefix(p, "github.com/jackc/") || strings.HasPrefix(p, "github.com/lib/pq"):
			t.Errorf("Rookery depends on %s: Rookery's state is SQLite", p)
		}
	}
}

// other is the module of others that p is in, or "".
func other(p string) string {
	for _, m := range others {
		if p == m || strings.HasPrefix(p, m+"/") {
			return m
		}
	}
	return ""
}
