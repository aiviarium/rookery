// Package deprule checks the dependency rules: the platform and Rookery
// never import each other, and Rookery never reaches Postgres. Rookery's
// plugin system, its state's contract (rookery/rk) and the value types both
// sides use are Rookery's own; the platform keeps its own copies, so that it
// can move to aiviarium/magpie as it is (mono#136).
package deprule

import (
	"bufio"
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

const (
	domain   = "github.com/aiviarium/rookery/rookery"
	platform = "github.com/aiviarium/rookery/platform"
)

// deps lists each package matched by pattern with its dependencies, tests
// included.
func deps(t *testing.T, pattern string) map[string][]string {
	t.Helper()
	c := exec.Command("go", "list", "-test", "-deps=false", "-f", `{{.ImportPath}} {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}`, pattern)
	c.Dir = "../../.."
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		t.Fatalf("go list %s: %v\n%s", pattern, err, errb.String())
	}
	m := map[string][]string{}
	sc := bufio.NewScanner(&out)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) > 0 {
			m[f[0]] = append(m[f[0]], f[1:]...)
		}
	}
	return m
}

func TestPlatformNeverImportsTheDomain(t *testing.T) {
	for pkg, imps := range deps(t, "./platform/...") {
		for _, i := range imps {
			if strings.HasPrefix(i, domain) {
				t.Errorf("%s imports %s: the platform must not depend on the domain", pkg, i)
			}
		}
	}
}

// Rookery, its commands and its tests included, depends on nothing of the
// platform's, directly or not, and never on Postgres: its state is SQLite.
func TestDomainNeverImportsThePlatformOrPostgres(t *testing.T) {
	c := exec.Command("go", "list", "-test", "-deps", "-f", "{{.ImportPath}}", "./rookery/...")
	c.Dir = "../../.."
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		t.Fatalf("go list: %v\n%s", err, errb.String())
	}
	for _, p := range strings.Fields(out.String()) {
		switch {
		case p == platform || strings.HasPrefix(p, platform+"/"):
			t.Errorf("Rookery depends on %s: the platform moves to aiviarium/magpie (mono#136); keep a copy in rookery/", p)
		case strings.HasPrefix(p, "github.com/jackc/") || strings.HasPrefix(p, "github.com/lib/pq"):
			t.Errorf("Rookery depends on %s: Rookery's state is SQLite", p)
		}
	}
}
