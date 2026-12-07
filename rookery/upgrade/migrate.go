package upgrade

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	sparrowupgrade "github.com/aiviarium/sparrow/upgrade"
)

// Identity is what moving to the built-in issuer asks of the machine, and
// what a test replaces. A field left nil does what the install does.
type Identity struct {
	// Embed is server.json with the built-in issuer in the stack's place.
	Embed func(*config.Server) (*config.Server, error)
	// Certify makes the issuer's certificate and gives it to the rookery
	// account.
	Certify func(*config.Server) error
	// IssuerAnswers checks that the issuer the hub trusts answers.
	IssuerAnswers func(ctx context.Context, o *config.OIDC) error
}

// migrateApply moves the server off the identity stack of an earlier
// release, or removes the stack that move left stopped, as root in the
// upgrade unit: it stops containers and restarts the server, which asked
// for it. Rookery serve has imported the people already.
func migrateApply(ctx context.Context, o Options) (State, error) {
	o = o.withDefaults()
	st := State{ID: o.Request.ID, From: o.Version, To: "the built-in issuer", Job: o.Request.Job}
	j, err := sparrowupgrade.OpenJournal(o.Layout, st, o.Log)
	if err != nil {
		return st, err
	}
	defer j.Close()
	r := &migration{o: o, j: j}
	r.set(Running, "")
	if o.Request.Action == ActionRemoveIdentityStack {
		return r.removeStack(ctx), nil
	}
	return r.moveIdentity(ctx), nil
}

// migration is one move off the identity stack, or one removal of it.
type migration struct {
	o Options
	j *sparrowupgrade.Journal
}

func (r *migration) log(level, format string, a ...any) { r.j.Logf(level, format, a...) }
func (r *migration) set(s, msg string)                  { r.j.Set(s, msg) }
func (r *migration) fail(s, format string, a ...any) State {
	return r.j.Fail(s, format, a...)
}
func (r *migration) state() State { return r.j.State() }

// restart restarts the server's units, and rookeryd on a server that is a
// nest of its own.
func (r *migration) restart(ctx context.Context) error {
	units := append([]string(nil), r.o.Units...)
	if _, err := os.Stat(filepath.Join(r.o.Layout.UnitDir, install.HostdUnit)); err == nil {
		units = append(units, install.HostdUnit)
	}
	r.log("info", "restarting %s", strings.Join(units, ", "))
	for _, u := range units {
		if _, err := r.o.System.Run(ctx, nil, "systemctl", "restart", u); err != nil {
			return fmt.Errorf("restarting %s: %w", u, err)
		}
	}
	return nil
}

func (r *migration) defaultHealthy(ctx context.Context, version string) error {
	return defaultHealthy(ctx, r.o, version)
}

// waitHealthy asks Healthy until it says yes or HealthTimeout ends.
func (r *migration) waitHealthy(ctx context.Context, version string) error {
	ctx, cancel := context.WithTimeout(ctx, r.o.HealthTimeout)
	defer cancel()
	healthy := r.o.Healthy
	if healthy == nil {
		healthy = r.defaultHealthy
	}
	var last error
	for {
		if last = healthy(ctx, version); last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the server did not run %s and link to the hub within %v: %v", version, r.o.HealthTimeout, last)
		case <-time.After(r.o.HealthEvery):
		}
	}
}

