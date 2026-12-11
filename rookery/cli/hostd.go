package cli

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/enrol"
	"github.com/aiviarium/rookery/rookery/facetcall"
	"github.com/aiviarium/rookery/rookery/hostadd"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/machine/seed"
	"github.com/aiviarium/rookery/rookery/plugindef"
)

// The commands for hosts: enrolling them, rookeryd itself, and
// using a host through its facet at the hub (or rookeryd's socket, for
// box), with no SSH.

// exitCode is a command's exit status, passed on as it is: a remote
// program's.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// HostWait bounds waiting for a host to come online after enrolling.
const HostWait = 2 * time.Minute

// hostConn is a host's facet on a session: at the hub, or rookeryd's
// local one for box.
type hostConn struct {
	n     *node.Node
	facet string
	t     *sval.Types
}

func (h *hostConn) call(ctx context.Context, method string, in any) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	out, err := h.n.Call(ctx, h.facet, method, in)
	if err != nil {
		return nil, callError(method, err)
	}
	return out, nil
}

func (h *hostConn) fields(typ string, v any) map[string]any {
	f, _ := h.t.Fields(typ, v)
	if f == nil {
		f = map[string]any{}
	}
	return f
}

// openHost reaches a host by its name (or facet) through the hub.
func openHost(ctx context.Context, e *Env, name string) (*hostConn, error) {
	n, err := connect(ctx, e, false)
	if err != nil {
		return nil, err
	}
	facet := name
	if !strings.HasPrefix(name, "host.") {
		t, err := facetTypes(n, "rookery.hosts", false)
		if err != nil {
			n.Close()
			return nil, err
		}
		cctx, cancel := context.WithTimeout(ctx, CallTimeout)
		res, err := n.Call(cctx, "rookery.hosts", "Hosts.getByName", name)
		cancel()
		if err != nil {
			n.Close()
			if session.Code(err) == status.NotFound {
				return nil, fmt.Errorf("there is no host %s; `rookery host list` lists them", name)
			}
			return nil, callError("find the host", err)
		}
		f, _ := t.Fields("HostInfo", res)
		facet = sval.String(f, "facet")
		if st := t.EnumName(f["state"]); st != "online" {
			n.Close()
			return nil, fmt.Errorf("the host %s is %s: its rookeryd is not connected to the hub", name, st)
		}
	}
	var f *sval.Types
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s := n.Session(); s != nil && s.PeerFacet(facet) != nil {
			f = sval.New(s.PeerFacet(facet))
			break
		}
		if time.Now().After(deadline) {
			n.Close()
			return nil, fmt.Errorf("the hub lists no facet %s for you: the host is offline, or you hold no grant on it", facet)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return &hostConn{n: n, facet: facet, t: f}, nil
}

// hostArg takes the host from the first argument, then parses flags.
func hostArg(fs *flag.FlagSet, args []string, what string) (string, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", usagef("give the host: rookery %s HOST", what)
	}
	// Flags may follow the words after the host, as the usage lines show;
	// the words stay for fs.Args.
	pos, rest := splitArgs(fs, args[1:])
	if err := fs.Parse(append(rest, append([]string{"--"}, pos...)...)); err != nil {
		return "", usageError{err}
	}
	return args[0], nil
}

// ---- enrolling

