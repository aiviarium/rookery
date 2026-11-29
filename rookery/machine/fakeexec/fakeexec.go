// Package fakeexec is what the engine fakes share: a machine as a folder
// whose files are pushed into it, and commands that run on this machine
// with the folder's bin directories first on the PATH, unless a hook takes
// them (such as rookery host join, which a test answers in process).
package fakeexec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Hook takes a command before it runs; handled false lets it run.
type Hook func(ctx context.Context, machine string, cmd []string, stdin []byte, stdout, stderr io.Writer) (code int, handled bool)

// Root is a machine's folder.
type Root string

// Path is a path of the machine in its folder.
func (r Root) Path(p string) string { return filepath.Join(string(r), filepath.Clean("/"+p)) }

// Write writes a file into the machine.
func (r Root) Write(p string, mode os.FileMode, data io.Reader) error {
	full := r.Path(p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	b, err := io.ReadAll(data)
	if err != nil {
		return err
	}
	_ = os.Remove(full)
	return os.WriteFile(full, b, mode.Perm())
}

// Run runs a command of the machine.
func (r Root) Run(ctx context.Context, machine string, hook Hook, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(cmd) == 0 {
		return -1, errors.New("no command")
	}
	var in []byte
	if stdin != nil {
		var err error
		if in, err = io.ReadAll(stdin); err != nil {
			return -1, err
		}
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if hook != nil {
		if code, ok := hook(ctx, machine, cmd, in, stdout, stderr); ok {
			return code, nil
		}
	}
	name := cmd[0]
	if strings.HasPrefix(name, "/") {
		if _, err := os.Stat(r.Path(name)); err == nil {
			name = r.Path(name)
		}
	} else if !strings.Contains(name, "/") {
		for _, d := range []string{"/usr/local/bin", "/usr/bin"} {
			if st, err := os.Stat(r.Path(d + "/" + name)); err == nil && !st.IsDir() {
				name = r.Path(d + "/" + name)
				break
			}
		}
	}
	c := exec.CommandContext(ctx, name, cmd[1:]...)
	c.Env = append(os.Environ(), "PATH="+r.Path("/usr/local/bin")+":"+r.Path("/usr/bin")+":"+os.Getenv("PATH"), "ROOKERY_FAKE_ROOT="+string(r))
	c.Dir = string(r)
	c.Stdin = bytes.NewReader(in)
	c.Stdout, c.Stderr = stdout, stderr
	err := c.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &ee):
		return ee.ExitCode(), nil
	case errors.Is(err, exec.ErrNotFound):
		_, _ = io.WriteString(stderr, cmd[0]+": command not found\n")
		return 127, nil
	}
	return -1, err
}
