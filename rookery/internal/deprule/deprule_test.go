// Package deprule checks the dependency rules: the platform never imports
// the domain, the domain imports only the platform's interfaces
// (platform/api and below) and never Postgres; only rookery/cmd wires an
// implementation in.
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
	api      = platform + "/api"
	cmd      = domain + "/cmd/"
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

// stateUses are what the state on SQLite takes from the platform besides its
// interfaces: the job runner it gives a queue, the sealing key, and the
// plugin store it implements. They stay until mono#139 moves them.
var stateUses = map[string]bool{platform + "/jobs": true, platform + "/seal": true, platform + "/plugins": true}

func TestDomainImportsOnlyThePlatformAPI(t *testing.T) {
	for pkg, imps := range deps(t, "./rookery/...") {
		if strings.HasPrefix(pkg, cmd) {
			continue // the wiring
		}
		isState := strings.HasPrefix(pkg, domain+"/state")
		for _, i := range imps {
			if isState && stateUses[i] {
				continue
			}
			if strings.HasPrefix(i, platform+"/") && i != api && !strings.HasPrefix(i, api+"/") {
				t.Errorf("%s imports %s: the domain uses only platform/api; wire implementations in rookery/cmd", strings.Fields(pkg)[0], i)
			}
		}
	}
}

// The domain's state is SQLite. Nothing in it, tests included, may reach
// Postgres: not the platform's store and not a Postgres driver.
func TestDomainNeverImportsPostgres(t *testing.T) {
	c := exec.Command("go", "list", "-test", "-deps", "-f", "{{.ImportPath}}", "./rookery/...")
	c.Dir = "../../.."
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		t.Fatalf("go list: %v\n%s", err, errb.String())
	}
	for _, p := range strings.Fields(out.String()) {
		if strings.HasPrefix(p, "github.com/jackc/") || p == platform+"/store" || strings.HasPrefix(p, "github.com/lib/pq") {
			t.Errorf("the domain depends on %s: Rookery's state is SQLite", p)
		}
	}
}
