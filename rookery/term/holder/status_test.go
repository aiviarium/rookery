//go:build linux

package holder_test

import (
	"context"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/term"
	"github.com/aiviarium/rookery/rookery/term/holder"
)

// report is what a program writes to report its status in its output.
func oscReport(body string) string { return `printf '\033]7501;` + body + `\033\\'` }

// statusIs waits until a terminal's status has the state and source.
func statusIs(t *testing.T, c *holder.Client, id, state, source string) *holder.Status {
	t.Helper()
	var got *holder.Status
	eventually(t, "the status "+state+" from "+source, func() bool {
		got = do(t, c, &holder.Request{Op: "get", ID: id}).Info.Status
		return got != nil && got.State == state && got.Source == source
	})
	return got
}

func noStatus(t *testing.T, c *holder.Client, id string) {
	t.Helper()
	eventually(t, "no status", func() bool { return do(t, c, &holder.Request{Op: "get", ID: id}).Info.Status == nil })
}

// post sends a report to a holder's status socket.
func post(t *testing.T, dir, method, id, body string) (int, string) {
	t.Helper()
	sock := filepath.Join(dir, holder.StatusSocketName)
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}, Timeout: 15 * time.Second}
	req, err := http.NewRequestWithContext(ctx(t), method, "http://localhost/v1/terminals/"+id+"/status", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestStatusFromOutput(t *testing.T) {
	c, _ := start(t)
	ev, err := c.Events(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer ev.Close()
	id := run(t, c, "/bin/sh", "-c", oscReport("state=blocked:kind=question:app=demo:title="+"dGl0bGU="+":msg=SGVsbG8=:progress=30")+"; read x")
	s := statusIs(t, c, id, "blocked", holder.SourceTerminal)
	if s.Kind != "question" || s.App != "demo" || s.Title != "title" || s.Msg != "Hello" || s.Progress == nil || *s.Progress != 30 || s.Since.IsZero() {
		t.Fatalf("status: %+v", s)
	}
	for {
		e, err := ev.Next()
		if err != nil {
			t.Fatal(err)
		}
		if e.ID == id && e.Change == "status" {
			if e.Info.Status == nil || e.Info.Status.State != "blocked" {
				t.Fatalf("the event: %+v", e.Info.Status)
			}
			break
		}
	}
	// Reports about a child and malformed ones change nothing.
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte("\r")})
}

func TestStatusIgnoresChildrenAndNonsense(t *testing.T) {
	c, _ := start(t)
	id := run(t, c, "/bin/sh", "-c", oscReport("state=working:id=build/test")+"; "+oscReport("state=paused")+"; "+oscReport("state=idle")+"; read x")
	s := statusIs(t, c, id, "idle", holder.SourceTerminal)
	if s.App != "" {
		t.Fatalf("status: %+v", s)
	}
}

// With nobody attached the holder answers, and its answer to the query
// comes ahead of the one to the device attributes request after it.
func TestStatusQueryAnsweredAheadOfDA1(t *testing.T) {
	c, _ := start(t)
	reply := term.ProgramStatusQueryReply
	n := len(reply) + 2
	id := runWide(t, c, "/bin/sh", "-c", `stty raw -echo; printf '\033]7501;?\033\\\033[c'; r=$(dd bs=1 count=`+itoa(n)+` 2>/dev/null | od -An -tx1 | tr -d ' \n'); stty sane; printf '\r\nreply %s\r\n' "$r"; read x`)
	want := hex.EncodeToString([]byte(reply)) + "1b5b"
	shows(t, c, id, "reply "+want)
}

