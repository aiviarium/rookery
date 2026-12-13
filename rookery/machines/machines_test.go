package machines_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/keyauth"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/enrol"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/docker/fakedocker"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
	"github.com/aiviarium/rookery/rookery/machines"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/provisioners"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

func TestImplementsMachinesInterface(t *testing.T) {
	f, err := machines.Build(facet.Deps{State: storetest.New(t)})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Machines)
}

// world is a rookery serve with no mesh, a node whose rookeryd runs in
// this process with Incus and Docker fakes behind its provisioners, and
// machines whose rookery host join a hook answers in process: it redeems
// the host invite at the hub's enrolment and starts a rookeryd.
type world struct {
	e     *testenv.Env
	p     rk.State
	ada   *node.Node
	fake  *fakeansible.Ansible
	incus *fakeincus.Fake
	dock  *fakedocker.Fake

	mu       sync.Mutex
	joined   map[string]string // machine → host name
	failJoin map[string]int    // host name → joins that fail first
}

func newWorld(t *testing.T) *world {
	t.Helper()
	return newWorldIn(t, func(*testenv.Env, *serve.Options) {})
}

// newWorldIn is newWorld with the serve options changed first.
func newWorldIn(t *testing.T, change func(*testenv.Env, *serve.Options)) *world {
	t.Helper()
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	change(e, &o)
	o.EdgeURL, o.EdgeAddress, o.EdgeName = "https://hub.example.test:7443", "192.0.2.10", "hub.example.test"
	o.HubPin = func() (string, error) { return strings.Repeat("ab", 32), nil }
	e.Serve(o, true)
	w := &world{e: e, p: o.State, ada: e.Client(testenv.AdminToken), fake: &fakeansible.Ansible{},
		incus: fakeincus.New(t.TempDir()), dock: fakedocker.New(t.TempDir()), joined: map[string]string{}, failJoin: map[string]int{}}
	w.incus.Hook, w.dock.Hook = w.hook(t), w.hook(t)
	return w
}

// TestMain stubs the program machines copy in, once: the tests run in parallel.
func TestMain(m *testing.M) {
	machine.Self = func() ([]byte, error) { return []byte("#!/bin/sh\necho rookery-test\n"), nil }
	os.Exit(m.Run())
}

// hook answers systemctl and rookery host join in a machine.
func (w *world) hook(t *testing.T) func(ctx context.Context, m string, cmd []string, stdin []byte, stdout, stderr io.Writer) (int, bool) {
	return func(ctx context.Context, m string, cmd []string, stdin []byte, stdout, stderr io.Writer) (int, bool) {
		switch {
		case len(cmd) >= 1 && cmd[0] == "systemctl":
			_, _ = io.WriteString(stdout, "running\n")
			return 0, true
		case len(cmd) >= 4 && cmd[0] == machine.BinaryPath && cmd[1] == "host" && cmd[2] == "join" && cmd[3] == "-":
			line, _ := bufio.NewReader(bytes.NewReader(stdin)).ReadString('\n')
			inv, err := enrol.ParseInvite(line)
			if err != nil {
				fmt.Fprintf(stderr, "join: %v\n", err)
				return 1, true
			}
			hid, _ := hex.DecodeString(inv.Host)
			x, err := w.p.Hosts().Get(ctx, [16]byte(hid))
			if err != nil {
				fmt.Fprintf(stderr, "join: %v\n", err)
				return 1, true
			}
			w.mu.Lock()
			fail := w.failJoin[x.Name] > 0
			if fail {
				w.failJoin[x.Name]--
			}
			w.mu.Unlock()
			if fail {
				_, _ = io.WriteString(stderr, "join: the hub at 192.0.2.1 does not answer\n")
				return 1, true
			}
			if err := w.join(t, ctx, inv, x); err != nil {
				fmt.Fprintf(stderr, "join: %v\n", err)
				return 1, true
			}
			fmt.Fprintf(stdout, "Enrolled as %s\n", x.Name)
			w.mu.Lock()
			w.joined[m] = x.Name
			w.mu.Unlock()
			return 0, true
		}
		return 0, false
	}
}

