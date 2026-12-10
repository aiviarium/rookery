package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/compat"
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
)

func TestVersionJSON(t *testing.T) {
	e := &Env{Version: "0.3.0", Commit: "4f1c9ab04f1c9ab04f1c9ab04f1c9ab04f1c9ab0"}
	code, out, errOut := run(t, e, "version", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	m, err := compat.ParseManifest([]byte(out))
	if err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	if m.Version != "0.3.0" || m.Provides["rookery.hosts"] != interfaces.Hosts.Version || m.Requires["rookery.server"] != "^"+interfaces.Server.Version {
		t.Fatalf("manifest: %+v", m)
	}
}

// Every facet of node rookery the command line names is among the
// interfaces its manifest requires.
func TestCallsCoverTheCommandLine(t *testing.T) {
	onNode := map[string]bool{}
	for _, d := range interfaces.Rookery() {
		if strings.HasSuffix(d.Implementers, "on node rookery") {
			onNode[d.Name] = true
		}
	}
	files, _ := filepath.Glob("*.go")
	re := regexp.MustCompile(`"(rookery\.[a-z]+)"`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			if onNode[m[1]] && !slices.ContainsFunc(calls, func(d *interfaces.Def) bool { return d.Name == m[1] }) {
				t.Errorf("%s calls %s, which calls does not list", f, m[1])
			}
		}
	}
}

// annotated is a schema whose facets implement documents the hub holds,
// each given as [hash, name, version], with the hub's annotation of them.
func annotated(facets ...[3]any) *schema.Schema {
	s := &schema.Schema{}
	b := cbor.AppendMapHead(nil, len(facets))
	for i, f := range facets {
		h := f[0].([]byte)
		s.Facets = append(s.Facets, schema.Facet{ID: uint64(i + 1), Name: f[1].(string), Implements: h})
		b = cbor.AppendBytes(b, h)
		b = cbor.AppendArrayHead(b, 2)
		b = cbor.AppendText(b, f[1].(string))
		b = cbor.AppendText(b, f[2].(string))
	}
	s.Annotations = schema.Annotations{compat.InterfacesAnnotation: b}
	return s
}

