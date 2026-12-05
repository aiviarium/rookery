//go:build linux

package holder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/aiviarium/rookery/rookery/term"
)

// Program status: what a program in a terminal reports about its work,
// through the Program Status Protocol (OSC 7501). A terminal has two
// records of it, one from the program's own output and one from the
// status socket. The socket's wins, as a CLI's hooks know more than its
// terminal sequences do. A record ends when its source clears it, when
// the terminal's foreground process group changes (the program is gone,
// or another took over) and when the program ends.

// statusBodyMax bounds a report posted on the status socket.
const statusBodyMax = 4096

// statusRec is one source's report and the foreground process group that
// was there when it came.
type statusRec struct {
	r  term.ProgramStatusReport
	fg int
}

// Indexes of a terminal's records, in the order of precedence reversed.
const (
	recTerminal = iota
	recReport
)

var recSource = [...]string{recTerminal: SourceTerminal, recReport: SourceReport}

// statusOSC takes an OSC 7501 sequence from the program's output. The
// emulator calls it while output holds t.mu.
func (t *terminal) statusOSC(body []byte) {
	m, ok := term.ParseProgramStatus(string(body))
	if !ok || t.finished != nil {
		return
	}
	if m.Query {
		// Not through the gate of the emulator's own replies, which only
		// answers while no viewer does: a client's terminal ignores this one. It is
		// queued ahead of whatever the program writes after the query.
		select {
		case t.replies <- []byte(term.ProgramStatusQueryReply):
		default:
		}
		return
	}
	t.setRecLocked(recTerminal, m.Report)
}

// setRecLocked applies a report to a source's record. A record about a
// child (an id) is ignored.
func (t *terminal) setRecLocked(source int, r term.ProgramStatusReport) {
	switch {
	case r.ID != "":
	case r.State == "clear":
		t.recs[source] = nil
	default:
		t.recs[source] = &statusRec{r: r, fg: t.foregroundLocked()}
	}
}

// settleLocked ends the records of a program that left the foreground,
// works out the status that shows and reports whether it changed.
func (t *terminal) settleLocked() bool {
	if t.recs[recTerminal] != nil || t.recs[recReport] != nil {
		// A zero group is unknown, which ends nothing.
		if fg := t.foregroundLocked(); fg > 0 {
			for i, rec := range t.recs {
				if rec != nil && rec.fg > 0 && rec.fg != fg {
					t.recs[i] = nil
				}
			}
		}
	}
	var next *Status
	for _, i := range []int{recReport, recTerminal} {
		if rec := t.recs[i]; rec != nil {
			next = &Status{State: rec.r.State, Kind: rec.r.Kind, App: rec.r.App, Title: rec.r.Title, Msg: rec.r.Msg,
				Progress: rec.r.Progress, Source: recSource[i]}
			break
		}
	}
	if next != nil {
		next.Since = time.Now()
		if prev := t.status; prev != nil && prev.State == next.State {
			next.Since = prev.Since
		}
	}
	changed := !sameStatus(t.status, next)
	t.status = next
	return changed
}

// sameStatus compares what a status says, not since when.
func sameStatus(a, b *Status) bool {
	if a == nil || b == nil {
		return a == b
	}
	if (a.Progress == nil) != (b.Progress == nil) || (a.Progress != nil && *a.Progress != *b.Progress) {
		return false
	}
	return a.State == b.State && a.Kind == b.Kind && a.App == b.App && a.Title == b.Title && a.Msg == b.Msg && a.Source == b.Source
}

func cloneStatus(s *Status) *Status {
	if s == nil {
		return nil
	}
	c := *s
	if s.Progress != nil {
		p := *s.Progress
		c.Progress = &p
	}
	return &c
}

// publishStatus tells the subscribers that the status that shows changed.
func (t *terminal) publishStatus() {
	t.s.publish(Event{Kind: "changed", Change: "status", ID: t.id, Info: t.info()})
}

// clearStatus ends both records, as the program does.
func (t *terminal) clearStatus() {
	t.mu.Lock()
	t.recs = [2]*statusRec{}
	changed := t.settleLocked()
	t.mu.Unlock()
	if changed {
		t.publishStatus()
	}
}

// report takes a report from the status socket.
func (t *terminal) report(r term.ProgramStatusReport) error {
	t.mu.Lock()
	if t.finished != nil {
		t.mu.Unlock()
		return errEnded
	}
	t.setRecLocked(recReport, r)
	changed := t.settleLocked()
	t.mu.Unlock()
	if changed {
		t.publishStatus()
	}
	return nil
}