// join redeems a host invite at the hub's enrolment, as the machine's
// rookery host join does, and starts the host's rookeryd with the link
// credential it got.
func (w *world) join(t *testing.T, ctx context.Context, inv *enrol.Invite, x rk.Host) error {
	key, err := keyauth.GenerateType(keyauth.MLDSA65Ed25519)
	if err != nil {
		return err
	}
	n := node.New(node.Options{Auth: key.Auth(keyauth.Audience(inv.Hub), time.Now()), Session: bulk.Configure})
	conn, err := w.e.Dial(ctx)
	if err != nil {
		return err
	}
	if err := n.Connect(ctx, conn, false); err != nil {
		return err
	}
	defer n.Close()
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c, err := n.Open(cctx, enrol.EnrollFacet, "request", value.Struct{0: inv.Node(), 2: inv.Token}, nil)
	if err != nil {
		return err
	}
	for {
		v, err := c.Recv(cctx)
		if err != nil {
			return err
		}
		u, _ := v.(value.Struct)
		switch st, _ := u[0].(string); st {
		case "approved":
			cred, _ := u[2].(string)
			if cred == "" {
				return errors.New("the hub approved the host without a credential")
			}
			w.start(t, x, []byte(cred), nil)
			return nil
		case "rejected":
			return fmt.Errorf("the hub refused the invite: %v", u[3])
		default:
			return fmt.Errorf("the hub answered %q to the invite", st)
		}
	}
}

// start runs a host's rookeryd in this process.
func (w *world) start(t *testing.T, x rk.Host, credential []byte, provs map[string]machine.Provisioner) {
	dir := t.TempDir()
	l := hostd.SingleLayout(dir)
	nodeID := hosts.NodeID(x.ID)
	id := &hostd.Identity{ID: strings.TrimPrefix(nodeID, "host."), Name: x.Name}
	d, err := hostd.New(hostd.Options{Layout: l, Version: "test", Log: w.e.Log, Identity: id, Credential: credential, Dial: w.e.Dial,
		Ansible: w.fake, Provisioners: provs})
	if err != nil {
		t.Error(err)
		return
	}
	ctx, cancel := context.WithCancel(w.e.Ctx)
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
}

