package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/release"
)

// DockerHeartbeat is the file the Docker upgrader touches every 30
// seconds, which tells rookery serve that a server installed as a Compose
// project can upgrade itself.
const DockerHeartbeat = "upgrader.heartbeat"

// HeartbeatEvery is how often the upgrader says it is alive.
const HeartbeatEvery = 30 * time.Second

// DockerUpgrader replaces rookery-upgrade.path and .service on a server
// that runs as a Compose project: it watches the same request file, pulls
// the release's image, rewrites the project's image tags, recreates the
// services, and puts the old project back when they do not come up
// healthy.
type DockerUpgrader struct {
	// Project is the Compose project folder, /project in the container.
	Project string
	// Layout holds the upgrade's files and the request, in the state
	// volume the upgrader shares with rookery serve.
	Layout Layout
	// Source finds the newest release when a request names none.
	Source release.Source
	// System runs docker and docker compose (default Exec).
	System install.System
	// Healthy says the services run the tag; it is asked until it says
	// yes or HealthTimeout ends (default: serve runs the program).
	Healthy func(ctx context.Context, tag string) error
	// HealthTimeout and HealthEvery bound the wait and space the tries.
	HealthTimeout, HealthEvery time.Duration
	// Poll is how often the request file is looked at (default 2 s).
	Poll time.Duration
	// Out gets progress lines.
	Out io.Writer
}

// Run watches the request file until ctx ends. It writes the heartbeat
// first, so a server that has just come up can be upgraded at once.
func (u *DockerUpgrader) Run(ctx context.Context) error {
	if u.System == nil {
		u.System = install.Exec{}
	}
	if u.Out == nil {
		u.Out = io.Discard
	}
	if u.Poll == 0 {
		u.Poll = 2 * time.Second
	}
	if u.Project == "" {
		return errors.New("the Compose project folder is missing: pass --project")
	}
	u.Heartbeat()
	beat := time.NewTicker(HeartbeatEvery)
	defer beat.Stop()
	poll := time.NewTicker(u.Poll)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-beat.C:
			u.Heartbeat()
		case <-poll.C:
			req, ok := u.readRequest()
			if !ok {
				continue
			}
			if _, err := u.Handle(ctx, req); err != nil {
				fmt.Fprintf(u.Out, "upgrade %s: %v\n", req.ID, err)
			}
		}
	}
}

