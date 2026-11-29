// Package deprule checks the one dependency rule of plan section 4: the
// platform never imports the domain, and the domain imports only the
// platform's interfaces (platform/api and below); only rookery/cmd wires
// the implementation in.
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

func TestDomainImportsOnlyThePlatformAPI(t *testing.T) {
	for pkg, imps := range deps(t, "./rookery/...") {
		if strings.HasPrefix(pkg, cmd) {
			continue // the wiring
		}
		for _, i := range imps {
			if strings.HasPrefix(i, platform+"/") && i != api && !strings.HasPrefix(i, api+"/") {
				t.Errorf("%s imports %s: the domain uses only platform/api; wire implementations in rookery/cmd", strings.Fields(pkg)[0], i)
			}
		}
	}
}
