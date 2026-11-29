package resources_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/docker/fakedocker"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/provisioners"
	"github.com/aiviarium/rookery/rookery/resources"
)

func TestImplementsResourcesInterface(t *testing.T) {
	f, err := resources.Build(facet.Deps{Platform: platformfake.New().Open()})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Resources)
}

// world is a rookery serve with a mesh authority, a node whose rookeryd
// runs in this process with Incus and Docker fakes behind its
// provisioners, and machines whose rookery host join a hook answers in
// process: it redeems the invite at rookery.mesh and starts a rookeryd.
type world struct {
	e     *testenv.Env
	p     api.Platform
	ada   *node.Node
	fake  *fakeansible.Ansible
	incus *fakeincus.Fake
	dock  *fakedocker.Fake

	mu     sync.Mutex
	joined map[string]string // machine → host name
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()
	e := testenv.New(t)
	online, err := pki.NewCA("rookery-online", nebcfg.OnlineGroups, []netip.Prefix{meshtest.Network}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	offline, err := pki.NewCA("rookery-offline", nebcfg.OfflineGroups, []netip.Prefix{meshtest.Network}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// The mesh is never started: the machines join at rookery.mesh and
	// reach the hub over the test's pipe.
	m := &meshtest.Mesh{T: t, Online: online, Offline: offline, LighthouseListen: "127.0.0.1:4242"}
	o := e.ServeOptions()
	o.Mesh = e.MeshOptions(m, authority.HubAccess{URL: "https://hub.mesh.internal:7443/sparrow/wt", Pin: make([]byte, 32)})
	e.Serve(o, true)
	w := &world{e: e, p: o.Platform, ada: e.Client(testenv.AdminToken), fake: &fakeansible.Ansible{},
		incus: fakeincus.New(t.TempDir()), dock: fakedocker.New(t.TempDir()), joined: map[string]string{}}
	w.incus.Hook, w.dock.Hook = w.hook(t), w.hook(t)
	machine.Self = func() ([]byte, error) { return []byte("#!/bin/sh\necho rookery-test\n"), nil }
	return w
}

// hook answers systemctl and rookery host join in a machine.
func (w *world) hook(t *testing.T) func(ctx context.Context, m string, cmd []string, stdin []byte, stdout, stderr io.Writer) (int, bool) {
	return func(ctx context.Context, m string, cmd []string, stdin []byte, stdout, stderr io.Writer) (int, bool) {
		switch {
		case len(cmd) >= 1 && cmd[0] == "systemctl":
			_, _ = io.WriteString(stdout, "running\n")
			return 0, true
		case len(cmd) >= 3 && cmd[0] == machine.BinaryPath && cmd[1] == "host" && cmd[2] == "join":
			name := ""
			for i, a := range cmd {
				if a == "--name" && i+1 < len(cmd) {
					name = cmd[i+1]
				}
			}
			token, _ := bufio.NewReader(bytes.NewReader(stdin)).ReadString('\n')
			if err := w.join(t, strings.TrimSpace(token), name); err != nil {
				_, _ = io.WriteString(stderr, "join: "+err.Error()+"\n")
				return 1, true
			}
			_, _ = io.WriteString(stdout, "Enrolled as "+name+"\n")
			w.mu.Lock()
			w.joined[m] = name
			w.mu.Unlock()
			return 0, true
		}
		return 0, false
	}
}

// join redeems an invite at rookery.mesh and starts the host's rookeryd.
func (w *world) join(t *testing.T, token, name string) error {
	an := w.e.Anonymous()
	mt := sval.New(an.Session().PeerFacet("rookery.mesh"))
	kp, err := pki.NewKeyPair()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(w.e.Ctx, 15*time.Second)
	defer cancel()
	res, err := an.Call(ctx, "rookery.mesh", "Join.join", mt.MustStruct("JoinRequest", map[string]any{"invite": token, "publicKey": kp.Public, "hostname": name}))
	if err != nil {
		return err
	}
	j, _ := mt.Fields("Joined", res)
	jh, err := mt.Fields("JoinedHost", j["host"])
	if err != nil {
		return err
	}
	id := jh["id"].(value.UUID)
	x, err := w.p.Hosts().Get(ctx, id)
	if err != nil {
		return err
	}
	w.start(t, x, jh["credential"].([]byte), nil)
	return nil
}

// start runs a host's rookeryd in this process.
func (w *world) start(t *testing.T, x api.Host, credential []byte, provs map[string]machine.Provisioner) {
	dir := t.TempDir()
	l := hostd.SingleLayout(dir)
	if err := os.MkdirAll(filepath.Dir(l.Settings), 0o755); err != nil {
		t.Error(err)
		return
	}
	if err := os.WriteFile(l.Settings, []byte(`{"roots":[]}`), 0o644); err != nil {
		t.Error(err)
		return
	}
	nodeID := hosts.NodeID(x.ID)
	id := &hostd.Identity{ID: strings.TrimPrefix(nodeID, "host."), Name: x.Name, Type: string(x.Type)}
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

// forge is a node with Incus and Docker, applied, so it offers their
// provisioners.
func (w *world) forge(t *testing.T) api.Host {
	t.Helper()
	x, err := w.p.Hosts().Create(w.e.Ctx, api.Host{Name: "forge", Type: api.HostNode})
	if err != nil {
		t.Fatal(err)
	}
	link, err := hubctl.EnsureLink(w.e.Ctx, w.p, hosts.NodeID(x.ID))
	if err != nil {
		t.Fatal(err)
	}
	inc := func(c machine.Config) (incus.Engine, error) { return w.incus, nil }
	ic, iv := incus.NewContainers(), incus.NewVMs()
	ic.Connect, iv.Connect = inc, inc
	dp := docker.New()
	dp.Connect = func(c machine.Config) (docker.Engine, error) { return w.dock, nil }
	w.start(t, x, link.Credential, map[string]machine.Provisioner{incus.TypeContainer: ic, incus.TypeVM: iv, docker.Type: dp})
	w.e.Eventually("forge is at the hub", func() bool { return testenv.Sees(w.ada, hosts.NodeID(x.ID)) })
	pt := w.types(t, "rookery.profiles")
	if _, err := w.call(w.ada, "rookery.profiles", "Profiles.put", pt.MustStruct("PutProfile", map[string]any{"host": value.UUID(x.ID), "base": uint64(0),
		"profile": draft(pt, "node", "docker/engine", "incus/server")})); err != nil {
		t.Fatal(err)
	}
	ht := w.types(t, hosts.Name)
	v, err := w.call(w.ada, hosts.Name, "Actions.apply", ht.MustStruct("ApplyRequest", map[string]any{"host": value.UUID(x.ID), "check": false, "tags": []any{}}))
	if err != nil {
		t.Fatal(err)
	}
	if j := w.waitJob(t, jobID(t, ht, v)); j.State != api.JobSucceeded {
		t.Fatalf("forge's apply: %s %+v", j.State, j.Failure)
	}
	return x
}

func draft(t *sval.Types, typ string, features ...string) value.Struct {
	fs := []any{}
	for _, f := range features {
		fs = append(fs, t.MustStruct("FeatureUse", map[string]any{"feature": f, "arguments": map[string]any{}}))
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

func (w *world) waitJob(t *testing.T, id [16]byte) api.Job {
	t.Helper()
	var j api.Job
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

// provisioner finds a registered provisioner by name.
func (w *world) provisioner(t *testing.T, name string) map[string]any {
	t.Helper()
	pt := w.types(t, provisioners.Name)
	var found map[string]any
	w.e.Eventually("the provisioner "+name, func() bool {
		v, err := w.call(w.ada, provisioners.Name, "Provisioners.list", nil)
		if err != nil {
			return false
		}
		for _, x := range v.([]any) {
			m, _ := pt.Fields("ProvisionerInfo", x)
			if sval.String(m, "name") == name {
				found = m
				return true
			}
		}
		return false
	})
	return found
}

// TestMachinesBecomeHosts: forge's provisioners are registered by
// themselves; an Incus container and a Docker container are made through
// rookery.resources, get rookery and an invite through the engine, join
// and are applied, without SSH; then they are destroyed with their hosts.
func TestMachinesBecomeHosts(t *testing.T) {
	w := newWorld(t)
	forge := w.forge(t)
	ic := w.provisioner(t, "forge-incus-container")
	dc := w.provisioner(t, "forge-docker-container")
	if ic["node"] != value.UUID(forge.ID) || sval.String(ic, "facet") != hosts.NodeID(forge.ID)+".prov.incus-container" {
		t.Fatalf("forge's Incus containers: %v", ic)
	}
	pt := w.types(t, provisioners.Name)
	hv, err := w.call(w.ada, provisioners.Name, "Provisioners.check", pt.MustStruct("CheckRequest", map[string]any{"id": ic["id"], "settings": map[string]any{}}))
	if err != nil {
		t.Fatal(err)
	}
	if h, _ := pt.Fields("Health", hv); pt.EnumName(h["state"]) != "ready" {
		t.Fatalf("forge's Incus: %v", h)
	}

	rt := w.types(t, resources.Name)
	mk := func(name string, prov map[string]any, typ string, features ...string) (map[string]any, error) {
		fs := []any{}
		for _, f := range features {
			fs = append(fs, f)
		}
		v, err := w.call(w.ada, resources.Name, "Resources.create", rt.MustStruct("CreateResource", map[string]any{"name": name, "kind": "machine",
			"provisioner": prov["id"], "arguments": map[string]any{}, "secrets": []any{},
			"host": rt.MustStruct("NewHost", map[string]any{"name": name, "type": rt.Enum("HostType." + typ), "features": fs, "labels": map[string]any{}})}))
		if err != nil {
			return nil, err
		}
		return rt.Fields("Created", v)
	}
	box, err := mk("box", ic, "managed")
	if err != nil {
		t.Fatal(err)
	}
	dock, err := mk("dock", dc, "node")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mk("box", ic, "managed"); session.Code(err) != status.AlreadyExists {
		t.Fatalf("a second box: %v", err)
	}
	for _, c := range []map[string]any{box, dock} {
		jid := jobID(t, rt, c["job"])
		if j := w.waitJob(t, jid); j.State != api.JobSucceeded {
			t.Fatalf("making a machine: %s %+v\n%s", j.State, j.Failure, w.jobLog(jid))
		}
	}
	if !strings.Contains(w.jobLog(jobID(t, rt, dock["job"])), "dock is made, joined and applied") {
		t.Fatalf("dock's log:\n%s", w.jobLog(jobID(t, rt, dock["job"])))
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

	v, err := w.call(w.ada, resources.Name, "Resources.get", box["resource"])
	if err != nil {
		t.Fatal(err)
	}
	r, _ := rt.Fields("Resource", v)
	if rt.EnumName(r["state"]) != "running" || sval.String(r, "externalId") != "box" || r["host"] != box["host"] {
		t.Fatalf("box: %v", r)
	}

	// exec through the engine.
	av, err := w.call(w.ada, resources.Name, "Resources.act", rt.MustStruct("ActRequest", map[string]any{"id": box["resource"], "action": "exec",
		"arguments": sval.ValuesOut(rt, api.Values{"command": "echo hello"})}))
	if err != nil {
		t.Fatal(err)
	}
	if name, x := rt.Variant("ActionResult", av); name != "value" {
		t.Fatalf("exec: %s %v", name, x)
	} else if got, _ := sval.ValueIn(rt, x); got.(api.Values)["stdout"] != "hello\n" {
		t.Fatalf("exec: %v", got)
	}

	// A member sees none of it.
	mo := w.e.Client(testenv.MemberToken)
	lv, err := w.call(mo, resources.Name, "Resources.list", rt.MustStruct("ResourceQuery", map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	if page, _ := rt.Fields("ResourcePage", lv); len(sval.List(page, "resources")) != 0 {
		t.Fatalf("a member lists %v", page)
	}

	// A provisioner that holds resources stays.
	if _, err := w.call(w.ada, provisioners.Name, "Provisioners.remove", ic["id"]); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("removing a provisioner with resources: %v", err)
	}

	// forge keeps the feature behind a provisioner that holds a machine.
	prt := w.types(t, "rookery.profiles")
	if _, err := w.call(w.ada, "rookery.profiles", "Profiles.put", prt.MustStruct("PutProfile", map[string]any{"host": value.UUID(forge.ID), "base": uint64(1),
		"profile": draft(prt, "node", "docker/engine")})); err != nil {
		t.Fatal(err)
	}
	hst := w.types(t, hosts.Name)
	if _, err := w.call(w.ada, hosts.Name, "Actions.apply", hst.MustStruct("ApplyRequest", map[string]any{"host": value.UUID(forge.ID), "check": false,
		"tags": []any{}})); session.Code(err) != status.FailedPrecondition || !strings.Contains(err.Error(), "forge-incus-container") {
		t.Fatalf("applying forge without Incus: %v", err)
	}

	// Stop, start, destroy.
	sv, err := w.call(w.ada, resources.Name, "Resources.setPower", rt.MustStruct("SetPower", map[string]any{"id": box["resource"], "state": rt.Enum("PowerState.stopped")}))
	if err != nil {
		t.Fatal(err)
	}
	if j := w.waitJob(t, jobID(t, rt, sv)); j.State != api.JobSucceeded {
		t.Fatalf("stopping box: %s %+v", j.State, j.Failure)
	}
	for _, c := range []map[string]any{box, dock} {
		dv, err := w.call(w.ada, resources.Name, "Resources.destroy", c["resource"])
		if err != nil {
			t.Fatal(err)
		}
		jid := jobID(t, rt, dv)
		if j := w.waitJob(t, jid); j.State != api.JobSucceeded {
			t.Fatalf("destroying: %s %+v\n%s", j.State, j.Failure, w.jobLog(jid))
		}
		if _, err := w.p.Hosts().Get(w.e.Ctx, [16]byte(c["host"].(value.UUID))); !errors.Is(err, api.ErrNotFound) {
			t.Fatalf("the host stays: %v", err)
		}
	}
	if is, _ := w.incus.Instances(w.e.Ctx); len(is) != 0 {
		t.Fatalf("Incus holds %v", is)
	}

	// Without its feature, forge's Incus provisioners go.
	av, err = w.call(w.ada, hosts.Name, "Actions.apply", hst.MustStruct("ApplyRequest", map[string]any{"host": value.UUID(forge.ID), "check": false, "tags": []any{}}))
	if err != nil {
		t.Fatal(err)
	}
	if j := w.waitJob(t, jobID(t, hst, av)); j.State != api.JobSucceeded {
		t.Fatalf("forge's apply: %s %+v", j.State, j.Failure)
	}
	w.e.Eventually("forge's Incus provisioners go", func() bool {
		v, err := w.call(w.ada, provisioners.Name, "Provisioners.list", nil)
		if err != nil {
			return false
		}
		var names []string
		for _, x := range v.([]any) {
			m, _ := pt.Fields("ProvisionerInfo", x)
			names = append(names, sval.String(m, "name"))
		}
		return strings.Join(names, " ") == "forge-docker-container"
	})
	if _, err := w.call(w.ada, provisioners.Name, "Provisioners.remove", dc["id"]); err != nil {
		t.Fatalf("removing an empty provisioner: %v", err)
	}
}