func runHostInvite(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "host invite")
	typ := fs.String("type", "managed", "managed, nest or workstation")
	expires := fs.Duration("expires", time.Hour, "how long the invite works (a day at most)")
	asJSON := fs.Bool("json", false, "print JSON")
	cloudInit := fs.Bool("cloud-init", false, "print a #cloud-config for a cloud provider's user data, which installs Rookery and joins")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	var labels labelFlags
	fs.Var(&labels, "label", "a label, key=value (repeatable)")
	var features listFlag
	fs.Var(&features, "feature", "a plugin feature for its profile, such as docker/engine (repeatable)")
	name, err := hostArg(fs, args, "host invite")
	if err != nil {
		return err
	}
	inv, err := inviteHost(ctx, e, name, *typ, features, labels, *expires, *local)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, inv.v)
	}
	if i, err := enrol.ParseInvite(inv.token()); err == nil && i.Local() {
		// A single machine's hub: no other machine reaches it, and this one
		// has Rookery (rookery.topology.single_machine_hosts).
		if *cloudInit {
			return errors.New("this server's hub listens on loopback only, so the machine it runs on is its one host: join it there with rookery host join, as root")
		}
		at, _ := inv.invite()["expiresAt"].(time.Time)
		fmt.Fprintf(e.Stdout, "Invited %s until %s. This machine joins as root, once:\n\n  sudo rookery host join %s\n",
			name, at.Local().Format("15:04"), inv.token())
		return nil
	}
	if *cloudInit {
		ud := str(inv.v["cloudInit"])
		if ud == "" {
			if ud, err = seed.HostUserData(name, inv.token()); err != nil {
				return err
			}
		}
		_, err := io.WriteString(e.Stdout, ud)
		return err
	}
	at, _ := inv.invite()["expiresAt"].(time.Time)
	script := str(inv.v["joinScript"])
	if script == "" {
		if script, err = seed.JoinScript(inv.token()); err != nil {
			return err
		}
	}
	fmt.Fprintf(e.Stdout, "Invited %s until %s. On any Linux machine, this installs Rookery and joins:\n\n  %s\n\n"+
		"Where rookery is installed already, as root: rookery host join %s\n"+
		"With --cloud-init, rookery host invite prints user-data that does the same on a machine's first boot. The invite works once.\n",
		name, at.Local().Format("15:04"), script, inv.token())
	return nil
}

type labelFlags map[string]string

func (l *labelFlags) String() string { return "" }
func (l *labelFlags) Set(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok || k == "" {
		return fmt.Errorf("a label is key=value")
	}
	if *l == nil {
		*l = labelFlags{}
	}
	(*l)[k] = v
	return nil
}

// hostInvite is rookery.hosts HostInvited by field names.
type hostInvite struct{ v map[string]any }

func (i hostInvite) invite() map[string]any { m, _ := i.v["invite"].(map[string]any); return m }
func (i hostInvite) token() string          { return str(i.invite()["token"]) }
func (i hostInvite) facet() string {
	m, _ := i.v["host"].(map[string]any)
	return str(m["facet"])
}

// inviteHost asks for an invite. extra gives the request more fields, such as
// a seed's binaryUrl.
func inviteHost(ctx context.Context, e *Env, name, typ string, features []string, labels map[string]string, life time.Duration, local bool, extra ...map[string]any) (*hostInvite, error) {
	n, err := connect(ctx, e, local)
	if err != nil {
		return nil, err
	}
	defer n.Close()
	t, err := facetTypes(n, "rookery.hosts", local)
	if err != nil {
		return nil, err
	}
	ls := map[string]any{}
	for k, v := range labels {
		ls[k] = v
	}
	fl := []any{}
	for _, f := range features {
		fl = append(fl, f)
	}
	req := map[string]any{"name": name, "type": t.Enum("HostType." + typ), "features": fl,
		"labels": ls, "expiresInMs": uint64(life.Milliseconds())}
	for _, m := range extra {
		maps.Copy(req, m)
	}
	in, err := t.Struct("HostInviteRequest", req)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := n.Call(cctx, "rookery.hosts", "Hosts.invite", in)
	if err != nil {
		return nil, callError("invite the host", err)
	}
	return &hostInvite{plainOf(t, "HostInvited", res)}, nil
}