// Heartbeat records that the upgrader is running.
func (u *DockerUpgrader) Heartbeat() {
	if u.Layout.Dir == "" {
		return
	}
	_ = os.MkdirAll(u.Layout.Dir, 0o755)
	p := filepath.Join(u.Layout.Dir, DockerHeartbeat)
	_ = os.WriteFile(p, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
}

// readRequest reads and removes the request the server wrote. A request
// that does not parse is removed and reported, so it does not wedge the
// upgrader.
func (u *DockerUpgrader) readRequest() (Request, bool) {
	p := u.Layout.RequestFile()
	b, err := os.ReadFile(p)
	if err != nil {
		return Request{}, false
	}
	_ = os.Remove(p)
	var r Request
	if err := json.Unmarshal(b, &r); err != nil || r.ID == "" {
		fmt.Fprintf(u.Out, "ignoring a request that does not parse: %v\n", err)
		return Request{}, false
	}
	return r, true
}

// Handle does what a request asks: pull, rewrite, recreate, wait for
// health, and roll back when it does not come up. It writes the same
// status file the systemd path writes before it recreates itself.
func (u *DockerUpgrader) Handle(ctx context.Context, r Request) (State, error) {
	if u.System == nil {
		u.System = install.Exec{}
	}
	if u.HealthTimeout == 0 {
		u.HealthTimeout = DefaultHealthTimeout
	}
	if u.HealthEvery == 0 {
		u.HealthEvery = 2 * time.Second
	}
	st := State{ID: r.ID, State: Running, From: u.currentTag(), To: strings.TrimPrefix(r.Version, "v"), Job: r.Job, At: time.Now().UTC()}
	fail := func(state, format string, args ...any) (State, error) {
		st.State, st.Message, st.At = state, fmt.Sprintf(format, args...), time.Now().UTC()
		fmt.Fprintf(u.Out, "%s: %s\n", state, st.Message)
		return st, u.writeState(st)
	}
	if r.Action == ActionMigrateIdentity || r.Action == ActionRemoveIdentityStack {
		return fail(Failed, "a Docker Compose project does not move its identity stack; nothing was changed")
	}
	if r.Version == "" {
		tag, _, err := u.Source.Latest(ctx)
		if err != nil {
			return fail(Failed, "the newest release: %v", err)
		}
		st.To = strings.TrimPrefix(tag, "v")
	}
	if !ValidVersion(st.To) {
		return fail(Failed, "%q is not a release's version", r.Version)
	}
	st.To = strings.TrimPrefix(st.To, "v")
	project := u.Project
	current, err := os.ReadFile(project)
	if err != nil {
		return fail(Failed, "reading %s: %v", project, err)
	}
	previous := project + ".previous"
	if err := os.WriteFile(previous, current, 0o600); err != nil {
		return fail(Failed, "keeping the project: %v", err)
	}
	image := releaseImage(st.To)
	fmt.Fprintf(u.Out, "pulling %s\n", image)
	if _, err := u.System.Run(ctx, nil, "docker", "pull", image); err != nil {
		return fail(Failed, "pulling %s: %v; nothing was changed", image, err)
	}
	st.State = Restarting
	st.At = time.Now().UTC()
	if err := u.writeState(st); err != nil {
		return st, err
	}
	next := RewriteRookeryImage(string(current), st.To)
	// An earlier release's mesh service becomes the edge, and its
	// container goes as an orphan (rookery.network.mesh_leftovers.server_leftovers).
	next, fromMesh := install.EdgeFromMesh(next)
	if err := config.WriteFile(project, []byte(next), 0o600); err != nil {
		return fail(Failed, "writing %s: %v", project, err)
	}
	fmt.Fprintf(u.Out, "bringing the services up on %s\n", st.To)
	if fromMesh {
		fmt.Fprintln(u.Out, "the mesh service becomes the edge")
	}
	if _, err := u.up(ctx, project, fromMesh); err != nil {
		return u.rollback(ctx, st, fmt.Sprintf("bringing the services up: %v", err))
	}
	if err := u.waitHealthy(ctx, st.To); err != nil {
		return u.rollback(ctx, st, err.Error())
	}
	fmt.Fprintf(u.Out, "the server runs %s\n", st.To)
	st.State, st.Message, st.At = Done, "the server runs "+st.To, time.Now().UTC()
	if err := u.writeState(st); err != nil {
		return st, err
	}
	_ = os.Remove(previous)
	// Recreate itself last, so it is the new program that watches next.
	if _, err := u.System.Run(ctx, nil, "docker", "compose", "-f", project, "up", "-d", "upgrader"); err != nil {
		fmt.Fprintf(u.Out, "recreating the upgrader: %v\n", err)
	}
	return st, nil
}

// up brings the project's services up, the edge first. orphans removes
// the containers of services the project no longer has, as a mesh's.
func (u *DockerUpgrader) up(ctx context.Context, project string, orphans bool) ([]byte, error) {
	args := []string{"compose", "-f", project, "up", "-d"}
	if orphans {
		args = append(args, "--remove-orphans")
	}
	args = append(args, install.UpServices(project)...)
	return u.System.Run(ctx, nil, "docker", args...)
}

// rollback puts the project back, brings the services up again, and
// records the state.
func (u *DockerUpgrader) rollback(ctx context.Context, st State, cause string) (State, error) {
	previous := u.Project + ".previous"
	old, err := os.ReadFile(previous)
	if err == nil {
		if err := config.WriteFile(u.Project, old, 0o600); err != nil {
			st.State, st.Message, st.At = Failed, fmt.Sprintf("%s; and putting the project back failed: %v. The project before is %s", cause, err, previous), time.Now().UTC()
			return st, u.writeState(st)
		}
		// A project of a mesh release takes its mesh back from the edge.
		_, wasMesh := install.EdgeFromMesh(string(old))
		if _, err := u.up(ctx, u.Project, wasMesh); err != nil {
			st.State, st.Message, st.At = Failed, fmt.Sprintf("%s; and rolling back failed: %v. The project before is %s", cause, err, previous), time.Now().UTC()
			return st, u.writeState(st)
		}
	}
	st.State, st.Message, st.At = RolledBack, cause+"; the server runs "+st.From+" again", time.Now().UTC()
	if err := u.writeState(st); err != nil {
		return st, err
	}
	return st, nil
}

func (u *DockerUpgrader) waitHealthy(ctx context.Context, tag string) error {
	ctx, cancel := context.WithTimeout(ctx, u.HealthTimeout)
	defer cancel()
	healthy := u.Healthy
	if healthy == nil {
		healthy = u.defaultHealthy
	}
	var last error
	for {
		if last = healthy(ctx, tag); last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the server did not run %s within %v: %v", tag, u.HealthTimeout, last)
		case <-time.After(u.HealthEvery):
		}
	}
}

// defaultHealthy asks the serve service which program it runs.
func (u *DockerUpgrader) defaultHealthy(ctx context.Context, tag string) error {
	out, err := u.System.Run(ctx, nil, "docker", "compose", "-f", u.Project, "exec", "-T", "serve", "rookery", "version")
	if err != nil {
		return fmt.Errorf("rookery serve does not answer: %w", err)
	}
	if got := strings.TrimSpace(string(out)); !strings.Contains(got, tag) {
		return fmt.Errorf("rookery serve runs %q", got)
	}
	return nil
}

func (u *DockerUpgrader) writeState(st State) error {
	if u.Layout.Dir == "" {
		return nil
	}
	if err := os.MkdirAll(u.Layout.Dir, 0o755); err != nil {
		return err
	}
	return u.Layout.WriteState(st)
}

// currentTag is the rookery image tag the project uses now.
func (u *DockerUpgrader) currentTag() string {
	b, err := os.ReadFile(u.Project)
	if err != nil {
		return ""
	}
	return RookeryImageTag(string(b))
}

// releaseImage is the server image of a tag.
func releaseImage(tag string) string { return install.DockerImageRepo + ":" + tag }

// rookeryImageRE matches a Rookery server image's tag. The machine image is
// a different repository (it has -machine after rookery), so it is not
// matched.
var rookeryImageRE = regexp.MustCompile(regexp.QuoteMeta(install.DockerImageRepo+":") + `[^\s"',]+`)

// RewriteRookeryImage points every Rookery server image in a Compose file
// at tag. The machine image is a different repository, so it is left as
// it is.
func RewriteRookeryImage(compose, tag string) string {
	return rookeryImageRE.ReplaceAllString(compose, install.DockerImageRepo+":"+tag)
}

// RookeryImageTag is the tag of the first Rookery server image in a
// Compose file, "" when there is none.
func RookeryImageTag(compose string) string {
	prefix := install.DockerImageRepo + ":"
	for _, f := range strings.Fields(compose) {
		if i := strings.Index(f, prefix); i >= 0 {
			t := f[i+len(prefix):]
			t = strings.TrimRight(t, `"',`)
			return t
		}
	}
	return ""
}
