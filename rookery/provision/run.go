package provision

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// HostVarsFile is the file rookeryd writes beside vars.json: where things
// go on this host, which the bundle does not know.
const HostVarsFile = "host.json"

// Invocation is one run of the playbook in an unpacked bundle.
type Invocation struct {
	// Dir is the unpacked bundle.
	Dir   string
	Check bool
	Tags  []string
	// Env is added to the run's environment.
	Env []string
}

// Event is one line of the rookery_events callback: a task that ended,
// or with End the run's totals.
type Event struct {
	Play   string `json:"play,omitempty"`
	Task   string `json:"task,omitempty"`
	Status string `json:"status,omitempty"` // ok, changed, failed, skipped
	Ms     uint64 `json:"ms,omitempty"`
	// Message is what a failed task said.
	Message string `json:"message,omitempty"`
	End     bool   `json:"end,omitempty"`
	OK      bool   `json:"ok,omitempty"`
	Changed uint64 `json:"changed,omitempty"`
	Failed  uint64 `json:"failed,omitempty"`
	Skipped uint64 `json:"skipped,omitempty"`
}

// ParseEvent reads one line of the callback.
func ParseEvent(line []byte) (Event, error) {
	var e Event
	if err := json.Unmarshal(line, &e); err != nil {
		return e, err
	}
	if !e.End {
		switch e.Status {
		case "ok", "changed", "failed", "skipped":
		default:
			return e, fmt.Errorf("a task event with the status %q", e.Status)
		}
	}
	return e, nil
}

// Ansible runs a bundle's playbook. Output is the human log; events get
// one Event per ended task, then the totals. The exit code is
// ansible-playbook's: 0 for success, 2 when a task failed, 4 when the host
// was unreachable, others for errors before the play.
type Ansible interface {
	Run(ctx context.Context, inv Invocation, output io.Writer, events func(Event)) (exit int, err error)
}

// Playbook is the real ansible-playbook.
type Playbook struct {
	// Path is ansible-playbook (default: found on the PATH).
	Path string
}

// Args are the arguments of an apply: local, on localhost only, with the
// bundle's variables and the host's.
func Args(inv Invocation) []string {
	args := []string{"-c", "local", "-i", "localhost,", "-e", "@" + VarsFile, "-e", "@" + HostVarsFile}
	if inv.Check {
		args = append(args, "--check", "--diff")
	}
	if len(inv.Tags) > 0 {
		args = append(args, "--tags", strings.Join(inv.Tags, ","))
	}
	return append(args, PlaybookFile)
}

// Find returns ansible-playbook's path.
func (p Playbook) Find() (string, error) {
	if p.Path != "" {
		return p.Path, nil
	}
	for _, c := range []string{"ansible-playbook", "/usr/bin/ansible-playbook", "/usr/local/bin/ansible-playbook"} {
		if path, err := exec.LookPath(c); err == nil {
			return path, nil
		}
	}
	return "", errors.New("ansible-playbook is not installed")
}

// Run implements Ansible.
func (p Playbook) Run(ctx context.Context, inv Invocation, output io.Writer, events func(Event)) (int, error) {
	bin, err := p.Find()
	if err != nil {
		return -1, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return -1, err
	}
	cmd := exec.CommandContext(ctx, bin, Args(inv)...)
	cmd.Dir = inv.Dir
	cmd.Stdout, cmd.Stderr = output, output
	cmd.ExtraFiles = []*os.File{w}
	cmd.Env = append(os.Environ(), "ROOKERY_EVENTS_FD=3", "ANSIBLE_CONFIG="+filepath.Join(inv.Dir, "ansible.cfg"),
		"ANSIBLE_FORCE_COLOR=0", "ANSIBLE_NOCOLOR=1", "PYTHONUNBUFFERED=1", "ANSIBLE_LOCAL_TEMP="+filepath.Join(inv.Dir, ".ansible-tmp"),
		"ANSIBLE_HOME="+filepath.Join(inv.Dir, ".ansible"))
	cmd.Env = append(cmd.Env, inv.Env...)
	// Cancelling stops the whole run, its modules too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Start(); err != nil {
		r.Close()
		w.Close()
		return -1, err
	}
	w.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ReadEvents(r, events)
	}()
	err = cmd.Wait()
	r.Close()
	<-done
	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}

// ReadEvents reads the callback's lines until r ends; lines it cannot
// read are skipped.
func ReadEvents(r io.Reader, events func(Event)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if e, err := ParseEvent(sc.Bytes()); err == nil {
			events(e)
		}
	}
}

// Applied is what an apply that succeeded records on the host
// (rookery_applied_file), as the role's applied.yml writes it.
type Applied struct {
	Revision uint64   `json:"revision"`
	SHA256   string   `json:"sha256"`
	Type     string   `json:"type"`
	Features []string `json:"features"`
	Offers   []Offer  `json:"offers"`
	Units    []string `json:"units"`
}

// Offer is what a node's feature offers once applied: provisioner types
// of its plugin, with the settings they are reached with.
type Offer struct {
	Feature      string         `json:"feature"`
	Provisioners []string       `json:"provisioners"`
	Settings     map[string]any `json:"settings,omitempty"`
	Aliases      map[string]any `json:"aliases,omitempty"`
	Fingerprint  string         `json:"fingerprint,omitempty"`
}

// ReadApplied reads the record; nil without one.
func ReadApplied(path string) (*Applied, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var a Applied
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &a, nil
}