func runHostAdd(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "host add")
	typ := fs.String("type", "managed", "managed, nest or workstation")
	port := fs.Int("port", 0, "SSH port (default 22)")
	key := fs.String("key", "", "an SSH key to log in with the first time, besides Rookery's own and ssh-agent's")
	pwStdin := fs.Bool("password-stdin", false, "read a password from standard input to log in with once; Rookery's key is installed with it")
	agent := fs.String("agent", "", "the host's agent account (default: the SSH user, or agent for root)")
	binary := fs.String("binary", "", "the rookery binary for the host (default: this one)")
	var labels labelFlags
	fs.Var(&labels, "label", "a label, key=value (repeatable)")
	var features listFlag
	fs.Var(&features, "feature", "a plugin feature for its profile, such as docker/engine (repeatable)")
	if len(args) < 2 {
		return usagef("rookery host add NAME [USER@]ADDRESS")
	}
	name, target := args[0], args[1]
	if err := fs.Parse(args[2:]); err != nil {
		return usageError{err}
	}
	o := hostadd.Options{Target: target, Port: *port, KeyFile: *key, Agent: *agent, Name: name, Binary: *binary, Out: e.Stderr}
	if *pwStdin {
		line, err := bufio.NewReader(e.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		o.Password = []byte(strings.TrimRight(line, "\r\n"))
	}
	if user, _, ok := strings.Cut(target, "@"); ok && user != "root" && o.Agent == "" {
		o.Agent = user
	}
	inv, err := inviteHost(ctx, e, name, *typ, features, labels, time.Hour, false)
	if err != nil {
		return err
	}
	if err := hostadd.Add(ctx, inv.token(), o); err != nil {
		return fmt.Errorf("%w\nThe host %s stays pending; once SSH works, run `rookery host add` again with another name, or `rookery host join` on it with an invite from `rookery host invite`", err, name)
	}
	return waitOnline(ctx, e, name, inv.facet())
}

