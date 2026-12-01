//go:build linux

package hostd

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// rookeryd keeps its lasting terminals in herdr core (hc): one core per
// account terminals run as, each reached over one private connection, the
// stdio of `hc connect`, which speaks hc's framed protocol (a hello line,
// then frames of [channel u32][kind u8][length u32] and the payload, little
// endian: JSON-RPC on channel 0, a channel per attach or subscription).
// Nothing of it leaves the host but through Terminals.connect.

// hc's frame kinds.
const (
	hcData      = 0
	hcCredit    = 1
	hcClose     = 2
	hcResize    = 3
	hcFocus     = 4
	hcFacts     = 5
	hcAutoInput = 6
)

// hcGeneration is the protocol generation rookeryd speaks.
const hcGeneration = 1

// hcNeeds are the methods and features rookeryd maps; a core without one
// works for the rest, and Terminals.status names what it lacks.
var (
	hcNeedMethods = []string{"terminal.run", "terminal.list", "terminal.get", "terminal.kill", "terminal.rm", "terminal.keep",
		"terminal.label", "terminal.read", "terminal.attach", "terminal.send", "terminal.wait", "terminal.keys",
		"terminal.interrupt", "terminal.put", "templates.list", "events.subscribe", "server.restart"}
	hcNeedFeatures = []string{"framed", "attach", "events", "automatic_input"}
)

// hcError is an error the core answered, with its stable kind.
type hcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Kind string `json:"kind"`
		Hint string `json:"hint"`
	} `json:"data"`
}

func (e *hcError) Error() string { return e.Message }

// Unwrap gives the core error a rookeryd error, by its kind.
func (e *hcError) Unwrap() error {
	switch e.Data.Kind {
	case "not_found":
		return errNotFound
	case "invalid", "invalid_params", "bad_request":
		return errInvalid
	case "exists", "name_taken":
		return errExists
	case "unavailable", "unreachable":
		return errUnavailable
	}
	if e.Code == -32602 {
		return errInvalid
	}
	return errPrecondition
}

