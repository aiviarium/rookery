// Package vcsgit is rookery.vcs@1 for git working copies: rookeryd serves
// it as host.<id>.vcs for the checkouts on its host. A repository's
// locator is the absolute path of a working copy's top folder. Every git
// command runs through a Host, which says where a locator may point, as
// which account git runs and how a working copy's files are read.
package vcsgit

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Host is where the provider runs git and reads working copies.
type Host interface {
	// Locate checks a locator and answers the folder it names: an
	// absolute path the caller may reach.
	Locate(locator string) (string, error)
	// Git runs git with args in dir and answers its standard output. A
	// git that fails answers a *GitError.
	Git(ctx context.Context, dir string, args ...string) ([]byte, error)
	// GitInput is Git with stdin as git's standard input.
	GitInput(ctx context.Context, dir string, stdin []byte, args ...string) ([]byte, error)
	// GitLines runs git with args in dir and gives its standard output to
	// fn a line at a time. It stops reading, and kills git, when fn
	// answers false; that stop is not an error. A git that fails before
	// then answers a *GitError.
	GitLines(ctx context.Context, dir string, fn func(line []byte) bool, args ...string) error
	// ReadDir lists a folder of a working copy, by absolute path.
	ReadDir(dir string) ([]Entry, error)
	// ReadFile reads at most limit bytes of a file from off, by absolute
	// path, and answers them with the file's whole size. It never follows
	// a link at the last part.
	ReadFile(path string, off, limit int64) ([]byte, int64, error)
}

// Entry is an entry of a working copy's folder.
type Entry struct {
	Name string
	// Kind is file, folder, link or other, as rookery.vcs@1 names them.
	Kind string
	Size int64
}

// GitError is a git that exited with an error.
type GitError struct {
	Args   []string
	Code   int
	Stderr string
}

func (e *GitError) Error() string {
	return fmt.Sprintf("git %s: %s", strings.Join(e.Args, " "), e.Message())
}

// Message is what git said went wrong, without its prefixes.
func (e *GitError) Message() string {
	for _, l := range strings.Split(e.Stderr, "\n") {
		l = strings.TrimSpace(l)
		for _, p := range []string{"fatal: ", "error: "} {
			if rest, ok := strings.CutPrefix(l, p); ok {
				return rest
			}
		}
	}
	if s := strings.TrimSpace(e.Stderr); s != "" {
		return s
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

// Env is the environment every git the provider runs gets: no prompts for
// credentials, no optional locks that slow down a person's own git, and
// messages in English, which the provider reads.
var Env = map[string]string{"GIT_TERMINAL_PROMPT": "0", "GIT_OPTIONAL_LOCKS": "0", "LC_ALL": "C", "GIT_PAGER": "cat"}

// Run runs a git command built by a Host, stopping it when ctx ends, and
// answers its standard output or a *GitError.
func Run(ctx context.Context, c *exec.Cmd, args []string) ([]byte, error) {
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("running git: %w", err)
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = c.Process.Kill()
		case <-done:
		}
	}()
	err := c.Wait()
	close(done)
	if ctx.Err() != nil {
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), ctx.Err())
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.Bytes(), &GitError{Args: args, Code: ee.ExitCode(), Stderr: errb.String()}
	}
	return out.Bytes(), err
}

// RunLines runs a git command built by a Host, giving its standard output
// to fn a line at a time. It stops reading, and kills git, when fn answers
// false or ctx ends; the kill's own error is ignored, and an early stop is
// not an error. A line may be up to a megabyte.
func RunLines(ctx context.Context, c *exec.Cmd, args []string, fn func(line []byte) bool) error {
	var errb bytes.Buffer
	c.Stderr = &errb
	stdout, err := c.StdoutPipe()
	if err != nil {
		return fmt.Errorf("running git: %w", err)
	}
	if err := c.Start(); err != nil {
		return fmt.Errorf("running git: %w", err)
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = c.Process.Kill()
		case <-done:
		}
	}()
	// A stop after the cap is ours, not git's failure: the kill is expected.
	stopped := false
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		if !fn(sc.Bytes()) {
			stopped = true
			_ = c.Process.Kill()
			break
		}
	}
	scanErr := sc.Err()
	if scanErr != nil && !stopped {
		// The pipe couldn't be read, so let git stop writing to it.
		_ = c.Process.Kill()
	}
	waitErr := c.Wait()
	close(done)
	if stopped {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("git %s: %w", strings.Join(args, " "), ctx.Err())
	}
	if scanErr != nil {
		return scanErr
	}
	var ee *exec.ExitError
	if errors.As(waitErr, &ee) {
		return &GitError{Args: args, Code: ee.ExitCode(), Stderr: errb.String()}
	}
	return waitErr
}

// Local is a Host on this machine as this process's account, inside one
// folder: for tests, and for a rookeryd in single mode.
type Local struct {
	// Root holds every repository the host may serve.
	Root string
	// Timeout bounds each git; zero is a minute.
	Timeout time.Duration
}

func (l Local) Locate(locator string) (string, error) {
	if !strings.HasPrefix(locator, "/") || strings.ContainsRune(locator, 0) {
		return "", fmt.Errorf("%q is not an absolute path: %w", locator, os.ErrInvalid)
	}
	clean := filepath.Clean(locator)
	if !within(clean, filepath.Clean(l.Root)) {
		return "", fmt.Errorf("%s is outside %s: %w", locator, l.Root, os.ErrNotExist)
	}
	return clean, nil
}

func (l Local) Git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return l.GitInput(ctx, dir, nil, args...)
}

func (l Local) GitInput(ctx context.Context, dir string, stdin []byte, args ...string) ([]byte, error) {
	t := l.Timeout
	if t == 0 {
		t = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = os.Environ()
	for k, v := range Env {
		c.Env = append(c.Env, k+"="+v)
	}
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	return Run(ctx, c, args)
}

func (l Local) GitLines(ctx context.Context, dir string, fn func(line []byte) bool, args ...string) error {
	t := l.Timeout
	if t == 0 {
		t = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = os.Environ()
	for k, v := range Env {
		c.Env = append(c.Env, k+"="+v)
	}
	return RunLines(ctx, c, args, fn)
}

func (l Local) ReadDir(dir string) ([]Entry, error) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(es))
	for _, e := range es {
		x := Entry{Name: e.Name(), Kind: "other"}
		switch t := e.Type(); {
		case t.IsDir():
			x.Kind = "folder"
		case t&os.ModeSymlink != 0:
			x.Kind = "link"
		case t.IsRegular():
			x.Kind = "file"
			if fi, err := e.Info(); err == nil {
				x.Size = fi.Size()
			}
		}
		out = append(out, x)
	}
	return out, nil
}

func (l Local) ReadFile(path string, off, limit int64) ([]byte, int64, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, 0, err
	}
	if !fi.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%s is not a file: %w", path, os.ErrInvalid)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	return ReadAt(f, fi.Size(), off, limit)
}

// ReadAt reads at most limit bytes of a file of size from off, for Hosts
// that open files their own way.
func ReadAt(f interface {
	ReadAt([]byte, int64) (int, error)
}, size, off, limit int64) ([]byte, int64, error) {
	if off >= size {
		return []byte{}, size, nil
	}
	buf := make([]byte, min(limit, size-off))
	n, err := f.ReadAt(buf, off)
	if err != nil && n < len(buf) {
		return nil, 0, err
	}
	return buf[:n], size, nil
}

func within(p, dir string) bool {
	dir = strings.TrimSuffix(dir, "/")
	return p == dir || dir == "" || strings.HasPrefix(p, dir+"/")
}
