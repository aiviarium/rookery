// Package dbdump dumps and restores the Postgres database of a server with
// the database's own tools, pg_dump's custom format and pg_restore
// (rookery.setup.backup.backend_backup). A backup puts a dump in its
// archive, and an upgrade keeps one to put back when it rolls back.
//
// A dump goes out on the tool's standard output and a restore comes in on
// its standard input, so the file is read and written by the caller's own
// account, whoever the tool runs as. A password in the URL goes to the
// tool in a password file (libpq's passfile), never on its command line.
package dbdump

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
)

// Timeout bounds one dump or restore: they are the longest thing a server
// does outside a job.
const Timeout = 30 * time.Minute

// Database is where a database is and who reaches it.
type Database struct {
	// URL is the database's Postgres URL, which may carry a password.
	URL string
	// User, if set, is the account the tools run as, through runuser: a
	// database on its Unix socket takes only the account that is its role
	// (peer authentication), and the upgrader runs as root.
	User string
	// Dir is where the password file is made (default: the temporary
	// directory); it is a private directory when there is a password.
	Dir string
}

// Of is the database at url as this process reaches it. A database on its
// Unix socket takes only the account that is its role, so a process that
// runs as root, as the upgrader does, has the tools run as that account.
func Of(raw string) Database {
	d := Database{URL: raw}
	if u, err := url.Parse(raw); err == nil && os.Geteuid() == 0 && strings.HasPrefix(u.Query().Get("host"), "/") {
		if _, err := user.Lookup(config.Account); err == nil {
			d.User = config.Account
		}
	}
	return d
}

// String names the database without its password.
func (d Database) String() string {
	u, err := url.Parse(d.URL)
	if err != nil {
		return "the database"
	}
	u.User = nil
	return "the database " + u.String()
}

// Dump writes the database to path, a new file with mode 0600, as one
// custom-format dump that a restore puts back whole.
func Dump(ctx context.Context, d Database, path string) (err error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	cmd, done, err := d.tool(ctx, "pg_dump", "--format=custom", "--no-owner", "--no-privileges")
	if err != nil {
		return err
	}
	defer done()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(path)
		}
	}()
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = out, &stderr
	if err := cmd.Run(); err != nil {
		return fail(ctx, "dumping "+d.String(), err, stderr.Bytes())
	}
	return out.Sync()
}

// dropSchemas empties the database of everything Rookery made: every
// schema but the system's and public.
const dropSchemas = `DO $$
DECLARE s name;
BEGIN
  FOR s IN SELECT nspname FROM pg_namespace
           WHERE nspname NOT LIKE 'pg\_%' AND nspname NOT IN ('information_schema', 'public') LOOP
    EXECUTE format('DROP SCHEMA %I CASCADE', s);
  END LOOP;
END $$;
`

// commitAfter is the end of the script psql runs: a COMMIT that is sent
// only once pg_restore has ended well, so a dump that is cut short is
// rolled back with the connection and never half put back.
type commitAfter struct {
	wait func() error
	sent bool
}

func (c *commitAfter) Read(p []byte) (int, error) {
	if c.sent {
		return 0, io.EOF
	}
	c.sent = true
	if err := c.wait(); err != nil {
		return 0, err
	}
	return copy(p, "COMMIT;\n"), nil
}