// The query is answered also while a viewer that types is attached, whose
// own terminal ignores it.
func TestStatusQueryAnsweredWithAViewer(t *testing.T) {
	c, _ := start(t)
	reply := term.ProgramStatusQueryReply
	id := runWide(t, c, "/bin/sh", "-c", `read y; stty raw -echo; printf '\033]7501;?\033\\'; r=$(dd bs=1 count=`+itoa(len(reply))+` 2>/dev/null | od -An -tx1 | tr -d ' \n'); stty sane; printf '\r\nreply %s\r\n' "$r"; read x`)
	a, err := c.Attach(ctx(t), &holder.Request{ID: id, Cols: 400, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if i := do(t, c, &holder.Request{Op: "get", ID: id}).Info; i.Viewers != 1 {
		t.Fatalf("viewers: %d", i.Viewers)
	}
	if err := a.Send(holder.FrameInput, []byte("\r")); err != nil {
		t.Fatal(err)
	}
	shows(t, c, id, "reply "+hex.EncodeToString([]byte(reply)))
}

// runWide runs a program on a terminal wide enough to show a long line unbroken.
func runWide(t *testing.T, c *holder.Client, argv ...string) string {
	t.Helper()
	return do(t, c, &holder.Request{Op: "run", Run: &holder.RunSpec{Argv: argv, Env: env, Dir: "/", Cols: 400, Rows: 24}}).Info.ID
}

func itoa(n int) string { return strconv.Itoa(n) }

// A report on the status socket shows over the program's own, and clears
// by itself without ending the program's.
func TestStatusSocketWinsOverOutput(t *testing.T) {
	c, dir := start(t)
	id := run(t, c, "/bin/sh", "-c", oscReport("state=working:app=own")+"; read x")
	statusIs(t, c, id, "working", holder.SourceTerminal)
	if code, body := post(t, dir, http.MethodPost, id, "state=blocked:kind=permission:app=hook"); code != http.StatusNoContent {
		t.Fatalf("post: %d %s", code, body)
	}
	s := statusIs(t, c, id, "blocked", holder.SourceReport)
	if s.Kind != "permission" || s.App != "hook" {
		t.Fatalf("status: %+v", s)
	}
	// A child's record is accepted and ignored.
	if code, _ := post(t, dir, http.MethodPost, id, "state=error:id=a/b"); code != http.StatusNoContent {
		t.Fatalf("a child: %d", code)
	}
	if s := do(t, c, &holder.Request{Op: "get", ID: id}).Info.Status; s.State != "blocked" {
		t.Fatalf("a child changed the status: %+v", s)
	}
	// Clearing the report brings the program's own back, with its own since.
	if code, body := post(t, dir, http.MethodPost, id, "state=clear"); code != http.StatusNoContent {
		t.Fatalf("clear: %d %s", code, body)
	}
	s = statusIs(t, c, id, "working", holder.SourceTerminal)
	if s.App != "own" {
		t.Fatalf("status: %+v", s)
	}
}

func TestStatusSinceIsWhenTheStateChanged(t *testing.T) {
	c, dir := start(t)
	id := run(t, c, "/bin/sh", "-c", "read x")
	post(t, dir, http.MethodPost, id, "state=working")
	first := statusIs(t, c, id, "working", holder.SourceReport).Since
	post(t, dir, http.MethodPost, id, "state=working:msg=SGk=")
	eventually(t, "the message", func() bool { return do(t, c, &holder.Request{Op: "get", ID: id}).Info.Status.Msg == "Hi" })
	if got := do(t, c, &holder.Request{Op: "get", ID: id}).Info.Status.Since; !got.Equal(first) {
		t.Fatalf("since moved from %s to %s though the state stayed", first, got)
	}
	post(t, dir, http.MethodPost, id, "state=done")
	if got := statusIs(t, c, id, "done", holder.SourceReport).Since; !got.After(first) {
		t.Fatalf("since stayed %s though the state changed", first)
	}
}

func TestStatusSocketAnswers(t *testing.T) {
	c, dir := start(t)
	id := run(t, c, "/bin/sh", "-c", "read x")
	for _, tc := range []struct {
		method, id, body string
		code             int
	}{
		{http.MethodPost, id, "state=idle", http.StatusNoContent},
		{http.MethodPost, id, "state=paused", http.StatusBadRequest},
		{http.MethodPost, id, "", http.StatusBadRequest},
		{http.MethodPost, id, "?", http.StatusBadRequest},
		{http.MethodPost, id, "state=idle:x=" + strings.Repeat("a", 4100), http.StatusBadRequest},
		{http.MethodPost, "0a0a0a0a-0a0a-4a0a-8a0a-0a0a0a0a0a0a", "state=idle", http.StatusNotFound},
		{http.MethodGet, id, "", http.StatusMethodNotAllowed},
		{http.MethodPut, id, "state=idle", http.StatusMethodNotAllowed},
	} {
		if code, body := post(t, dir, tc.method, tc.id, tc.body); code != tc.code {
			t.Errorf("%s %.12s %.20q: %d %q, want %d", tc.method, tc.id, tc.body, code, body, tc.code)
		}
	}
	// Once its program has ended, a report is refused.
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte("\r")})
	eventually(t, "the program ends", func() bool { return !do(t, c, &holder.Request{Op: "get", ID: id}).Info.Running() })
	if code, body := post(t, dir, http.MethodPost, id, "state=idle"); code != http.StatusConflict || !strings.Contains(body, "has ended") {
		t.Errorf("an ended terminal: %d %q", code, body)
	}
}