// tcgetpgrp is the process group in a PTY master's foreground.
func tcgetpgrp(ptmx *os.File) int {
	rc, err := ptmx.SyscallConn()
	if err != nil {
		return 0
	}
	pg := 0
	_ = rc.Control(func(fd uintptr) {
		pg, _ = unix.IoctlGetInt(int(fd), unix.TIOCGPGRP)
	})
	return pg
}

// foregroundLocked is foreground for a caller that holds t.mu.
func (t *terminal) foregroundLocked() int {
	if t.ptmx == nil || t.finished != nil {
		return 0
	}
	return tcgetpgrp(t.ptmx)
}

// ---- the status socket

// listenStatus makes the status socket beside the holder's. Without it
// the holder runs on and gives its programs no ROOKERY_STATUS_SOCKET.
func (s *Server) listenStatus() {
	path := filepath.Join(s.o.Dir, StatusSocketName)
	_ = os.Remove(path)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err == nil {
		err = os.Chmod(path, 0o600)
		if err != nil {
			_ = ln.Close()
		}
	}
	if err != nil {
		s.o.Log.Warn("no status socket: programs in terminals cannot report their status through it", "path", path, "err", err)
		return
	}
	s.statusLn = ln
	s.statusSrv = &http.Server{Handler: http.HandlerFunc(s.statusHandler), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second}
}

// statusPath is the status socket's path, or "" when there is none.
func (s *Server) statusPath() string {
	if s.statusLn == nil {
		return ""
	}
	return filepath.Join(s.o.Dir, StatusSocketName)
}

func (s *Server) serveStatus() {
	if s.statusSrv != nil {
		_ = s.statusSrv.Serve(s.statusLn)
	}
}

func (s *Server) closeStatus() {
	if s.statusSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if s.statusSrv.Shutdown(ctx) != nil {
			_ = s.statusSrv.Close()
		}
		_ = os.Remove(filepath.Join(s.o.Dir, StatusSocketName))
	}
}

// statusHandler answers POST /v1/terminals/{id}/status, whose body is a
// report as OSC 7501 carries it, such as state=blocked:kind=permission.
func (s *Server) statusHandler(w http.ResponseWriter, r *http.Request) {
	fail := func(code int, format string, args ...any) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(code)
		_, _ = fmt.Fprintf(w, format+"\n", args...)
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/v1/terminals/")
	id, ok2 := strings.CutSuffix(rest, "/status")
	if !ok || !ok2 || id == "" || strings.Contains(id, "/") {
		fail(http.StatusNotFound, "no such address: POST /v1/terminals/ID/status")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(http.StatusMethodNotAllowed, "POST a report to this address")
		return
	}
	t, err := s.find(id)
	if err != nil {
		fail(http.StatusNotFound, "no terminal %s", id)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, statusBodyMax))
	if err != nil {
		fail(http.StatusBadRequest, "the body is a report of at most %d bytes", statusBodyMax)
		return
	}
	m, ok := term.ParseProgramStatus(string(body))
	if !ok || m.Query {
		fail(http.StatusBadRequest, "not a status report: it needs state=idle, working, blocked, done, error or clear, and its limits hold (the Program Status Protocol)")
		return
	}
	if err := t.report(m.Report); err != nil {
		if errors.Is(err, errEnded) {
			fail(http.StatusConflict, "%s", errEnded)
			return
		}
		fail(http.StatusInternalServerError, "%v", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// programEnv is a program's environment: the spec's, with the terminal's
// id as ROOKERY_SESSION when it has none and the status socket.
func (t *terminal) programEnv() []string {
	env := make([]string, 0, len(t.spec.Env)+2)
	haveSession := false
	for _, kv := range t.spec.Env {
		switch {
		case strings.HasPrefix(kv, "ROOKERY_STATUS_SOCKET="):
			continue
		case strings.HasPrefix(kv, "ROOKERY_SESSION="):
			haveSession = true
		}
		env = append(env, kv)
	}
	if !haveSession {
		env = append(env, "ROOKERY_SESSION="+t.id)
	}
	if p := t.s.statusPath(); p != "" {
		env = append(env, "ROOKERY_STATUS_SOCKET="+p)
	}
	return env
}