// Restore puts the dump at path back, replacing what the database holds,
// in one transaction: pg_restore turns the dump into a script, which psql
// runs after the schemas of the database are dropped. A dump that does not
// load changes nothing.
func Restore(ctx context.Context, d Database, path string) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	script, doneScript, err := d.tool(ctx, "pg_restore", "--no-owner", "--no-privileges", "--file=-")
	if err != nil {
		return err
	}
	defer doneScript()
	load, doneLoad, err := d.tool(ctx, "psql", "--no-psqlrc", "--quiet", "--set=ON_ERROR_STOP=1", "--file=-")
	if err != nil {
		return err
	}
	defer doneLoad()
	var scriptErr, loadErr bytes.Buffer
	script.Stdin, script.Stderr = in, &scriptErr
	pipe, err := script.StdoutPipe()
	if err != nil {
		return err
	}
	wait := sync.OnceValue(script.Wait)
	load.Stdin = io.MultiReader(strings.NewReader("BEGIN;\n"+dropSchemas), pipe, &commitAfter{wait: wait})
	load.Stdout, load.Stderr = io.Discard, &loadErr
	if err := script.Start(); err != nil {
		return fail(ctx, "reading the dump "+path, err, nil)
	}
	loadRunErr := load.Run()
	// psql that stopped early leaves pg_restore writing to nobody.
	_ = pipe.Close()
	if err := wait(); err != nil {
		return fail(ctx, "reading the dump "+path, err, scriptErr.Bytes())
	}
	if loadRunErr != nil {
		return fail(ctx, "restoring "+d.String(), loadRunErr, loadErr.Bytes())
	}
	return nil
}

// Query runs one statement with psql and answers what it printed: each row
// on a line, its values apart by |, with no header.
func Query(ctx context.Context, d Database, statement string) (string, error) {
	cmd, done, err := d.tool(ctx, "psql", "--no-psqlrc", "--tuples-only", "--no-align", "--set=ON_ERROR_STOP=1", "--command", statement)
	if err != nil {
		return "", err
	}
	defer done()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fail(ctx, "asking "+d.String(), err, stderr.Bytes())
	}
	return strings.TrimSpace(string(out)), nil
}

// tool is the command of one of Postgres's tools against the database, and
// a function that removes the password file it made.
func (d Database) tool(ctx context.Context, name string, args ...string) (*exec.Cmd, func(), error) {
	u, err := url.Parse(d.URL)
	if err != nil {
		// The error quotes the URL, which may hold the password.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, nil, fmt.Errorf("the database's URL: %w", err)
	}
	done := func() {}
	if pw, ok := u.User.Password(); ok {
		dir, err := os.MkdirTemp(d.Dir, "dbdump-")
		if err != nil {
			return nil, nil, err
		}
		done = func() { _ = os.RemoveAll(dir) }
		file := filepath.Join(dir, "pgpass")
		// A pgpass line is host:port:database:user:password, with ':' and
		// '\' in the password escaped.
		line := "*:*:*:*:" + strings.NewReplacer(`\`, `\\`, `:`, `\:`).Replace(pw) + "\n"
		if err := os.WriteFile(file, []byte(line), 0o600); err != nil {
			done()
			return nil, nil, err
		}
		u.User = url.User(u.User.Username())
		q := u.Query()
		q.Set("passfile", file)
		u.RawQuery = q.Encode()
	}
	// The pool's settings in the URL are pgx's, which libpq rejects.
	q := u.Query()
	for k := range q {
		if strings.HasPrefix(k, "pool_") {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	argv := append(append([]string{}, args...), "--dbname="+u.String())
	if name == "pg_restore" {
		// pg_restore reads no database to write a script, and takes
		// no connection.
		argv = args
	}
	if d.User != "" {
		argv = append([]string{"-u", d.User, "--", name}, argv...)
		name = "runuser"
	}
	cmd := exec.CommandContext(ctx, name, argv...)
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "LC_ALL=C", "PGCONNECT_TIMEOUT=20")
	return cmd, done, nil
}

// fail says what failed with the end of the tool's standard error, which
// holds no password.
func fail(ctx context.Context, what string, err error, stderr []byte) error {
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("%s did not finish within %v", what, Timeout)
	}
	if msg := strings.TrimSpace(string(stderr)); msg != "" {
		if len(msg) > 800 {
			msg = "…" + msg[len(msg)-800:]
		}
		return fmt.Errorf("%s: %w: %s", what, err, msg)
	}
	return fmt.Errorf("%s: %w", what, err)
}
