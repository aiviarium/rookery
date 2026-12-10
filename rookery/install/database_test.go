package install

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

	"github.com/aiviarium/rookery/rookery/config"
)

// The machine's own database is reached over the Unix socket as the
// rookery account, with no password to keep
// (rookery.topology.shape.managed_postgres).
func TestSystemURLIsTheSocket(t *testing.T) {
	c, err := pgx.ParseConfig(systemURL())
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != postgresSocketDir || c.User != config.Account || c.Database != DatabaseName || c.Password != "" {
		t.Errorf("host %q, user %q, database %q, password %q", c.Host, c.User, c.Database, c.Password)
	}
}

func TestDockerURLCarriesAnyPassword(t *testing.T) {
	const password = "a/b:c@d?e#f%g"
	c, err := pgx.ParseConfig(dockerURL(password))
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != PostgresService || c.Port != 5432 || c.User != DatabaseName || c.Database != DatabaseName || c.Password != password {
		t.Errorf("host %q:%d, user %q, database %q, password %q", c.Host, c.Port, c.User, c.Database, c.Password)
	}
}

// postgresSystem answers the commands of the managed database's step from
// what the machine has: whether the package is installed and which of the
// role and the database exist.
type postgresSystem struct {
	fakeSystem
	installed bool
	role, db  bool
}

func newPostgresSystem(s *postgresSystem) *postgresSystem {
	s.out = func(name string, args []string) []byte {
		joined := strings.Join(args, " ")
		switch {
		case name == "dpkg-query" && s.installed:
			return []byte("install ok installed")
		case name == "apt-get":
			s.installed = true
		case name == "runuser" && strings.Contains(joined, "FROM pg_roles"):
			return answer(s.role)
		case name == "runuser" && strings.Contains(joined, "FROM pg_database"):
			return answer(s.db)
		case name == "runuser" && strings.Contains(joined, "CREATE ROLE"):
			s.role = true
		case name == "runuser" && strings.Contains(joined, "CREATE DATABASE"):
			s.db = true
		}
		return nil
	}
	return s
}

func answer(found bool) []byte {
	if found {
		return []byte(" 1\n")
	}
	return nil
}

func (s *postgresSystem) names() []string {
	var out []string
	for _, c := range s.calls {
		out = append(out, c[0])
	}
	return out
}

func (s *postgresSystem) ran(name, text string) bool {
	for _, c := range s.calls {
		if c[0] == name && strings.Contains(strings.Join(c[1:], " "), text) {
			return true
		}
	}
	return false
}

