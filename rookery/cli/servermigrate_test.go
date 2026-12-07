package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/issuer"
	"github.com/aiviarium/rookery/rookery/migrateidentity"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/upgrade"
	"github.com/aiviarium/rookery/rookery/zitadelread"
)

// legacyServerJSON is the server.json of a server installed with the
// identity stack of an earlier release.
const legacyServerJSON = `{"dataDir": "/d", "secretKeyFile": "/d/secrets/seal.key",
 "hub": {"listen": ["10.42.0.1:7443"], "bootstrap": {"principal": "node:bootstrap", "credentialFile": "/d/secrets/bootstrap"},
   "oidc": {"issuer": "https://id.mesh.internal", "clientId": "209", "audience": "208", "introspectionUrl": "https://id.mesh.internal/oauth/v2/introspect", "caFile": "/etc/rookery/ca.pem"}},
 "install": {"address": "192.0.2.10", "adminEmail": "ada@example.test", "private": true},
 "zitadel": {"orgId": "org-1", "projectId": "project-1", "keyFile": "/d/secrets/zitadel-users-key.json"}}`

// importer keeps what it is given, as the built-in issuer does.
type importer struct{ accounts []rk.Account }

func (i *importer) Accounts(context.Context, int, string) ([]rk.Account, string, error) {
	return i.accounts, "", nil
}

func (i *importer) Import(_ context.Context, in issuer.Imported, _ string) (rk.Link, error) {
	for _, a := range i.accounts {
		if a.Subject == in.Subject {
			return rk.Link{}, issuer.ErrImported
		}
	}
	i.accounts = append(i.accounts, rk.Account{Subject: in.Subject, Login: in.Login})
	return rk.Link{URL: "https://id.mesh.internal/invite#" + in.Subject, Expires: time.Now().Add(7 * 24 * time.Hour)}, nil
}

// movePeople are the people of the stack, as Zitadel lists them.
var movePeople = []zitadelread.Account{
	{Subject: "281474976710656", Name: "Ada Example", Login: "ada@example.test", Role: "admin"},
	{Subject: "281474976710657", Name: "Bo Example", Login: "bo@example.test", Role: "member"},
}

// moveWorld is a server with the stack running, over the upgrade unit: the
// world, the environment that asks through the hub, the issuer that takes
// the people and the file that keeps their invites. mod changes what serve
// is given.
func moveWorld(t *testing.T, world func(*serverWorld), mod func(*serve.Options)) (*serverWorld, *Env, *importer, string) {
	t.Helper()
	w := newServerWorld(t)
	w.sys.docker = func(args []string) []byte {
		if args[0] == "ps" {
			return []byte("rookery-proxy running\nrookery-postgres running\nsomething-else running\n")
		}
		return nil
	}
	w.identity = upgrade.Identity{Certify: func(*config.Server) error { return nil }, IssuerAnswers: func(context.Context, *config.OIDC) error { return nil }}
	if err := os.WriteFile(w.l.ServerFile, []byte(legacyServerJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if world != nil {
		world(w)
	}
	w.unit(t)
	iss := &importer{}
	invites := filepath.Join(t.TempDir(), "migrate-invites.json")
	mv := &migrateidentity.Mover{
		Read:        func(context.Context) ([]zitadelread.Account, error) { return movePeople, nil },
		Issuer:      func(context.Context) (migrateidentity.Importer, error) { return iss, nil },
		InvitesFile: invites,
	}
	ch := upgrade.Channel{L: w.l}
	upgradePoll = 10 * time.Millisecond
	t.Cleanup(func() { upgradePoll = 2 * time.Second })
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		o.Release = release.New("2.0.0", "", t.TempDir())
		o.ReleaseSource = w.source()
		o.ReleaseCheckEvery = time.Hour
		o.Upgrade = &ch
		o.IdentityStack = true
		o.IdentityMove = mv
		o.MigrationResult = func() (rk.Values, error) { return migrateidentity.KeptValues(invites) }
		if mod != nil {
			mod(o)
		}
	})
	return w, e, iss, invites
}

