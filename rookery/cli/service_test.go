package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/services"
)

func TestServiceCommands(t *testing.T) {
	te, e := hubEnv(t, testenv.AdminToken)
	if code, out, errOut := run(t, e, "service", "create", "web", "--host", "anvil", "--image", "nginx:1.27", "--port", "local:8080:80",
		"--env", "GREETING=hi", "--secret", "TOKEN=web-token", "--mount", "web-data:/data", "--mount", "tmpfs:/tmp"); code != 0 || !strings.Contains(out, "revision 1") {
		t.Fatalf("create: %d %q %s", code, out, errOut)
	}
	if code, _, errOut := run(t, e, "service", "create", "bad", "--host", "anvil", "--image", "x", "--port", "0"); code == 0 || !strings.Contains(errOut, "ports.0.container") {
		t.Fatalf("a bad port: %d %s", code, errOut)
	}
	var list []map[string]any
	code, out, errOut := run(t, e, "service", "list", "--json")
	if code != 0 || json.Unmarshal([]byte(out), &list) != nil || len(list) != 1 || list[0]["state"] != "draft" {
		t.Fatalf("list: %d %q %s", code, out, errOut)
	}
	if code, out, _ := run(t, e, "service", "list"); code != 0 || !strings.Contains(out, "anvil") {
		t.Fatalf("list: %s", out)
	}
	if code, out, errOut := run(t, e, "service", "edit", "web", "--image", "nginx:1.28", "--note", "newer"); code != 0 || !strings.Contains(out, "revision 2") {
		t.Fatalf("edit: %d %q %s", code, out, errOut)
	}
	spec := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(spec, []byte("image: redis:7\nrestart: always\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := run(t, e, "service", "edit", "web", "--file", spec); code != 0 || !strings.Contains(out, "revision 3") {
		t.Fatalf("edit --file: %d %q %s", code, out, errOut)
	}
	code, out, errOut = run(t, e, "service", "show", "web", "--json")
	var shown map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &shown) != nil {
		t.Fatalf("show: %d %q %s", code, out, errOut)
	}
	if s := shown["spec"].(map[string]any); s["image"] != "redis:7" || s["restart"] != "always" {
		t.Fatalf("show: %v", shown)
	}
	if code, out, _ := run(t, e, "service", "revisions", "web"); code != 0 || strings.Count(out, "\n") != 4 || !strings.Contains(out, "newer") {
		t.Fatalf("revisions: %q", out)
	}
	e.Stdin = strings.NewReader("s3cret\n")
	if code, out, errOut := run(t, e, "service", "secret", "web-token"); code != 0 {
		t.Fatalf("secret: %d %q %s", code, out, errOut)
	}
	if v, err := te.Backend.Open().Secrets().Get(te.Ctx, rk.SecretKey{Namespace: services.SecretNamespace, Name: "web-token"}); err != nil || string(v) != "s3cret" {
		t.Fatalf("the stored secret: %q, %v", v, err)
	}
	if code, _, errOut := run(t, e, "service", "deploy", "web"); code == 0 || !strings.Contains(errOut, "not connected") {
		t.Fatalf("deploy to an offline host: %d %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "volume", "list", "--host", "anvil"); code == 0 || !strings.Contains(errOut, "not connected") {
		t.Fatalf("volumes of an offline host: %d %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "volume", "list"); code != 2 || !strings.Contains(errOut, "--host") {
		t.Fatalf("volume list without a host: %d %s", code, errOut)
	}
}

func TestSpecFlags(t *testing.T) {
	sf := specFlags{image: "nginx", ports: listFlag{"8080:80", "public:443:8443/tcp", "53/udp"}, mounts: listFlag{"/srv:/srv:ro", "data:/data"},
		env: listFlag{"A=1", "A=2"}}
	s, err := sf.spec(&Env{}, services.Spec{})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Ports) != 3 || s.Ports[0].Host != 8080 || s.Ports[0].Container != 80 || s.Ports[1].Bind != "public" || s.Ports[1].Container != 8443 ||
		s.Ports[2].Container != 53 || s.Ports[2].Protocol != "udp" {
		t.Fatalf("%+v", s.Ports)
	}
	if s.Mounts[0].Kind != "bind" || !s.Mounts[0].ReadOnly || s.Mounts[1].Kind != "named" || s.Mounts[1].Volume != "data" {
		t.Fatalf("%+v", s.Mounts)
	}
	if len(s.Env) != 1 || *s.Env[0].Value.Literal != "2" {
		t.Fatalf("%+v", s.Env)
	}
	if err := services.Check(s); len(err) != 0 {
		t.Fatal(err)
	}
}