// hcHello is what the core said in its hello.
type hcHello struct {
	Generation int      `json:"generation"`
	Version    string   `json:"version"`
	Methods    []string `json:"methods"`
	Features   []string `json:"features"`
	Core       struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"core"`
}

// missing lists what rookeryd needs that this core lacks.
func (h *hcHello) missing() []string {
	var out []string
	have := map[string]bool{}
	for _, m := range h.Methods {
		have[m] = true
	}
	for _, f := range h.Features {
		have["feature:"+f] = true
	}
	for _, m := range hcNeedMethods {
		if !have[m] {
			out = append(out, m)
		}
	}
	for _, f := range hcNeedFeatures {
		if !have["feature:"+f] {
			out = append(out, f)
		}
	}
	return out
}

func (h *hcHello) has(method string) bool {
	for _, m := range h.Methods {
		if m == method {
			return true
		}
	}
	return false
}

// hcFrame is one frame for a channel.
type hcFrame struct {
	kind    byte
	payload []byte
}

// hcChannel is an attach's or a subscription's channel: frames queue up
// until read; the core sends no more than the credit given back.
type hcChannel struct {
	id     uint32
	mu     sync.Mutex
	cond   *sync.Cond
	q      []hcFrame
	closed bool
	reason string
}

func newHCChannel(id uint32) *hcChannel {
	c := &hcChannel{id: id}
	c.cond = sync.NewCond(&c.mu)
	return c
}

func (c *hcChannel) push(f hcFrame) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.q = append(c.q, f)
	c.cond.Broadcast()
}

func (c *hcChannel) end(reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed, c.reason = true, reason
	}
	c.cond.Broadcast()
}

// next waits for the next frame; ok is false once the channel ended and
// everything queued was read.
func (c *hcChannel) next(ctx context.Context) (hcFrame, bool) {
	stop := context.AfterFunc(ctx, func() {
		c.mu.Lock()
		c.cond.Broadcast()
		c.mu.Unlock()
	})
	defer stop()
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.q) == 0 && !c.closed && ctx.Err() == nil {
		c.cond.Wait()
	}
	if len(c.q) == 0 {
		return hcFrame{}, false
	}
	f := c.q[0]
	c.q = c.q[1:]
	return f, true
}

// hcConn is one `hc connect`.
type hcConn struct {
	cmd   *exec.Cmd
	in    io.WriteCloser
	wmu   sync.Mutex
	hello hcHello

	mu       sync.Mutex
	nextID   int64
	pending  map[int64]chan hcReply
	channels map[uint32]*hcChannel
	early    map[uint32][]hcFrame
	done     chan struct{}
	err      error
}

type hcReply struct {
	result json.RawMessage
	err    error
}

// dialHC starts `hc connect` and says hello.
func dialHC(cmd *exec.Cmd) (*hcConn, error) {
	var stderr tail
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	outp, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: the terminal core: %v", errUnavailable, err)
	}
	c := &hcConn{cmd: cmd, in: in, pending: map[int64]chan hcReply{}, channels: map[uint32]*hcChannel{}, early: map[uint32][]hcFrame{},
		done: make(chan struct{})}
	out := bufio.NewReaderSize(outp, 64<<10)
	hello, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 0, "method": "hello",
		"params": map[string]any{"framed": true, "generation": hcGeneration, "features": []string{"automatic_input", "resize_notifications"}}})
	type lineRes struct {
		line []byte
		err  error
	}
	got := make(chan lineRes, 1)
	go func() {
		l, err := out.ReadBytes('\n')
		got <- lineRes{l, err}
	}()
	if _, err := in.Write(append(hello, '\n')); err != nil {
		c.kill()
		return nil, fmt.Errorf("%w: the terminal core: %v: %s", errUnavailable, err, stderr.String())
	}
	var lr lineRes
	select {
	case lr = <-got:
	case <-time.After(30 * time.Second):
		c.kill()
		return nil, fmt.Errorf("%w: the terminal core did not answer within 30 s: %s", errUnavailable, stderr.String())
	}
	if lr.err != nil {
		c.kill()
		return nil, fmt.Errorf("%w: the terminal core: %v: %s", errUnavailable, lr.err, stderr.String())
	}
	var m struct {
		Result *hcHello `json:"result"`
		Error  *hcError `json:"error"`
	}
	if err := json.Unmarshal(lr.line, &m); err != nil || (m.Result == nil && m.Error == nil) {
		c.kill()
		return nil, fmt.Errorf("%w: the terminal core answered the hello with %q", errUnavailable, string(lr.line))
	}
	if m.Error != nil {
		c.kill()
		return nil, fmt.Errorf("%w: the terminal core refused the hello: %s", errUnavailable, m.Error.Message)
	}
	c.hello = *m.Result
	go c.read(out)
	go func() {
		<-c.done
		_ = c.in.Close()
		w := make(chan struct{})
		go func() { _ = cmd.Wait(); close(w) }()
		select {
		case <-w:
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
			<-w
		}
	}()
	return c, nil
}

func (c *hcConn) kill() {
	_ = c.in.Close()
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
		_ = c.cmd.Wait()
	}
}

func (c *hcConn) read(out *bufio.Reader) {
	h := make([]byte, 9)
	for {
		if _, err := io.ReadFull(out, h); err != nil {
			c.fail(err)
			return
		}
		ch, kind, n := binary.LittleEndian.Uint32(h), h[4], binary.LittleEndian.Uint32(h[5:])
		if n > maxHCFrame {
			c.fail(fmt.Errorf("a frame of %d bytes", n))
			return
		}
		p := make([]byte, n)
		if _, err := io.ReadFull(out, p); err != nil {
			c.fail(err)
			return
		}
		if ch == 0 {
			c.reply(p)
			continue
		}
		c.mu.Lock()
		hc := c.channels[ch]
		if hc == nil {
			// An attach's first paint comes right after its answer.
			c.early[ch] = append(c.early[ch], hcFrame{kind, p})
		}
		c.mu.Unlock()
		if hc != nil {
			hc.push(hcFrame{kind, p})
			if kind == hcClose {
				hc.end(string(p))
				c.mu.Lock()
				delete(c.channels, ch)
				c.mu.Unlock()
			}
		}
	}
}

func (c *hcConn) reply(p []byte) {
	var m struct {
		ID     *int64          `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *hcError        `json:"error"`
	}
	if json.Unmarshal(p, &m) != nil || m.ID == nil {
		return
	}
	c.mu.Lock()
	ch := c.pending[*m.ID]
	delete(c.pending, *m.ID)
	c.mu.Unlock()
	if ch == nil {
		return
	}
	if m.Error != nil {
		ch <- hcReply{err: m.Error}
	} else {
		ch <- hcReply{result: m.Result}
	}
}