func TestServerProblems(t *testing.T) {
	h := interfaces.Hosts
	other := func(s string) []byte { x := sha256.Sum256([]byte(s)); return x[:] }
	minor := func(v string) string { // h's major, another minor
		maj, _, _ := strings.Cut(h.Version, ".")
		return maj + "." + v
	}
	for _, c := range []struct {
		name   string
		schema *schema.Schema
		want   []compat.Kind
	}{
		{"the documents it was built with", annotated([3]any{h.Hash(), h.Name, h.Version}), nil},
		{"nothing served: left to the command", &schema.Schema{}, nil},
		{"a newer minor, by the hub's annotation", annotated([3]any{other("newer"), h.Name, minor("99.0")}), nil},
		{"an older minor", annotated([3]any{other("older"), h.Name, minor("0.0")}), []compat.Kind{compat.OlderMinor}},
		{"a newer major", annotated([3]any{other("major"), h.Name, "99.0.0"}), []compat.Kind{compat.NewerMajor}},
		{"a newer major beside the one it uses", annotated([3]any{h.Hash(), h.Name, h.Version}, [3]any{other("major"), h.Name, "99.0.0"}), nil},
	} {
		var got []compat.Kind
		for _, p := range serverProblems(c.schema) {
			if p.Contract != h.Name {
				t.Errorf("%s: a problem with %s", c.name, p.Contract)
			}
			got = append(got, p.Kind)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// The hub of the tests serves what this program was built with: no word.
func TestConnectChecksTheServer(t *testing.T) {
	te, e := hubEnv(t, testenv.AdminToken)
	e.Version = "0.3.0"
	// The hub's schema names what rookery serve implements, so the check
	// finds it and doesn't pass for want of anything to look at.
	s := te.Client(testenv.AdminToken).Session().PeerSchema().Schema()
	for _, d := range []*interfaces.Def{interfaces.Hosts, interfaces.Plugins, interfaces.Server, interfaces.Jobs} {
		res, err := compat.FacetsImplementing(s, d.Name, "^"+d.Version, nil)
		if err != nil || len(res.Matches) == 0 {
			t.Errorf("%s: %+v %v", d.Name, res, err)
		}
	}
	code, _, errOut := run(t, e, "host", "list")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %q", code, errOut)
	}
}

// releases is a mirror with a program for this system that says the
// version of its tag; sabotage makes SHA256SUMS name another file.
func releases(t *testing.T, latest string, sabotage bool) *httptest.Server {
	name := "rookery-" + runtime.GOOS + "-" + runtime.GOARCH
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(rw http.ResponseWriter, _ *http.Request) { fmt.Fprintln(rw, latest) })
	mux.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) {
		tag, file, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		prog := script(strings.TrimPrefix(tag, "v"))
		switch file {
		case "SHA256SUMS":
			sum := sha256.Sum256(prog)
			if sabotage {
				sum = sha256.Sum256([]byte("another program"))
			}
			fmt.Fprintf(rw, "%s  %s\n", hex.EncodeToString(sum[:]), name)
		case name:
			_, _ = rw.Write(prog)
		default:
			http.NotFound(rw, r)
		}
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// updateHere points rookery update at a program in a folder of the test's.
func updateHere(t *testing.T, version string) string {
	if runtime.GOOS == "windows" {
		t.Skip("the programs of the test are shell scripts")
	}
	exe := filepath.Join(t.TempDir(), "rookery")
	if err := os.WriteFile(exe, script(version), 0o755); err != nil {
		t.Fatal(err)
	}
	saved := selfUpdate
	t.Cleanup(func() { selfUpdate = saved })
	selfUpdate.executable = func() (string, error) { return exe, nil }
	selfUpdate.installed = exe
	selfUpdate.serverFile = filepath.Join(t.TempDir(), "server.json")
	selfUpdate.hostFile = filepath.Join(t.TempDir(), "host.json")
	return exe
}

func says(t *testing.T, exe string) string {
	t.Helper()
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestUpdate(t *testing.T) {
	exe := updateHere(t, "0.2.0")
	m := releases(t, "v0.3.0", false)
	e := &Env{Version: "0.2.0"}
	code, out, errOut := run(t, e, "update", "--release-url", m.URL)
	if code != 0 || !strings.Contains(out, "from 0.2.0 to 0.3.0") || says(t, exe) != string(script("0.3.0")) {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".rookery-*")); len(left) > 0 {
		t.Fatalf("left behind: %v", left)
	}
	e.Version = "0.3.0"
	if code, out, _ := run(t, e, "update", "--release-url", m.URL); code != 0 || !strings.Contains(out, "0.3.0 is the newest release") {
		t.Fatalf("at the newest: %d %s", code, out)
	}
	// Back to an older one, by name.
	if code, out, errOut := run(t, e, "update", "--to", "0.1.0", "--release-url", m.URL); code != 0 || says(t, exe) != string(script("0.1.0")) {
		t.Fatalf("back: %d %s %s", code, out, errOut)
	}
}

func TestUpdateRefusesAProgramThatIsNotTheRelease(t *testing.T) {
	exe := updateHere(t, "0.2.0")
	m := releases(t, "v0.3.0", true)
	code, _, errOut := run(t, &Env{Version: "0.2.0"}, "update", "--release-url", m.URL)
	if code != 1 || !strings.Contains(errOut, "SHA256SUMS") || says(t, exe) != string(script("0.2.0")) {
		t.Fatalf("exit %d: %s", code, errOut)
	}
}

func TestUpdateRefusedOnAServer(t *testing.T) {
	updateHere(t, "0.2.0")
	if err := os.WriteFile(selfUpdate.serverFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := run(t, &Env{Version: "0.2.0"}, "update", "--release-url", "http://192.0.2.1")
	if code != 1 || !strings.Contains(errOut, "rookery server upgrade") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
}
