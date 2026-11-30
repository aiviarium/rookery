// Package dockerhost runs Rookery's services on a host's Docker engine,
// for rookeryd's Docker service: each service is a Compose project in a
// folder of its own, run with docker compose, and volumes are the
// engine's, labelled as Rookery's. Everything goes through the docker
// command (Runner), so tests use a fake of it (dockerfake).
package dockerhost

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Dir is where a host keeps its services' projects.
const Dir = "/var/lib/rookery/services"

// Files of a project's folder.
const (
	ComposeFile = "compose.yaml"
	SecretsFile = "secrets.env"
	MetaFile    = "meta.json"
	FilesDir    = "files"
)

// Labels.
const (
	ServiceLabel        = "rookery.service"
	VolumeLabel         = "rookery.volume"
	composeProjectLabel = "com.docker.compose.project"
	composeServiceLabel = "com.docker.compose.service"
)

// Errors, wrapped; test with errors.Is.
var (
	ErrInvalid     = errors.New("invalid")
	ErrNotFound    = errors.New("not found")
	ErrExists      = errors.New("exists")
	ErrInUse       = errors.New("in use")
	ErrUnavailable = errors.New("unavailable")
	ErrFailed      = errors.New("failed")
)

// Cmd is a docker command: its arguments after docker, the folder it runs
// in, and variables for its environment besides PATH and HOME.
type Cmd struct {
	Dir  string
	Args []string
	Env  []string
}

// Runner runs docker. stdout and stderr get its output as it comes. A
// docker that cannot run at all is an error; one that ran answers its
// exit code.
type Runner interface {
	Run(ctx context.Context, c Cmd, stdout, stderr io.Writer) (int, error)
}

// ExecRunner runs the docker program.
type ExecRunner struct {
	// Program is docker's path; docker on PATH by default.
	Program string
}

// Run runs docker with a small environment: PATH, HOME and c.Env.
func (r ExecRunner) Run(ctx context.Context, c Cmd, stdout, stderr io.Writer) (int, error) {
	prog := r.Program
	if prog == "" {
		prog = "docker"
	}
	cmd := exec.CommandContext(ctx, prog, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = append([]string{"PATH=" + envOr("PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"), "HOME=" + envOr("HOME", "/root")}, c.Env...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ctx.Err() == nil {
		return ee.ExitCode(), nil
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return -1, fmt.Errorf("%w: docker is not installed; apply docker/engine to the host", ErrUnavailable)
		}
		return -1, err
	}
	return 0, nil
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// Engine is a host's services and volumes.
type Engine struct {
	// Dir holds the projects; Dir by default.
	Dir    string
	Runner Runner
	// Chown gives a volume's folder its owner; os.Chown by default.
	Chown func(path string, uid, gid int) error
	Now   func() time.Time
	// Timeout bounds the commands that do not stream; 2 minutes by
	// default.
	Timeout time.Duration

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func (e *Engine) dir() string {
	if e.Dir == "" {
		return Dir
	}
	return e.Dir
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) timeout() time.Duration {
	if e.Timeout > 0 {
		return e.Timeout
	}
	return 2 * time.Minute
}

// lock holds a project while it changes.
func (e *Engine) lock(project string) func() {
	e.mu.Lock()
	if e.locks == nil {
		e.locks = map[string]*sync.Mutex{}
	}
	l, ok := e.locks[project]
	if !ok {
		l = &sync.Mutex{}
		e.locks[project] = l
	}
	e.mu.Unlock()
	l.Lock()
	return l.Unlock
}

var projectRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// CheckProject checks a project's name: a service id in hex.
func CheckProject(p string) error {
	if !projectRe.MatchString(p) {
		return fmt.Errorf("%w: a project is a service id, 32 hex digits", ErrInvalid)
	}
	return nil
}

// ComposeProject is a project's name for docker compose.
func ComposeProject(p string) string { return "rookery-" + p }

// Log receives the lines of a command's output: stdout as info, stderr
// as what docker compose writes there, its progress.
type Log func(stderr bool, line string)

// lines turns a Log into writers.
func lines(l Log) (stdout, stderr *lineWriter) {
	if l == nil {
		l = func(bool, string) {}
	}
	return &lineWriter{f: func(s string) { l(false, s) }}, &lineWriter{f: func(s string) { l(true, s) }}
}

type lineWriter struct {
	mu  sync.Mutex
	buf []byte
	f   func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexAny(w.buf, "\n\r")
		if i < 0 {
			break
		}
		if s := strings.TrimRight(string(w.buf[:i]), " "); s != "" {
			w.f(s)
		}
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s := strings.TrimSpace(string(w.buf)); s != "" {
		w.f(s)
	}
	w.buf = nil
}

// run runs a command to its end and answers its stdout; a failure says
// what it wrote on stderr.
func (e *Engine) run(ctx context.Context, c Cmd) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, e.timeout())
	defer cancel()
	var out, errb bytes.Buffer
	code, err := e.Runner.Run(ctx, c, &out, &errb)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: docker %s did not end in %s", ErrUnavailable, strings.Join(c.Args[:min(2, len(c.Args))], " "), e.timeout())
		}
		return nil, err
	}
	if code != 0 {
		return out.Bytes(), commandError(c.Args, code, errb.String())
	}
	return out.Bytes(), nil
}

