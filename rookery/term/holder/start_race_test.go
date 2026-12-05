//go:build linux

package holder

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

// A terminal that is still starting is in nobody's reach: a remove for
// its id finds nothing, and a shutdown that comes before it is published
// ends it, instead of waiting for a program that is not there yet or
// leaving it behind.
func TestRemoveAndShutdownDuringStart(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("", "rk-holder-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	s, err := Listen(Options{Dir: dir, KillWait: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.ln.Close() })
	started, release := make(chan *terminal, 1), make(chan struct{})
	s.beforePublish = func(tm *terminal) {
		started <- tm
		<-release
	}
	id := newID()
	result := make(chan error, 1)
	go func() {
		_, err := s.do(&Request{Op: "run", Run: &RunSpec{ID: id, Argv: []string{"/bin/sleep", "300"}, Dir: "/"}})
		result <- err
	}()
	var tm *terminal
	select {
	case tm = <-started:
	case <-time.After(15 * time.Second):
		t.Fatal("the terminal did not start within 15 s")
	}
	tm.mu.Lock()
	cmd := tm.cmd
	tm.mu.Unlock()
	if cmd == nil {
		t.Fatal("the program is not there once the terminal has started")
	}
	pid := cmd.Process.Pid
	if _, err := s.do(&Request{Op: "remove", ID: id}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove of a terminal that is starting: %v", err)
	}
	if _, err := s.do(&Request{Op: "run", Run: &RunSpec{ID: id, Argv: []string{"/bin/true"}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("the id of a terminal that is starting is taken: %v", err)
	}
	shut := make(chan struct{})
	go func() { defer close(shut); s.shutdown() }()
	select {
	case <-shut:
	case <-time.After(15 * time.Second):
		t.Fatal("shutdown did not return within 15 s")
	}
	close(release)
	select {
	case err := <-result:
		if !errors.Is(err, ErrPrecondition) {
			t.Fatalf("run after shutdown: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return within 15 s")
	}
	// run ended the program before it returned, and it is reaped.
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("the program %d outlived the holder: %v", pid, err)
	}
	s.mu.Lock()
	n := len(s.terms) + len(s.starting)
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d terminals are left", n)
	}
}
