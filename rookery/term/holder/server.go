//go:build linux

package holder

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Limits of a holder.
const (
	// MaxTerminals bounds the terminals a holder keeps, ended ones too.
	MaxTerminals = 64
	// RingBytes is how much raw output a terminal keeps for output and
	// for attaching from an offset.
	RingBytes = 2 << 20
	// PaintHistory is how many lines of scrollback a viewer that joins
	// gets with the screen.
	PaintHistory = 2000
	// ViewerQueue bounds the output waiting for one viewer. A viewer
	// further behind gets the screen drawn again instead, once it reads.
	ViewerQueue = 1 << 20
	// PutMax bounds a file put beside a terminal.
	PutMax = 8 << 20
	// requestMax bounds a request's line, a put's file included.
	requestMax = PutMax*4/3 + 64<<10
	// eventsBacklog bounds the events waiting for a slow subscriber,
	// which is then told to list again.
	eventsBacklog = 1024
	// writeTimeout bounds one write to a client, so that one that stops
	// reading is dropped instead of held.
	writeTimeout = 30 * time.Second
)

// Options configure a holder.
type Options struct {
	// Dir is the holder's folder: its socket and the files put beside
	// terminals.
	Dir string
	// Version and Build name the program the holder runs from.
	Version, Build string
	Log            *slog.Logger
	// ViewerQueue, if set, replaces ViewerQueue (tests).
	ViewerQueue int
	// WriteTimeout, if set, replaces how long a write to a client may
	// take before the client is dropped (tests).
	WriteTimeout time.Duration
	// KillWait, if set, replaces how long kill waits after SIGHUP and
	// SIGTERM before sending the next signal (tests).
	KillWait time.Duration
}

// Server is a running holder.
type Server struct {
	o       Options
	ln      *net.UnixListener
	sock    os.FileInfo // the socket file Listen made, so only it is removed
	started time.Time
	// statusLn and statusSrv serve the status socket (status.go); nil
	// when it could not be made.
	statusLn  *net.UnixListener
	statusSrv *http.Server

	mu    sync.Mutex
	terms map[string]*terminal
	subs  map[*sub]struct{}
	// conns are the connections being served, which shutdown closes.
	conns map[net.Conn]struct{}
	// starting counts the terminals being started, which are not in
	// terms yet but take a place in it.
	starting map[string]struct{}
	closing  bool
	// beforePublish, if set, runs between a terminal's start and its
	// publication (tests).
	beforePublish func(*terminal)

	quit     chan struct{}
	quitOnce sync.Once
}

// Listen makes the holder's socket; Serve then serves on it. A socket
// left by a holder that is gone is replaced.
func Listen(o Options) (*Server, error) {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.ViewerQueue <= 0 {
		o.ViewerQueue = ViewerQueue
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(o.Dir, SocketName)
	if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
		_ = c.Close()
		return nil, fmt.Errorf("a holder already serves %s", path)
	}
	_ = os.Remove(path)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	// The file is removed by unlinkSocket, which leaves a successor's alone;
	// Go's own removal on close would delete the path of a new holder that
	// listened there in the meantime.
	ln.SetUnlinkOnClose(false)
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(path)
		return nil, err
	}
	sock, _ := os.Lstat(path)
	s := &Server{o: o, ln: ln, sock: sock, started: time.Now(), terms: map[string]*terminal{}, subs: map[*sub]struct{}{}, conns: map[net.Conn]struct{}{}, starting: map[string]struct{}{}, quit: make(chan struct{})}
	s.listenStatus()
	return s, nil
}

// Serve serves until ctx ends or rookeryd asks the holder to quit. Its
// terminals end with it.
func (s *Server) Serve(ctx context.Context) error {
	go func() {
		select {
		case <-ctx.Done():
		case <-s.quit:
		}
		// The path goes first: a client that finds nothing there knows the
		// holder is going, and a successor can listen at once.
		s.unlinkSocket()
		_ = s.ln.Close()
	}()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.serveStatus()
	}()
	for {
		c, err := s.ln.AcceptUnix()
		if err != nil {
			break
		}
		// Tracked before the goroutine starts, so shutdown cannot miss it.
		s.mu.Lock()
		s.conns[c] = struct{}{}
		s.mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.handle(c)
			s.mu.Lock()
			delete(s.conns, c)
			s.mu.Unlock()
		}()
	}
	s.shutdown()
	s.closeStatus()
	wg.Wait()
	s.unlinkSocket()
	return nil
}

// unlinkSocket removes the socket file if it is still the one Listen made:
// a holder that replaces this one listens at the same path.
func (s *Server) unlinkSocket() {
	path := filepath.Join(s.o.Dir, SocketName)
	if fi, err := os.Lstat(path); err == nil && s.sock != nil && os.SameFile(fi, s.sock) {
		_ = os.Remove(path)
	}
}

