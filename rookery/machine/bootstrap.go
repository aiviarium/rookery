package machine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// BinaryPath is where the rookery binary goes in a machine.
const BinaryPath = "/usr/local/bin/rookery"

// ReadyTimeout bounds waiting for a new machine to take commands and for
// its systemd to come up; JoinTimeout bounds rookery host join in it.
const (
	ReadyTimeout = 2 * time.Minute
	JoinTimeout  = 2 * time.Minute
)

// Shell is a machine's engine as bootstrap needs it: commands and files.
type Shell interface {
	Exec(ctx context.Context, cmd []string, stdin []byte, stdout, stderr io.Writer) (int, error)
	Push(ctx context.Context, path string, mode os.FileMode, data []byte) error
}

// Self is the binary a node pushes when Rookery sends none: the program
// it runs as. Tests replace it.
var Self = func() ([]byte, error) {
	p, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// WaitReady waits until the machine takes commands and its systemd has
// booted (running or degraded), within ReadyTimeout.
func WaitReady(ctx context.Context, sh Shell, ev Events) error {
	ctx, cancel := context.WithTimeout(ctx, ReadyTimeout)
	defer cancel()
	ev.Log("info", "waiting for the machine to take commands")
	var last string
	for {
		var out bytes.Buffer
		code, err := sh.Exec(ctx, []string{"systemctl", "is-system-running"}, nil, &out, io.Discard)
		st := strings.TrimSpace(out.String())
		switch {
		case err == nil && (st == "running" || st == "degraded"):
			return nil
		case err == nil && code == 127:
			// No systemd to ask: a machine that only has to run commands.
			return nil
		case err != nil:
			last = err.Error()
		default:
			last = "systemd is " + st
		}
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded && last != "" {
				return Precondition("machine.not_ready", "look at its console log", "the machine was not ready within %v: %s", ReadyTimeout, last)
			}
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Bootstrap pushes the rookery binary into a machine unless it has that
// binary already, and runs rookery host join there with the invite on
// standard input. The invite is never logged.
func Bootstrap(ctx context.Context, sh Shell, r BootstrapRequest, ev Events) error {
	if err := WaitReady(ctx, sh, ev); err != nil {
		return err
	}
	var bin []byte
	var err error
	if r.Binary != nil {
		bin, err = io.ReadAll(io.LimitReader(r.Binary, 512<<20))
	} else {
		bin, err = Self()
	}
	if err != nil {
		return fmt.Errorf("the rookery binary: %w", err)
	}
	sum := sha256.Sum256(bin)
	if len(r.SHA256) > 0 && !bytes.Equal(r.SHA256, sum[:]) {
		return &Error{Code: 15, Reason: "machine.binary", Message: "the rookery binary does not match its SHA-256"}
	}
	var out bytes.Buffer
	if code, err := sh.Exec(ctx, []string{"sha256sum", BinaryPath}, nil, &out, io.Discard); err == nil && code == 0 &&
		strings.HasPrefix(out.String(), hex.EncodeToString(sum[:])) {
		ev.Log("info", "the machine has this rookery binary already")
	} else {
		ev.Log("info", fmt.Sprintf("pushing the rookery binary (%d MiB, sha256 %x)", len(bin)>>20, sum[:6]))
		if err := sh.Push(ctx, BinaryPath, 0o755, bin); err != nil {
			return fmt.Errorf("push the rookery binary: %w", err)
		}
	}
	ev.Progress(1, 2, "rookery host join")
	jctx, cancel := context.WithTimeout(ctx, JoinTimeout)
	defer cancel()
	lw := &logLines{ev: ev}
	cmd := append([]string{BinaryPath, "host", "join", "-"}, r.Join...)
	code, err := sh.Exec(jctx, cmd, []byte(r.Invite+"\n"), lw, lw)
	lw.flush()
	if err != nil {
		return fmt.Errorf("rookery host join: %w", err)
	}
	if code != 0 {
		return Precondition("machine.join_failed", "look at the machine's log above", "rookery host join exited %d: %s", code, lw.last())
	}
	ev.Progress(2, 2, "joined")
	return nil
}

// logLines turns output into log lines.
type logLines struct {
	ev    Events
	buf   []byte
	lines []string
}

func (l *logLines) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		l.line(string(l.buf[:i]))
		l.buf = l.buf[i+1:]
	}
	return len(p), nil
}

func (l *logLines) line(s string) {
	s = strings.TrimRight(s, "\r")
	if s == "" {
		return
	}
	l.ev.Log("info", s)
	l.lines = append(l.lines, s)
	if len(l.lines) > 5 {
		l.lines = l.lines[1:]
	}
}

func (l *logLines) flush() {
	if len(l.buf) > 0 {
		l.line(string(l.buf))
		l.buf = nil
	}
}

func (l *logLines) last() string {
	if len(l.lines) == 0 {
		return "no output"
	}
	return strings.Join(l.lines, "; ")
}

// Tail is the last n lines of a text.
func Tail(text string, n int) []string {
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}
