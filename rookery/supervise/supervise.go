// Package supervise runs a Docker install's parts in one container: the
// first process starts each part as a child, starts one that exits again
// after a pause that grows with each failure in a row, stops, starts and
// restarts one on request, and stops them all when its context ends
// (rookery.setup.docker.docker_one_process).
package supervise

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

// Part is one program the supervisor keeps running.
type Part struct {
	Name string
	// Command makes the part's command; it is asked again at each start,
	// so that a start after an upgrade runs the new program.
	Command func() *exec.Cmd
	// Before runs before each start, such as writing the hub's config; an
	// error counts as a failed start.
	Before func(ctx context.Context) error
}

// State is a part as Status reports it.
type State struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	// Held is a part stopped on request, which starts again only when
	// asked to.
	Held     bool `json:"held,omitempty"`
	PID      int  `json:"pid,omitempty"`
	Restarts int  `json:"restarts"`
	// Since is when the part last started.
	Since time.Time `json:"since,omitzero"`
	// LastError is why the part last stopped, "" when it never did.
	LastError string `json:"lastError,omitempty"`
}

// The requests a part takes.
const (
	OpStart   = "start"
	OpStop    = "stop"
	OpRestart = "restart"
)

// request is one Ask, answered on done once it is carried out.
type request struct {
	op   string
	done chan error
}

func (r *request) answer(err error) {
	if r != nil {
		r.done <- err
	}
}

// Supervisor runs parts.
type Supervisor struct {
	Parts []Part
	// Log gets one line per start and stop (default: discarded).
	Log io.Writer
	// FirstPause and MaxPause bound the pause before a start again
	// (default 1 s and 30 s).
	FirstPause, MaxPause time.Duration
	// MaxFailures is how many failed runs in a row, each shorter than
	// Steady, end Run with an error, so that the container stops and
	// Docker's restart policy shows it (default 10).
	MaxFailures int
	// Steady is how long a run lasts to count as a success (default 1 min).
	Steady time.Duration
	// StopTimeout is how long a part has after SIGTERM before SIGKILL
	// (default 20 s).
	StopTimeout time.Duration

	mu     sync.Mutex
	states map[string]*State
	ctl    map[string]chan *request
	ended  chan struct{}
}

func (s *Supervisor) defaults() {
	if s.Log == nil {
		s.Log = io.Discard
	}
	if s.FirstPause == 0 {
		s.FirstPause = time.Second
	}
	if s.MaxPause == 0 {
		s.MaxPause = 30 * time.Second
	}
	if s.MaxFailures == 0 {
		s.MaxFailures = 10
	}
	if s.Steady == 0 {
		s.Steady = time.Minute
	}
	if s.StopTimeout == 0 {
		s.StopTimeout = 20 * time.Second
	}
}

// Run keeps every part running until ctx ends, then stops them all and
// answers nil. A part that keeps failing ends Run with its error, after
// stopping the others.
func (s *Supervisor) Run(ctx context.Context) error {
	s.defaults()
	s.mu.Lock()
	s.states = map[string]*State{}
	s.ctl = map[string]chan *request{}
	s.ended = make(chan struct{})
	for _, p := range s.Parts {
		s.states[p.Name] = &State{Name: p.Name}
		s.ctl[p.Name] = make(chan *request)
	}
	ended := s.ended
	s.mu.Unlock()
	defer close(ended)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, len(s.Parts))
	var wg sync.WaitGroup
	for _, p := range s.Parts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.keep(ctx, p); err != nil {
				errs <- err
				cancel()
			}
		}()
	}
	wg.Wait()
	close(errs)
	return <-errs
}

// Ask stops, starts or restarts a part, and answers once that is done: a
// stopped part is held until a start or restart, and a start or restart
// answers once the part started again.
func (s *Supervisor) Ask(ctx context.Context, name, op string) error {
	switch op {
	case OpStart, OpStop, OpRestart:
	default:
		return fmt.Errorf("%q is not a request a part takes", op)
	}
	s.mu.Lock()
	ch, ok := s.ctl[name]
	ended := s.ended
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("%q: %w", name, ErrNoPart)
	}
	r := &request{op: op, done: make(chan error, 1)}
	select {
	case ch <- r:
	case <-ended:
		return ErrStopped
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-r.done:
		return err
	case <-ended:
		return ErrStopped
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Restart stops a part and starts it again at once, as an upgrade asks.
func (s *Supervisor) Restart(name string) error {
	return s.Ask(context.Background(), name, OpRestart)
}

// Status answers the parts' states, in the order of Parts.
func (s *Supervisor) Status() []State {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]State, 0, len(s.Parts))
	for _, p := range s.Parts {
		if st, ok := s.states[p.Name]; ok {
			out = append(out, *st)
		}
	}
	return out
}

