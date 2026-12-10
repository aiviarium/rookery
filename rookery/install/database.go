package install

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/platform/pg"
)

// The server's database (rookery.topology.shape.managed_postgres). On
// Ubuntu the install makes it in the distribution's Postgres, reached over
// its Unix socket by the rookery account, so there is no password to keep.
// A Docker project runs the official image beside the server, with its
// password in a file of the volume etc. With --database the operator's own
// Postgres takes its place.
const (
	// DatabaseName is the role and the database the install makes.
	DatabaseName = "rookery"
	// DatabaseURLFile is the file of the secrets directory that holds the
	// database's URL, with its password when it has one: server.json names
	// it.
	DatabaseURLFile = "database-url"
	// PostgresUnit is Ubuntu's Postgres.
	PostgresUnit = "postgresql.service"
	// PostgresService is the Compose project's Postgres, of the official
	// image's current major release: a project keeps its major until its
	// data is moved on purpose.
	PostgresService = "postgres"
	PostgresImage   = "postgres:19"
	// PostgresPasswordFile is the managed Postgres's password in the volume
	// etc. The image reads it as its own user, so it is world-readable
	// inside the volume, which only the project's services mount.
	PostgresPasswordFile = "postgres-password"

	postgresSocketDir = "/var/run/postgresql"
	// databaseCheck bounds the check that the operator's database answers.
	databaseCheck = 20 * time.Second
)

// systemURL is the database on the machine's own Postgres, as the rookery
// account: no host and no password, the account is the role.
func systemURL() string {
	return "postgres://" + config.Account + "@/" + DatabaseName + "?host=" + postgresSocketDir
}

// dockerURL is the database of the Compose project's Postgres service.
func dockerURL(password string) string {
	u := url.URL{Scheme: "postgres", User: url.UserPassword(DatabaseName, password), Host: PostgresService + ":5432",
		Path: "/" + DatabaseName, RawQuery: "sslmode=disable"}
	return u.String()
}

// databasePlan says what the database step does.
func (a *Answers) databasePlan() string {
	switch {
	case a.Database != "":
		return "keep everything in your own Postgres at " + redacted(a.Database) + ", whose password is kept in " + DatabaseURLFile + " in the secrets directory"
	case a.Docker:
		return "the password of the project's " + PostgresService + " service, " + PostgresImage + ", and the database's URL"
	}
	return "Ubuntu's postgresql package with the role and database " + DatabaseName + ", which rookery serve reaches over its Unix socket"
}

// redacted is a database URL as people may read it back: without a
// password, which --database does not take in the URL anyway.
func redacted(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "the database"
	}
	u.User = nil
	return u.String()
}

// database makes the database the server keeps its state in, and its URL
// file, which server.json names.
func (i *Installer) database(ctx context.Context) (string, error) {
	var (
		dsn string
		did []string
		err error
	)
	switch {
	case i.a.Database != "":
		dsn, did, err = i.ownDatabase(ctx)
	case i.o.InsideDocker:
		dsn, did, err = i.dockerDatabase()
	default:
		dsn, did, err = i.systemDatabase(ctx)
	}
	if err != nil {
		return "", err
	}
	changed, err := i.keepURL(dsn)
	if err != nil {
		return "", err
	}
	if changed {
		did = append(did, "wrote its URL")
	}
	if len(did) == 0 {
		return "exists", nil
	}
	return strings.Join(did, ", "), nil
}

// psql runs one statement as the postgres user of the machine's Postgres
// and answers what it printed.
func psql(ctx context.Context, sys System, statement string) (string, error) {
	out, err := sys.Run(ctx, nil, "runuser", "-u", "postgres", "--", "psql", "--no-psqlrc", "--tuples-only", "--no-align",
		"--set=ON_ERROR_STOP=1", "--command", statement)
	return strings.TrimSpace(string(out)), err
}

