package install

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// noSystem fails every command: the plan and the questions run none.
type noSystem struct{}

func (noSystem) Run(context.Context, io.Reader, string, ...string) ([]byte, error) {
	return nil, errors.New("no commands in this test")
}

func plan(t *testing.T, o Options) (string, error) {
	t.Helper()
	var out strings.Builder
	o.Out, o.Plan, o.System = &out, true, noSystem{}
	err := Run(context.Background(), o)
	return out.String(), err
}

func TestPlan(t *testing.T) {
	out, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", AdminEmail: "ada@example.com"}, Yes: true, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"https://10.0.0.5:7443", "Zitadel at https://10.0.0.5:8443", "zitadel setup", "firewall", `"adminEmail": "ada@example.com"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan lacks %q:\n%s", want, out)
		}
	}
}

func TestPlanWithAnotherProvider(t *testing.T) {
	out, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", OIDCIssuer: "https://id.example.com/", OIDCClient: "cli"}, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "zitadel") || !strings.Contains(out, "https://id.example.com, client cli (no Zitadel)") {
		t.Fatalf("plan:\n%s", out)
	}
}

func TestQuestions(t *testing.T) {
	// --yes asks nothing and says what is missing.
	_, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5"}, Yes: true})
	var p ProblemsError
	if !errors.As(err, &p) || !strings.Contains(err.Error(), "--admin-email") {
		t.Fatalf("err %v", err)
	}
	// Interactive: the one question without a default.
	out, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5"}, Interactive: true, In: strings.NewReader("ada@example.com\n")})
	if err != nil || !strings.Contains(out, "first admin ada@example.com") {
		t.Fatalf("%v\n%s", err, out)
	}
	// Every problem at once.
	_, err = plan(t, Options{Answers: Answers{Address: "not-an-ip", AdminEmail: "nope", OIDCIssuer: "https://id.example.com"}, Yes: true})
	if !errors.As(err, &p) || len(p) != 3 {
		t.Fatalf("err %v", err)
	}
}

func TestAnswersFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "answers.json")
	if err := os.WriteFile(path, []byte(`{"address": "10.0.0.7", "adminEmail": "ada@example.com", "hubPort": 9443}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := ReadAnswers(path)
	if err != nil {
		t.Fatal(err)
	}
	a := Answers{HubPort: 7000}
	a.Merge(f)
	a.Defaults()
	if a.Address != "10.0.0.7" || a.HubPort != 7000 || a.IdentityPort != 8443 || a.AdminEmail != "ada@example.com" {
		t.Fatalf("answers %+v", a)
	}
	if err := os.WriteFile(path, []byte(`{"adress": "10.0.0.7"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadAnswers(path); err == nil {
		t.Fatal("an unknown field was accepted")
	}
}

func TestNetwork(t *testing.T) {
	a := Answers{Address: "10.0.0.5"}
	a.Defaults()
	n := a.Network()
	if got := strings.Join(n.HubListen(), " "); got != "127.0.0.1:7443 10.0.0.5:7443" {
		t.Fatalf("listen %s", got)
	}
	if n.Issuer() != "https://10.0.0.5:8443" || n.HubWeb() != "https://10.0.0.5:7443" {
		t.Fatalf("names %s %s", n.Issuer(), n.HubWeb())
	}
}