// moveIdentity stops the stack, writes server.json with the built-in
// issuer and restarts the server on it. When the server does not come up
// healthy, it puts server.json back and starts the stack again. It never
// removes the stack.
func (r *migration) moveIdentity(ctx context.Context) State {
	l, id := r.o.Layout, r.o.Identity
	if id.Embed == nil {
		id.Embed = install.EmbedIssuer
	}
	if id.Certify == nil {
		id.Certify = install.CertifyIdentity
	}
	if id.IssuerAnswers == nil {
		id.IssuerAnswers = install.IssuerAnswers
	}
	c, err := config.ReadServer(l.ServerFile)
	if err != nil {
		return r.fail(Failed, "reading server.json: %v; nothing was changed", err)
	}
	if c.Install != nil && c.Install.Docker {
		return r.fail(Failed, "this server runs as a Docker Compose project, whose identity stack is not moved; nothing was changed")
	}
	if !c.LegacyIdentity() {
		return r.fail(Failed, "server.json names no identity stack of an earlier release, so there is none to move off; nothing was changed")
	}
	next, err := id.Embed(c)
	if err != nil {
		return r.fail(Failed, "%v; nothing was changed", err)
	}
	_, running, err := install.LegacyStackPresent(ctx, r.o.System)
	if err != nil {
		return r.fail(Failed, "%v; nothing was changed", err)
	}
	if err := id.Certify(c); err != nil {
		return r.fail(Failed, "the certificate of the sign-in: %v; nothing was changed", err)
	}
	dir := l.BeforeDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return r.fail(Failed, "keeping server.json: %v; nothing was changed", err)
	}
	kept := filepath.Join(dir, filepath.Base(l.ServerFile))
	if err := sparrowupgrade.CopyFile(l.ServerFile, kept, 0o644); err != nil {
		return r.fail(Failed, "keeping server.json: %v; nothing was changed", err)
	}
	var stopped []string
	for _, name := range running {
		r.log("info", "stopping %s", name)
		if _, err := r.o.System.Run(ctx, nil, "docker", "stop", name); err != nil {
			r.startStack(ctx, stopped)
			return r.fail(Failed, "stopping %s: %v; the stack runs again, and nothing else was changed", name, err)
		}
		stopped = append(stopped, name)
	}
	if err := config.Write(l.ServerFile, next, 0o644); err != nil {
		r.startStack(ctx, stopped)
		return r.fail(Failed, "writing server.json: %v; the stack runs again, and nothing else was changed", err)
	}
	r.set(Restarting, "the server restarts on the built-in issuer")
	base := r.o.Healthy
	if base == nil {
		base = r.defaultHealthy
	}
	r.o.Healthy = func(ctx context.Context, version string) error {
		if err := base(ctx, version); err != nil {
			return err
		}
		return id.IssuerAnswers(ctx, next.Hub.OIDC)
	}
	err = r.restart(ctx)
	if err == nil {
		err = r.waitHealthy(ctx, r.state().From)
	}
	if err == nil {
		r.log("info", "the server serves the built-in issuer; the identity stack is stopped, not removed")
		r.set(Done, "the server serves the built-in issuer, and the identity stack is stopped, not removed")
		return r.state()
	}
	// The issuer did not come up healthy: put the stack and server.json
	// back, as they were.
	r.log("error", "%v", err)
	r.o.Healthy = base
	if rerr := r.putBack(ctx, kept, stopped); rerr != nil {
		return r.fail(Failed, "the server did not come up on the built-in issuer (%v), and putting the stack back failed: %v; run `rookery server status` on the server", err, rerr)
	}
	return r.fail(RolledBack, "the server did not come up healthy on the built-in issuer, so the identity stack and server.json are back as they were: %v", err)
}

// putBack starts the stack again, puts server.json back and restarts the
// server on it.
func (r *migration) putBack(ctx context.Context, kept string, stopped []string) error {
	r.startStack(ctx, stopped)
	if err := sparrowupgrade.CopyFile(kept, r.o.Layout.ServerFile, 0o644); err != nil {
		return err
	}
	if err := r.restart(ctx); err != nil {
		return err
	}
	return r.waitHealthy(ctx, r.state().From)
}

// startStack starts the containers that were stopped, the one everything
// rests on first. A container that does not start is logged: the stack is
// the earlier release's, and it is left as it can be.
func (r *migration) startStack(ctx context.Context, stopped []string) {
	for _, name := range slices.Backward(stopped) {
		r.log("info", "starting %s", name)
		if _, err := r.o.System.Run(ctx, nil, "docker", "start", name); err != nil {
			r.log("error", "starting %s: %v", name, err)
		}
	}
}

// removeStack removes the stopped stack's containers and volumes, once the
// server serves the built-in issuer.
func (r *migration) removeStack(ctx context.Context) State {
	c, err := config.ReadServer(r.o.Layout.ServerFile)
	if err != nil {
		return r.fail(Failed, "reading server.json: %v; nothing was removed", err)
	}
	if c.Install != nil && c.Install.Docker {
		return r.fail(Failed, "this server runs as a Docker Compose project, whose identity stack is not moved; nothing was removed")
	}
	if c.LegacyIdentity() {
		return r.fail(Failed, "the identity stack still serves this server: move it to the built-in issuer first with `rookery server migrate-identity`; nothing was removed")
	}
	present, _, err := install.LegacyStackPresent(ctx, r.o.System)
	if err != nil {
		return r.fail(Failed, "%v; nothing was removed", err)
	}
	for _, name := range present {
		r.log("info", "removing the container %s", name)
		if _, err := r.o.System.Run(ctx, nil, "docker", "rm", "-f", name); err != nil {
			return r.fail(Failed, "removing %s: %v", name, err)
		}
	}
	out, err := r.o.System.Run(ctx, nil, "docker", "volume", "ls", "-q")
	if err != nil {
		return r.fail(Failed, "listing Docker's volumes: %v", err)
	}
	have := strings.Fields(string(out))
	removed := len(present)
	for _, v := range install.LegacyStackVolumes {
		if !slices.Contains(have, v) {
			continue
		}
		r.log("info", "removing the volume %s", v)
		if _, err := r.o.System.Run(ctx, nil, "docker", "volume", "rm", v); err != nil {
			return r.fail(Failed, "removing the volume %s: %v", v, err)
		}
		removed++
	}
	if removed == 0 {
		r.set(Done, "no identity stack is left to remove")
		return r.state()
	}
	msg := fmt.Sprintf("removed the identity stack's %d containers and volumes", removed)
	r.log("info", "%s", msg)
	r.set(Done, msg)
	return r.state()
}
