package supervise

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

// OpStatus asks the control socket for the parts' states.
const OpStatus = "status"

// message is one line on the control socket: a request, or its answer.
type message struct {
	Op    string  `json:"op,omitempty"`
	Part  string  `json:"part,omitempty"`
	Error string  `json:"error,omitempty"`
	Parts []State `json:"parts,omitempty"`
}

// Serve answers requests on a Unix socket at path until ctx ends, so that
// a command run in the container (an upgrade, a restore, the health check)
// can stop, start and restart parts and read their states. Only the
// container's root reaches it.
func (s *Supervisor) Serve(ctx context.Context, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	_ = os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return err
	}
	go func() {
		<-ctx.Done()
		l.Close()
	}()
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go s.answer(ctx, c)
	}
}

func (s *Supervisor) answer(ctx context.Context, c net.Conn) {
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	var req, res message
	if err := json.Unmarshal(line, &req); err != nil {
		res.Error = "the request does not parse: " + err.Error()
	} else if req.Op != OpStatus {
		if err := s.Ask(ctx, req.Part, req.Op); err != nil {
			res.Error = err.Error()
		}
	}
	res.Parts = s.Status()
	b, _ := json.Marshal(res)
	_, _ = c.Write(append(b, '\n'))
}

// Call sends one request to the control socket at path and answers the
// parts' states after it. op is OpStatus, or a part's OpStart, OpStop or
// OpRestart.
func Call(ctx context.Context, path, op, part string) ([]State, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrUnreachable, path, err)
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	b, _ := json.Marshal(message{Op: op, Part: part})
	if _, err := c.Write(append(b, '\n')); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("the supervisor's answer: %w", err)
	}
	var res message
	if err := json.Unmarshal(line, &res); err != nil {
		return nil, fmt.Errorf("the supervisor's answer: %w", err)
	}
	if res.Error != "" {
		return res.Parts, errors.New(res.Error)
	}
	return res.Parts, nil
}

// ErrUnreachable is a control socket that doesn't take connections: the
// supervisor isn't running, or hasn't started yet.
var ErrUnreachable = errors.New("the supervisor's socket doesn't answer")
