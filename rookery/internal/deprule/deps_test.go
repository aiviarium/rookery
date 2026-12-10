// Package deprule checks the dependency rules: Rookery is one module that
// depends on no other Aiviarium project but Sparrow, only its Postgres backend
// reaches Postgres, and it names no project it has absorbed.
package deprule

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

// own is Rookery's module, and sparrow the prefix of the one project it
// depends on.
const (
	own     = "github.com/aiviarium/rookery/rookery"
	sparrow = "github.com/aiviarium/sparrow/"
)

// Rookery, its commands and its tests included, depends on no other
// Aiviarium module but Sparrow's, directly or not.
func TestNoOtherProject(t *testing.T) {
	c := exec.Command("go", "list", "-test", "-deps", "-f", "{{.ImportPath}}", "./...")
	c.Dir = "../.."
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		t.Fatalf("go list: %v\n%s", err, errb.String())
	}
	n := 0
	for _, p := range strings.Fields(out.String()) {
		n++
		if other(p) {
			t.Errorf("Rookery depends on %s: it depends on no other project but Sparrow", p)
		}
	}
	if n < 100 {
		t.Fatalf("go list named only %d packages", n)
	}
}

// other reports whether p is in an Aiviarium module other than Rookery's and
// Sparrow's.
func other(p string) bool {
	if p == own || strings.HasPrefix(p, own+"/") || strings.HasPrefix(p, sparrow) {
		return false
	}
	return strings.HasPrefix(p, "github.com/aiviarium/")
}

func TestOther(t *testing.T) {
	for p, want := range map[string]bool{
		"github.com/aiviarium/rookery/rookery":               false,
		"github.com/aiviarium/rookery/rookery/platform/data": false,
		"github.com/aiviarium/sparrow/go/session":            false,
		"github.com/aiviarium/rookery/rookery2":              true,
		"github.com/aiviarium/rookery/other":                 true,
		"github.com/aiviarium/example/go":                    true,
		"github.com/example/rookery":                         false,
	} {
		if got := other(p); got != want {
			t.Errorf("other(%q) = %v, want %v", p, got, want)
		}
	}
}