// A bare machine gets the package, the role and the database; the same
// install on the result changes nothing
// (rookery.topology.shape.managed_postgres, rookery.setup.install.idempotent).
func TestSystemDatabaseMakesWhatIsMissingOnce(t *testing.T) {
	sys := newPostgresSystem(&postgresSystem{})
	i := &Installer{sys: sys}
	url, did, err := i.systemDatabase(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if url != systemURL() {
		t.Errorf("the URL is %q", url)
	}
	if want := "installed postgresql, made the role, made the database"; strings.Join(did, ", ") != want {
		t.Errorf("did %q, want %q", strings.Join(did, ", "), want)
	}
	if !sys.ran("apt-get", "install -y -q postgresql") || !sys.ran("systemctl", "enable --now "+PostgresUnit) {
		t.Errorf("calls: %v", sys.calls)
	}
	if !sys.ran("runuser", "CREATE ROLE "+config.Account+" LOGIN") || !sys.ran("runuser", "CREATE DATABASE "+DatabaseName+" OWNER "+config.Account) {
		t.Errorf("calls: %v", sys.calls)
	}
	for _, c := range sys.calls {
		if strings.Contains(strings.Join(c, " "), "PASSWORD") {
			t.Errorf("the role is given a password: %v", c)
		}
	}

	again := newPostgresSystem(&postgresSystem{installed: true, role: true, db: true})
	_, did, err = (&Installer{sys: again}).systemDatabase(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(did) != 0 {
		t.Errorf("a second run did %v", did)
	}
	for _, name := range again.names() {
		if name == "apt-get" {
			t.Errorf("a second run installs the package: %v", again.calls)
		}
	}
	if again.ran("runuser", "CREATE") {
		t.Errorf("a second run creates: %v", again.calls)
	}
}

// A role that exists without its database, as an interrupted install
// leaves it, gets the database alone.
func TestSystemDatabaseFinishesAnInterruptedInstall(t *testing.T) {
	sys := newPostgresSystem(&postgresSystem{installed: true, role: true})
	_, did, err := (&Installer{sys: sys}).systemDatabase(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(did, ", ") != "made the database" || sys.ran("runuser", "CREATE ROLE") {
		t.Errorf("did %v; calls %v", did, sys.calls)
	}
}

// With the operator's database, the programs that back it up come from
// Ubuntu's client package when they are missing.
func TestClientToolsInstallOnlyWhatIsMissing(t *testing.T) {
	missing := &fakeSystem{fail: func(name string, _ []string) error {
		if name == "pg_dump" {
			return os.ErrNotExist
		}
		return nil
	}}
	did, err := (&Installer{sys: missing}).clientTools(context.Background())
	if err != nil || strings.Join(did, ", ") != "installed postgresql-client" {
		t.Fatalf("did %v, %v", did, err)
	}
	last := missing.calls[len(missing.calls)-1]
	if strings.Join(last, " ") != "apt-get install -y -q postgresql-client" {
		t.Errorf("the last call is %v", last)
	}

	present := &fakeSystem{}
	if did, err := (&Installer{sys: present}).clientTools(context.Background()); err != nil || len(did) != 0 || len(present.calls) != 1 {
		t.Errorf("with the programs there: did %v, %v, calls %v", did, err, present.calls)
	}
	docker := &fakeSystem{}
	if did, err := (&Installer{sys: docker, a: Answers{Docker: true}}).clientTools(context.Background()); err != nil || len(did) != 0 || len(docker.calls) != 0 {
		t.Errorf("a Docker project: did %v, %v, calls %v", did, err, docker.calls)
	}
}

// The operator's URL takes no password, which comes on standard input; a
// kept one is reused only for the same database and account
// (rookery.topology.shape.managed_postgres).
func TestOwnURL(t *testing.T) {
	const given = "postgres://app@db.example.test:5432/rookery?sslmode=require"
	for _, tc := range []struct {
		name, given, password, kept, want, err string
	}{
		{name: "the password from the input", given: given, password: "s3cret/x", want: "postgres://app:s3cret%2Fx@db.example.test:5432/rookery?sslmode=require"},
		{name: "no password at all", given: given, want: given},
		{name: "the kept password", given: given, kept: "postgres://app:old@db.example.test:5432/rookery?sslmode=require", want: "postgres://app:old@db.example.test:5432/rookery?sslmode=require"},
		{name: "the input beats the kept one", given: given, password: "new", kept: "postgres://app:old@db.example.test:5432/rookery?sslmode=require", want: "postgres://app:new@db.example.test:5432/rookery?sslmode=require"},
		{name: "another database keeps nothing", given: given, kept: "postgres://app:old@other.example.test:5432/rookery?sslmode=require", want: given},
		{name: "another account keeps nothing", given: given, kept: "postgres://admin:old@db.example.test:5432/rookery?sslmode=require", want: given},
		{name: "a password in the URL", given: "postgres://app:pw@db.example.test/rookery", err: "without its password"},
		{name: "not Postgres", given: "mysql://app@db.example.test/rookery", err: "Postgres URL"},
		{name: "not a URL", given: "::", err: "Postgres URL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ownURL(tc.given, tc.password, tc.kept)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("got %q, %v; want an error with %q", got, err, tc.err)
				}
				if strings.Contains(err.Error(), "pw@") {
					t.Errorf("the error shows the password: %v", err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// The server image carries the client programs of the major release that
// the project's Postgres service runs: a dump never reads a newer server.
func TestDockerfileClientMatchesTheService(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docker", "rookery.Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^ARG POSTGRES_MAJOR=(\d+)$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("the Dockerfile names no POSTGRES_MAJOR")
	}
	if want := strings.TrimPrefix(PostgresImage, "postgres:"); string(m[1]) != want {
		t.Errorf("the image has the client of Postgres %s, the service is %s", m[1], PostgresImage)
	}
}

func TestRedactedDropsTheAccount(t *testing.T) {
	if got := redacted("postgres://app:pw@db.example.test/rookery"); strings.Contains(got, "pw") || strings.Contains(got, "app") {
		t.Errorf("redacted is %q", got)
	}
	a := Answers{Database: "postgres://app@db.example.test/rookery"}
	if plan := a.databasePlan(); !strings.Contains(plan, "db.example.test") || strings.Contains(plan, "app@") {
		t.Errorf("plan: %q", plan)
	}
}

type composeFull struct {
	Services map[string]struct {
		Image       string            `yaml:"image"`
		Environment map[string]string `yaml:"environment"`
		Volumes     []string          `yaml:"volumes"`
		DependsOn   map[string]struct {
			Condition string `yaml:"condition"`
		} `yaml:"depends_on"`
		Healthcheck struct {
			Test []string `yaml:"test"`
		} `yaml:"healthcheck"`
	} `yaml:"services"`
	Volumes map[string]any `yaml:"volumes"`
}

// The project runs the official Postgres beside the server, reads its
// password from the volume etc, and starts the server once it answers
// (rookery.topology.shape.managed_postgres).
func TestComposeRunsPostgresUnlessTheOperatorsServes(t *testing.T) {
	c := DockerCompose{Tag: "0.9.0", HubName: "hub.example.com", IdentityName: "id.example.com",
		Address: "192.0.2.2/32", Ports: dockerPorts("127.0.0.1", 7443), Postgres: true}
	text, err := Compose(c)
	if err != nil {
		t.Fatal(err)
	}
	var d composeFull
	if err := yaml.Unmarshal([]byte(text), &d); err != nil {
		t.Fatalf("%v:\n%s", err, text)
	}
	pg, ok := d.Services[PostgresService]
	if !ok {
		t.Fatalf("no %s service:\n%s", PostgresService, text)
	}
	if pg.Image != PostgresImage {
		t.Errorf("the image is %q", pg.Image)
	}
	if want := config.EtcDir + "/" + PostgresPasswordFile; pg.Environment["POSTGRES_PASSWORD_FILE"] != want {
		t.Errorf("the password file is %q, want %q", pg.Environment["POSTGRES_PASSWORD_FILE"], want)
	}
	if _, has := pg.Environment["POSTGRES_PASSWORD"]; has {
		t.Errorf("the password is in the project")
	}
	if !containsString(pg.Volumes, "etc:"+config.EtcDir+":ro") || !containsString(pg.Volumes, "postgres:/var/lib/postgresql") {
		t.Errorf("the volumes are %v", pg.Volumes)
	}
	if _, has := d.Volumes["postgres"]; !has {
		t.Errorf("the volume postgres is not declared: %v", d.Volumes)
	}
	if got := d.Services[DockerService].DependsOn[PostgresService].Condition; got != "service_healthy" {
		t.Errorf("the server waits for Postgres with %q", got)
	}
	if len(pg.Healthcheck.Test) == 0 {
		t.Errorf("Postgres has no health check")
	}

	c.Postgres = false
	text, err = Compose(c)
	if err != nil {
		t.Fatal(err)
	}
	d = composeFull{}
	if err := yaml.Unmarshal([]byte(text), &d); err != nil {
		t.Fatal(err)
	}
	if _, has := d.Services[PostgresService]; has || len(d.Volumes) != 2 || len(d.Services[DockerService].DependsOn) != 0 {
		t.Errorf("the operator's database leaves a Postgres behind:\n%s", text)
	}
}

// The Docker setup passes the operator's database to the server install
// without its password, which goes on standard input.
func TestDockerSetupArgsNameTheOperatorsDatabase(t *testing.T) {
	a := installAnswers()
	a.Database = "postgres://app@db.example.test/rookery"
	a.DatabasePassword = "s3cret"
	args := strings.Join(dockerSetupArgs(a), " ")
	if !strings.Contains(args, "--database "+a.Database) || strings.Contains(args, "s3cret") {
		t.Errorf("the arguments are %q", args)
	}
	if strings.Contains(strings.Join(dockerSetupArgs(installAnswers()), " "), "--database") {
		t.Errorf("the managed database is named in the arguments")
	}
}

func TestSavedAnswersKeepTheDatabase(t *testing.T) {
	a := installAnswers()
	a.Database = "postgres://app@db.example.test/rookery"
	a.DatabasePassword = "s3cret"
	saved := Saved(a, a)
	b, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "s3cret") {
		t.Errorf("server.json keeps the password: %s", b)
	}
	var back config.Install
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if got := FromSaved(&back).Database; got != a.Database {
		t.Errorf("the saved database is %q", got)
	}
}

// Purging drops the database the install made and leaves the operator's
// own and a Docker project's volume alone.
func TestUninstallPurgeDropsOnlyTheManagedDatabase(t *testing.T) {
	for _, tc := range []struct {
		name    string
		install config.Install
		drops   bool
	}{
		{"managed", config.Install{Address: "192.0.2.2"}, true},
		{"the operator's", config.Install{Address: "192.0.2.2", Database: "postgres://app@db.example.test/rookery"}, false},
		{"docker", config.Install{Address: "192.0.2.2", Docker: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := installedRoot(t, false)
			server := config.Server{DataDir: config.DataDir, Database: &config.Database{URLFile: secretPath(DatabaseURLFile)}, Install: &tc.install}
			server.Hub.Listen = []string{"127.0.0.1:7443"}
			server.Hub.Bootstrap = config.Bootstrap{Principal: "admin", CredentialFile: "/etc/rookery/bootstrap"}
			b, err := json.Marshal(server)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, config.ServerFile), b, 0o600); err != nil {
				t.Fatal(err)
			}
			sys := &fakeSystem{}
			var out strings.Builder
			if err := Uninstall(context.Background(), UninstallOptions{System: sys, Purge: true, Yes: true, Out: &out, Root: root}); err != nil {
				t.Fatal(err)
			}
			dropped := false
			for _, c := range sys.calls {
				if strings.Contains(strings.Join(c, " "), "DROP DATABASE IF EXISTS "+DatabaseName) {
					dropped = true
				}
			}
			if dropped != tc.drops {
				t.Errorf("dropped %v, want %v: %v", dropped, tc.drops, sys.calls)
			}
			if named := strings.Contains(out.String(), "the database "+DatabaseName+" that the install made"); named != tc.drops {
				t.Errorf("the confirmation names the database: %v, want %v:\n%s", named, tc.drops, out.String())
			}
		})
	}
}
