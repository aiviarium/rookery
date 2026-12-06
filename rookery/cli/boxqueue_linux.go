package cli

// box run: a command that waits for its place in rookeryd's queue for
// heavy commands, then runs as box's child (rookery.host Queue).

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	exitQueueBusy    = 75  // no place before --wait ran out
	exitQueueTimeout = 124 // the command ran past its timeout
	killAfter        = 10 * time.Second
	redialEvery      = 2 * time.Second
)

// queueMsg is an answer of Queue.acquire, or the end of the stream.
type queueMsg struct {
	kind     string
	position uint64
	running  uint64
	limit    uint64
	max      time.Duration
	err      error
}

// queueStream is an open Queue.acquire call, read in the background.
type queueStream struct {
	msgs   chan queueMsg
	cancel context.CancelFunc
	conn   *hostConn
}

func (s *queueStream) close() {
	s.cancel()
	s.conn.n.Close()
}

// acquire asks rookeryd for a place. running says the command runs
// already, after a restart of rookeryd.
func acquireQueue(ctx context.Context, tier string, timeout time.Duration, command string, running bool) (*queueStream, error) {
	h, err := openBox(ctx)
	if err != nil {
		return nil, err
	}
	f := map[string]any{"tier": tier, "timeoutMs": uint64(max(timeout.Milliseconds(), 1)), "command": command, "pid": uint64(os.Getpid())}
	if running {
		f["running"] = true
	}
	in, err := h.t.Struct("QueueRequest", f)
	if err != nil {
		h.n.Close()
		return nil, err
	}
	sctx, cancel := context.WithCancel(ctx)
	cc, err := h.n.Open(sctx, h.facet, "Queue.acquire", in, nil)
	if err != nil {
		cancel()
		h.n.Close()
		return nil, callError("ask for a place", err)
	}
	s := &queueStream{msgs: make(chan queueMsg, 8), cancel: cancel, conn: h}
	go func() {
		for {
			v, err := cc.Recv(sctx)
			if err != nil {
				if !errors.Is(err, io.EOF) {
					err = callError("hold the place", err)
				}
				select {
				case s.msgs <- queueMsg{err: err}:
				case <-sctx.Done():
				}
				return
			}
			f := h.fields("QueueEvent", v)
			m := queueMsg{kind: h.t.EnumName(f["kind"]), position: uintOf(f["position"]), running: uintOf(f["running"]), limit: uintOf(f["limit"]),
				max: time.Duration(uintOf(f["maxTimeoutMs"])) * time.Millisecond}
			select {
			case s.msgs <- m:
			case <-sctx.Done():
				return
			}
		}
	}()
	return s, nil
}

func uintOf(v any) uint64 { u, _ := v.(uint64); return u }

func runBoxRun(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "box run")
	tier := fs.String("tier", "", "the tier to queue in, such as heavy or medium")
	timeout := fs.Duration("timeout", 0, "the longest the command may run (required; the host cuts it to its longest)")
	wait := fs.Duration("wait", -1, "give up after waiting this long for a place (exit 75); default: wait for ever")
	noWait := fs.Bool("no-wait", false, "give up at once when there is no place (exit 75)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return usageError{err}
	}
	argv := fs.Args()
	if len(argv) == 0 {
		return usagef("box run --tier TIER --timeout DURATION [--wait DURATION | --no-wait] -- COMMAND...")
	}
	if *noWait {
		*wait = 0
	}
	command := strings.Join(argv, " ")
	nested, isNested := queuedTier(os.Getenv(queueEnv))
	if !isNested {
		if *tier == "" {
			return usagef("box run needs --tier, such as heavy")
		}
		if *timeout <= 0 {
			return usagef("a queued command needs --timeout, such as 30m")
		}
	}
	r := &boxRun{e: e, argv: argv, command: command, tier: *tier, timeout: *timeout}
	if isNested {
		fmt.Fprintf(e.Stderr, "box: already in a %s place; running without queuing\n", nested)
		r.tier = nested
		return r.supervise(ctx, nil)
	}
	return r.queue(ctx, *wait)
}

type boxRun struct {
	e       *Env
	argv    []string
	command string
	tier    string
	timeout time.Duration
}

