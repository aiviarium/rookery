//go:build linux

package hostd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// LspDir is where a host declares more language servers: one JSON file each,
//
//	{"name": "pyright", "languages": ["python"], "extensions": [".py"],
//	 "rootMarkers": ["pyproject.toml"], "command": ["pyright-langserver", "--stdio"]}
//
// A file is how a plugin's feature adds one (it puts the file there); a name
// that is a built-in's replaces it. Only root writes here, so what Lsp.connect
// starts is never what a caller sends.
const LspDir = EtcDir + "/lsp.d"

// maxLspServers bounds the language servers a host runs at once.
const maxLspServers = 16

// lspSpec is a language server rookeryd may start.
type lspSpec struct {
	Name        string   `json:"name"`
	Languages   []string `json:"languages"`
	Extensions  []string `json:"extensions"`
	RootMarkers []string `json:"rootMarkers"`
	Command     []string `json:"command"`
	source      string
}

var lspName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// builtinLsp are the servers every host offers when their programs are installed.
func builtinLsp() []lspSpec {
	return []lspSpec{
		{Name: "gopls", Languages: []string{"go", "gomod"}, Extensions: []string{".go"}, RootMarkers: []string{"go.work", "go.mod"}, Command: []string{"gopls"}},
		{Name: "typescript-language-server", Languages: []string{"typescript", "typescriptreact", "javascript", "javascriptreact"},
			Extensions:  []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"},
			RootMarkers: []string{"tsconfig.json", "jsconfig.json", "package.json"}, Command: []string{"typescript-language-server", "--stdio"}},
		{Name: "rust-analyzer", Languages: []string{"rust"}, Extensions: []string{".rs"}, RootMarkers: []string{"Cargo.toml"}, Command: []string{"rust-analyzer"}},
	}
}

func (s lspSpec) check() error {
	switch {
	case !lspName.MatchString(s.Name):
		return fmt.Errorf("the name %q is lowercase letters, digits, . _ and -", s.Name)
	case len(s.Command) == 0 || s.Command[0] == "":
		return fmt.Errorf("%s has no command", s.Name)
	case len(s.Languages) == 0:
		return fmt.Errorf("%s serves no language", s.Name)
	}
	return nil
}

// lspSpecs are the built-in servers with those declared in the folder over them, by name.
func (d *Daemon) lspSpecs() []lspSpec {
	by := map[string]lspSpec{}
	for _, s := range builtinLsp() {
		s.source = "builtin"
		by[s.Name] = s
	}
	dir := d.o.LspDir
	if dir == "" {
		dir = LspDir
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var s lspSpec
		if err := json.Unmarshal(b, &s); err != nil {
			d.log.Warn("a language server file is not JSON", "file", f, "err", err)
			continue
		}
		if err := s.check(); err != nil {
			d.log.Warn("a language server file is refused", "file", f, "err", err)
			continue
		}
		s.source = "config"
		by[s.Name] = s
	}
	out := make([]lspSpec, 0, len(by))
	for _, s := range by {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// lspPath is the PATH a language server is looked for and run with: the system's, then where the language's own
// tools put programs in the account's home (go install, cargo, npm -g with a prefix, pipx).
func lspPath(a *Account) string {
	dirs := []string{"/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin", "/usr/local/go/bin"}
	for _, h := range []string{"go/bin", ".cargo/bin", ".local/bin", ".npm-global/bin", ".bun/bin"} {
		dirs = append(dirs, filepath.Join(a.Home, h))
	}
	return strings.Join(dirs, ":")
}

// lookLsp finds a server's program on path, as exec.LookPath would with that PATH.
func lookLsp(prog, path string) string {
	if strings.Contains(prog, "/") {
		if st, err := os.Stat(prog); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return prog
		}
		return ""
	}
	for _, dir := range filepath.SplitList(path) {
		p := filepath.Join(dir, prog)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func strs(l []string) []any {
	out := make([]any, 0, len(l))
	for _, s := range l {
		out = append(out, s)
	}
	return out
}

func (d *Daemon) lspServers(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	a, err := d.resolve("agent")
	if err != nil {
		return nil, err
	}
	path := lspPath(a)
	out := []any{}
	for _, s := range d.lspSpecs() {
		out = append(out, d.t.MustStruct("LspServer", map[string]any{
			"name": s.Name, "languages": strs(s.Languages), "extensions": strs(s.Extensions), "rootMarkers": strs(s.RootMarkers),
			"source": s.source, "available": lookLsp(s.Command[0], path) != "",
		}))
	}
	return out, nil
}

var lspRunning atomic.Int32

// connectLsp starts a language server as the agent account, in the workspace, and relays its stdio.
func (d *Daemon) connectLsp(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "LspConnect")
	if err != nil {
		return nil, err
	}
	name, ws := sval.String(f, "server"), sval.String(f, "workspace")
	var spec *lspSpec
	for _, s := range d.lspSpecs() {
		if s.Name == name {
			s := s
			spec = &s
		}
	}
	if spec == nil {
		return nil, fmt.Errorf("%w: no language server %q (Lsp.servers lists them)", errNotFound, name)
	}
	if !filepath.IsAbs(ws) || filepath.Clean(ws) != ws {
		return nil, fmt.Errorf("%w: the workspace is a clean absolute path", errInvalid)
	}
	a, err := d.resolve("agent")
	if err != nil {
		return nil, err
	}
	path := lspPath(a)
	prog := lookLsp(spec.Command[0], path)
	if prog == "" {
		return nil, fmt.Errorf("%w: %s is not installed for the agent (not on %s)", errUnavailable, spec.Command[0], path)
	}
	if lspRunning.Add(1) > maxLspServers {
		lspRunning.Add(-1)
		return nil, fmt.Errorf("%w: %d language servers already run on this host", errExhausted, maxLspServers)
	}
	defer lspRunning.Add(-1)

	argv := append([]string{prog}, spec.Command[1:]...)
	cmd, err := d.command(a, "agent", argv, ws, map[string]string{"PATH": path})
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
		return nil, fmt.Errorf("%w: %s: %v", errUnavailable, spec.Name, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		// The server ends with the call: its stdin closes, then it is killed if it stays.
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
		d.log.Info("a language server ended", "server", spec.Name, "err", werr, "stderr", stderr.String())
		return nil, fmt.Errorf("%w: %s ended: %v: %s", errUnavailable, spec.Name, werr, stderr.String())
	}
	return nil, w.Close()
}

// tail keeps the last bytes written to it: what a server said on stderr before it ended.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2048 {
		t.b = t.b[len(t.b)-2048:]
	}
	return len(p), nil
}

func (t *tail) String() string { return string(bytes.TrimSpace(t.b)) }
