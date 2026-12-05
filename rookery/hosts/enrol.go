package hosts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/hostadd"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Enrolling a host over SSH from the server (Hosts.sshKey, probe and add):
// what `rookery host add` does from a person's machine, done by rookery
// serve with its own SSH key, so the console can do it. The server's key
// and the host keys it trusts are in StateDir/ssh. A password given for
// the first login stays in this process's memory until the job takes it,
// and never reaches the job's parameters, its log or a command line.

// AddKind enrols a host over SSH: invite, log in, copy rookery, host join,
// wait until it is online, apply it when its profile applies. A host that
// does not join is forgotten again, so the same name can be tried again.
const AddKind = "hosts.add"

// Bounds of an enrolment over SSH.
const (
	// AddTimeout bounds the whole job, apply included.
	AddTimeout = 30 * time.Minute
	// AddOnlineTimeout bounds waiting for a joined host at the hub.
	AddOnlineTimeout = 2 * time.Minute
	// ProbeTimeout bounds reading a host key.
	ProbeTimeout = 20 * time.Second
	// passwordLife is how long a password waits for its job.
	passwordLife = 10 * time.Minute
)

// binary is the rookery binary copied to hosts; "" is this one. Tests set
// it.
var binary = ""

// passwords hold the passwords of enrolments whose jobs have not started,
// by a random reference in the job's parameters.
var passwords = struct {
	sync.Mutex
	m map[string]heldPassword
}{m: map[string]heldPassword{}}

type heldPassword struct {
	pw []byte
	at time.Time
}

func holdPassword(pw []byte) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	ref := hex.EncodeToString(b[:])
	passwords.Lock()
	defer passwords.Unlock()
	now := time.Now()
	for k, v := range passwords.m {
		if now.Sub(v.at) > passwordLife {
			clear(v.pw)
			delete(passwords.m, k)
		}
	}
	passwords.m[ref] = heldPassword{pw: append([]byte(nil), pw...), at: now}
	return ref, nil
}

// takePassword hands over a held password once.
func takePassword(ref string) ([]byte, bool) {
	passwords.Lock()
	defer passwords.Unlock()
	h, ok := passwords.m[ref]
	delete(passwords.m, ref)
	if !ok || time.Since(h.at) > passwordLife {
		clear(h.pw)
		return nil, false
	}
	return h.pw, true
}

func (h *hostsFacet) sshDir() (string, error) {
	if h.d.StateDir == "" {
		msg := "this server has no state directory for its SSH key"
		return "", h.t.Error(status.FailedPrecondition, msg, "precondition", "Precondition",
			map[string]any{"reason": "hosts.no_state_dir", "message": msg, "fix": "run rookery serve with its state directory"})
	}
	return filepath.Join(h.d.StateDir, "ssh"), nil
}

// sshKey is Hosts.sshKey.
func (h *hostsFacet) sshKey(ctx context.Context, call *session.ServerCall) (any, error) {
	dir, err := h.sshDir()
	if err != nil {
		return nil, err
	}
	line, fp, err := hostadd.PublicKey(dir)
	if err != nil {
		return nil, err
	}
	return h.t.Struct("ServerSshKey", map[string]any{"publicKey": line, "fingerprint": fp})
}

// target reads an SshTarget as hostadd's target and port.
func (h *hostsFacet) target(v any, path ...string) (string, int, error) {
	t, err := h.t.Fields("SshTarget", v)
	if err != nil {
		return "", 0, err
	}
	addr := strings.TrimSpace(sval.String(t, "address"))
	port := int(sval.Uint(t, "port"))
	bad := func(msg string) error { return h.t.Invalid(append(path, "address"), msg) }
	if addr == "" || strings.ContainsAny(addr, "@ \t\n/") {
		return "", 0, bad("an SSH address is a name or an IP address, with :port or not, and no user")
	}
	if port > 65535 {
		return "", 0, h.t.Invalid(append(path, "port"), "a port is 1 to 65535")
	}
	if hst, p, err := net.SplitHostPort(addr); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 || hst == "" {
			return "", 0, bad("the port in the address is 1 to 65535")
		}
	}
	return addr, port, nil
}