// commandError says how a docker command failed.
func commandError(args []string, code int, stderr string) error {
	msg := strings.TrimSpace(stderr)
	if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
		msg = strings.TrimSpace(msg[i+1:])
	}
	if msg == "" {
		msg = "exit status " + strconv.Itoa(code)
	}
	low := strings.ToLower(msg)
	what := "docker " + strings.Join(args[:min(2, len(args))], " ")
	switch {
	case strings.Contains(low, "no such volume") || strings.Contains(low, "no such container"):
		return fmt.Errorf("%w: %s", ErrNotFound, msg)
	case strings.Contains(low, "volume is in use"):
		return fmt.Errorf("%w: %s", ErrInUse, msg)
	case strings.Contains(low, "cannot connect to the docker daemon") || strings.Contains(low, "is the docker daemon running"):
		return fmt.Errorf("%w: the Docker engine does not answer: %s", ErrUnavailable, msg)
	}
	return fmt.Errorf("%w: %s: %s", ErrFailed, what, msg)
}

// stream runs a command, its output going to log line by line.
func (e *Engine) stream(ctx context.Context, c Cmd, log Log) error {
	var tail strings.Builder
	keep := func(stderr bool, s string) {
		if stderr {
			tail.Reset()
			tail.WriteString(s)
		}
		if log != nil {
			log(stderr, s)
		}
	}
	o, er := lines(keep)
	code, err := e.Runner.Run(ctx, c, o, er)
	o.flush()
	er.flush()
	if err != nil {
		return err
	}
	if code != 0 {
		return commandError(c.Args, code, tail.String())
	}
	return nil
}

// ---- Projects

// File is a file of a project's folder.
type File struct {
	Path    string
	Content []byte
	Mode    os.FileMode
}

// Deploy is a project to write and bring up.
type Deploy struct {
	Project  string
	Compose  string
	Env      map[string]string
	Files    []File
	Pull     bool
	Name     string
	Revision uint64
}

// Meta is what a project's folder records of its deploy.
type Meta struct {
	Name       string    `json:"name,omitempty"`
	Revision   uint64    `json:"revision,omitempty"`
	DeployedAt time.Time `json:"deployedAt"`
	SHA256     string    `json:"sha256"`
}

func (e *Engine) projectDir(p string) string { return filepath.Join(e.dir(), p) }

// checkFile checks a file's path in a project's folder.
func checkFile(p string) error {
	c := filepath.Clean(p)
	if p == "" || filepath.IsAbs(p) || c != p || c == "." || strings.HasPrefix(c, "..") {
		return fmt.Errorf("%w: %q is not a path inside the project's folder", ErrInvalid, p)
	}
	switch c {
	case ComposeFile, SecretsFile, MetaFile:
		return fmt.Errorf("%w: %s is the project's own", ErrInvalid, c)
	}
	return nil
}