// The whole move, as an admin asks for it: serve imports the people, the
// upgrade unit stops the stack and switches the server, and the invites are
// printed to the terminal and to nothing else. The stopped stack is then removed on request.
func TestServerMigrateIdentityThroughTheHub(t *testing.T) {
	var mu sync.Mutex
	var stopped, removed []string
	w, e, iss, invites := moveWorld(t, func(w *serverWorld) {
		w.sys.docker = func(args []string) []byte {
			mu.Lock()
			defer mu.Unlock()
			switch {
			case args[0] == "ps":
				return []byte("rookery-proxy running\nrookery-postgres running\nsomething-else running\n")
			case args[0] == "stop":
				stopped = append(stopped, args[1])
			case args[0] == "rm":
				removed = append(removed, args[2])
			case args[0] == "volume" && args[1] == "ls":
				return []byte("rookery-pg\nunrelated\n")
			case args[0] == "volume" && args[1] == "rm":
				removed = append(removed, args[2])
			}
			return nil
		}
	}, nil)
	people := movePeople

	code, out, errOut := run(t, e, "server", "migrate-identity")
	if code != 0 {
		t.Fatalf("migrate-identity: %d\n%s\n%s", code, out, errOut)
	}
	for _, p := range people {
		if !strings.Contains(out, "https://id.mesh.internal/invite#"+p.Subject) || !strings.Contains(out, p.Login) {
			t.Fatalf("the invite of %s is not printed:\n%s", p.Login, out)
		}
	}
	if strings.Contains(errOut, "invite#") {
		t.Fatalf("an invite went to stderr:\n%s", errOut)
	}
	if len(iss.accounts) != 2 {
		t.Fatalf("the issuer has %+v", iss.accounts)
	}
	mu.Lock()
	if !slices.Equal(stopped, []string{"rookery-proxy", "rookery-postgres"}) || len(removed) != 0 {
		t.Fatalf("stopped %v, removed %v", stopped, removed)
	}
	mu.Unlock()
	c, err := config.ReadServer(w.l.ServerFile)
	if err != nil || c.Issuer == nil || c.LegacyIdentity() || c.Hub.OIDC.ClientID != issuer.ClientID {
		t.Fatalf("server.json: %+v, %v", c, err)
	}
	if fi, err := os.Stat(invites); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the invites file: %v, %v", fi, err)
	}

	// The stack is stopped and the server serves the issuer: asking to
	// remove the stack takes it away.
	removeArgs := []string{"server", "migrate-identity", "--remove-stack", "--yes"}
	if code, _, errOut = run(t, e, removeArgs...); code != 0 || !strings.Contains(errOut, "removed") && !strings.Contains(errOut, "done") {
		t.Fatalf("remove: %d\n%s", code, errOut)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(removed, []string{"rookery-proxy", "rookery-postgres", "rookery-pg"}) {
		t.Fatalf("removed %v", removed)
	}
}

// A switch that does not hold ends the job as rolled back, with its cause:
// the command fails with it, prints no invites, and the people stay imported
// for the next try.
func TestServerMigrateIdentityRolledBack(t *testing.T) {
	_, e, iss, invites := moveWorld(t, func(w *serverWorld) {
		w.identity.IssuerAnswers = func(context.Context, *config.OIDC) error { return errors.New("connection refused") }
	}, nil)
	code, out, errOut := run(t, e, "server", "migrate-identity")
	if code == 0 || !strings.Contains(errOut, "back as they were") || !strings.Contains(errOut, "connection refused") {
		t.Fatalf("migrate-identity: %d\n%s\n%s", code, out, errOut)
	}
	if strings.Contains(out+errOut, "invite#") {
		t.Fatalf("an invite was printed:\n%s\n%s", out, errOut)
	}
	if len(iss.accounts) != 2 {
		t.Fatalf("the issuer has %+v", iss.accounts)
	}
	if _, err := os.Stat(invites); err != nil {
		t.Fatalf("the invites file: %v", err)
	}
	if code, out, _ = run(t, e, "server", "status"); code != 0 || !strings.Contains(out, "last upgrade: rolledBack") {
		t.Fatalf("status: %d %s", code, out)
	}
}