// queue waits for the place, then runs the command in it.
func (r *boxRun) queue(ctx context.Context, wait time.Duration) error {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)
	s, err := acquireQueue(ctx, r.tier, r.timeout, r.command, false)
	if err != nil {
		return err
	}
	var giveUp <-chan time.Time
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		giveUp = t.C
	}
	busy := func() error {
		s.close()
		fmt.Fprintf(r.e.Stderr, "box: no %s place after %s; try again later\n", r.tier, durationText(wait))
		return exitCode(exitQueueBusy)
	}
	since := time.Now()
	for {
		select {
		case m := <-s.msgs:
			switch {
			case m.err != nil:
				s.close()
				if errors.Is(m.err, io.EOF) {
					return errors.New("rookeryd ended the call for a place")
				}
				return m.err
			case m.kind == "waiting":
				fmt.Fprintf(r.e.Stderr, "box: waiting for a %s place (%d ahead, %d/%d running) since %s\n", r.tier, m.position, m.running, m.limit, since.Format("15:04:05"))
				if wait == 0 {
					return busy()
				}
			case m.kind == "granted":
				if m.max > 0 && m.max < r.timeout {
					fmt.Fprintf(r.e.Stderr, "box: the host allows %s at most; the timeout is cut to it\n", durationText(m.max))
					r.timeout = m.max
				}
				return r.supervise(ctx, s)
			case m.kind == "expired":
				s.close()
				return r.timedOut()
			}
		case <-giveUp:
			return busy()
		case sig := <-sigs:
			s.close()
			return exitCode(128 + int(sig.(syscall.Signal)))
		case <-ctx.Done():
			s.close()
			return ctx.Err()
		}
	}
}

func (r *boxRun) timedOut() error {
	fmt.Fprintf(r.e.Stderr, "box: %s ran past its %s timeout of %s\n", r.command, r.tier, durationText(r.timeout))
	return exitCode(exitQueueTimeout)
}

// supervise starts the command as box's child in a process group of its
// own, holds the place (s is nil inside a place that is held already),
// and ends with the command's exit status, or 124 when it ran past its
// timeout.
func (r *boxRun) supervise(ctx context.Context, s *queueStream) error {
	cmd := exec.Command(r.argv[0], r.argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = r.e.Stdin, r.e.Stdout, r.e.Stderr
	cmd.Env = append(os.Environ(), queueEnv+"="+r.tier+":"+strconv.Itoa(os.Getpid()))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	if err := cmd.Start(); err != nil {
		if s != nil {
			s.close()
		}
		fmt.Fprintf(r.e.Stderr, "box: %v\n", err)
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return exitCode(127)
		}
		return exitCode(126)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	pgid := cmd.Process.Pid
	deadline := time.Now().Add(r.timeout)
	var limit <-chan time.Time
	if r.timeout > 0 {
		t := time.NewTimer(r.timeout)
		defer t.Stop()
		limit = t.C
	}
	var msgs <-chan queueMsg
	if s != nil {
		msgs = s.msgs
		defer func() { s.close() }()
	}
	var retry <-chan time.Time
	var killAt <-chan time.Time
	over := false
	stop := func() {
		if over {
			return
		}
		over = true
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		killAt = time.After(killAfter)
	}
	for {
		select {
		case err := <-exited:
			if over {
				return r.timedOut()
			}
			return exitStatus(err)
		case m := <-msgs:
			switch {
			case m.err != nil:
				// rookeryd went away; the command runs on, and asks again.
				s.close()
				msgs, retry = nil, time.After(redialEvery)
			case m.kind == "expired":
				stop()
			}
		case <-retry:
			remaining := time.Until(deadline)
			ns, err := acquireQueue(ctx, r.tier, remaining, r.command, true)
			if err != nil {
				retry = time.After(redialEvery)
				continue
			}
			s, msgs, retry = ns, ns.msgs, nil
		case <-limit:
			stop()
		case <-killAt:
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		case sig := <-sigs:
			_ = syscall.Kill(-pgid, sig.(syscall.Signal))
		}
	}
}

// exitStatus passes on how the child ended.
func exitStatus(err error) error {
	if err == nil {
		return nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return exitCode(128 + int(ws.Signal()))
		}
		return exitCode(ee.ExitCode())
	}
	return err
}