// waitOnline waits until a host's rookeryd is at the hub.
func waitOnline(ctx context.Context, e *Env, name, facet string) error {
	deadline := time.Now().Add(HostWait)
	for {
		h, err := openHost(ctx, e, name)
		if err == nil {
			h.n.Close()
			fmt.Fprintf(e.Stdout, "%s is enrolled and online as %s. SSH is no longer needed.\n", name, facet)
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not come online within %v: %w (on the host: journalctl -u rookeryd)", name, HostWait, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// ---- using a host

func runHostStatus(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "host status")
	asJSON := fs.Bool("json", false, "print JSON")
	name, err := hostArg(fs, args, "host status")
	if err != nil {
		return err
	}
	h, err := openHost(ctx, e, name)
	if err != nil {
		return err
	}
	defer h.n.Close()
	quarantined := hostQuarantined(ctx, h.n, name)
	return h.printStatus(ctx, e, *asJSON, quarantined)
}

func hostQuarantined(ctx context.Context, n *node.Node, name string) []any {
	t, err := facetTypes(n, "rookery.hosts", false)
	if err != nil {
		return nil
	}
	method, in := "Hosts.getByName", any(name)
	if strings.HasPrefix(name, "host.") {
		raw, err := hex.DecodeString(strings.TrimPrefix(name, "host."))
		if err != nil || len(raw) != 16 {
			return nil
		}
		var id value.UUID
		copy(id[:], raw)
		method, in = "Hosts.get", id
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, "rookery.hosts", method, in)
	cancel()
	if err != nil {
		return nil
	}
	info := plainOf(t, "HostInfo", res)
	q, _ := info["quarantined"].([]any)
	return q
}

func (h *hostConn) printStatus(ctx context.Context, e *Env, asJSON bool, quarantined []any) error {
	res, err := h.call(ctx, "Host.status", nil)
	if err != nil {
		return err
	}
	st := h.fields("HostStatus", res)
	stats, err := h.call(ctx, "Host.stats", nil)
	if err != nil {
		return err
	}
	sf := h.fields("Stats", stats)
	osf := h.fields("OsInfo", st["os"])
	features := []string{}
	for _, f := range sval.List(st, "features") {
		features = append(features, fmt.Sprint(f))
	}
	var applied map[string]any
	if v, ok := st["applied"]; ok && v != nil {
		a := h.fields("Applied", v)
		applied = map[string]any{"revision": a["revision"], "ok": a["ok"], "at": timeOf(a["at"])}
	}
	if asJSON {
		out := map[string]any{"status": plainOf(h.t, "HostStatus", res), "stats": plainOf(h.t, "Stats", stats)}
		if len(quarantined) > 0 {
			out["quarantined"] = quarantined
		}
		return printJSON(e.Stdout, out)
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	mem := h.fields("Memory", sf["memory"])
	fmt.Fprintf(tw, "Host\t%s\n", st["hostname"])
	fmt.Fprintf(tw, "Type\t%s\n", h.t.EnumName(st["type"]))
	if len(features) > 0 {
		fmt.Fprintf(tw, "Features\t%s\n", strings.Join(features, ", "))
	}
	if applied != nil {
		res := "succeeded"
		if applied["ok"] != true {
			res = "failed"
		}
		fmt.Fprintf(tw, "Applied\trevision %v, %s at %s\n", applied["revision"], res, applied["at"].(time.Time).Local().Format("2006-01-02 15:04"))
	}
	fmt.Fprintf(tw, "System\t%s %s (%s, %s)\n", osf["name"], osf["version"], osf["arch"], osf["kernel"])
	fmt.Fprintf(tw, "rookeryd\t%s\n", st["version"])
	fmt.Fprintf(tw, "Uptime\t%s\n", (time.Duration(sval.Uint(sf, "uptimeMs")) * time.Millisecond).Round(time.Second))
	fmt.Fprintf(tw, "Load\t%v on %d CPUs\n", sval.List(sf, "load"), sval.Uint(sf, "cpus"))
	fmt.Fprintf(tw, "Memory\t%s of %s used\n", size(sval.Uint(mem, "used")), size(sval.Uint(mem, "total")))
	for _, x := range sval.List(sf, "filesystems") {
		fsf := h.fields("Filesystem", x)
		fmt.Fprintf(tw, "Disk\t%s: %s of %s used\n", fsf["mount"], size(sval.Uint(fsf, "used")), size(sval.Uint(fsf, "total")))
	}
	fmt.Fprintf(tw, "Sessions\t%d running\n", sval.Uint(st, "sessions"))
	for _, msg := range quarantinedSummary(quarantined) {
		fmt.Fprintf(tw, "Quarantined\t%s\n", msg)
	}
	// Each feature's facet, found by the interface it implements, with
	// its status action's result, or its actions when it has none.
	for _, f := range features {
		pf := facetcall.FeatureFacetOf(h.n, h.facet, f)
		if pf == nil {
			continue
		}
		if m, svc, ok := roleMethod(pf, "status"); ok {
			cctx, cancel := context.WithTimeout(ctx, CallTimeout)
			res, err := h.n.Call(cctx, pf.Name, svc+"."+m.Name, nil)
			cancel()
			if err != nil {
				fmt.Fprintf(tw, "%s\t%s\n", f, callError("read its status", err))
				continue
			}
			label := plugindef.AnnotationText(m.Annotations, "sparrow.title")
			if label == "" {
				label = f
			}
			if err := printStatus(tw, label, sval.ToPlain(pf, m.Output, res)); err != nil {
				return err
			}
			continue
		}
		var methods []string
		for _, svc := range pf.Services {
			if svc.Name != "Actions" {
				continue
			}
			for _, m := range svc.Methods {
				if hidden, _ := plugindef.Annotation(m.Annotations, "rookery.ui.hidden"); hidden == true {
					continue
				}
				methods = append(methods, m.Name)
			}
		}
		fmt.Fprintf(tw, "%s\t%s, actions: %s\n", f, pf.Name, strings.Join(methods, ", "))
	}
	return tw.Flush()
}

func size(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

func runHostUpgrade(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "host upgrade")
	name, err := hostArg(fs, args, "host upgrade")
	if err != nil {
		return err
	}
	h, err := openHost(ctx, e, name)
	if err != nil {
		return err
	}
	defer h.n.Close()
	res, err := h.call(ctx, "Host.update", nil)
	if err != nil {
		return err
	}
	return h.follow(ctx, e, h.fields("Session", res)["id"])
}

func runHostReboot(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "host reboot")
	force := fs.Bool("force", false, "reboot although sessions run")
	name, err := hostArg(fs, args, "host reboot")
	if err != nil {
		return err
	}
	h, err := openHost(ctx, e, name)
	if err != nil {
		return err
	}
	defer h.n.Close()
	in, err := h.t.Struct("PowerRequest", map[string]any{"verb": h.t.Enum("PowerVerb.reboot"), "force": *force})
	if err != nil {
		return err
	}
	if _, err := h.call(ctx, "Host.power", in); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "%s reboots.\n", name)
	return nil
}

// follow writes a session's output from its start until its program
// ends, and answers its exit status.
func (h *hostConn) follow(ctx context.Context, e *Env, id any) error {
	if err := h.attach(ctx, e, id, true, ptr(uint64(0))); err != nil {
		return err
	}
	return h.exitOf(ctx, id)
}

func ptr[T any](v T) *T { return &v }

func (h *hostConn) exitOf(ctx context.Context, id any) error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		res, err := h.call(ctx, "Sessions.get", id)
		if err != nil {
			return err
		}
		s := h.fields("Session", res)
		if h.t.EnumName(s["state"]) == "exited" {
			code, _ := s["exitCode"].(int64)
			if code != 0 {
				return exitCode(code)
			}
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("the session's output ended but its program still runs")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// attach joins a session: its output to standard output, and standard
// input to it unless readOnly. On a terminal, the terminal is raw.
func (h *hostConn) attach(ctx context.Context, e *Env, id any, readOnly bool, from *uint64) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	in := map[string]any{"session": id, "readOnly": readOnly, "input": value.Token(1)}
	if from != nil {
		in["from"] = *from
	}
	req, err := h.t.Struct("AttachRequest", in)
	if err != nil {
		return err
	}
	cc, err := h.n.Open(ctx, h.facet, "Sessions.attach", req, nil)
	if err != nil {
		return callError("attach", err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		return callError("attach", err)
	}
	att := h.fields("Attached", res)
	tok, _ := att["output"].(value.Token)
	w := cc.Writer(ctx, 1)
	if readOnly {
		_ = w.Close()
	} else {
		if f, ok := e.Stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			if st, err := term.MakeRaw(int(f.Fd())); err == nil {
				defer func() { _ = term.Restore(int(f.Fd()), st) }()
			}
		}
		go func() {
			_, _ = io.Copy(w, e.Stdin)
			_ = w.Close()
		}()
	}
	_, err = io.Copy(e.Stdout, cc.Reader(uint64(tok)))
	if err != nil && ctx.Err() == nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func runExec(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "exec")
	as := fs.String("as", "", "run as another account, such as root (needs manage on the host)")
	timeout := fs.Duration("timeout", 60*time.Second, "at most this long (an hour at most)")
	cwd := fs.String("cwd", "", "the folder to run in")
	if len(args) == 0 {
		return usagef("rookery exec HOST [--as ACCOUNT] -- COMMAND...")
	}
	name := args[0]
	if err := fs.Parse(args[1:]); err != nil {
		return usageError{err}
	}
	if fs.NArg() == 0 {
		return usagef("give the command: rookery exec HOST -- COMMAND...")
	}
	h, err := openHost(ctx, e, name)
	if err != nil {
		return err
	}
	defer h.n.Close()
	return h.exec(ctx, e, fs.Args(), *as, *cwd, *timeout)
}

func (h *hostConn) exec(ctx context.Context, e *Env, argv []string, as, cwd string, timeout time.Duration) error {
	cmd := []any{}
	for _, a := range argv {
		cmd = append(cmd, a)
	}
	f := map[string]any{"command": cmd, "env": map[string]any{}, "timeoutMs": uint64(timeout.Milliseconds())}
	if cwd != "" {
		f["cwd"] = cwd
	}
	if st, ok := e.Stdin.(*os.File); !ok || !term.IsTerminal(int(st.Fd())) {
		if b, err := io.ReadAll(io.LimitReader(e.Stdin, 512<<10)); err == nil && len(b) > 0 {
			f["stdin"] = b
		}
	}
	in, err := h.t.Struct("ExecRequest", f)
	if err != nil {
		return err
	}
	method := "Sessions.exec"
	if as != "" {
		method = "Sessions.execPrivileged"
		in = h.t.MustStruct("ExecAs", map[string]any{"account": as, "exec": in})
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+CallTimeout)
	defer cancel()
	res, err := h.n.Call(ctx, h.facet, method, in)
	if err != nil {
		return callError("run the command", err)
	}
	r := h.fields("ExecResult", res)
	_, _ = e.Stdout.Write(r["stdout"].([]byte))
	_, _ = e.Stderr.Write(r["stderr"].([]byte))
	if r["truncated"] == true {
		fmt.Fprintln(e.Stderr, "rookery: the output was cut; run it as a session for all of it")
	}
	if r["timedOut"] == true {
		return fmt.Errorf("the command ran out of its %v", timeout)
	}
	if c, _ := r["exitCode"].(int64); c != 0 {
		if c < 0 {
			return errors.New("a signal ended the command")
		}
		return exitCode(c)
	}
	return nil
}

// ---- sessions

func runSession(ctx context.Context, e *Env, args []string) error {
	if len(args) < 2 {
		return usagef("rookery session list|open|attach|screen|write|output|close HOST ...")
	}
	verb, name, rest := args[0], args[1], args[2:]
	fs := flags(e, "session "+verb)
	terminal := fs.Bool("terminal", false, "open: a terminal (default a process)")
	as := fs.String("as", "", "open: as another account, such as root")
	title := fs.String("title", "", "open: a title")
	ansi := fs.Bool("ansi", false, "screen: keep colours")
	readOnly := fs.Bool("read-only", false, "attach: only watch")
	if err := fs.Parse(rest); err != nil {
		return usageError{err}
	}
	h, err := openHost(ctx, e, name)
	if err != nil {
		return err
	}
	defer h.n.Close()
	id := func() (any, error) {
		if fs.NArg() == 0 {
			return nil, usagef("give the session's id: rookery session %s HOST ID", verb)
		}
		return parseUUID(fs.Arg(0))
	}
	switch verb {
	case "list":
		res, err := h.call(ctx, "Sessions.list", nil)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tKIND\tSTATE\tACCOUNT\tTITLE")
		l, _ := res.([]any)
		for _, x := range l {
			s := h.fields("Session", x)
			sid := s["id"].(value.UUID)
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", uuidText(sid), h.t.EnumName(s["kind"]), h.t.EnumName(s["state"]), s["account"], sval.String(s, "title"))
		}
		return tw.Flush()
	case "open":
		kind := "process"
		if *terminal {
			kind = "terminal"
		}
		cmd := []any{}
		for _, a := range fs.Args() {
			cmd = append(cmd, a)
		}
		f := map[string]any{"kind": h.t.Enum("SessionKind." + kind), "command": cmd, "env": map[string]any{}}
		if *title != "" {
			f["title"] = *title
		}
		if *terminal {
			cols, rows := 80, 24
			if st, ok := e.Stdout.(*os.File); ok {
				if c, r, err := term.GetSize(int(st.Fd())); err == nil {
					cols, rows = c, r
				}
			}
			f["size"] = h.t.MustStruct("TermSize", map[string]any{"cols": uint64(cols), "rows": uint64(rows)})
		}
		in := h.t.MustStruct("OpenSession", f)
		method := "Sessions.open"
		if *as != "" {
			method = "Sessions.openPrivileged"
			in = h.t.MustStruct("OpenSessionAs", map[string]any{"account": *as, "session": in})
		}
		res, err := h.call(ctx, method, in)
		if err != nil {
			return err
		}
		s := h.fields("Session", res)
		fmt.Fprintln(e.Stdout, uuidText(s["id"].(value.UUID)))
		return nil
	case "attach":
		sid, err := id()
		if err != nil {
			return err
		}
		return h.attach(ctx, e, sid, *readOnly, nil)
	case "screen":
		sid, err := id()
		if err != nil {
			return err
		}
		res, err := h.call(ctx, "Sessions.screen", h.t.MustStruct("ScreenRequest", map[string]any{"session": sid, "ansi": *ansi}))
		if err != nil {
			return err
		}
		sc := h.fields("Screen", res)
		lines := sval.List(sc, "lines")
		for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1].(string)) == "" {
			lines = lines[:len(lines)-1]
		}
		for _, l := range lines {
			fmt.Fprintln(e.Stdout, strings.TrimRight(l.(string), " "))
		}
		return nil
	case "write":
		sid, err := id()
		if err != nil {
			return err
		}
		data := strings.Join(fs.Args()[1:], " ")
		if data == "" || data == "-" {
			b, err := io.ReadAll(io.LimitReader(e.Stdin, 512<<10))
			if err != nil {
				return err
			}
			data = string(b)
		}
		_, err = h.call(ctx, "Sessions.write", h.t.MustStruct("WriteRequest", map[string]any{"session": sid, "data": []byte(data)}))
		return err
	case "output":
		sid, err := id()
		if err != nil {
			return err
		}
		res, err := h.call(ctx, "Sessions.output", h.t.MustStruct("OutputRequest", map[string]any{"session": sid}))
		if err != nil {
			return err
		}
		_, err = e.Stdout.Write(h.fields("Output", res)["data"].([]byte))
		return err
	case "close":
		sid, err := id()
		if err != nil {
			return err
		}
		_, err = h.call(ctx, "Sessions.close", sid)
		return err
	}
	return usagef("no session command %q: list, open, attach, screen, write, output or close", verb)
}

