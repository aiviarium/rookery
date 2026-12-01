//go:build linux

package hostd_test

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/hostd"
)

// hcWrapper runs the real hc in scratch state, config and runtime dirs, so the test never reaches a core someone
// uses. It skips the test when hc is not installed ($HC_BIN, else ~/.local/bin/hc or hc on PATH).
func hcWrapper(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("HC_BIN")
	if bin == "" {
		if home, err := os.UserHomeDir(); err == nil {
			if p := filepath.Join(home, ".local", "bin", "hc"); fileExists(p) {
				bin = p
			}
		}
	}
	if bin == "" {
		if p, err := exec.LookPath("hc"); err == nil {
			bin = p
		}
	}
	if bin == "" {
		t.Skip("herdr core (hc) is not installed")
	}
	// Short paths: the core's socket lives under the runtime dir.
	dir, err := os.MkdirTemp("", "rk-hc-")
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(dir, "hc")
	script := fmt.Sprintf("#!/bin/sh\nexport XDG_STATE_HOME=%[1]s/state XDG_CONFIG_HOME=%[1]s/config XDG_RUNTIME_DIR=%[1]s/run\nexec %[2]s \"$@\"\n", dir, bin)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop := exec.Command(wrapper, "server", "stop")
		stop.Env = append(os.Environ(), "HC_SESSION=rookery")
		if out, err := stop.CombinedOutput(); err != nil {
			t.Logf("stopping the scratch core: %v: %s", err, out)
		}
		// A stopped core leaves its terminal holder parked; end what still runs from the scratch dirs.
		procs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
		for _, f := range procs {
			if b, err := os.ReadFile(f); err == nil && strings.Contains(string(b), dir) {
				if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(f))); err == nil {
					_ = syscall.Kill(pid, syscall.SIGTERM)
				}
			}
		}
		_ = os.RemoveAll(dir)
	})
	return wrapper
}

type hcConn struct {
	in  io.Writer
	out *bufio.Reader
	id  int
}

func (c *hcConn) frame(ch uint32, kind byte, payload []byte) error {
	b := make([]byte, 9+len(payload))
	binary.LittleEndian.PutUint32(b, ch)
	b[4] = kind
	binary.LittleEndian.PutUint32(b[5:], uint32(len(payload)))
	copy(b[9:], payload)
	_, err := c.in.Write(b)
	return err
}

func (c *hcConn) read() (uint32, byte, []byte, error) {
	h := make([]byte, 9)
	if _, err := io.ReadFull(c.out, h); err != nil {
		return 0, 0, nil, err
	}
	p := make([]byte, binary.LittleEndian.Uint32(h[5:]))
	_, err := io.ReadFull(c.out, p)
	return binary.LittleEndian.Uint32(h), h[4], p, err
}

// call sends a JSON-RPC request on channel 0 and reads frames until its answer, handing others to other.
func (c *hcConn) call(method string, params any, other func(ch uint32, kind byte, p []byte)) (map[string]any, error) {
	c.id++
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if err := c.frame(0, 0, b); err != nil {
		return nil, err
	}
	for {
		ch, kind, p, err := c.read()
		if err != nil {
			return nil, err
		}
		if ch == 0 && kind == 0 {
			var m map[string]any
			if json.Unmarshal(p, &m) == nil && m["id"] == float64(c.id) {
				if e, ok := m["error"]; ok {
					return nil, fmt.Errorf("%s: %v", method, e)
				}
				r, _ := m["result"].(map[string]any)
				return r, nil
			}
			continue
		}
		if other != nil {
			other(ch, kind, p)
		}
	}
}

func TestTerminalsConnect(t *testing.T) {
	hc := hcWrapper(t)
	h := startWith(t, func(o *hostd.Options) { o.HC = hc })
	ctx, cancel := context.WithTimeout(h.e.Ctx, 60*time.Second)
	defer cancel()

	open := func() (*hcConn, *session.ClientCall) {
		cc, err := h.ada.Open(ctx, h.name, "Terminals.connect", h.t.MustStruct("TerminalsConnect", map[string]any{"data": value.Token(1)}), nil)
		if err != nil {
			t.Fatal(err)
		}
		c := &hcConn{in: cc.Writer(ctx, 1), out: bufio.NewReader(cc.Reader(0))}
		hello, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 0, "method": "hello",
			"params": map[string]any{"framed": true, "generation": 1, "features": []string{"automatic_input", "resize_notifications"}}})
		if _, err := c.in.Write(append(hello, '\n')); err != nil {
			t.Fatal(err)
		}
		line, err := c.out.ReadString('\n')
		if err != nil || !strings.Contains(line, `"framed":true`) {
			t.Fatalf("hello: %q %v", line, err)
		}
		return c, cc
	}

	c, cc := open()
	if _, err := c.call("terminal.run", map[string]any{"argv": []string{"sh", "-c", "exec cat"}, "name": "bridge",
		"size": map[string]any{"cols": 80, "rows": 24}, "no_parent": true}, nil); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	a, err := c.call("terminal.attach", map[string]any{"terminal": "bridge", "cols": 100, "rows": 30, "resize_notifications": true},
		func(ch uint32, kind byte, p []byte) {
			if kind == 0 {
				out.Write(p)
			}
		})
	if err != nil {
		t.Fatal(err)
	}
	ch := uint32(a["channel"].(float64))
	// Typed input goes through, the output comes back as DATA frames on the attach channel, and credit flows back.
	if err := c.frame(ch, 0, []byte("through the bridge\r")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for !strings.Contains(out.String(), "through the bridge") && time.Now().Before(deadline) {
		gotCh, kind, p, err := c.read()
		if err != nil {
			t.Fatal(err)
		}
		if gotCh == ch && kind == 0 {
			out.Write(p)
			credit := make([]byte, 4)
			binary.LittleEndian.PutUint32(credit, uint32(len(p)))
			_ = c.frame(ch, 1, credit)
		}
	}
	if !strings.Contains(out.String(), "through the bridge") {
		t.Fatalf("output: %q", out.String())
	}
	_ = cc.Cancel(status.Cancelled)

	// The terminal outlives the connection: a new one finds it still running.
	c2, cc2 := open()
	defer func() { _ = cc2.Cancel(status.Cancelled) }()
	got, err := c2.call("terminal.get", map[string]any{"terminal": "bridge"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	term, _ := got["terminal"].(map[string]any)
	if term == nil {
		term = got
	}
	if term["state"] != "live" {
		t.Fatalf("the terminal after the first connection: %v", got)
	}
	if _, err := c2.call("terminal.kill", map[string]any{"terminal": "bridge"}, nil); err != nil {
		t.Fatal(err)
	}
}