func (s *Supervisor) set(name string, f func(*State)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s.states[name])
}

// keep runs one part until ctx ends.
func (s *Supervisor) keep(ctx context.Context, p Part) error {
	pause, failures := s.FirstPause, 0
	ctl := s.ctl[p.Name]
	var pending *request
	held := false
	for {
		if held {
			select {
			case <-ctx.Done():
				return nil
			case r := <-ctl:
				if r.op == OpStop {
					r.answer(nil)
					continue
				}
				held, pending = false, r
				pause, failures = s.FirstPause, 0
				s.set(p.Name, func(st *State) { st.Held = false; st.Restarts++ })
			}
		}
		started := time.Now()
		r, err := s.runOnce(ctx, p, pending)
		pending = nil
		msg := "exited"
		if err != nil {
			msg = err.Error()
		}
		if ctx.Err() != nil {
			s.set(p.Name, func(st *State) { st.Running, st.PID = false, 0 })
			return nil
		}
		s.set(p.Name, func(st *State) { st.Running, st.PID, st.LastError = false, 0, msg })
		if r != nil {
			pause, failures = s.FirstPause, 0
			if r.op == OpStop {
				fmt.Fprintf(s.Log, "%s: stopped as asked\n", p.Name)
				held = true
				s.set(p.Name, func(st *State) { st.Held = true })
				r.answer(nil)
				continue
			}
			fmt.Fprintf(s.Log, "%s: restarting as asked\n", p.Name)
			s.set(p.Name, func(st *State) { st.Restarts++ })
			pending = r
			continue
		}
		if time.Since(started) >= s.Steady {
			pause, failures = s.FirstPause, 0
		}
		failures++
		if failures >= s.MaxFailures {
			return fmt.Errorf("%s failed %d times in a row: %s", p.Name, failures, msg)
		}
		fmt.Fprintf(s.Log, "%s: %s; starting again in %s\n", p.Name, msg, pause)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		case r := <-ctl:
			if r.op == OpStop {
				held = true
				s.set(p.Name, func(st *State) { st.Held = true })
				r.answer(nil)
				continue
			}
			pending = r
		}
		pause = min(2*pause, s.MaxPause)
		s.set(p.Name, func(st *State) { st.Restarts++ })
	}
}

// runOnce starts the part, answers pending once it started, and waits for
// it to end, for ctx to end or for a stop or restart request, which it
// answers with.
func (s *Supervisor) runOnce(ctx context.Context, p Part, pending *request) (*request, error) {
	if p.Before != nil {
		if err := p.Before(ctx); err != nil {
			pending.answer(err)
			return nil, err
		}
	}
	cmd := p.Command()
	if cmd.Stdout == nil {
		cmd.Stdout = os.Stdout
	}
	if cmd.Stderr == nil {
		cmd.Stderr = os.Stderr
	}
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		pending.answer(err)
		return nil, err
	}
	s.set(p.Name, func(st *State) { st.Running, st.PID, st.Since = true, cmd.Process.Pid, time.Now() })
	fmt.Fprintf(s.Log, "%s: started, pid %d\n", p.Name, cmd.Process.Pid)
	pending.answer(nil)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case err := <-done:
			return nil, err
		case <-ctx.Done():
			s.stop(cmd, done)
			return nil, nil
		case r := <-s.ctl[p.Name]:
			if r.op == OpStart {
				r.answer(nil)
				continue
			}
			s.stop(cmd, done)
			return r, nil
		}
	}
}

// stop sends the part's group SIGTERM, then SIGKILL after StopTimeout.
func (s *Supervisor) stop(cmd *exec.Cmd, done chan error) {
	terminate(cmd)
	select {
	case <-done:
	case <-time.After(s.StopTimeout):
		kill(cmd)
		<-done
	}
}

// ErrNoPart is a request for a part the supervisor doesn't run.
var ErrNoPart = errors.New("no such part")

// ErrStopped is a request the supervisor can't take because it stopped.
var ErrStopped = errors.New("the supervisor stopped")