func parseUUID(s string) (value.UUID, error) {
	var u value.UUID
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil || len(b) != 16 {
		return u, usagef("%q is not a session id", s)
	}
	copy(u[:], b)
	return u, nil
}

func uuidText(u value.UUID) string {
	h := hex.EncodeToString(u[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// ---- files

func runFile(ctx context.Context, e *Env, args []string) error {
	if len(args) < 3 {
		return usagef("rookery file put HOST LOCAL REMOTE | get HOST REMOTE LOCAL | ls HOST PATH | rm HOST PATH | mv HOST FROM TO")
	}
	verb, name, rest := args[0], args[1], args[2:]
	fs := flags(e, "file "+verb)
	overwrite := fs.Bool("overwrite", false, "put: replace a file that exists")
	recursive := fs.Bool("recursive", false, "rm: also a folder with what it holds")
	if err := fs.Parse(rest); err != nil {
		return usageError{err}
	}
	h, err := openHost(ctx, e, name)
	if err != nil {
		return err
	}
	defer h.n.Close()
	p := fs.Args()
	switch {
	case verb == "put" && len(p) == 2:
		return h.put(ctx, e, p[0], p[1], *overwrite)
	case verb == "get" && len(p) == 2:
		return h.get(ctx, e, p[0], p[1])
	case verb == "ls" && len(p) == 1:
		res, err := h.call(ctx, "Files.list", h.t.MustStruct("ListRequest", map[string]any{"path": p[0]}))
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		for _, x := range sval.List(h.fields("Listing", res), "entries") {
			f := h.fields("FileInfo", x)
			fmt.Fprintf(tw, "%s\t%o\t%d\t%s\n", h.t.EnumName(f["kind"]), sval.Uint(f, "mode"), sval.Uint(f, "size"), filepath.Base(sval.String(f, "path")))
		}
		return tw.Flush()
	case verb == "rm" && len(p) == 1:
		_, err := h.call(ctx, "Files.remove", h.t.MustStruct("RemoveRequest", map[string]any{"path": p[0], "recursive": *recursive}))
		return err
	case verb == "mv" && len(p) == 2:
		_, err := h.call(ctx, "Files.rename", h.t.MustStruct("RenameRequest", map[string]any{"from": p[0], "to": p[1]}))
		return err
	}
	return usagef("rookery file put HOST LOCAL REMOTE | get HOST REMOTE LOCAL | ls HOST PATH | rm HOST PATH | mv HOST FROM TO")
}

func (h *hostConn) put(ctx context.Context, e *Env, local, remote string, overwrite bool) error {
	r := e.Stdin
	mode := uint64(0o644)
	if local != "-" {
		f, err := os.Open(local)
		if err != nil {
			return err
		}
		defer f.Close()
		if st, err := f.Stat(); err == nil {
			mode = uint64(st.Mode().Perm())
		}
		r = f
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	in := h.t.MustStruct("WriteFile", map[string]any{"path": remote, "data": value.Token(1), "overwrite": overwrite, "mode": mode})
	cc, err := h.n.Open(ctx, h.facet, "Files.write", in, nil)
	if err != nil {
		return callError("write the file", err)
	}
	w := cc.Writer(ctx, 1)
	n, err := io.Copy(w, r)
	if err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	res, err := cc.Response(ctx)
	if err != nil {
		if session.Code(err) == status.AlreadyExists {
			return fmt.Errorf("%s exists on the host; give --overwrite to replace it", remote)
		}
		return callError("write the file", err)
	}
	f := h.fields("FileInfo", res)
	fmt.Fprintf(e.Stderr, "Wrote %d bytes to %s.\n", n, sval.String(f, "path"))
	return nil
}

func (h *hostConn) get(ctx context.Context, e *Env, remote, local string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	cc, err := h.n.Open(ctx, h.facet, "Files.read", h.t.MustStruct("ReadRequest", map[string]any{"path": remote}), nil)
	if err != nil {
		return callError("read the file", err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		return callError("read the file", err)
	}
	fd := h.fields("FileData", res)
	tok, _ := fd["data"].(value.Token)
	w := e.Stdout
	if local != "-" {
		f, err := os.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	_, err = io.Copy(w, cc.Reader(uint64(tok)))
	return err
}

// ---- units and logs

func runUnit(ctx context.Context, e *Env, args []string) error {
	if len(args) < 2 {
		return usagef("rookery unit list HOST | show HOST UNIT | start|stop|restart|reload|enable|disable HOST UNIT")
	}
	verb, name := args[0], args[1]
	h, err := openHost(ctx, e, name)
	if err != nil {
		return err
	}
	defer h.n.Close()
	switch {
	case verb == "list" && len(args) == 2:
		res, err := h.call(ctx, "Units.list", nil)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "UNIT\tACTIVE\tSUB\tDESCRIPTION")
		l, _ := res.([]any)
		for _, x := range l {
			u := h.fields("SystemUnit", x)
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", u["name"], u["active"], u["sub"], u["description"])
		}
		return tw.Flush()
	case verb == "show" && len(args) == 3:
		res, err := h.call(ctx, "Units.get", args[2])
		if err != nil {
			return err
		}
		d := h.fields("UnitDetail", res)
		u := h.fields("SystemUnit", d["unit"])
		fmt.Fprintf(e.Stdout, "%s: %s (%s), %s\n", u["name"], u["active"], u["sub"], sval.String(u, "enabled"))
		props := sval.StringMap(d["properties"])
		for _, k := range []string{"Description", "MainPID", "ActiveEnterTimestamp", "FragmentPath"} {
			if v := props[k]; v != "" {
				fmt.Fprintf(e.Stdout, "  %s=%s\n", k, v)
			}
		}
		return nil
	case len(args) == 3:
		_, err := h.call(ctx, "Units.act", h.t.MustStruct("UnitAction", map[string]any{"unit": args[2], "verb": h.t.Enum("UnitVerb." + verb)}))
		return err
	}
	return usagef("rookery unit list HOST | show HOST UNIT | start|stop|restart|reload|enable|disable HOST UNIT")
}

func runLogs(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "logs")
	unit := fs.String("unit", "", "only this unit's entries")
	n := fs.Uint64("n", 50, "the last N entries")
	follow := fs.Bool("follow", false, "then each new entry, until interrupted")
	name, err := hostArg(fs, args, "logs")
	if err != nil {
		return err
	}
	h, err := openHost(ctx, e, name)
	if err != nil {
		return err
	}
	defer h.n.Close()
	q := map[string]any{"limit": *n}
	if *unit != "" {
		q["unit"] = *unit
	}
	print := func(x any) {
		f := h.fields("JournalEntry", x)
		fmt.Fprintf(e.Stdout, "%s %s %s\n", timeOf(f["at"]).Local().Format("Jan 02 15:04:05"), sval.String(f, "unit"), f["message"])
	}
	if !*follow {
		res, err := h.call(ctx, "Logs.read", h.t.MustStruct("LogQuery", q))
		if err != nil {
			return err
		}
		for _, x := range sval.List(h.fields("JournalPage", res), "entries") {
			print(x)
		}
		return nil
	}
	cc, err := h.n.Open(ctx, h.facet, "Logs.follow", h.t.MustStruct("LogQuery", q), nil)
	if err != nil {
		return callError("follow the logs", err)
	}
	for {
		x, err := cc.Recv(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return nil
			}
			return callError("follow the logs", err)
		}
		print(x)
	}
}