var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Deploy writes a project's folder and brings it up.
func (e *Engine) Deploy(ctx context.Context, d Deploy, log Log) error {
	if err := CheckProject(d.Project); err != nil {
		return err
	}
	if strings.TrimSpace(d.Compose) == "" {
		return fmt.Errorf("%w: the Compose file is empty", ErrInvalid)
	}
	for k := range d.Env {
		if !envNameRe.MatchString(k) {
			return fmt.Errorf("%w: %q is not a variable's name", ErrInvalid, k)
		}
	}
	keep := map[string]bool{}
	for _, f := range d.Files {
		if err := checkFile(f.Path); err != nil {
			return err
		}
		keep[f.Path] = true
	}
	defer e.lock(d.Project)()
	dir := e.projectDir(d.Project)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, SecretsFile), encodeEnv(d.Env), 0o600); err != nil {
		return err
	}
	for _, f := range d.Files {
		p := filepath.Join(dir, f.Path)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		mode := f.Mode
		if mode == 0 {
			mode = 0o600
		}
		if err := writeFile(p, f.Content, mode); err != nil {
			return err
		}
	}
	if err := prune(dir, keep); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, ComposeFile), []byte(d.Compose), 0o600); err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(d.Compose))
	meta, _ := json.Marshal(Meta{Name: d.Name, Revision: d.Revision, DeployedAt: e.now().UTC(), SHA256: hex.EncodeToString(sum[:])})
	if err := writeFile(filepath.Join(dir, MetaFile), meta, 0o600); err != nil {
		return err
	}
	env := envList(d.Env)
	if d.Pull {
		if err := e.stream(ctx, e.compose(d.Project, env, "pull"), log); err != nil {
			return err
		}
	}
	return e.stream(ctx, e.compose(d.Project, env, "up", "-d", "--remove-orphans"), log)
}

// compose is a docker compose command on a project with its file.
func (e *Engine) compose(p string, env []string, args ...string) Cmd {
	dir := e.projectDir(p)
	all := []string{"compose", "-p", ComposeProject(p)}
	if _, err := os.Stat(filepath.Join(dir, ComposeFile)); err == nil {
		all = append(all, "-f", filepath.Join(dir, ComposeFile))
	} else {
		dir = ""
	}
	return Cmd{Dir: dir, Args: append(all, args...), Env: env}
}

