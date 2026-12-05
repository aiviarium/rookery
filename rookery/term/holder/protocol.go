//go:build linux

// Package holder keeps a host's terminals alive across rookeryd's restarts
// and upgrades. A holder is a small process, the rookery program run as
// `rookery terminals-holder`, one per account terminals run as. It owns
// the PTYs, their programs and their emulators (rookery/term), and serves
// rookeryd on a Unix socket in a folder only root and the account reach.
// rookeryd starts it once and finds it again after a restart.
//
// The protocol is a request per connection: a JSON line in, a JSON line
// out. An attach then carries frames both ways, and events carries JSON
// lines, until either side closes. Hello names the protocol's version, so
// a rookeryd can tell a holder it does not speak, which keeps running its
// terminals until they end.
package holder

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/aiviarium/rookery/rookery/term"
)

// Protocol is the version of the protocol this holder speaks.
const Protocol = 1

// SocketName is the holder's socket in its folder; files put beside
// terminals go under FilesName.
const (
	SocketName = "holder.sock"
	FilesName  = "files"
	// StatusSocketName is the status socket, in the same folder: programs
	// in terminals report their status on it (status.go).
	StatusSocketName = "status.sock"
)

// Request is one call. Op says which; the other fields are its arguments.
type Request struct {
	Op string `json:"op"`
	// ID names a terminal.
	ID string `json:"id,omitempty"`
	// Run starts a terminal (run).
	Run *RunSpec `json:"run,omitempty"`
	// Data is what write types, or a file's content (put).
	Data []byte `json:"data,omitempty"`
	// Cols and Rows are a size: resize, and attach's viewer.
	Cols int `json:"cols,omitempty"`
	Rows int `json:"rows,omitempty"`
	// Signal is a signal's number (signal).
	Signal int `json:"signal,omitempty"`
	// Labels to set; an empty value removes one (label).
	Labels map[string]string `json:"labels,omitempty"`
	Keep   bool              `json:"keep,omitempty"`
	// Name is a file's name (put).
	Name string `json:"name,omitempty"`
	// From is an output offset: attach replays from it instead of
	// drawing the screen; output reads from it.
	From *uint64 `json:"from,omitempty"`
	// Limit bounds what output answers, in bytes.
	Limit int `json:"limit,omitempty"`
	// Tail asks output for its last lines instead.
	Tail int `json:"tail,omitempty"`
	// History is how many lines of scrollback screen adds.
	History int `json:"history,omitempty"`
	// Observe attaches without typing or resizing.
	Observe bool `json:"observe,omitempty"`
}