// A job that the restart left running is followed again through a new
// connection until the server has finished it, and what is printed is what
// is new.
func TestFollowJobAgainFinishesWhatTheRestartLeft(t *testing.T) {
	_, e, _, _ := moveWorld(t, nil, nil)
	var out, errOut bytes.Buffer
	e.Stdout, e.Stderr = &out, &errOut
	n, err := connect(context.Background(), e, false)
	if err != nil {
		t.Fatal(err)
	}
	ty, err := facetTypes(n, serverFacet, false)
	if err != nil {
		t.Fatal(err)
	}
	res, err := n.Call(context.Background(), serverFacet, "Server.migrateIdentity", ty.MustStruct("MigrateIdentity", map[string]any{"removeStack": false}))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := ty.Fields("JobRef", res)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := ref["id"].(value.UUID)
	n.Close()
	var after uint64
	result, err := followJobAgain(context.Background(), e, false, id, &after, errors.New("the stream ended"))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	printInvites(&b, result)
	for _, p := range movePeople {
		if !strings.Contains(b.String(), p.Login) {
			t.Fatalf("no invite of %s:\n%s", p.Login, b.String())
		}
	}
	if after == 0 {
		t.Fatal("the log position did not move")
	}
	// Following the finished job again prints no log, only its end.
	out.Reset()
	if _, err := followJobAgain(context.Background(), e, false, id, &after, nil); err != nil || out.Len() != 0 {
		t.Fatalf("following again: %v, printed %q", err, out.String())
	}
}

// Removing the stack asks first, and anything but a yes is a no.
func TestServerMigrateIdentityRemovalAsksFirst(t *testing.T) {
	_, e := hubEnv(t, testenv.AdminToken)
	for _, answer := range []string{"", "n\n", "maybe\n"} {
		e.Stdin = strings.NewReader(answer)
		if code, _, errOut := run(t, e, "server", "migrate-identity", "--remove-stack"); code == 0 || !strings.Contains(errOut, "nothing was changed") {
			t.Fatalf("answering %q: %d %s", answer, code, errOut)
		}
	}
}

// A server with no stack answers that there is nothing to move.
func TestServerMigrateIdentityWithoutAStack(t *testing.T) {
	w := newServerWorld(t)
	ch := upgrade.Channel{L: w.l}
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) { o.Upgrade = &ch })
	code, _, errOut := run(t, e, "server", "migrate-identity")
	if code == 0 || !strings.Contains(errOut, "no identity stack") {
		t.Fatalf("%d %s", code, errOut)
	}
}

// Invites are printed with who they are for, when they end and the link,
// and an empty list says how to get a new one.
func TestPrintInvites(t *testing.T) {
	var b strings.Builder
	printInvites(&b, map[string]any{"file": "/var/lib/rookery/serve/migrate-invites.json", "invites": []any{
		map[string]any{"name": "Ada Example", "login": "ada@example.test", "role": "admin", "expires": "2026-12-14T00:00:00Z", "link": "https://id.example.test/invite#abc"}}})
	for _, want := range []string{"Ada Example <ada@example.test>, admin", "valid until 2026-12-14T00:00:00Z", "https://id.example.test/invite#abc", "/var/lib/rookery/serve/migrate-invites.json"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("no %q in:\n%s", want, b.String())
		}
	}
	b.Reset()
	printInvites(&b, map[string]any{"invites": []any{}})
	if !strings.Contains(b.String(), "rookery user reset") {
		t.Fatalf("an empty list: %s", b.String())
	}
}

// Health says that a stack of an earlier release still signs people in, and
// how to move it; a server without one says nothing of it.
func TestHealthNamesTheIdentityStack(t *testing.T) {
	for _, stack := range []bool{true, false} {
		_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) { o.IdentityStack = stack })
		code, out, errOut := run(t, e, "health", "--json")
		if code > 1 {
			t.Fatalf("health: %d\n%s\n%s", code, out, errOut)
		}
		if got := strings.Contains(out, "rookery server migrate-identity"); got != stack {
			t.Fatalf("the finding is there: %v, for a server that keeps a stack: %v\n%s", got, stack, out)
		}
	}
}