// prune removes the files of a project's files folder it no longer has.
func prune(dir string, keep map[string]bool) error {
	root := filepath.Join(dir, FilesDir)
	err := filepath.WalkDir(root, func(p string, de os.DirEntry, err error) error {
		if err != nil || de.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if !keep[rel] {
			return os.Remove(p)
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func writeFile(p string, b []byte, mode os.FileMode) error {
	tmp := p + ".new"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// encodeEnv writes variables as NAME="value" lines, Go-quoted. Only
// rookeryd reads the file back.
func encodeEnv(env map[string]string) []byte {
	var b bytes.Buffer
	for _, k := range sortedKeys(env) {
		fmt.Fprintf(&b, "%s=%s\n", k, strconv.Quote(env[k]))
	}
	return b.Bytes()
}

func decodeEnv(b []byte) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		if s, err := strconv.Unquote(v); err == nil {
			out[k] = s
		}
	}
	return out
}

func envList(env map[string]string) []string {
	out := []string{}
	for _, k := range sortedKeys(env) {
		out = append(out, k+"="+env[k])
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// secrets are a project's variables, from its folder.
func (e *Engine) secrets(p string) []string {
	b, err := os.ReadFile(filepath.Join(e.projectDir(p), SecretsFile))
	if err != nil {
		return nil
	}
	return envList(decodeEnv(b))
}

// Verbs of Act.
const (
	Start   = "start"
	Stop    = "stop"
	Restart = "restart"
	Down    = "down"
)

// Act starts, stops, restarts or takes down a project. Down removes its
// folder too.
func (e *Engine) Act(ctx context.Context, p, verb string, removeVolumes bool, log Log) error {
	if err := CheckProject(p); err != nil {
		return err
	}
	defer e.lock(p)()
	dir := e.projectDir(p)
	_, statErr := os.Stat(dir)
	env := e.secrets(p)
	switch verb {
	case Start, Stop, Restart:
		if statErr != nil {
			return fmt.Errorf("%w: service %s is not deployed on this host", ErrNotFound, p)
		}
		return e.stream(ctx, e.compose(p, env, verb), log)
	case Down:
		args := []string{"down", "--remove-orphans"}
		if removeVolumes {
			args = append(args, "--volumes")
		}
		if err := e.stream(ctx, e.compose(p, env, args...), log); err != nil {
			return err
		}
		return os.RemoveAll(dir)
	}
	return fmt.Errorf("%w: %q is not start, stop, restart or down", ErrInvalid, verb)
}

// Container is a container as docker ps shows it.
type Container struct {
	Name     string
	ID       string
	Service  string
	Project  string
	State    string
	Health   string
	Status   string
	Image    string
	ExitCode *int
	Ports    []Port
	Mounts   []string
	Labels   map[string]string
}

// Port is a published port.
type Port struct {
	Container uint64
	Host      uint64
	Protocol  string
	Address   string
}

// Project is a project on the host.
type Project struct {
	Project    string
	Deployed   bool
	Meta       *Meta
	Containers []Container
}

// psLine is a line of docker ps --format '{{json .}}'.
type psLine struct {
	ID     string `json:"ID"`
	Names  string `json:"Names"`
	Image  string `json:"Image"`
	State  string `json:"State"`
	Status string `json:"Status"`
	Ports  string `json:"Ports"`
	Labels string `json:"Labels"`
	Mounts string `json:"Mounts"`
}

// containers lists containers, stopped ones too, with these filters.
func (e *Engine) containers(ctx context.Context, filters ...string) ([]Container, error) {
	args := []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"}
	for _, f := range filters {
		args = append(args, "--filter", f)
	}
	out, err := e.run(ctx, Cmd{Args: args})
	if err != nil {
		return nil, err
	}
	var cs []Container
	for _, l := range bytes.Split(out, []byte("\n")) {
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		var p psLine
		if err := json.Unmarshal(l, &p); err != nil {
			return nil, fmt.Errorf("docker ps: %w", err)
		}
		cs = append(cs, p.container())
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].Name < cs[j].Name })
	return cs, nil
}

var exitedRe = regexp.MustCompile(`^Exited \((-?\d+)\)`)

func (p psLine) container() Container {
	c := Container{Name: p.Names, ID: p.ID, Image: p.Image, State: strings.ToLower(p.State), Status: p.Status, Health: "none",
		Labels: parseLabels(p.Labels)}
	c.Project = c.Labels[composeProjectLabel]
	c.Service = c.Labels[composeServiceLabel]
	switch {
	case strings.Contains(p.Status, "(healthy)"):
		c.Health = "healthy"
	case strings.Contains(p.Status, "(unhealthy)"):
		c.Health = "unhealthy"
	case strings.Contains(p.Status, "(health: starting)"):
		c.Health = "starting"
	}
	if m := exitedRe.FindStringSubmatch(p.Status); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			c.ExitCode = &n
		}
	}
	for _, m := range strings.Split(p.Mounts, ",") {
		if m = strings.TrimSpace(m); m != "" {
			c.Mounts = append(c.Mounts, m)
		}
	}
	c.Ports = parsePorts(p.Ports)
	return c
}

// parseLabels reads docker ps's k=v,k=v. A value with a comma is cut at
// it; Rookery's own labels have none.
func parseLabels(s string) map[string]string {
	out := map[string]string{}
	for _, kv := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	return out
}

// parsePorts reads docker ps's ports, such as 0.0.0.0:8080->80/tcp,
// [::]:8080->80/tcp, 80/tcp. A port published on two addresses of a
// family shows once per address.
func parsePorts(s string) []Port {
	var out []Port
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var p Port
		pub, ctr, mapped := strings.Cut(part, "->")
		if !mapped {
			ctr, pub = part, ""
		}
		num, proto, _ := strings.Cut(ctr, "/")
		p.Protocol = orDefault(proto, "tcp")
		if lo, _, _ := strings.Cut(num, "-"); lo != "" {
			p.Container, _ = strconv.ParseUint(lo, 10, 16)
		}
		if pub != "" {
			i := strings.LastIndexByte(pub, ':')
			if i >= 0 {
				p.Address = strings.Trim(pub[:i], "[]")
				lo, _, _ := strings.Cut(pub[i+1:], "-")
				p.Host, _ = strconv.ParseUint(lo, 10, 16)
			}
		}
		out = append(out, p)
	}
	return out
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (e *Engine) readMeta(p string) (*Meta, bool) {
	b, err := os.ReadFile(filepath.Join(e.projectDir(p), MetaFile))
	if err != nil {
		_, serr := os.Stat(filepath.Join(e.projectDir(p), ComposeFile))
		return nil, serr == nil
	}
	var m Meta
	if json.Unmarshal(b, &m) != nil {
		return nil, true
	}
	return &m, true
}

// Status is a project's containers.
func (e *Engine) Status(ctx context.Context, p string) (Project, error) {
	if err := CheckProject(p); err != nil {
		return Project{}, err
	}
	cs, err := e.containers(ctx, "label="+composeProjectLabel+"="+ComposeProject(p))
	if err != nil {
		return Project{}, err
	}
	meta, deployed := e.readMeta(p)
	return Project{Project: p, Deployed: deployed, Meta: meta, Containers: cs}, nil
}

// Projects are every project with a folder or containers on the host.
func (e *Engine) Projects(ctx context.Context) ([]Project, error) {
	cs, err := e.containers(ctx, "label="+composeProjectLabel)
	if err != nil {
		return nil, err
	}
	by := map[string]*Project{}
	get := func(p string) *Project {
		if by[p] == nil {
			by[p] = &Project{Project: p}
		}
		return by[p]
	}
	for _, c := range cs {
		if p, ok := strings.CutPrefix(c.Project, "rookery-"); ok && CheckProject(p) == nil {
			x := get(p)
			x.Containers = append(x.Containers, c)
		}
	}
	des, err := os.ReadDir(e.dir())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, de := range des {
		if de.IsDir() && CheckProject(de.Name()) == nil {
			get(de.Name())
		}
	}
	var out []Project
	for _, k := range sortedKeys(by) {
		x := by[k]
		x.Meta, x.Deployed = e.readMeta(k)
		out = append(out, *x)
	}
	return out, nil
}

// Logs streams a project's container logs, each line with its container.
func (e *Engine) Logs(ctx context.Context, p string, tail int, follow bool, service string, line func(container, text string)) error {
	if err := CheckProject(p); err != nil {
		return err
	}
	if _, err := os.Stat(e.projectDir(p)); err != nil {
		return fmt.Errorf("%w: service %s is not deployed on this host", ErrNotFound, p)
	}
	if tail <= 0 {
		tail = 100
	}
	args := []string{"logs", "--no-color", "--tail", strconv.Itoa(tail)}
	if follow {
		args = append(args, "--follow")
	}
	if service != "" {
		args = append(args, service)
	}
	split := func(_ bool, s string) {
		name, text, ok := strings.Cut(s, " | ")
		if !ok {
			line("", s)
			return
		}
		line(strings.TrimSpace(name), text)
	}
	err := e.stream(ctx, e.compose(p, e.secrets(p), args...), split)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// ---- Volumes

// Volume is a volume of the engine.
type Volume struct {
	Name       string
	Driver     string
	Labels     map[string]string
	Mountpoint string
	CreatedAt  *time.Time
	SizeBytes  *uint64
	Containers []string
	Projects   []string
}

// Rookery's reports whether Rookery made the volume.
func (v Volume) Rookery() bool { return v.Labels[VolumeLabel] != "" }

type inspected struct {
	Name       string            `json:"Name"`
	Driver     string            `json:"Driver"`
	Labels     map[string]string `json:"Labels"`
	Mountpoint string            `json:"Mountpoint"`
	CreatedAt  string            `json:"CreatedAt"`
}

var volumeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func checkVolume(n string) error {
	if !volumeRe.MatchString(n) {
		return fmt.Errorf("%w: a volume's name is letters, digits, _, . and -, starting with a letter or digit", ErrInvalid)
	}
	return nil
}

// inspect reads volumes by name.
func (e *Engine) inspect(ctx context.Context, names []string) ([]Volume, error) {
	if len(names) == 0 {
		return nil, nil
	}
	out, err := e.run(ctx, Cmd{Args: append([]string{"volume", "inspect"}, names...)})
	if err != nil {
		return nil, err
	}
	var vs []inspected
	if err := json.Unmarshal(out, &vs); err != nil {
		return nil, fmt.Errorf("docker volume inspect: %w", err)
	}
	res := make([]Volume, 0, len(vs))
	for _, v := range vs {
		x := Volume{Name: v.Name, Driver: v.Driver, Labels: v.Labels, Mountpoint: v.Mountpoint}
		if x.Labels == nil {
			x.Labels = map[string]string{}
		}
		if t, err := time.Parse(time.RFC3339, v.CreatedAt); err == nil {
			t = t.UTC()
			x.CreatedAt = &t
		}
		res = append(res, x)
	}
	return res, nil
}

// users fills in which containers mount each volume.
func (e *Engine) users(ctx context.Context, vs []Volume) error {
	cs, err := e.containers(ctx)
	if err != nil {
		return err
	}
	for i := range vs {
		vs[i].Containers, vs[i].Projects = []string{}, []string{}
		for _, c := range cs {
			for _, m := range c.Mounts {
				if m == vs[i].Name {
					vs[i].Containers = append(vs[i].Containers, c.Name)
					if s := c.Labels[ServiceLabel]; s != "" && !contains(vs[i].Projects, s) {
						vs[i].Projects = append(vs[i].Projects, s)
					}
				}
			}
		}
	}
	return nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// sizes measures volumes with docker system df -v, whose table of local
// volumes has a name, a count of links and a size such as 1.2MB.
func (e *Engine) sizes(ctx context.Context, vs []Volume) error {
	out, err := e.run(ctx, Cmd{Args: []string{"system", "df", "-v"}})
	if err != nil {
		return err
	}
	size := map[string]uint64{}
	in := false
	for _, l := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(l, "Local Volumes space usage"):
			in = true
			continue
		case !in:
			continue
		case strings.TrimSpace(l) == "":
			if len(size) > 0 {
				in = false
			}
			continue
		}
		f := strings.Fields(l)
		if len(f) < 3 || f[0] == "VOLUME" {
			continue
		}
		if n, ok := ParseSize(f[len(f)-1]); ok {
			size[f[0]] = n
		}
	}
	for i := range vs {
		if n, ok := size[vs[i].Name]; ok {
			vs[i].SizeBytes = &n
		}
	}
	return nil
}

var sizeRe = regexp.MustCompile(`^([0-9.]+)([kKMGTP]?i?B)$`)

// ParseSize reads a size as Docker prints it: 0B, 12.5kB, 1.2MB, 3GB.
func ParseSize(s string) (uint64, bool) {
	m := sizeRe.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	f, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	mult := map[string]float64{"B": 1, "kB": 1e3, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12, "PB": 1e15,
		"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40}[m[2]]
	if mult == 0 {
		return 0, false
	}
	return uint64(f * mult), true
}

// Volumes lists the engine's volumes: Rookery's, or all.
func (e *Engine) Volumes(ctx context.Context, all, sizes bool) ([]Volume, error) {
	args := []string{"volume", "ls", "-q"}
	if !all {
		args = append(args, "--filter", "label="+VolumeLabel)
	}
	out, err := e.run(ctx, Cmd{Args: args})
	if err != nil {
		return nil, err
	}
	names := strings.Fields(string(out))
	sort.Strings(names)
	vs, err := e.inspect(ctx, names)
	if err != nil {
		return nil, err
	}
	if err := e.users(ctx, vs); err != nil {
		return nil, err
	}
	if sizes {
		if err := e.sizes(ctx, vs); err != nil {
			return nil, err
		}
	}
	sort.Slice(vs, func(i, j int) bool { return vs[i].Name < vs[j].Name })
	return vs, nil
}

// Volume is one volume, measured.
func (e *Engine) Volume(ctx context.Context, name string) (Volume, error) {
	if err := checkVolume(name); err != nil {
		return Volume{}, err
	}
	vs, err := e.inspect(ctx, []string{name})
	if err != nil {
		return Volume{}, err
	}
	if len(vs) != 1 {
		return Volume{}, fmt.Errorf("%w: no volume %s", ErrNotFound, name)
	}
	if err := e.users(ctx, vs); err != nil {
		return Volume{}, err
	}
	if err := e.sizes(ctx, vs); err != nil {
		return Volume{}, err
	}
	return vs[0], nil
}

// CreateVolume makes a local volume labelled as Rookery's, then gives its
// folder its owner, uid:gid, when there is one.
func (e *Engine) CreateVolume(ctx context.Context, name string, labels map[string]string, owner string) (Volume, error) {
	if err := checkVolume(name); err != nil {
		return Volume{}, err
	}
	uid, gid := -1, -1
	if owner != "" {
		u, g, ok := strings.Cut(owner, ":")
		var err1, err2 error
		uid, err1 = strconv.Atoi(u)
		gid, err2 = strconv.Atoi(g)
		if !ok || err1 != nil || err2 != nil || uid < 0 || gid < 0 {
			return Volume{}, fmt.Errorf("%w: an owner is uid:gid, such as 1000:1000", ErrInvalid)
		}
	}
	if _, err := e.inspect(ctx, []string{name}); err == nil {
		return Volume{}, fmt.Errorf("%w: a volume %s is there", ErrExists, name)
	} else if !errors.Is(err, ErrNotFound) {
		return Volume{}, err
	}
	args := []string{"volume", "create", "--driver", "local", "--label", VolumeLabel + "=" + name}
	for _, k := range sortedKeys(labels) {
		if k == VolumeLabel {
			continue
		}
		args = append(args, "--label", k+"="+labels[k])
	}
	if _, err := e.run(ctx, Cmd{Args: append(args, name)}); err != nil {
		return Volume{}, err
	}
	vs, err := e.inspect(ctx, []string{name})
	if err != nil {
		return Volume{}, err
	}
	if len(vs) != 1 {
		return Volume{}, fmt.Errorf("%w: docker made no volume %s", ErrFailed, name)
	}
	v := vs[0]
	if uid >= 0 {
		chown := e.Chown
		if chown == nil {
			chown = os.Chown
		}
		if v.Mountpoint == "" {
			return v, fmt.Errorf("%w: volume %s has no folder to give to %s", ErrFailed, name, owner)
		}
		if err := chown(v.Mountpoint, uid, gid); err != nil {
			return v, fmt.Errorf("%w: giving volume %s to %s: %v", ErrFailed, name, owner, err)
		}
	}
	v.Containers, v.Projects = []string{}, []string{}
	return v, nil
}

// RemoveVolume removes a volume nothing mounts.
func (e *Engine) RemoveVolume(ctx context.Context, name string) error {
	if err := checkVolume(name); err != nil {
		return err
	}
	vs, err := e.inspect(ctx, []string{name})
	if err != nil {
		return err
	}
	if err := e.users(ctx, vs); err != nil {
		return err
	}
	if len(vs) == 1 && len(vs[0].Containers) > 0 {
		return fmt.Errorf("%w: volume %s is mounted by %s", ErrInUse, name, strings.Join(vs[0].Containers, ", "))
	}
	_, err = e.run(ctx, Cmd{Args: []string{"volume", "rm", name}})
	return err
}