// RunSpec is a program to run on a new terminal. rookeryd builds its
// environment, folder and arguments as it does for every program it runs
// as the account.
type RunSpec struct {
	// ID is the terminal's id, a UUID, when rookeryd chose it (it gives
	// it to the program as ROOKERY_SESSION); else the holder makes one.
	ID   string   `json:"id,omitempty"`
	Argv []string `json:"argv"`
	Env  []string `json:"env"`
	Dir  string   `json:"dir"`
	Cols int      `json:"cols"`
	Rows int      `json:"rows"`
	// Shell replaces the program when it ends while the terminal is
	// kept.
	Shell  []string          `json:"shell,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
	Keep   bool              `json:"keep,omitempty"`
}

// Hello is what a holder says of itself.
type Hello struct {
	Protocol int `json:"protocol"`
	// Version and Build are the rookery program it runs from: its version
	// and the SHA-256 rookeryd knows it by.
	Version   string    `json:"version"`
	Build     string    `json:"build"`
	PID       int       `json:"pid"`
	Started   time.Time `json:"started"`
	Terminals int       `json:"terminals"`
	Running   int       `json:"running"`
}

// Info is a terminal as the holder keeps it.
type Info struct {
	ID       string            `json:"id"`
	Argv     []string          `json:"argv"`
	Dir      string            `json:"dir"`
	Labels   map[string]string `json:"labels"`
	Keep     bool              `json:"keep"`
	Created  time.Time         `json:"created"`
	Finished *time.Time        `json:"finished,omitempty"`
	ExitCode *int              `json:"exitCode,omitempty"`
	// Signal is the signal that ended the program, when one did.
	Signal *int   `json:"signal,omitempty"`
	PID    int    `json:"pid,omitempty"`
	Cols   int    `json:"cols"`
	Rows   int    `json:"rows"`
	Title  string `json:"title,omitempty"`
	// Foreground is the program in the terminal's foreground, such as a
	// shell or what it runs.
	Foreground *Process `json:"foreground,omitempty"`
	// Output is how many bytes the program wrote.
	Output     uint64    `json:"output"`
	LastOutput time.Time `json:"lastOutput"`
	// LastInput is when someone last typed, which emulators' replies are
	// not.
	LastInput time.Time `json:"lastInput"`
	Viewers   int       `json:"viewers"`
	// Status is what the program reports about its work, when it does.
	// A holder of an earlier build has none.
	Status *Status `json:"status,omitempty"`
}

// Where a Status came from.
const (
	// SourceTerminal is the program's own OSC 7501 reports in its output.
	SourceTerminal = "terminal"
	// SourceReport is a report on the status socket.
	SourceReport = "report"
)

// Status is a terminal's program status (the Program Status Protocol):
// what the report that shows says, when its state last changed, and where
// it came from.
type Status struct {
	// State is idle, working, blocked, done or error.
	State string `json:"state"`
	// Kind is permission, question or auth, when blocked.
	Kind  string `json:"kind,omitempty"`
	App   string `json:"app,omitempty"`
	Title string `json:"title,omitempty"`
	Msg   string `json:"msg,omitempty"`
	// Progress is from 0 to 100, when the program says.
	Progress *int      `json:"progress,omitempty"`
	Since    time.Time `json:"since"`
	// Source is SourceTerminal or SourceReport.
	Source string `json:"source"`
}

// Running reports whether the terminal's program runs.
func (i *Info) Running() bool { return i.Finished == nil }

// Process is a process in a terminal.
type Process struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

// Response answers a request. Error is set when it failed; the rest is the
// op's result.
type Response struct {
	Error     *Error       `json:"error,omitempty"`
	Hello     *Hello       `json:"hello,omitempty"`
	Info      *Info        `json:"info,omitempty"`
	Terminals []Info       `json:"terminals,omitempty"`
	Screen    *term.Screen `json:"screen,omitempty"`
	Data      []byte       `json:"data,omitempty"`
	From      uint64       `json:"from,omitempty"`
	Next      uint64       `json:"next,omitempty"`
	// Offset is where an attach's stream starts.
	Offset uint64 `json:"offset,omitempty"`
	// Path is where put left a file.
	Path string `json:"path,omitempty"`
}

// Error is a failed request: its kind and what went wrong.
type Error struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// Errors by kind. A holder's error wraps one of these.
var (
	ErrNotFound     = errors.New("not_found")
	ErrInvalid      = errors.New("invalid")
	ErrPrecondition = errors.New("precondition")
	ErrExhausted    = errors.New("exhausted")
)

var kinds = map[string]error{"not_found": ErrNotFound, "invalid": ErrInvalid, "precondition": ErrPrecondition, "exhausted": ErrExhausted}

func (e *Error) Error() string { return e.Message }

// Unwrap is the error of the kind.
func (e *Error) Unwrap() error { return kinds[e.Kind] }

func errorOf(err error) *Error {
	for k, v := range kinds {
		if errors.Is(err, v) {
			return &Error{Kind: k, Message: err.Error()}
		}
	}
	return &Error{Kind: "internal", Message: err.Error()}
}

func failf(kind error, f string, args ...any) error {
	return fmt.Errorf("%w: "+f, append([]any{kind}, args...)...)
}

// Frames of an attach: a kind, a 32-bit little-endian length, the payload.
const (
	// From the holder: what the program writes, then the end, whose
	// payload says why.
	FrameOutput = 1
	FrameEnd    = 2
	// From the viewer: typing, a size (cols and rows, 16-bit little
	// endian each), focus (one byte) and the emulator's replies to the
	// program's queries, which are not typing.
	FrameInput  = 1
	FrameResize = 2
	FrameFocus  = 3
	FrameReply  = 4
)

// maxFrame bounds a frame's payload.
const maxFrame = 4 << 20

// WriteFrame writes one frame.
func WriteFrame(w io.Writer, kind byte, p []byte) error {
	h := make([]byte, 5, 5+len(p))
	h[0] = kind
	binary.LittleEndian.PutUint32(h[1:], uint32(len(p)))
	_, err := w.Write(append(h, p...))
	return err
}

// ReadFrame reads one frame.
func ReadFrame(r io.Reader) (byte, []byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.LittleEndian.Uint32(h[1:])
	if n > maxFrame {
		return 0, nil, fmt.Errorf("a frame of %d bytes", n)
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(r, p); err != nil {
		return 0, nil, err
	}
	return h[0], p, nil
}

// Event is a change the events stream tells of.
type Event struct {
	// Kind is created, changed, removed or output.
	Kind string `json:"kind"`
	// Change says what changed: title, size, labels, keep, finished,
	// restarted.
	Change string `json:"change,omitempty"`
	ID     string `json:"id"`
	Info   *Info  `json:"info,omitempty"`
	// Offset is how much the terminal has written, for output.
	Offset uint64 `json:"offset,omitempty"`
}