// A report ends with the program that made it: when another program takes
// the foreground, and when the program ends.
func TestStatusEnds(t *testing.T) {
	c, dir := start(t)
	// A job of an interactive shell has a process group of its own.
	id := run(t, c, "/bin/sh")
	shows(t, c, id, "$")
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte(`sh -c 'printf "\033]7501;state=working\033\\\\"; read x'` + "\r")})
	statusIs(t, c, id, "working", holder.SourceTerminal)
	post(t, dir, http.MethodPost, id, "state=blocked")
	statusIs(t, c, id, "blocked", holder.SourceReport)
	// The job ends, the shell takes the foreground and draws its prompt.
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte("\r")})
	noStatus(t, c, id)

	// The program's end.
	id = run(t, c, "/bin/sh", "-c", oscReport("state=working")+"; read x")
	statusIs(t, c, id, "working", holder.SourceTerminal)
	post(t, dir, http.MethodPost, id, "state=blocked")
	statusIs(t, c, id, "blocked", holder.SourceReport)
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte("\r")})
	noStatus(t, c, id)
	if i := do(t, c, &holder.Request{Op: "get", ID: id}).Info; i.Running() {
		t.Fatalf("still running: %+v", i)
	}
}

func TestStatusClearedByTheProgram(t *testing.T) {
	c, _ := start(t)
	id := run(t, c, "/bin/sh", "-c", oscReport("state=working")+"; read x; "+oscReport("state=clear")+"; read y")
	statusIs(t, c, id, "working", holder.SourceTerminal)
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte("\r")})
	noStatus(t, c, id)
}

// The program and the shell that replaces it have the terminal's session
// and the status socket in their environment, and a kept terminal's
// status ends with its program.
func TestStatusEnvironmentAndKeptShell(t *testing.T) {
	c, dir := start(t)
	r := do(t, c, &holder.Request{Op: "run", Run: &holder.RunSpec{Argv: []string{"/bin/sh", "-c", `echo "first $ROOKERY_SESSION $ROOKERY_STATUS_SOCKET"; ` + oscReport("state=done") + `; read x`},
		Env: append([]string{"ROOKERY_STATUS_SOCKET=/elsewhere"}, env...), Dir: "/", Cols: 400, Rows: 24, Shell: []string{"/bin/sh"}, Keep: true}})
	id, sock := r.Info.ID, filepath.Join(dir, holder.StatusSocketName)
	shows(t, c, id, "first "+id+" "+sock)
	statusIs(t, c, id, "done", holder.SourceTerminal)
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte("\r")})
	noStatus(t, c, id)
	eventually(t, "the shell", func() bool {
		i := do(t, c, &holder.Request{Op: "get", ID: id}).Info
		return i.Running() && i.Foreground != nil && i.PID != r.Info.PID
	})
	shows(t, c, id, "$")
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte(`echo "shell $ROOKERY_SESSION $ROOKERY_STATUS_SOCKET"` + "\r")})
	shows(t, c, id, "shell "+id+" "+sock)
	// The shell's own reports count too.
	if code, _ := post(t, dir, http.MethodPost, id, "state=idle"); code != http.StatusNoContent {
		t.Fatalf("post: %d", code)
	}
	statusIs(t, c, id, "idle", holder.SourceReport)
}

// A session id the caller gave is kept.
func TestStatusKeepsTheCallersSession(t *testing.T) {
	c, _ := start(t)
	r := do(t, c, &holder.Request{Op: "run", Run: &holder.RunSpec{Argv: []string{"/bin/sh", "-c", `echo "mine $ROOKERY_SESSION"; read x`},
		Env: append([]string{"ROOKERY_SESSION=custom-1"}, env...), Dir: "/", Cols: 400, Rows: 24}})
	shows(t, c, r.Info.ID, "mine custom-1")
}
