//go:build linux

package hostd

import (
	"context"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"
)

// Terminals bridges herdr core (hc): each Terminals.connect runs `hc connect`
// as the agent account and relays its stdio, which carries hc's protocol
// (a hello line, then framed JSON-RPC and attach streams), unchanged. hc
// starts its core on first use and keeps the terminals alive across
// connections; its socket stays on the host.

// HCSession is the hc session rookeryd's core runs under, apart from any core
// the agent account's user runs by hand.
const HCSession = "rookery"

const maxTerminalConnections = 64

var terminalConnections atomic.Int32

// hcProgram finds hc for an account: Options.HC in tests, else on the
// account's PATH (lspPath adds ~/.local/bin, where hc installs itself).
func (d *Daemon) hcProgram(a *Account) string {
	if d.o.HC != "" {
		return d.o.HC
	}
	return lookLsp("hc", lspPath(a))
}

func (d *Daemon) connectTerminals(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalsConnect")
	if err != nil {
		return nil, err
	}
	a, err := d.resolve("agent")
	if err != nil {
		return nil, err
	}
	prog := d.hcProgram(a)
	if prog == "" {
		return nil, fmt.Errorf("%w: herdr core (hc) is not installed for the agent", errUnavailable)
	}
	if terminalConnections.Add(1) > maxTerminalConnections {
		terminalConnections.Add(-1)
		return nil, fmt.Errorf("%w: %d terminal connections already open on this host", errExhausted, maxTerminalConnections)
	}
	defer terminalConnections.Add(-1)

	cmd, err := d.command(a, "agent", []string{prog, "connect", "--session", HCSession}, a.Home, map[string]string{"PATH": lspPath(a)})
	if err != nil {
		return nil, err
	}
	var stderr tail
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: hc: %v", errUnavailable, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		// The connection ends with the call; the core and its terminals stay.
		select {
		case <-ctx.Done():
			_ = in.Close()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = cmd.Process.Kill()
			}
		case <-done:
		}
	}()
	if tok, ok := f["data"].(value.Token); ok {
		go func() {
			r := call.Reader(uint64(tok))
			buf := make([]byte, readChunk)
			for {
				n, err := r.ReadContext(ctx, buf)
				if n > 0 {
					if _, werr := in.Write(buf[:n]); werr != nil {
						return
					}
				}
				if err != nil {
					_ = in.Close()
					return
				}
			}
		}()
	}
	w := call.Writer(ctx, 0)
	_, cerr := io.Copy(w, out)
	werr := cmd.Wait()
	close(done)
	if cerr != nil && ctx.Err() == nil {
		return nil, cerr
	}
	if werr != nil && ctx.Err() == nil {
		return nil, fmt.Errorf("%w: hc ended: %v: %s", errUnavailable, werr, stderr.String())
	}
	return nil, w.Close()
}