// systemDatabase installs Ubuntu's Postgres if it is not there, and makes
// the role and the database. Each step checks first, so running it again
// changes nothing.
func (i *Installer) systemDatabase(ctx context.Context) (string, []string, error) {
	var did []string
	if status, _ := i.run(ctx, "dpkg-query", "--show", "--showformat=${Status}", "postgresql"); !strings.Contains(status, "install ok installed") {
		if _, err := i.run(ctx, "apt-get", "install", "-y", "-q", "postgresql"); err != nil {
			return "", nil, fmt.Errorf("installing Ubuntu's postgresql package: %w", err)
		}
		did = append(did, "installed postgresql")
	}
	if _, err := i.run(ctx, "systemctl", "enable", "--now", PostgresUnit); err != nil {
		return "", nil, err
	}
	if err := poll(ctx, "Postgres", ReadyTimeout, time.Second, func(ctx context.Context) error {
		_, err := i.run(ctx, "pg_isready", "--quiet")
		return err
	}); err != nil {
		return "", nil, err
	}
	for _, q := range []struct{ what, check, create string }{
		{"role", "SELECT 1 FROM pg_roles WHERE rolname = '" + config.Account + "'", "CREATE ROLE " + config.Account + " LOGIN"},
		{"database", "SELECT 1 FROM pg_database WHERE datname = '" + DatabaseName + "'", "CREATE DATABASE " + DatabaseName + " OWNER " + config.Account},
	} {
		found, err := psql(ctx, i.sys, q.check)
		if err != nil {
			return "", nil, fmt.Errorf("looking for the %s %s: %w", q.what, DatabaseName, err)
		}
		if found != "" {
			continue
		}
		if _, err := psql(ctx, i.sys, q.create); err != nil {
			return "", nil, fmt.Errorf("making the %s %s: %w", q.what, DatabaseName, err)
		}
		did = append(did, "made the "+q.what)
	}
	return systemURL(), did, nil
}

// dockerDatabase keeps the password of the project's Postgres service in
// the volume etc, where the service reads it.
func (i *Installer) dockerDatabase() (string, []string, error) {
	var did []string
	file := filepath.Join(config.EtcDir, PostgresPasswordFile)
	password, err := config.ReadSecret(file)
	if errors.Is(err, os.ErrNotExist) {
		password = randHex(24)
		if err := config.WriteFile(file, []byte(password+"\n"), 0o444); err != nil {
			return "", nil, err
		}
		did = append(did, "made its password")
	} else if err != nil {
		return "", nil, err
	}
	return dockerURL(password), did, nil
}

// ownDatabase answers the URL of the operator's database, with the
// password read from standard input, after checking that it answers, and
// makes sure the programs that back it up are here. Installing again keeps
// the password it has: it is asked for only when none is kept for this
// database.
func (i *Installer) ownDatabase(ctx context.Context) (string, []string, error) {
	kept, _ := config.ReadSecret(secretPath(DatabaseURLFile))
	raw, err := ownURL(i.a.Database, i.a.DatabasePassword, kept)
	if err != nil {
		return "", nil, err
	}
	if err := checkDatabase(ctx, raw); err != nil {
		return "", nil, err
	}
	did, err := i.clientTools(ctx)
	if err != nil {
		return "", nil, err
	}
	return raw, did, nil
}

// clientTools makes sure Postgres's programs are here, which back up and
// restore the operator's database. The server image of a Docker project has
// them, and the managed database's package brings them.
func (i *Installer) clientTools(ctx context.Context) ([]string, error) {
	if i.o.InsideDocker || i.a.Docker {
		return nil, nil
	}
	if _, err := i.run(ctx, "pg_dump", "--version"); err == nil {
		return nil, nil
	}
	if _, err := i.run(ctx, "apt-get", "install", "-y", "-q", "postgresql-client"); err != nil {
		return nil, fmt.Errorf("installing Ubuntu's postgresql-client package, whose programs back up the database: %w", err)
	}
	return []string{"installed postgresql-client"}, nil
}

// ownURL is the operator's database URL with its password: the one given,
// else the one kept in the URL file when that was for this database.
func ownURL(given, password, kept string) (string, error) {
	u, err := url.Parse(given)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", errors.New("--database takes a Postgres URL, such as postgres://USER@HOST/DATABASE")
	}
	if _, has := u.User.Password(); has {
		return "", errors.New("--database takes the URL without its password: the password is read from standard input")
	}
	if password == "" {
		if ku, err := url.Parse(kept); err == nil && redacted(kept) == redacted(given) && ku.User.Username() == u.User.Username() {
			password, _ = ku.User.Password()
		}
	}
	if password != "" {
		u.User = url.UserPassword(u.User.Username(), password)
	}
	return u.String(), nil
}

// checkDatabase says what is wrong when the database does not answer.
func checkDatabase(ctx context.Context, raw string) error {
	ctx, cancel := context.WithTimeout(ctx, databaseCheck)
	defer cancel()
	if err := pg.Ping(ctx, raw); err != nil {
		return fmt.Errorf("the database does not answer within %v: %w; check --database and the password on standard input", databaseCheck, err)
	}
	return nil
}

// keepURL writes the database's URL file, which only root and the rookery
// account read, and reports whether it changed.
func (i *Installer) keepURL(raw string) (bool, error) {
	uid, gid, err := i.ids()
	if err != nil {
		return false, err
	}
	path := secretPath(DatabaseURLFile)
	changed, err := writeIfChanged(path, []byte(raw+"\n"), 0o600)
	if err != nil {
		return false, err
	}
	return changed, os.Chown(path, uid, gid)
}
