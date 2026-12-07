package install

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// CommandTimeout bounds one command; every wait in the install is at most
// two minutes and fails with what it waited for.
const CommandTimeout = 2 * time.Minute

// System runs commands. Tests replace it.
type System interface {
	// Run runs a command with stdin and returns its standard output; the
	// error carries the end of its standard error.
	Run(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error)
}

// Exec runs commands for real.
type Exec struct{}

// Run implements System.
func (Exec) Run(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, CommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C")
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		return out, fmt.Errorf("%s %s did not finish within %v", name, strings.Join(args, " "), CommandTimeout)
	}
	if err != nil {
		msg := tail(stderr.Bytes())
		if msg == "" {
			msg = tail(out)
		}
		return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
	}
	return out, nil
}

// Stream implements Streamer: it runs a command with a longer timeout and
// copies its standard output to out as it comes.
func (Exec) Stream(ctx context.Context, stdin io.Reader, out io.Writer, timeout time.Duration, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C")
	cmd.WaitDelay = 5 * time.Second
	if out == nil {
		out = io.Discard
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = io.MultiWriter(out, &stdout)
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("%s %s did not finish within %v", name, strings.Join(args, " "), timeout)
	}
	if err != nil {
		msg := tail(stderr.Bytes())
		if msg == "" {
			msg = tail(stdout.Bytes())
		}
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
	}
	return nil
}

func tail(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 800 {
		s = "…" + s[len(s)-800:]
	}
	return s
}

func (i *Installer) run(ctx context.Context, name string, args ...string) (string, error) {
	out, err := i.sys.Run(ctx, nil, name, args...)
	return strings.TrimSpace(string(out)), err
}

// poll calls cond every interval until it returns nil or limit passes;
// the error says what was waited for and the last failure.
func poll(ctx context.Context, what string, limit, interval time.Duration, cond func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var last error
	for {
		if last = cond(ctx); last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s: not within %v (%v)", what, limit, last)
		case <-time.After(interval):
		}
	}
}