// probe is Hosts.probe.
func (h *hostsFacet) probe(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	addr, port, err := h.target(in)
	if err != nil {
		return nil, err
	}
	dir, err := h.sshDir()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	hk, err := hostadd.Probe(ctx, hostadd.Options{Target: addr, Port: port, Dir: dir})
	if err != nil {
		msg := "cannot read the host key: " + err.Error()
		return nil, h.t.Error(status.FailedPrecondition, msg, "precondition", "Precondition",
			map[string]any{"reason": "hosts.ssh_unreachable", "message": msg, "fix": "check the address and port, and that the server can reach the host's SSH"})
	}
	return h.t.Struct("SshHostKey", map[string]any{"address": hk.Address, "algorithm": hk.Algorithm, "fingerprint": hk.Fingerprint,
		"known": hk.Known, "changed": hk.Changed, "knownHostsFile": filepath.Join(dir, hostadd.KnownHostsName)})
}

// addOverSSH is Hosts.add: the pending host now, the enrolment as a job.
func (h *hostsFacet) addOverSSH(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := h.t.Fields("HostAddRequest", in)
	if err != nil {
		return nil, err
	}
	addr, port, err := h.target(r["target"], "target")
	if err != nil {
		return nil, err
	}
	user := strings.TrimSpace(sval.String(r, "user"))
	if user == "" {
		user = "root"
	}
	if strings.ContainsAny(user, "@: \t\n/'\"") {
		return nil, h.t.Invalid([]string{"user"}, "an SSH user is an account name")
	}
	hostKey := strings.TrimSpace(sval.String(r, "hostKey"))
	if !strings.HasPrefix(hostKey, "SHA256:") {
		return nil, h.t.Invalid([]string{"hostKey"}, "confirm the host key first: its SHA256 fingerprint, from Hosts.probe")
	}
	agent := strings.TrimSpace(sval.String(r, "agent"))
	if agent == "" && user != "root" {
		agent = user
	}
	if strings.ContainsAny(agent, " \t\n/'\"") {
		return nil, h.t.Invalid([]string{"agent"}, "an agent is an account name")
	}
	if _, err := h.sshDir(); err != nil {
		return nil, err
	}
	if h.d.Mesh == nil || h.d.Mesh() == nil {
		return nil, h.t.Error(status.FailedPrecondition, "this server has no mesh to invite hosts to", "precondition", "Precondition",
			map[string]any{"reason": "hosts.no_mesh", "message": "this server has no mesh to invite hosts to"})
	}
	pw, _ := r["password"].([]byte)
	c := h.d.Caller(ctx, call)
	dr, err := h.draft(r, c.Principal)
	if err != nil {
		return nil, err
	}
	x, err := h.add(ctx, dr)
	if err != nil {
		return nil, err
	}
	params := rk.Values{"host": hex.EncodeToString(x.ID[:]), "address": addr, "port": int64(port), "user": user, "hostKey": hostKey, "agent": agent}
	if len(pw) > 0 {
		ref, err := holdPassword(pw)
		if err != nil {
			_ = Forget(ctx, h.d, x.ID, c.Principal)
			return nil, err
		}
		params["password"] = ref
		clear(pw)
	}
	if !c.Local && strings.HasPrefix(c.Principal, "user:") {
		_ = h.d.State.Access().SetOwner(ctx, Resource(x.ID), c.Principal)
	}
	j, err := h.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: AddKind, Subject: Resource(x.ID), CreatedBy: c.Principal, MaxAttempts: 1, Params: params})
	if err != nil {
		if ref, ok := params["password"].(string); ok {
			held, _ := takePassword(ref)
			clear(held)
		}
		_ = Forget(ctx, h.d, x.ID, c.Principal)
		return nil, err
	}
	return h.t.Struct("HostAdded", map[string]any{"host": h.info(ctx, x, c), "job": h.jobRef(j)})
}

// enrol is the add job.
func (a *applier) enrol(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	p := job.Params
	var pw []byte
	if ref, _ := p["password"].(string); ref != "" {
		var ok bool
		if pw, ok = takePassword(ref); !ok {
			return nil, rk.Fail(9, "hosts.password_gone", "the password for the first login is gone (the server restarted, or the job waited too long): add the host again")
		}
		defer clear(pw)
	}
	id, err := hostParam(p)
	if err != nil {
		return nil, err
	}
	x, err := a.d.State.Hosts().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, AddTimeout)
	defer cancel()
	joined := false
	out, err := a.enrolHost(ctx, run, x, pw, &joined)
	if err != nil && !joined {
		// It never joined: nothing of it is anywhere but here.
		if ferr := Forget(context.WithoutCancel(ctx), a.d, x.ID, job.CreatedBy); ferr == nil {
			logf(ctx, run, rk.LogInfo, "%s did not join and is removed again; fix the problem and add it again", x.Name)
		}
	}
	return out, err
}