// shutdown ends every terminal and every subscriber, and closes the
// connections, so that a client that does not read cannot hold it.
func (s *Server) shutdown() {
	s.mu.Lock()
	s.closing = true
	terms := make([]*terminal, 0, len(s.terms))
	for _, t := range s.terms {
		terms = append(terms, t)
	}
	for sb := range s.subs {
		sb.close()
	}
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, t := range terms {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = t.kill()
			t.close()
		}()
	}
	wg.Wait()
}

func (s *Server) handle(c *net.UnixConn) {
	r := bufio.NewReaderSize(io.LimitReader(c, requestMax), 64<<10)
	_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
	line, err := r.ReadBytes('\n')
	if err != nil {
		_ = c.Close()
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		respond(c, nil, failf(ErrInvalid, "a request is a JSON line: %v", err))
		_ = c.Close()
		return
	}
	switch req.Op {
	case "attach":
		// The frames after the request are not bound by its limit.
		s.attach(c, bufio.NewReader(io.MultiReader(r, c)), &req)
		return
	case "events":
		s.events(c)
		return
	}
	resp, err := s.do(&req)
	respond(c, resp, err)
	_ = c.Close()
	if req.Op == "quit" && err == nil {
		s.quitOnce.Do(func() { close(s.quit) })
	}
}

func respond(w io.Writer, resp *Response, err error) {
	if resp == nil {
		resp = &Response{}
	}
	if err != nil {
		resp = &Response{Error: errorOf(err)}
	}
	b, _ := json.Marshal(resp)
	_, _ = w.Write(append(b, '\n'))
}

func (s *Server) writeTimeout() time.Duration {
	if s.o.WriteTimeout > 0 {
		return s.o.WriteTimeout
	}
	return writeTimeout
}

func (s *Server) find(id string) (*terminal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.terms[id]
	if t == nil {
		return nil, failf(ErrNotFound, "no terminal %s", id)
	}
	return t, nil
}

func (s *Server) all() []*terminal {
	s.mu.Lock()
	out := make([]*terminal, 0, len(s.terms))
	for _, t := range s.terms {
		out = append(out, t)
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].created.Before(out[j].created) })
	return out
}

func (s *Server) hello() *Hello {
	h := &Hello{Protocol: Protocol, Version: s.o.Version, Build: s.o.Build, PID: os.Getpid(), Started: s.started}
	for _, t := range s.all() {
		h.Terminals++
		if t.info().Running() {
			h.Running++
		}
	}
	return h
}

// do answers the requests that are a call and its answer.
func (s *Server) do(req *Request) (*Response, error) {
	switch req.Op {
	case "hello":
		return &Response{Hello: s.hello()}, nil
	case "list":
		out := []Info{}
		for _, t := range s.all() {
			out = append(out, *t.info())
		}
		return &Response{Terminals: out}, nil
	case "run":
		if req.Run == nil || len(req.Run.Argv) == 0 || req.Run.Argv[0] == "" {
			return nil, failf(ErrInvalid, "run names no program")
		}
		s.mu.Lock()
		if s.closing {
			s.mu.Unlock()
			return nil, failf(ErrPrecondition, "the holder is stopping")
		}
		if len(s.terms)+len(s.starting) >= MaxTerminals {
			s.mu.Unlock()
			return nil, failf(ErrExhausted, "%d terminals are kept already; remove some first", MaxTerminals)
		}
		id := req.Run.ID
		if id == "" {
			id = newID()
		} else if _, busy := s.starting[id]; busy || s.terms[id] != nil || !validID(id) {
			s.mu.Unlock()
			return nil, failf(ErrInvalid, "the id %q is taken or not a UUID", id)
		}
		s.starting[id] = struct{}{}
		s.mu.Unlock()
		// Started before it is published: nothing can remove or shut down
		// a terminal whose program is not there yet.
		t := newTerminal(s, id, *req.Run)
		t.start()
		if s.beforePublish != nil {
			s.beforePublish(t)
		}
		s.mu.Lock()
		delete(s.starting, id)
		if s.closing {
			s.mu.Unlock()
			_ = t.kill()
			t.close()
			return nil, failf(ErrPrecondition, "the holder is stopping")
		}
		s.terms[id] = t
		s.mu.Unlock()
		s.publish(Event{Kind: "created", ID: t.id, Info: t.info()})
		return &Response{Info: t.info()}, nil
	case "quit":
		if h := s.hello(); h.Running > 0 {
			return nil, failf(ErrPrecondition, "%d terminals run", h.Running)
		}
		return &Response{}, nil
	}
	t, err := s.find(req.ID)
	if err != nil {
		return nil, err
	}
	switch req.Op {
	case "get":
	case "write":
		if err := t.input(req.Data, true); err != nil {
			return nil, err
		}
	case "resize":
		if err := t.resize(req.Cols, req.Rows); err != nil {
			return nil, err
		}
	case "signal":
		if err := t.signal(req.Signal); err != nil {
			return nil, err
		}
	case "kill":
		if err := t.kill(); err != nil {
			return nil, err
		}
	case "remove":
		_ = t.kill()
		t.close()
		s.mu.Lock()
		delete(s.terms, t.id)
		s.mu.Unlock()
		_ = os.RemoveAll(filepath.Join(s.o.Dir, FilesName, t.id))
		s.publish(Event{Kind: "removed", ID: t.id})
		return &Response{}, nil
	case "label":
		t.label(req.Labels)
		s.publish(Event{Kind: "changed", Change: "labels", ID: t.id, Info: t.info()})
	case "keep":
		t.setKeep(req.Keep)
		s.publish(Event{Kind: "changed", Change: "keep", ID: t.id, Info: t.info()})
	case "put":
		p, err := s.put(t, req.Name, req.Data)
		if err != nil {
			return nil, err
		}
		return &Response{Path: p}, nil
	case "screen":
		return &Response{Screen: t.screen(req.History)}, nil
	case "output":
		data, from, next := t.since(req.From, req.Limit, req.Tail)
		return &Response{Data: data, From: from, Next: next}, nil
	default:
		return nil, failf(ErrInvalid, "no op %q", req.Op)
	}
	return &Response{Info: t.info()}, nil
}

