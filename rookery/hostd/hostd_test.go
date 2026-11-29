package hostd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
)

// host is a rookeryd in single mode, linked to a hub in memory.
type host struct {
	e    *testenv.Env
	d    *hostd.Daemon
	dir  string
	root string
	name string // its node
	ada  *node.Node
	t    *sval.Types
}

func start(t *testing.T, settings map[string]any) *host {
	t.Helper()
	return startWith(t, settings, nil)
}

// startWith starts a host whose options mod changes.
func startWith(t *testing.T, settings map[string]any, mod func(*hostd.Options)) *host {
	t.Helper()
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	e.Serve(o, true)
	h, err := o.Platform.Hosts().Create(e.Ctx, api.Host{Name: "web-1", Type: api.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	nodeID := authority.HostNode(h.ID)
	link, err := hubctl.EnsureLink(e.Ctx, o.Platform, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "home", "work")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	l := hostd.SingleLayout(dir)
	if err := os.MkdirAll(filepath.Dir(l.Settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if settings == nil {
		settings = map[string]any{}
	}
	if settings["roots"] == nil {
		settings["roots"] = []string{root}
	}
	writeJSON(t, l.Settings, settings)
	id := &hostd.Identity{ID: strings.TrimPrefix(nodeID, "host."), Name: "web-1", Type: "managed"}
	ho := hostd.Options{Layout: l, Version: "test", Log: e.Log, Identity: id, Credential: link.Credential, Dial: e.Dial}
	if mod != nil {
		mod(&ho)
	}
	d, err := hostd.New(ho)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(e.Ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("rookeryd did not stop within 10 s")
		}
	})
	ada := e.Client(testenv.AdminToken)
	e.Eventually("ada sees the host", func() bool { return testenv.Sees(ada, nodeID) })
	return &host{e: e, d: d, dir: dir, root: root, name: nodeID, ada: ada, t: sval.New(ada.Session().PeerFacet(nodeID))}
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (h *host) call(method string, in any) (any, error) {
	ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
	defer cancel()
	return h.ada.Call(ctx, h.name, method, in)
}

func (h *host) must(t *testing.T, method string, in any) any {
	t.Helper()
	out, err := h.call(method, in)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return out
}

func (h *host) fields(t *testing.T, typ string, v any) map[string]any {
	t.Helper()
	f, err := h.t.Fields(typ, v)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func list(v ...string) []any {
	out := []any{}
	for _, s := range v {
		out = append(out, s)
	}
	return out
}

// output waits for a session to end and answers its output.
func (h *host) output(t *testing.T, id any) (string, map[string]any) {
	t.Helper()
	var s map[string]any
	h.e.Eventually("the session ends", func() bool {
		s = h.fields(t, "Session", h.must(t, "Sessions.get", id))
		return h.t.EnumName(s["state"]) == "exited"
	})
	o := h.fields(t, "Output", h.must(t, "Sessions.output", h.t.MustStruct("OutputRequest", map[string]any{"session": id})))
	return string(o["data"].([]byte)), s
}

func TestStatusAndActions(t *testing.T) {
	h := start(t, nil)
	st := h.fields(t, "HostStatus", h.must(t, "Host.status", nil))
	if st["version"] != "test" || h.t.EnumName(st["type"]) != "managed" || len(sval.List(st, "roots")) != 1 {
		t.Fatalf("status: %v", st)
	}
	stats := h.fields(t, "Stats", h.must(t, "Host.stats", nil))
	if stats["cpus"].(uint64) == 0 || len(sval.List(stats, "load")) != 3 {
		t.Fatalf("stats: %v", stats)
	}

	writeJSON(t, filepath.Join(h.dir, "etc", "actions.json"), []hostd.Action{
		{Name: "greet", Label: "Greet", Agent: true, Arguments: []hostd.ActionArgument{{Name: "who", Required: true}},
			Run: `echo "hello $ROOKERY_ARG_WHO from $ROOKERY_ACTION"`},
		{Name: "greet-more", Extends: []string{"greet"}, Run: `echo "and more"; exit 4`},
	})
	acts := sval.List(map[string]any{"l": h.must(t, "Actions.list", nil)}, "l")
	names := map[string]bool{}
	for _, a := range acts {
		names[h.fields(t, "ActionInfo", a)["name"].(string)] = true
	}
	if !names["status"] || !names["greet"] || !names["reboot"] || names["greet-more"] {
		t.Fatalf("actions: %v", names)
	}

	// The built-in status action prints what the old e2e checks.
	s := h.fields(t, "Session", h.must(t, "Actions.run", h.t.MustStruct("RunAction", map[string]any{"name": "status", "arguments": map[string]any{}})))
	out, _ := h.output(t, s["id"])
	if !strings.Contains(out, "Host        ") || !strings.Contains(out, "Disk        ") || !strings.Contains(out, "Type        managed") {
		t.Fatalf("status output:\n%s", out)
	}

	// Arguments become variables; steps that extend an action follow it.
	args := map[string]any{"who": h.t.MustUnion("Value", "text", "ada")}
	s = h.fields(t, "Session", h.must(t, "Actions.run", h.t.MustStruct("RunAction", map[string]any{"name": "greet", "arguments": args})))
	out, end := h.output(t, s["id"])
	if out != "hello ada from greet\nand more\n" || end["exitCode"] != int64(4) {
		t.Fatalf("greet: %q %v", out, end["exitCode"])
	}
	_, err := h.call("Actions.run", h.t.MustStruct("RunAction", map[string]any{"name": "greet", "arguments": map[string]any{}}))
	if session.Code(err) != status.InvalidArgument {
		t.Fatalf("a missing argument: %v", err)
	}
	_, err = h.call("Actions.run", h.t.MustStruct("RunAction", map[string]any{"name": "reboot", "arguments": map[string]any{}}))
	if session.Code(err) != status.PermissionDenied {
		t.Fatalf("reboot without runPrivileged: %v", err)
	}
	_, err = h.call("Actions.run", h.t.MustStruct("RunAction", map[string]any{"name": "nope", "arguments": map[string]any{}}))
	if session.Code(err) != status.NotFound {
		t.Fatalf("an unknown action: %v", err)
	}

	// A member has no grant on the host.
	mo := h.e.Client(testenv.MemberToken)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 5*time.Second)
	defer cancel()
	if _, err := mo.Call(ctx, h.name, "Host.status", nil); err == nil {
		t.Fatal("a member called the host")
	}
}

func TestTerminal(t *testing.T) {
	h := start(t, nil)
	s := h.fields(t, "Session", h.must(t, "Sessions.open", h.t.MustStruct("OpenSession", map[string]any{
		"kind": h.t.Enum("SessionKind.terminal"), "command": list("/bin/sh"), "env": map[string]any{"PS1": "$ "},
		"size": h.t.MustStruct("TermSize", map[string]any{"rows": uint64(24), "cols": uint64(80)})})))
	id := s["id"]
	ctx, cancel := context.WithTimeout(h.e.Ctx, 20*time.Second)
	defer cancel()
	cc, err := h.ada.Open(ctx, h.name, "Sessions.attach", h.t.MustStruct("AttachRequest", map[string]any{"session": id, "from": uint64(0),
		"readOnly": false, "input": value.Token(1)}), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		t.Fatal(err)
	}
	att := h.fields(t, "Attached", res)
	tok := att["output"].(value.Token)
	got := make(chan string, 1)
	go func() {
		var all bytes.Buffer
		buf := make([]byte, 4096)
		r := cc.Reader(uint64(tok))
		for {
			n, err := r.ReadContext(ctx, buf)
			all.Write(buf[:n])
			if strings.Contains(all.String(), "rk-42") || err != nil {
				got <- all.String()
				return
			}
		}
	}()
	w := cc.Writer(ctx, 1)
	if _, err := w.Write([]byte("echo rk-$((40+2))\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case out := <-got:
		if !strings.Contains(out, "rk-42") {
			t.Fatalf("the terminal wrote %q", out)
		}
	case <-ctx.Done():
		t.Fatal("no output from the terminal")
	}
	// The screen shows it, and a resize reaches the program.
	h.must(t, "Sessions.resize", h.t.MustStruct("ResizeRequest", map[string]any{"session": id,
		"size": h.t.MustStruct("TermSize", map[string]any{"rows": uint64(30), "cols": uint64(100)})}))
	h.must(t, "Sessions.write", h.t.MustStruct("WriteRequest", map[string]any{"session": id, "data": []byte("stty size\n")}))
	h.e.Eventually("the screen shows the new size", func() bool {
		sc := h.fields(t, "Screen", h.must(t, "Sessions.screen", h.t.MustStruct("ScreenRequest", map[string]any{"session": id, "ansi": false})))
		return strings.Contains(strings.Join(strList(sval.List(sc, "lines")), "\n"), "30 100")
	})
	_ = w.Close()
	_ = cc.Cancel(status.Cancelled)

	// KILL ends it with 128+9; close forgets it.
	h.must(t, "Sessions.signal", h.t.MustStruct("SignalRequest", map[string]any{"session": id, "signal": h.t.Enum("Signal.kill")}))
	_, end := h.output(t, id)
	if end["exitCode"] != int64(137) {
		t.Fatalf("killed: %v", end["exitCode"])
	}
	all := h.must(t, "Sessions.list", nil).([]any)
	if len(all) != 1 {
		t.Fatalf("sessions: %v", all)
	}
	h.must(t, "Sessions.close", id)
	if _, err := h.call("Sessions.get", id); session.Code(err) != status.NotFound {
		t.Fatalf("a closed session: %v", err)
	}
}

func strList(l []any) []string {
	var out []string
	for _, x := range l {
		out = append(out, x.(string))
	}
	return out
}

func TestProcessAndExec(t *testing.T) {
	h := start(t, nil)
	s := h.fields(t, "Session", h.must(t, "Sessions.open", h.t.MustStruct("OpenSession", map[string]any{
		"kind": h.t.Enum("SessionKind.process"), "command": list("/bin/sh", "-c", `read l; echo "$l" | tr a-z A-Z; cat; echo oops >&2; exit 3`),
		"env": map[string]any{}, "input": []byte("piped\n")})))
	h.e.Eventually("the process reads its input", func() bool {
		o := h.fields(t, "Output", h.must(t, "Sessions.output", h.t.MustStruct("OutputRequest", map[string]any{"session": s["id"]})))
		return strings.Contains(string(o["data"].([]byte)), "PIPED")
	})
	// Its input stays open until a caller attached with input ends it.
	ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
	defer cancel()
	cc, err := h.ada.Open(ctx, h.name, "Sessions.attach", h.t.MustStruct("AttachRequest", map[string]any{"session": s["id"],
		"readOnly": false, "input": value.Token(1)}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cc.Response(ctx); err != nil {
		t.Fatal(err)
	}
	_ = cc.Writer(ctx, 1).Close()
	_, end := h.output(t, s["id"])
	if end["exitCode"] != int64(3) {
		t.Fatalf("the process ended with %v", end["exitCode"])
	}
	o := h.fields(t, "Output", h.must(t, "Sessions.output", h.t.MustStruct("OutputRequest", map[string]any{"session": s["id"],
		"stream": h.t.Enum("OutputStream.stderr")})))
	if string(o["data"].([]byte)) != "oops\n" || o["ended"] != true {
		t.Fatalf("stderr: %v", o)
	}

	r := h.fields(t, "ExecResult", h.must(t, "Sessions.exec", h.t.MustStruct("ExecRequest", map[string]any{
		"command": list("/bin/sh", "-c", "cat; echo err >&2; exit 2"), "env": map[string]any{}, "stdin": []byte("in")})))
	if r["exitCode"] != int64(2) || string(r["stdout"].([]byte)) != "in" || string(r["stderr"].([]byte)) != "err\n" {
		t.Fatalf("exec: %v", r)
	}
	r = h.fields(t, "ExecResult", h.must(t, "Sessions.exec", h.t.MustStruct("ExecRequest", map[string]any{
		"command": list("sleep", "5"), "env": map[string]any{}, "timeoutMs": uint64(200)})))
	if r["timedOut"] != true {
		t.Fatalf("a timeout: %v", r)
	}
}

func TestFiles(t *testing.T) {
	h := start(t, nil)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
	defer cancel()
	put := func(path string, data []byte, extra map[string]any) (any, error) {
		in := map[string]any{"path": path, "data": value.Token(1), "overwrite": false}
		for k, v := range extra {
			in[k] = v
		}
		cc, err := h.ada.Open(ctx, h.name, "Files.write", h.t.MustStruct("WriteFile", in), nil)
		if err != nil {
			return nil, err
		}
		if err := cc.Writer(ctx, 1).WriteAll(data); err != nil {
			return nil, err
		}
		return cc.Response(ctx)
	}
	p := filepath.Join(h.root, "sub", "a.txt")
	big := bytes.Repeat([]byte("0123456789"), 300_000) // more than one message
	fi, err := put(p, big, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f := h.fields(t, "FileInfo", fi); f["size"] != uint64(len(big)) || f["mode"] != uint64(0o644) {
		t.Fatalf("written: %v", f)
	}
	if _, err := put(p, []byte("again"), nil); session.Code(err) != status.AlreadyExists {
		t.Fatalf("a second write without overwrite: %v", err)
	}
	// Read it back, then write only if it did not change.
	cc, err := h.ada.Open(ctx, h.name, "Files.read", h.t.MustStruct("ReadRequest", map[string]any{"path": p}), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fd := h.fields(t, "FileData", res)
	back, err := io.ReadAll(cc.Reader(uint64(fd["data"].(value.Token))))
	if err != nil || !bytes.Equal(back, big) {
		t.Fatalf("read %d bytes: %v", len(back), err)
	}
	if _, err := put(p, []byte("v2"), map[string]any{"ifMatch": fd["sha256"]}); err != nil {
		t.Fatal(err)
	}
	if _, err := put(p, []byte("v3"), map[string]any{"ifMatch": fd["sha256"]}); session.Code(err) != status.Aborted {
		t.Fatalf("a stale ifMatch: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "v2" {
		t.Fatalf("the file holds %q", b)
	}
	ls := h.fields(t, "Listing", h.must(t, "Files.list", h.t.MustStruct("ListRequest", map[string]any{"path": filepath.Dir(p)})))
	if len(sval.List(ls, "entries")) != 1 {
		t.Fatalf("listing: %v", ls)
	}
	if st := h.must(t, "Files.stat", filepath.Join(h.root, "none")); st != nil {
		t.Fatalf("stat of nothing: %v", st)
	}

	// Outside the roots, by path or by a link, is refused.
	if _, err := h.call("Files.stat", "/etc/passwd"); session.Code(err) != status.PermissionDenied {
		t.Fatalf("outside the roots: %v", err)
	}
	if err := os.Symlink("/etc", filepath.Join(h.root, "etc")); err != nil {
		t.Fatal(err)
	}
	_, err = h.call("Files.read", h.t.MustStruct("ReadRequest", map[string]any{"path": filepath.Join(h.root, "etc", "passwd")}))
	if session.Code(err) != status.PermissionDenied {
		t.Fatalf("through a link out of the root: %v", err)
	}
	if _, err := put(filepath.Join(h.root, "etc", "x"), []byte("x"), nil); session.Code(err) != status.PermissionDenied {
		t.Fatalf("a write through a link out of the root: %v", err)
	}

	if _, err := h.call("Files.remove", h.t.MustStruct("RemoveRequest", map[string]any{"path": filepath.Dir(p), "recursive": false})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("removing a full folder: %v", err)
	}
	h.must(t, "Files.remove", h.t.MustStruct("RemoveRequest", map[string]any{"path": filepath.Dir(p), "recursive": true}))
	if _, err := os.Stat(filepath.Dir(p)); !os.IsNotExist(err) {
		t.Fatalf("the folder is still there: %v", err)
	}
	if _, err := h.call("Files.remove", h.t.MustStruct("RemoveRequest", map[string]any{"path": h.root, "recursive": true})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("removing a root: %v", err)
	}
}

func TestUnitsWithoutSystemd(t *testing.T) {
	h := start(t, nil)
	for _, m := range []struct {
		method string
		in     any
	}{
		{"Units.list", nil},
		{"Units.get", "ssh.service"},
		{"Logs.read", h.t.MustStruct("LogQuery", map[string]any{})},
	} {
		if _, err := h.call(m.method, m.in); session.Code(err) != status.FailedPrecondition {
			t.Fatalf("%s without systemd: %v", m.method, err)
		}
	}
	// rookeryd is still there.
	h.must(t, "Host.status", nil)
}

func TestSecrets(t *testing.T) {
	h := start(t, nil)
	sec := func(name, v string) any {
		return h.t.MustStruct("HostSecret", map[string]any{"name": name, "value": []byte(v)})
	}
	h.must(t, "Secrets.put", h.t.MustStruct("SecretPut", map[string]any{"secrets": []any{sec("API_TOKEN", "it's secret"), sec("OTHER", "x")}, "replace": false}))
	env, err := os.ReadFile(filepath.Join(h.dir, "home", ".config", "rookery", "secrets.env"))
	if err != nil || !strings.Contains(string(env), `export API_TOKEN='it'\''s secret'`) {
		t.Fatalf("secrets.env: %q %v", env, err)
	}
	if st, _ := os.Stat(filepath.Join(h.dir, "home", ".config", "rookery", "secrets.env")); st.Mode().Perm() != 0o600 {
		t.Fatalf("secrets.env is %v", st.Mode())
	}
	ls := h.must(t, "Secrets.list", nil).([]any)
	if len(ls) != 2 {
		t.Fatalf("secrets: %v", ls)
	}
	h.must(t, "Secrets.remove", list("OTHER"))
	if ls := h.must(t, "Secrets.list", nil).([]any); len(ls) != 1 {
		t.Fatalf("after remove: %v", ls)
	}
	_, err = h.call("Secrets.put", h.t.MustStruct("SecretPut", map[string]any{"secrets": []any{sec("not a name", "x")}, "replace": false}))
	if session.Code(err) != status.InvalidArgument {
		t.Fatalf("a bad name: %v", err)
	}

	npmrc := filepath.Join(h.dir, "home", ".npmrc")
	if err := os.WriteFile(npmrc, []byte("save-exact=true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.must(t, "Registries.put", h.t.MustStruct("RegistryPut", map[string]any{"replace": false, "logins": []any{
		h.t.MustStruct("RegistryLogin", map[string]any{"name": "npm", "kind": h.t.Enum("RegistryKind.npm"), "url": "https://npm.example.test",
			"password": []byte("tok"), "mirror": true}),
		h.t.MustStruct("RegistryLogin", map[string]any{"name": "ghcr", "kind": h.t.Enum("RegistryKind.docker"), "url": "ghcr.io",
			"username": "ada", "password": []byte("pw"), "mirror": false}),
	}}))
	b, _ := os.ReadFile(npmrc)
	if !strings.HasPrefix(string(b), "save-exact=true\n# rookery: managed") || !strings.Contains(string(b), "//npm.example.test/:_authToken=tok") {
		t.Fatalf(".npmrc:\n%s", b)
	}
	b, _ = os.ReadFile(filepath.Join(h.dir, "home", ".docker", "config.json"))
	if !strings.Contains(string(b), `"ghcr.io"`) {
		t.Fatalf("docker config:\n%s", b)
	}
	h.must(t, "Registries.remove", list("npm", "ghcr"))
	b, _ = os.ReadFile(npmrc)
	if string(b) != "save-exact=true\n" {
		t.Fatalf(".npmrc after remove: %q", b)
	}
}

func TestChannel(t *testing.T) {
	h := start(t, nil)
	pub := func(topic, text string, keep bool) error {
		_, err := h.call("Channel.publish", h.t.MustStruct("ChannelPublish", map[string]any{"topic": topic,
			"payload": h.t.MustUnion("Value", "text", text), "keep": keep}))
		return err
	}
	if err := pub("rookery/x", "no", false); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a reserved topic: %v", err)
	}
	if err := pub("app/state", "one", true); err != nil {
		t.Fatal(err)
	}
	if err := pub("app/state", "two", true); err != nil {
		t.Fatal(err)
	}
	if err := pub("app/event", "e", false); err != nil {
		t.Fatal(err)
	}
	kept := h.must(t, "Channel.read", h.t.MustStruct("ChannelQuery", map[string]any{"topic": "app/"})).([]any)
	if len(kept) != 1 {
		t.Fatalf("kept: %v", kept)
	}
	m := h.fields(t, "ChannelMessage", kept[0])
	if _, v := h.t.Variant("Value", m["payload"]); v != "two" || m["from"] != "user:ada" {
		t.Fatalf("kept message: %v", m)
	}
	all := h.must(t, "Channel.read", h.t.MustStruct("ChannelQuery", map[string]any{"topic": "app/", "after": uint64(0)})).([]any)
	if len(all) != 3 {
		t.Fatalf("all: %v", all)
	}
}

func TestLocalSocket(t *testing.T) {
	h := start(t, nil)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
	defer cancel()
	n, err := hostd.DialLocal(ctx, filepath.Join(h.dir, "rookeryd.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	f := hostd.LocalFacet(n)
	if f == "" {
		t.Fatal("rookeryd lists no host facet on its socket")
	}
	out, err := n.Call(ctx, f, "Sessions.exec", h.t.MustStruct("ExecRequest", map[string]any{"command": list("echo", "local"), "env": map[string]any{}}))
	if err != nil {
		t.Fatal(err)
	}
	if r := h.fields(t, "ExecResult", out); string(r["stdout"].([]byte)) != "local\n" {
		t.Fatalf("exec over the socket: %v", r)
	}
}

func TestService(t *testing.T) {
	h := start(t, nil)
	writeJSON(t, filepath.Join(h.dir, "etc", "services.json"), []hostd.ServiceDecl{{Plugin: "demo", Name: "echo", Description: "Says it back."}})
	ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
	defer cancel()
	var prog *node.Node
	b := node.NewFacet("svc.demo-echo", "1.0.0")
	b.Service("Echo").Method("say", node.String, node.String, session.HandlerFunc(func(ctx context.Context, c *session.ServerCall) (any, error) {
		in, err := c.Input()
		if err != nil {
			return nil, err
		}
		p, _ := prog.Principal(c)
		return in.(string) + " to " + p, nil
	}))
	prog, err := hostd.DialLocal(ctx, filepath.Join(h.dir, "rookeryd.sock"), b.MustBuild())
	if err != nil {
		t.Fatal(err)
	}
	facet := h.name + ".svc.demo-echo"
	h.e.Eventually("ada sees the service", func() bool { return testenv.Sees(h.ada, facet) })
	out, err := h.ada.Call(ctx, facet, "Echo.say", "hello")
	if err != nil || out != "hello to user:ada" {
		t.Fatalf("the service answered %v, %v", out, err)
	}
	svcs := h.must(t, "Services.list", nil).([]any)
	if len(svcs) != 1 || h.fields(t, "HostService", svcs[0])["up"] != true {
		t.Fatalf("services: %v", svcs)
	}
	prog.Close()
	h.e.Eventually("the service goes away with its program", func() bool { return !testenv.Sees(h.ada, facet) })
	if f := h.fields(t, "HostService", h.must(t, "Services.list", nil).([]any)[0]); f["up"] != false {
		t.Fatalf("a service down: %v", f)
	}
}