func (a *applier) enrolHost(ctx context.Context, run rk.JobRun, x rk.Host, pw []byte, joined *bool) (rk.Value, error) {
	job := run.Job()
	p := job.Params
	str := func(k string) string { s, _ := p[k].(string); return s }
	port, _ := p["port"].(int64)
	if a.d.StateDir == "" {
		return nil, rk.Fail(9, "hosts.no_state_dir", "this server has no state directory for its SSH key")
	}
	if a.d.Mesh == nil || a.d.Mesh() == nil {
		return nil, rk.Fail(9, "hosts.no_mesh", "this server has no mesh for "+x.Name+" to join")
	}
	mesh := a.d.Mesh()
	id := x.ID
	inv, err := mesh.NewInvite(ctx, authority.InviteRequest{Kind: "host", Label: x.Name, Host: &id, Life: InviteLife, By: job.CreatedBy})
	if err != nil {
		return nil, err
	}
	w := &jobWriter{ctx: ctx, run: run}
	user := str("user")
	o := hostadd.Options{Target: user + "@" + str("address"), Port: int(port), Password: pw, Agent: str("agent"), Name: x.Name,
		Binary: binary, Dir: filepath.Join(a.d.StateDir, "ssh"), HostKey: str("hostKey"), NoAgent: true, Out: w}
	logf(ctx, run, rk.LogInfo, "logging in to %s as %s", str("address"), user)
	err = hostadd.Add(ctx, inv.Token, o)
	w.Flush()
	if err != nil {
		_ = mesh.RevokeInvite(context.WithoutCancel(ctx), inv.ID, job.CreatedBy)
		return nil, rk.Fail(9, "hosts.ssh_enrol", err.Error())
	}
	*joined = true
	out := rk.Values{"host": x.Name}
	if err := a.online(ctx, x.ID); err != nil {
		return nil, rk.Fail(14, "hosts.not_online", x.Name+" joined but its rookeryd is not at the hub after "+AddOnlineTimeout.String()+
			" (on the host: journalctl -u rookeryd -u rookery-mesh)")
	}
	logf(ctx, run, rk.LogInfo, "%s is at the hub; SSH is no longer needed", x.Name)
	rec, err := a.s.Current(ctx, x)
	if err != nil {
		return nil, err
	}
	if !rec.Profile.Applies() {
		return out, nil
	}
	parent := job.ID
	child, err := a.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: ApplyKind, Subject: Resource(x.ID), CreatedBy: job.CreatedBy,
		MaxAttempts: 1, Parent: &parent, Params: rk.Values{"host": hex.EncodeToString(x.ID[:]), "check": false, "tags": []any{}}})
	if err != nil {
		return nil, err
	}
	logf(ctx, run, rk.LogInfo, "applying %s (job %x)", x.Name, child.ID[:4])
	done, err := a.wait(ctx, child.ID)
	if err != nil {
		return nil, err
	}
	if done.State != rk.JobSucceeded {
		why := string(done.State)
		if done.Failure != nil {
			why = done.Failure.Message
		}
		return nil, rk.Fail(9, "hosts.apply_failed", x.Name+" is enrolled, but its apply failed: "+why)
	}
	out["applied"] = true
	logf(ctx, run, rk.LogInfo, "%s is enrolled and applied", x.Name)
	return out, nil
}

// online waits for a host's rookeryd at the hub.
func (a *applier) online(ctx context.Context, id [16]byte) error {
	if a.d.Nodes == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, AddOnlineTimeout)
	defer cancel()
	for {
		if st, _, ok := a.d.Nodes.Node(NodeID(id)); ok && st == "connected" {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// jobWriter writes what hostadd says to the job's log, a line at a time.
type jobWriter struct {
	ctx context.Context
	run rk.JobRun
	mu  sync.Mutex
	buf []byte
}

func (w *jobWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, b...)
	for {
		i := strings.IndexByte(string(w.buf), '\n')
		if i < 0 {
			break
		}
		w.line(string(w.buf[:i]))
		w.buf = w.buf[i+1:]
	}
	return len(b), nil
}

// Flush writes what is left without a newline.
func (w *jobWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.line(string(w.buf))
		w.buf = nil
	}
}

func (w *jobWriter) line(s string) {
	if s = strings.TrimRight(s, "\r"); s != "" {
		level := rk.LogInfo
		if strings.HasPrefix(s, "Warning: ") {
			level = rk.LogWarn
		}
		_ = w.run.Log(w.ctx, rk.LogLine{Level: level, Text: s})
	}
}
