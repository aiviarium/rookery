//go:build linux

package supervise

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sh(script string) func() *exec.Cmd {
	return func() *exec.Cmd { return exec.Command("/bin/sh", "-c", script) }
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("not within 10 s: %s", what)
}

// A part that exits starts again, and a restart request stops it and
// starts it at once; the end of the context stops every part
// (rookery.setup.docker.docker_one_process).
func TestPartsStartAgain(t *testing.T) {
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	s := &Supervisor{FirstPause: 10 * time.Millisecond, StopTimeout: time.Second, Parts: []Part{
		{Name: "flaky", Command: sh("echo x >> " + runs + "; sleep 0.05; exit 1")},
		{Name: "steady", Command: sh("exec sleep 60")},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()

	eventually(t, "the flaky part ran three times", func() bool {
		b, _ := os.ReadFile(runs)
		return strings.Count(string(b), "x") >= 3
	})
	eventually(t, "the steady part runs", func() bool { st := s.Status(); return len(st) == 2 && st[1].Running })
	first := s.Status()[1].PID
	if err := s.Restart("steady"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the steady part restarted", func() bool {
		st := s.Status()[1]
		return st.Running && st.PID != first && st.Restarts == 1
	})
	if err := s.Restart("nothing"); !errors.Is(err, ErrNoPart) {
		t.Fatalf("restarting an unknown part: %v", err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
	if st := s.Status()[1]; st.Running {
		t.Fatalf("the steady part runs on: %+v", st)
	}
}

// A part that keeps failing ends Run with its error, so that the container
// stops, and the other parts are stopped.
func TestPartThatKeepsFailing(t *testing.T) {
	s := &Supervisor{FirstPause: time.Millisecond, MaxPause: 5 * time.Millisecond, MaxFailures: 3, StopTimeout: time.Second, Parts: []Part{
		{Name: "broken", Command: sh("exit 3")},
		{Name: "steady", Command: sh("exec sleep 60")},
	}}
	err := s.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "broken failed 3 times") {
		t.Fatalf("Run: %v", err)
	}
	if st := s.Status()[1]; st.Running {
		t.Fatalf("the steady part runs on: %+v", st)
	}
}

// A failed Before counts as a failed start.
func TestBeforeFails(t *testing.T) {
	s := &Supervisor{FirstPause: time.Millisecond, MaxFailures: 2, Parts: []Part{
		{Name: "hub", Command: sh("exit 0"), Before: func(context.Context) error { return errors.New("no config") }},
	}}
	if err := s.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "no config") {
		t.Fatalf("Run: %v", err)
	}
}

// A stopped part is held until it is started, and the control socket
// carries the requests and the states (rookery.setup.docker.docker_upgrade:
// an upgrade stops and restarts parts from another process).
func TestStopStartOverTheSocket(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s.sock")
	s := &Supervisor{FirstPause: 10 * time.Millisecond, StopTimeout: time.Second, Parts: []Part{
		{Name: "serve", Command: sh("exec sleep 60")},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	go func() { _ = s.Serve(ctx, sock) }()
	eventually(t, "the part runs and the socket answers", func() bool {
		st, err := Call(ctx, sock, OpStatus, "")
		return err == nil && len(st) == 1 && st[0].Running
	})
	st, err := Call(ctx, sock, OpStop, "serve")
	if err != nil || st[0].Running || !st[0].Held {
		t.Fatalf("stop: %+v %v", st, err)
	}
	time.Sleep(50 * time.Millisecond)
	if s.Status()[0].Running {
		t.Fatal("a held part started again by itself")
	}
	st, err = Call(ctx, sock, OpStart, "serve")
	if err != nil || !st[0].Running || st[0].Held {
		t.Fatalf("start: %+v %v", st, err)
	}
	pid := st[0].PID
	if st, err = Call(ctx, sock, OpRestart, "serve"); err != nil || !st[0].Running || st[0].PID == pid {
		t.Fatalf("restart: %+v %v", st, err)
	}
	if _, err := Call(ctx, sock, OpRestart, "nothing"); err == nil || !strings.Contains(err.Error(), "no such part") {
		t.Fatalf("an unknown part: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