// put writes a file into the terminal's folder of files.
func (s *Server) put(t *terminal, name string, data []byte) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return "", failf(ErrInvalid, "a file's name, without folders")
	}
	if len(data) > PutMax {
		return "", failf(ErrInvalid, "a file put beside a terminal holds at most %d MiB", PutMax>>20)
	}
	dir := filepath.Join(s.o.Dir, FilesName, t.id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return "", err
	}
	return p, nil
}

// validID reports whether an id is a UUID in its usual form.
func validID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, c := range id {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case !strings.ContainsRune("0123456789abcdef", c):
			return false
		}
	}
	return true
}

func newID() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16])
}

// ---- events

// sub is a subscriber to the events: rookeryd, which tells its watchers
// and follows its terminals' activity.
type sub struct {
	mu     sync.Mutex
	queue  []Event
	dirty  map[string]bool // terminals that wrote since the last output event
	lost   bool
	closed bool
	wake   chan struct{}
}

func (sb *sub) signal() {
	select {
	case sb.wake <- struct{}{}:
	default:
	}
}

func (sb *sub) close() {
	sb.mu.Lock()
	sb.closed = true
	sb.mu.Unlock()
	sb.signal()
}

func (s *Server) publish(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sb := range s.subs {
		sb.mu.Lock()
		if len(sb.queue) >= eventsBacklog {
			sb.lost = true
		} else {
			sb.queue = append(sb.queue, ev)
		}
		sb.mu.Unlock()
		sb.signal()
	}
}

// wrote marks a terminal's output for the subscribers, who hear of it
// once however much it wrote meanwhile.
func (s *Server) wrote(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sb := range s.subs {
		sb.mu.Lock()
		sb.dirty[id] = true
		sb.mu.Unlock()
		sb.signal()
	}
}

// events streams changes as JSON lines until the subscriber leaves. A
// subscriber that fell behind gets {"kind":"lost"} and lists again.
func (s *Server) events(c *net.UnixConn) {
	sb := &sub{dirty: map[string]bool{}, wake: make(chan struct{}, 1)}
	s.mu.Lock()
	s.subs[sb] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, sb)
		s.mu.Unlock()
		_ = c.Close()
	}()
	respond(c, &Response{Hello: s.hello()}, nil)
	go func() {
		// The subscriber sends nothing; its end is the stream's.
		_, _ = io.Copy(io.Discard, c)
		sb.close()
	}()
	enc := json.NewEncoder(c)
	for range sb.wake {
		sb.mu.Lock()
		q, dirty, lost, closed := sb.queue, sb.dirty, sb.lost, sb.closed
		sb.queue, sb.dirty, sb.lost = nil, map[string]bool{}, false
		sb.mu.Unlock()
		if closed {
			return
		}
		if lost {
			q = []Event{{Kind: "lost"}}
		}
		for id := range dirty {
			if t, err := s.find(id); err == nil {
				q = append(q, Event{Kind: "output", ID: id, Offset: t.total()})
			}
		}
		for _, ev := range q {
			_ = c.SetWriteDeadline(time.Now().Add(s.writeTimeout()))
			if err := enc.Encode(ev); err != nil {
				return
			}
		}
	}
}

var errEnded = errors.New("the terminal's program has ended")