// forge is a nest with Incus and Docker, applied, so it offers their
// provisioners.
func (w *world) forge(t *testing.T) rk.Host {
	t.Helper()
	x, err := w.p.Hosts().Create(w.e.Ctx, rk.Host{Name: "forge", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	link, err := hubctl.EnsureLink(w.e.Ctx, w.p, hosts.NodeID(x.ID))
	if err != nil {
		t.Fatal(err)
	}
	inc := func() (incus.Engine, error) { return w.incus, nil }
	ic, iv := incus.NewContainers(), incus.NewVMs()
	ic.Connect, iv.Connect = inc, inc
	dp := docker.New()
	dp.Connect = func() (docker.Engine, error) { return w.dock, nil }
	w.start(t, x, link.Credential, map[string]machine.Provisioner{incus.TypeContainer: ic, incus.TypeVM: iv, docker.Type: dp})
	w.e.Eventually("forge is at the hub", func() bool { return testenv.Sees(w.ada, hosts.NodeID(x.ID)) })
	pt := w.types(t, "rookery.profiles")
	if _, err := w.call(w.ada, "rookery.profiles", "Profiles.put", pt.MustStruct("PutProfile", map[string]any{"host": value.UUID(x.ID), "base": uint64(0),
		"profile": draft(pt, "nest", "docker/engine", "incus/server")})); err != nil {
		t.Fatal(err)
	}
	ht := w.types(t, hosts.Name)
	v, err := w.call(w.ada, hosts.Name, "Actions.apply", ht.MustStruct("ApplyRequest", map[string]any{"host": value.UUID(x.ID), "check": false, "tags": []any{}}))
	if err != nil {
		t.Fatal(err)
	}
	if j := w.waitJob(t, jobID(t, ht, v)); j.State != rk.JobSucceeded {
		t.Fatalf("forge's apply: %s %+v", j.State, j.Failure)
	}
	return x
}

func draft(t *sval.Types, typ string, features ...string) value.Struct {
	fs := []any{}
	for _, f := range features {
		fs = append(fs, t.MustStruct("FeatureUse", map[string]any{"feature": f, "config": map[string]any{}}))
	}
	return t.MustStruct("ProfileDraft", map[string]any{"type": t.Enum("HostType." + typ), "features": fs, "settings": map[string]any{}})
}

func (w *world) types(t *testing.T, facetName string) *sval.Types {
	t.Helper()
	w.e.Eventually("the hub lists "+facetName, func() bool { return testenv.Sees(w.ada, facetName) })
	return sval.New(w.ada.Session().PeerFacet(facetName))
}

func (w *world) call(n *node.Node, facetName, method string, in any) (any, error) {
	ctx, cancel := context.WithTimeout(w.e.Ctx, 15*time.Second)
	defer cancel()
	return n.Call(ctx, facetName, method, in)
}

func (w *world) waitJob(t *testing.T, id [16]byte) rk.Job {
	t.Helper()
	var j rk.Job
	w.e.Eventually("the job ends", func() bool {
		var err error
		j, err = w.p.Jobs().Get(w.e.Ctx, id)
		return err == nil && j.State.Done()
	})
	return j
}

func (w *world) jobLog(id [16]byte) string {
	logs, _ := w.p.Jobs().Log(w.e.Ctx, id, 0, 0)
	var text []string
	for _, l := range logs {
		text = append(text, l.Text)
	}
	return strings.Join(text, "\n")
}

func jobID(t *testing.T, ts *sval.Types, v any) [16]byte {
	t.Helper()
	r, err := ts.Fields("JobRef", v)
	if err != nil {
		t.Fatal(err)
	}
	return r["id"].(value.UUID)
}

// provisioner finds a provisioner at the hub by its type.
func (w *world) provisioner(t *testing.T, typ string) map[string]any {
	t.Helper()
	pt := w.types(t, provisioners.Name)
	var found map[string]any
	w.e.Eventually("the provisioner "+typ, func() bool {
		v, err := w.call(w.ada, provisioners.Name, "Provisioners.list", nil)
		if err != nil {
			return false
		}
		for _, x := range v.([]any) {
			m, _ := pt.Fields("ProvisionerInfo", x)
			if sval.String(m, "type") == typ {
				found = m
				return true
			}
		}
		return false
	})
	return found
}

// TestMachinesBecomeHosts: forge's provisioners are at the hub once it is
// applied; an Incus container and a Docker container are made through
// rookery.machines, get rookery and an invite through the engine, join
// and are applied, without SSH; then they are destroyed with their hosts.
func TestMachinesBecomeHosts(t *testing.T) {
	w := newWorld(t)
	forge := w.forge(t)
	ic := w.provisioner(t, "incus/container")
	dc := w.provisioner(t, "docker/container")
	icFacet := sval.String(ic, "facet")
	if ic["node"] != value.UUID(forge.ID) || !strings.HasPrefix(icFacet, hosts.NodeID(forge.ID)+".prov.incus") || sval.String(ic, "label") != "Incus container" {
		t.Fatalf("forge's Incus containers: %v", ic)
	}
	pt := w.types(t, provisioners.Name)
	hv, err := w.call(w.ada, provisioners.Name, "Provisioners.check", icFacet)
	if err != nil {
		t.Fatal(err)
	}
	if h, _ := pt.Fields("Health", hv); pt.EnumName(h["state"]) != "ready" {
		t.Fatalf("forge's Incus: %v", h)
	}
	// The kind's arguments are its createMachine's struct, from the schema.
	if st := machine.ArgumentsOf(w.ada.Session().PeerFacet(icFacet)); st == nil || st.Fields[0].Name != "image" {
		t.Fatalf("forge's Incus arguments: %+v", st)
	}

	rt := w.types(t, machines.Name)
	mk := func(name string, prov map[string]any, args map[string]any, typ string, features ...string) (map[string]any, error) {
		fs := []any{}
		for _, f := range features {
			fs = append(fs, rt.MustStruct("FeatureUse", map[string]any{"feature": f, "config": map[string]any{}}))
		}
		v, err := w.call(w.ada, machines.Name, "Machines.create", rt.MustStruct("CreateMachine", map[string]any{"name": name,
			"provisioner": prov["facet"], "arguments": sval.ValuesOut(rt, args),
			"host": rt.MustStruct("NewHost", map[string]any{"name": name, "type": rt.Enum("HostType." + typ), "features": []any{}, "featureUses": fs, "labels": map[string]any{}})}))
		if err != nil {
			return nil, err
		}
		return rt.Fields("Created", v)
	}
	// An argument the provisioner does not take, or of the wrong type, fails the call.
	if _, err := mk("bad", ic, map[string]any{"colour": "red"}, "managed"); session.Code(err) != status.InvalidArgument {
		t.Fatalf("an unknown argument: %v", err)
	}
	if _, err := mk("bad", ic, map[string]any{"nesting": "yes"}, "managed"); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a wrong type: %v", err)
	}
	box, err := mk("box", ic, map[string]any{"cpus": "2", "nesting": true}, "managed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mk("odd", dc, map[string]any{}, "nest", "no/such"); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a feature no plugin has: %v", err)
	}
	dock, err := mk("dock", dc, map[string]any{}, "nest", "docker/engine")
	if err != nil {
		t.Fatal(err)
	}
	pv, err := w.call(w.ada, "rookery.profiles", "Profiles.get", dock["host"])
	if err != nil {
		t.Fatal(err)
	}
	prof, _ := w.types(t, "rookery.profiles").Fields("Profile", pv)
	if fl := sval.List(prof, "features"); len(fl) != 1 {
		t.Fatalf("dock's profile: %v", prof)
	}
	if _, err := mk("box", ic, map[string]any{}, "managed"); session.Code(err) != status.AlreadyExists {
		t.Fatalf("a second box: %v", err)
	}
	for _, c := range []map[string]any{box, dock} {
		jid := jobID(t, rt, c["job"])
		if j := w.waitJob(t, jid); j.State != rk.JobSucceeded {
			t.Fatalf("making a machine: %s %+v\n%s", j.State, j.Failure, w.jobLog(jid))
		}
	}
	if !strings.Contains(w.jobLog(jobID(t, rt, dock["job"])), "dock is made, joined and applied") {
		t.Fatalf("dock's log:\n%s", w.jobLog(jobID(t, rt, dock["job"])))
	}
	if in, err := w.incus.Instance(w.e.Ctx, "box"); err != nil || in.Config["limits.cpu"] != "2" {
		t.Fatalf("box in Incus: %+v %v", in, err)
	}
	w.mu.Lock()
	joined := len(w.joined)
	w.mu.Unlock()
	if joined != 2 {
		t.Fatalf("%d machines joined", joined)
	}
	for _, c := range []map[string]any{box, dock} {
		hid := c["host"].(value.UUID)
		if !testenv.Sees(w.ada, hosts.NodeID(hid)) {
			t.Fatalf("host %x is not at the hub", hid[:4])
		}
	}
	// The binary went in through the engine.
	if b, err := os.ReadFile(w.incus.Root("box").Path(machine.BinaryPath)); err != nil || !strings.Contains(string(b), "rookery-test") {
		t.Fatalf("box's rookery: %q %v", b, err)
	}

	v, err := w.call(w.ada, machines.Name, "Machines.get", box["machine"])
	if err != nil {
		t.Fatal(err)
	}
	r, _ := rt.Fields("Machine", v)
	if rt.EnumName(r["state"]) != "running" || sval.String(r, "externalId") != "box" || r["host"] != box["host"] || sval.String(r, "provisioner") != icFacet {
		t.Fatalf("box: %v", r)
	}

	// Renamed, its host names the machine: ids tie them, and the engine
	// keeps its own name.
	ht := w.types(t, hosts.Name)
	if _, err := w.call(w.ada, hosts.Name, "Hosts.update", ht.MustStruct("HostUpdate", map[string]any{"id": box["host"], "name": "crate"})); err != nil {
		t.Fatal(err)
	}
	v, err = w.call(w.ada, machines.Name, "Machines.get", box["machine"])
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := rt.Fields("Machine", v); r["name"] != "crate" || sval.String(r, "externalId") != "box" {
		t.Fatalf("box after its host is renamed: %v", r)
	}
	all, err := w.call(w.ada, machines.Name, "Machines.list", rt.MustStruct("MachineQuery", map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	lp, _ := rt.Fields("MachinePage", all)
	var names []string
	for _, m := range sval.List(lp, "machines") {
		mf, _ := rt.Fields("Machine", m)
		names = append(names, sval.String(mf, "name"))
	}
	if strings.Join(names, ",") != "crate,dock" {
		t.Fatalf("the machines listed: %v", names)
	}

	// exec through the engine.
	ev, err := w.call(w.ada, machines.Name, "Machines.exec", rt.MustStruct("ExecRequest", map[string]any{"id": box["machine"],
		"command": []any{"sh", "-c", "echo hello"}}))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := rt.Fields("ExecResult", ev); string(got["stdout"].([]byte)) != "hello\n" {
		t.Fatalf("exec: %v", got)
	}

	// A member sees none of it.
	mo := w.e.Client(testenv.MemberToken)
	lv, err := w.call(mo, machines.Name, "Machines.list", rt.MustStruct("MachineQuery", map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	if page, _ := rt.Fields("MachinePage", lv); len(sval.List(page, "machines")) != 0 {
		t.Fatalf("a member lists %v", page)
	}
	if _, err := w.call(mo, machines.Name, "Machines.create", rt.MustStruct("CreateMachine", map[string]any{"name": "m", "provisioner": icFacet,
		"arguments": map[string]any{}})); session.Code(err) != status.PermissionDenied {
		t.Fatalf("a member makes a machine: %v", err)
	}

	// forge keeps the feature behind a provisioner that holds a machine.
	prt := w.types(t, "rookery.profiles")
	if _, err := w.call(w.ada, "rookery.profiles", "Profiles.put", prt.MustStruct("PutProfile", map[string]any{"host": value.UUID(forge.ID), "base": uint64(1),
		"profile": draft(prt, "nest", "docker/engine")})); err != nil {
		t.Fatal(err)
	}
	hst := w.types(t, hosts.Name)
	if _, err := w.call(w.ada, hosts.Name, "Actions.apply", hst.MustStruct("ApplyRequest", map[string]any{"host": value.UUID(forge.ID), "check": false,
		"tags": []any{}})); session.Code(err) != status.FailedPrecondition || !strings.Contains(err.Error(), "incus/container") {
		t.Fatalf("applying forge without Incus: %v", err)
	}

	// Stop, start, destroy.
	sv, err := w.call(w.ada, machines.Name, "Machines.setPower", rt.MustStruct("SetPower", map[string]any{"id": box["machine"], "state": rt.Enum("PowerState.stopped")}))
	if err != nil {
		t.Fatal(err)
	}
	if j := w.waitJob(t, jobID(t, rt, sv)); j.State != rk.JobSucceeded {
		t.Fatalf("stopping box: %s %+v", j.State, j.Failure)
	}
	for _, c := range []map[string]any{box, dock} {
		dv, err := w.call(w.ada, machines.Name, "Machines.destroy", c["machine"])
		if err != nil {
			t.Fatal(err)
		}
		jid := jobID(t, rt, dv)
		if j := w.waitJob(t, jid); j.State != rk.JobSucceeded {
			t.Fatalf("destroying: %s %+v\n%s", j.State, j.Failure, w.jobLog(jid))
		}
		if _, err := w.p.Hosts().Get(w.e.Ctx, [16]byte(c["host"].(value.UUID))); !errors.Is(err, rk.ErrNotFound) {
			t.Fatalf("the host stays: %v", err)
		}
	}
	if is, _ := w.incus.Instances(w.e.Ctx); len(is) != 0 {
		t.Fatalf("Incus holds %v", is)
	}

	// Without its feature, forge's Incus provisioners go.
	av, err := w.call(w.ada, hosts.Name, "Actions.apply", hst.MustStruct("ApplyRequest", map[string]any{"host": value.UUID(forge.ID), "check": false, "tags": []any{}}))
	if err != nil {
		t.Fatal(err)
	}
	if j := w.waitJob(t, jobID(t, hst, av)); j.State != rk.JobSucceeded {
		t.Fatalf("forge's apply: %s %+v", j.State, j.Failure)
	}
	w.e.Eventually("forge's Incus provisioners go", func() bool {
		v, err := w.call(w.ada, provisioners.Name, "Provisioners.list", nil)
		if err != nil {
			return false
		}
		var types []string
		for _, x := range v.([]any) {
			m, _ := pt.Fields("ProvisionerInfo", x)
			types = append(types, sval.String(m, "type"))
		}
		return strings.Join(types, " ") == "docker/container"
	})
}

// TestFailedMachineRetryAndRemove: a machine whose host does not join is
// failed, never running, with Rookery's error detail and its raw output in
// the job's log; its host offers no capability and says why; a retry goes
// on from the made container and joins it; a machine that failed again is
// removed with its container and host (rookery.machines.failed_state,
// machine_retry, retry_skips_done_steps and rookery.hosts.capabilities_live).
func TestFailedMachineRetryAndRemove(t *testing.T) {
	w := newWorld(t)
	w.forge(t)
	dc := w.provisioner(t, "docker/container")
	rt := w.types(t, machines.Name)
	ht := w.types(t, hosts.Name)
	w.mu.Lock()
	w.failJoin["flaky"], w.failJoin["doomed"] = 1, 5
	w.mu.Unlock()
	mk := func(name string) map[string]any {
		t.Helper()
		v, err := w.call(w.ada, machines.Name, "Machines.create", rt.MustStruct("CreateMachine", map[string]any{"name": name,
			"provisioner": dc["facet"], "arguments": map[string]any{},
			"host": rt.MustStruct("NewHost", map[string]any{"name": name, "type": rt.Enum("HostType.managed"), "features": []any{}, "labels": map[string]any{}})}))
		if err != nil {
			t.Fatal(err)
		}
		c, _ := rt.Fields("Created", v)
		return c
	}
	get := func(c map[string]any) map[string]any {
		t.Helper()
		v, err := w.call(w.ada, machines.Name, "Machines.get", c["machine"])
		if err != nil {
			t.Fatal(err)
		}
		m, _ := rt.Fields("Machine", v)
		return m
	}
	detail := func(ts *sval.Types, failure any) map[string]any {
		t.Helper()
		f, _ := ts.Fields("Failure", failure)
		name, d := ts.Variant("ErrorDetail", f["detail"])
		p, _ := ts.Fields("Precondition", d)
		if name != "precondition" {
			t.Fatalf("a failure without Rookery's detail: %v", f)
		}
		return p
	}
	hostInfo := func(c map[string]any) map[string]any {
		t.Helper()
		v, err := w.call(w.ada, hosts.Name, "Hosts.get", c["host"])
		if err != nil {
			t.Fatal(err)
		}
		h, _ := ht.Fields("HostInfo", v)
		return h
	}
	capabilities := func(h map[string]any) map[string]string {
		out := map[string]string{}
		for _, x := range sval.List(h, "capabilities") {
			c, _ := ht.Fields("HostCapability", x)
			why := "ready"
			if ready, _ := c["ready"].(bool); !ready {
				p, _ := ht.Fields("Precondition", c["problem"])
				why = sval.String(p, "reason")
			}
			out[ht.EnumName(c["name"])] = why
		}
		return out
	}

	flaky := mk("flaky")
	if st := rt.EnumName(get(flaky)["state"]); st != "creating" && st != "failed" {
		t.Fatalf("flaky as its job starts: %s", st)
	}
	jid := jobID(t, rt, flaky["job"])
	if j := w.waitJob(t, jid); j.State != rk.JobFailed || j.Failure == nil || j.Failure.Reason != "machine.join_failed" || !j.Failure.Retryable ||
		strings.Contains(j.Failure.Message, "sparrow:") {
		t.Fatalf("flaky's job: %s %+v", j.State, j.Failure)
	}
	if log := w.jobLog(jid); !strings.Contains(log, "192.0.2.1 does not answer") {
		t.Fatalf("the raw output is not in the job's log:\n%s", log)
	}
	m := get(flaky)
	if rt.EnumName(m["state"]) != "failed" || sval.String(m, "externalId") == "" {
		t.Fatalf("flaky after its join failed: %v", m)
	}
	if p := detail(rt, m["problem"]); sval.String(p, "reason") != "machine.join_failed" || p["retryable"] != true || sval.String(p, "fix") == "" {
		t.Fatalf("flaky's problem: %v", p)
	}
	h := hostInfo(flaky)
	if ht.EnumName(h["state"]) != "pending" || h["machine"] != flaky["machine"] {
		t.Fatalf("flaky's host: %v", h)
	}
	if hp, _ := ht.Fields("Precondition", h["problem"]); sval.String(hp, "reason") != "host.machine_failed" {
		t.Fatalf("flaky's host problem: %v", h["problem"])
	}
	if c := capabilities(h); c["terminals"] != "host.not_joined" || c["files"] != "host.not_joined" || c["units"] != "host.not_joined" {
		t.Fatalf("flaky's capabilities before it joined: %v", c)
	}

	rv, err := w.call(w.ada, machines.Name, "Machines.retry", flaky["machine"])
	if err != nil {
		t.Fatal(err)
	}
	rid := jobID(t, rt, rv)
	if j := w.waitJob(t, rid); j.State != rk.JobSucceeded {
		t.Fatalf("retrying flaky: %s %+v\n%s", j.State, j.Failure, w.jobLog(rid))
	}
	if log := w.jobLog(rid); !strings.Contains(log, "flaky exists already") || strings.Contains(log, "making the machine flaky") {
		t.Fatalf("the retry made the container again:\n%s", log)
	}
	if m := get(flaky); rt.EnumName(m["state"]) != "running" || m["problem"] != nil {
		t.Fatalf("flaky after its retry: %v", m)
	}
	w.e.Eventually("flaky's capabilities are ready", func() bool {
		c := capabilities(hostInfo(flaky))
		return c["terminals"] == "ready" && c["files"] == "ready" && c["units"] == "ready"
	})
	if _, err := w.call(w.ada, machines.Name, "Machines.retry", flaky["machine"]); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("retrying a running machine: %v", err)
	}

	doomed := mk("doomed")
	if j := w.waitJob(t, jobID(t, rt, doomed["job"])); j.State != rk.JobFailed {
		t.Fatalf("doomed's job: %s", j.State)
	}
	ext := sval.String(get(doomed), "externalId")
	dv, err := w.call(w.ada, machines.Name, "Machines.destroy", doomed["machine"])
	if err != nil {
		t.Fatal(err)
	}
	if j := w.waitJob(t, jobID(t, rt, dv)); j.State != rk.JobSucceeded {
		t.Fatalf("removing doomed: %s %+v", j.State, j.Failure)
	}
	if _, err := w.p.Hosts().Get(w.e.Ctx, [16]byte(doomed["host"].(value.UUID))); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("doomed's host stays: %v", err)
	}
	if _, err := w.dock.Inspect(w.e.Ctx, ext); err == nil {
		t.Fatalf("doomed's container %s stays", ext)
	}
}

// The profile selected in the form is checked before creating anything and
// reaches the joining host in its first revision (rookery.machines.initial_profile).
func TestInitialProfile(t *testing.T) {
	w := newWorld(t)
	w.forge(t)
	dc := w.provisioner(t, "docker/container")
	rt := w.types(t, machines.Name)
	config := map[string]any{
		"settings": map[string]any{"timezone": "Etc/UTC", "securityUpdates": false},
		"labels":   map[string]any{"team": "orchard"},
		"features": map[string]any{"workstationIde": map[string]any{"workspace": "orchard"}},
	}
	in := map[string]any{"name": "garden", "provisioner": dc["facet"], "arguments": map[string]any{}, "configuration": sval.ValuesOut(rt, config)}
	create := func() (any, error) {
		return w.call(w.ada, machines.Name, "Machines.create", rt.MustStruct("CreateMachine", in))
	}
	if _, err := create(); session.Code(err) != status.InvalidArgument {
		t.Fatalf("configuration without a profile: %v", err)
	}
	in["profile"] = rt.Enum("HostType.nest")
	if _, err := create(); session.Code(err) != status.InvalidArgument {
		t.Fatalf("workstation feature on a nest: %v", err)
	}
	in["profile"] = rt.Enum("HostType.workstation")
	in["host"] = rt.MustStruct("NewHost", map[string]any{"name": "garden", "type": rt.Enum("HostType.managed"), "features": []any{}, "labels": map[string]any{}})
	if _, err := create(); session.Code(err) != status.InvalidArgument {
		t.Fatalf("both profile and host: %v", err)
	}
	delete(in, "host")
	v, err := create()
	if err != nil {
		t.Fatal(err)
	}
	created, err := rt.Fields("Created", v)
	if err != nil {
		t.Fatal(err)
	}
	h, err := w.p.Hosts().Get(w.e.Ctx, [16]byte(created["host"].(value.UUID)))
	if err != nil || h.Name != "garden" || h.Type != rk.HostWorkstation || h.Labels["team"] != "orchard" {
		t.Fatalf("initial host: %+v %v", h, err)
	}
	cur, err := (profiles.Store{P: w.p}).Current(w.e.Ctx, h)
	if err != nil || cur.Revision != 1 || cur.Profile.Settings["timezone"] != "Etc/UTC" || cur.Profile.Settings["securityUpdates"] != false ||
		len(cur.Profile.Features) != 1 || cur.Profile.Features[0].Feature != "workstation/ide" || cur.Profile.Features[0].Config["workspace"] != "orchard" {
		t.Fatalf("initial profile: %+v %v", cur, err)
	}
	jid := jobID(t, rt, created["job"])
	if j := w.waitJob(t, jid); j.State != rk.JobSucceeded {
		t.Fatalf("creating with a profile: %s %+v\n%s", j.State, j.Failure, w.jobLog(jid))
	}
}