func (c *hcConn) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		return
	default:
	}
	c.err = err
	close(c.done)
	for id, ch := range c.pending {
		ch <- hcReply{err: fmt.Errorf("%w: the terminal core's connection ended: %v", errUnavailable, err)}
		delete(c.pending, id)
	}
	for id, hc := range c.channels {
		hc.end("connection lost")
		delete(c.channels, id)
	}
}

func (c *hcConn) close() { c.fail(errors.New("closed")) }

func (c *hcConn) alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// maxHCFrame bounds a frame's payload either way.
const maxHCFrame = 64 << 20

func (c *hcConn) frame(ch uint32, kind byte, payload []byte) error {
	if len(payload) > maxHCFrame {
		return fmt.Errorf("a frame of %d bytes", len(payload))
	}
	b := make([]byte, 9+len(payload))
	binary.LittleEndian.PutUint32(b, ch)
	b[4] = kind
	binary.LittleEndian.PutUint32(b[5:], uint32(len(payload)))
	copy(b[9:], payload)
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.in.Write(b)
	return err
}

// call makes a JSON-RPC call and decodes its result into out (when not nil).
func (c *hcConn) call(ctx context.Context, method string, params, out any) error {
	c.mu.Lock()
	if !c.alive() {
		c.mu.Unlock()
		return fmt.Errorf("%w: the terminal core's connection ended", errUnavailable)
	}
	c.nextID++
	id := c.nextID
	ch := make(chan hcReply, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	if params == nil {
		params = map[string]any{}
	}
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	if err := c.frame(0, hcData, b); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return fmt.Errorf("%w: the terminal core: %v", errUnavailable, err)
	}
	select {
	case r := <-ch:
		if r.err != nil {
			return r.err
		}
		if out != nil {
			if err := json.Unmarshal(r.result, out); err != nil {
				return fmt.Errorf("the terminal core's answer to %s: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

// open makes a call that opens a channel (terminal.attach,
// events.subscribe) and claims the channel its answer names, with what
// came on it already.
func (c *hcConn) open(ctx context.Context, method string, params any, out any) (*hcChannel, error) {
	var raw json.RawMessage
	if err := c.call(ctx, method, params, &raw); err != nil {
		return nil, err
	}
	var r struct {
		Channel *uint32 `json:"channel"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Channel == nil {
		return nil, fmt.Errorf("the terminal core's answer to %s names no channel", method)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return nil, err
		}
	}
	hc := newHCChannel(*r.Channel)
	c.mu.Lock()
	if !c.alive() {
		c.mu.Unlock()
		return nil, fmt.Errorf("%w: the terminal core's connection ended", errUnavailable)
	}
	c.channels[hc.id] = hc
	early := c.early[hc.id]
	delete(c.early, hc.id)
	c.mu.Unlock()
	for _, f := range early {
		hc.push(f)
		if f.kind == hcClose {
			hc.end(string(f.payload))
		}
	}
	return hc, nil
}

// release forgets a channel rookeryd closed.
func (c *hcConn) release(hc *hcChannel) {
	c.mu.Lock()
	delete(c.channels, hc.id)
	c.mu.Unlock()
	hc.end("closed")
}

// hcCore is one account's core: its program, and the connection to it,
// made again when it ends.
type hcCore struct {
	d    *Daemon
	role string // agent, operator or root

	mu      sync.Mutex
	conn    *hcConn
	dialing chan struct{}
	lastErr error
	lastTry time.Time
}

// hcSession names the core of an account apart from cores its user runs
// by hand, and apart from each other in single mode, where every account
// is rookeryd's own.
func hcSession(role string) string {
	if role == "agent" {
		return "rookery"
	}
	return "rookery-" + role
}

// get returns the live connection, dialing one when there is none.
func (k *hcCore) get(ctx context.Context) (*hcConn, error) {
	for {
		k.mu.Lock()
		if k.conn != nil && k.conn.alive() {
			c := k.conn
			k.mu.Unlock()
			return c, nil
		}
		if w := k.dialing; w != nil {
			k.mu.Unlock()
			select {
			case <-w:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		// A core that failed to start is not tried again at once.
		if k.lastErr != nil && time.Since(k.lastTry) < 2*time.Second {
			err := k.lastErr
			k.mu.Unlock()
			return nil, err
		}
		w := make(chan struct{})
		k.dialing = w
		k.mu.Unlock()
		c, err := k.dial()
		k.mu.Lock()
		k.dialing = nil
		k.lastTry = time.Now()
		k.lastErr = err
		if err == nil {
			k.conn = c
		}
		close(w)
		k.mu.Unlock()
		if err != nil {
			return nil, err
		}
		k.d.terms.connected(k, c)
		return c, nil
	}
}

func (k *hcCore) dial() (*hcConn, error) {
	prog, err := k.d.hcProgram()
	if err != nil {
		return nil, err
	}
	a, err := k.d.resolve(k.role)
	if err != nil {
		return nil, err
	}
	cmd, err := k.command(prog, a)
	if err != nil {
		return nil, err
	}
	c, err := dialHC(cmd)
	if err != nil {
		k.d.log.Warn("the terminal core does not start", "account", k.role, "err", err)
		return nil, err
	}
	if c.hello.Generation != hcGeneration {
		c.close()
		return nil, fmt.Errorf("%w: the terminal core speaks protocol generation %d, rookeryd %d; update rookeryd", errUnavailable, c.hello.Generation, hcGeneration)
	}
	if miss := c.hello.missing(); len(miss) > 0 {
		k.d.log.Warn("the terminal core lacks what rookeryd uses", "account", k.role, "version", c.hello.Version, "missing", miss)
	}
	return c, nil
}

// command is `hc connect` to the core, as its account. The program's folder
// comes first on the PATH, so hc inside a terminal is rookeryd's too; on a
// host the account's user manager, which the core runs under to outlive
// rookeryd, is reached through its runtime folder.
func (k *hcCore) command(prog string, a *Account) (*exec.Cmd, error) {
	env := map[string]string{"PATH": filepath.Dir(prog) + ":" + lspPath(a)}
	if !k.d.layout.Single {
		k.d.ensureLinger(a)
		if run := filepath.Join("/run/user", strconv.FormatUint(uint64(a.UID), 10)); dirExists(run) {
			env["XDG_RUNTIME_DIR"] = run
			env["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=" + filepath.Join(run, "bus")
		}
	}
	for key, v := range k.d.o.HCEnv {
		env[key] = v
	}
	return k.d.command(a, k.role, []string{prog, "connect", "--session", hcSession(k.role)}, a.Home, env)
}

// call is a call on the core, which needs the method.
func (k *hcCore) call(ctx context.Context, method string, params, out any) error {
	c, err := k.get(ctx)
	if err != nil {
		return err
	}
	if !c.hello.has(method) {
		return fmt.Errorf("%w: the terminal core %s has no %s; update it with Terminals.update", errPrecondition, c.hello.Version, method)
	}
	return c.call(ctx, method, params, out)
}

// drop closes the connection, as after an update restarted the core.
func (k *hcCore) drop() {
	k.mu.Lock()
	c := k.conn
	k.conn = nil
	k.lastErr = nil
	k.mu.Unlock()
	if c != nil {
		c.close()
	}
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}
