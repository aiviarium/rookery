//go:build linux

package hostd_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/hostd"
)

// readFrame reads one LSP message: Content-Length headers, then the body.
func readFrame(r *bufio.Reader) (map[string]any, error) {
	n := -1
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		l = strings.TrimSpace(l)
		if l == "" {
			break
		}
		if v, ok := strings.CutPrefix(l, "Content-Length: "); ok {
			n, _ = strconv.Atoi(v)
		}
	}
	if n < 0 {
		return nil, fmt.Errorf("a frame without Content-Length")
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	var m map[string]any
	return m, json.Unmarshal(body, &m)
}

func writeFrame(w io.Writer, m map[string]any) error {
	b, _ := json.Marshal(m)
	_, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n%s", len(b), b)
	return err
}

// TestLspFakeServer is the language server the tests run: rookeryd starts this test binary with --lsp-fake. It
// answers initialize and shutdown, echoes any other request's method, and ends when stdin does.
func TestLspFakeServer(t *testing.T) {
	if !slices.Contains(os.Args, "--lsp-fake") {
		t.Skip("run by the LSP tests")
	}
	r := bufio.NewReader(os.Stdin)
	for {
		m, err := readFrame(r)
		if err != nil {
			os.Exit(0)
		}
		id, hasID := m["id"]
		if !hasID {
			continue
		}
		var result any
		switch m["method"] {
		case "initialize":
			wd, _ := os.Getwd()
			result = map[string]any{"capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "fake", "version": wd}}
		case "shutdown":
			result = nil
		default:
			result = m["method"]
		}
		_ = writeFrame(os.Stdout, map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
}

// declare writes a language server file in dir.
func declare(t *testing.T, dir string, s map[string]any) {
	t.Helper()
	b, _ := json.Marshal(s)
	if err := os.WriteFile(filepath.Join(dir, s["name"].(string)+".json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

type lspConn struct {
	in  io.WriteCloser
	out *bufio.Reader
	cc  *session.ClientCall
}

// lspOpen calls Lsp.connect.
func (h *host) lspOpen(ctx context.Context, server, workspace string) (*lspConn, error) {
	in := h.t.MustStruct("LspConnect", map[string]any{"server": server, "workspace": workspace, "data": value.Token(1)})
	cc, err := h.ada.Open(ctx, h.name, "Lsp.connect", in, nil)
	if err != nil {
		return nil, err
	}
	return &lspConn{in: cc.Writer(ctx, 1), out: bufio.NewReader(cc.Reader(0)), cc: cc}, nil
}

// lspRefused opens a connection that should be refused, and says how: the refusal comes with the first read.
func (h *host) lspRefused(ctx context.Context, server, workspace string) error {
	c, err := h.lspOpen(ctx, server, workspace)
	if err != nil {
		return err
	}
	defer func() { _ = c.cc.Cancel(status.Cancelled) }()
	_, err = c.out.ReadByte()
	return err
}

func TestLspServers(t *testing.T) {
	dir := t.TempDir()
	h := startWith(t, func(o *hostd.Options) { o.LspDir = dir })
	declare(t, dir, map[string]any{"name": "fake", "languages": []string{"fake"}, "extensions": []string{".fk"}, "rootMarkers": []string{"fake.toml"},
		"command": []string{os.Args[0], "-test.run=^TestLspFakeServer$", "--", "--lsp-fake"}})
	// A file that is wrong, and one that names a program that isn't there.
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte(`{"name": "Bad Name"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	declare(t, dir, map[string]any{"name": "missing", "languages": []string{"x"}, "command": []string{"no-such-language-server"}})

	list := h.must(t, "Lsp.servers", nil).([]any)
	got := map[string]map[string]any{}
	for _, x := range list {
		m := h.fields(t, "LspServer", x)
		got[m["name"].(string)] = m
	}
	for _, n := range []string{"gopls", "typescript-language-server", "rust-analyzer", "fake", "missing"} {
		if got[n] == nil {
			t.Fatalf("no server %s in %v", n, got)
		}
	}
	if got["Bad Name"] != nil || got["bad"] != nil {
		t.Fatal("a wrong file was offered")
	}
	if got["fake"]["available"] != true || got["fake"]["source"] != "config" || got["missing"]["available"] != false || got["gopls"]["source"] != "builtin" {
		t.Fatalf("servers: %v", got)
	}
	if exts, _ := got["fake"]["extensions"].([]any); len(exts) != 1 || exts[0] != ".fk" {
		t.Fatalf("extensions: %v", exts)
	}
}

func TestLspConnect(t *testing.T) {
	dir := t.TempDir()
	h := startWith(t, func(o *hostd.Options) { o.LspDir = dir })
	declare(t, dir, map[string]any{"name": "fake", "languages": []string{"fake"}, "command": []string{os.Args[0], "-test.run=^TestLspFakeServer$", "--", "--lsp-fake"}})
	declare(t, dir, map[string]any{"name": "missing", "languages": []string{"x"}, "command": []string{"no-such-language-server"}})
	ws := t.TempDir()

	ctx, cancel := context.WithTimeout(h.e.Ctx, 30*time.Second)
	defer cancel()

	// The refusals come before any byte.
	if err := h.lspRefused(ctx, "nothing", ws); session.Code(err) != status.NotFound {
		t.Fatalf("an unknown server: %v", err)
	}
	if err := h.lspRefused(ctx, "fake", "relative/dir"); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a relative workspace: %v", err)
	}
	if err := h.lspRefused(ctx, "fake", ws+"/../"+filepath.Base(ws)); session.Code(err) != status.InvalidArgument {
		t.Fatalf("an unclean workspace: %v", err)
	}
	if err := h.lspRefused(ctx, "missing", ws); session.Code(err) != status.Unavailable {
		t.Fatalf("a server that is not installed: %v", err)
	}
	if err := h.lspRefused(ctx, "fake", filepath.Join(ws, "nowhere")); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a workspace that is not there: %v", err)
	}

	c, err := h.lspOpen(ctx, "fake", ws)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFrame(c.in, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	m, err := readFrame(c.out)
	if err != nil {
		t.Fatal(err)
	}
	info := m["result"].(map[string]any)["serverInfo"].(map[string]any)
	// It runs in the workspace.
	if want, _ := filepath.EvalSymlinks(ws); info["version"] != ws && info["version"] != want {
		t.Fatalf("the server ran in %v, not %s", info["version"], ws)
	}
	if err := writeFrame(c.in, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "textDocument/hover"}); err != nil {
		t.Fatal(err)
	}
	if m, err = readFrame(c.out); err != nil || m["result"] != "textDocument/hover" {
		t.Fatalf("a second request: %v %v", m, err)
	}
	// Ending the client's stream ends the server, and the call with it.
	_ = c.in.Close()
	if _, err := io.Copy(io.Discard, c.out); err != nil {
		t.Fatalf("the stream ended with %v", err)
	}
}

// TestLspGopls runs the real gopls through rookeryd and the hub: it opens a file with a type error and waits for the
// diagnostic. It needs gopls on the machine and is skipped without it; CI installs it.
func TestLspGopls(t *testing.T) {
	gopls, err := exec.LookPath("gopls")
	if err != nil {
		if p := filepath.Join(os.Getenv("HOME"), "go", "bin", "gopls"); fileExists(p) {
			gopls = p
		} else {
			t.Skip("gopls is not installed")
		}
	}
	// gopls runs the go command, which the host looks for on the system's
	// PATH and in the account's ~/go/bin. A machine whose Go comes from a
	// version manager (CI's mise) has it on neither, so the test's own go
	// goes into the account's ~/go/bin.
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Skipf("no go command: %v", err)
	}
	goCmd := filepath.Join(strings.TrimSpace(string(goroot)), "bin", "go")
	dir := t.TempDir()
	h := startWith(t, func(o *hostd.Options) {
		o.LspDir = dir
		bin := filepath.Join(o.Layout.Home, "go", "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(goCmd, filepath.Join(bin, "go")); err != nil {
			t.Fatal(err)
		}
	})
	declare(t, dir, map[string]any{"name": "gopls-test", "languages": []string{"go"}, "command": []string{gopls}})
	ws := t.TempDir()
	src := "package main\n\nfunc main() {\n\tvar x int = \"not a number\"\n\t_ = x\n}\n"
	for f, body := range map[string]string{"go.mod": "module example.com/lsp\n\ngo 1.21\n", "main.go": src} {
		if err := os.WriteFile(filepath.Join(ws, f), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(h.e.Ctx, 120*time.Second)
	defer cancel()
	c, err := h.lspOpen(ctx, "gopls-test", ws)
	if err != nil {
		t.Fatal(err)
	}
	uri := "file://" + filepath.Join(ws, "main.go")
	for _, m := range []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"processId": nil, "rootUri": "file://" + ws, "capabilities": map[string]any{}}},
		{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}},
		{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": "go", "version": 1, "text": src}}},
	} {
		if err := writeFrame(c.in, m); err != nil {
			t.Fatal(err)
		}
	}
	for {
		m, err := readFrame(c.out)
		if err != nil {
			t.Fatalf("gopls said nothing about the error: %v", err)
		}
		if m["method"] != "textDocument/publishDiagnostics" {
			continue
		}
		ds := m["params"].(map[string]any)["diagnostics"].([]any)
		if len(ds) == 0 {
			continue
		}
		if msg, _ := json.Marshal(ds[0]); !bytes.Contains(msg, []byte("cannot use")) {
			t.Fatalf("a diagnostic: %s", msg)
		}
		break
	}
	_ = c.in.Close()
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
