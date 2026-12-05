package main

import (
	"bytes"
	"context"
	"errors"
	"github.com/aiviarium/rookery/rookery/internal/platformshim"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/facets"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
)

// noCommands fails every command: the nest step runs none with a test's
// layout.
type noCommands struct{}

func (noCommands) Run(context.Context, io.Reader, string, ...string) ([]byte, error) {
	return nil, errors.New("no commands in this test")
}

// TestNestStep is `rookery server install --nest` in one process: the
// step enrols the server on rookery serve's local socket, its rookeryd
// (run here, with fake Ansible and a fake Incus) comes online beside the
// control host's mesh profile and is applied once. rookeryd takes the
// mesh configuration Rookery pushes without touching the server's
// Nebula. A second run keeps the host; once Rookery removed it, a plain
// run takes the files away.
func TestNestStep(t *testing.T) {
	e := testenv.New(t)
	online, err := pki.NewCA("rookery-online", nebcfg.OnlineGroups, []netip.Prefix{meshtest.Network}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	offline, err := pki.NewCA("rookery-offline", nebcfg.OfflineGroups, []netip.Prefix{meshtest.Network}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	m := &meshtest.Mesh{T: t, Online: online, Offline: offline, LighthouseListen: "203.0.113.5:4242"}
	sockDir, err := os.MkdirTemp("", "rk-nest-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "local.sock")
	o := e.ServeOptions()
	p := platformshim.New(e.State)
	o.State = e.State
	o.Mesh = e.MeshOptions(m, authority.HubAccess{URL: "https://hub.mesh.internal:7443/sparrow/wt", Pin: bytes.Repeat([]byte{7}, 32)})
	o.SocketPath, o.LocalUIDs = sock, []uint32{uint32(os.Getuid())}
	o.PlatformFacets = func(d facet.Deps) ([]*node.Facet, error) {
		return facets.Build(facets.Deps{Platform: p, Log: d.Log, Caller: d.Caller})
	}
	e.Serve(o, true)

	// The server's mesh directory, as the install's mesh step leaves it.
	l := hostd.SingleLayout(t.TempDir())
	if err := os.MkdirAll(l.Mesh, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(l.Home, 0o755); err != nil {
		t.Fatal(err)
	}
	ctl := &nebcfg.Profile{Role: nebcfg.RoleControl, CA: "ca.crt", Cert: "host.crt", Key: "host.key", Lighthouse: true,
		Listen: "0.0.0.0:4242", Firewall: nebcfg.Policy(nebcfg.RoleControl, 7443)}
	profile := filepath.Join(l.Mesh, nebcfg.FileName)
	if err := config.Write(profile, ctl, 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(profile)

	// rookeryd starts once the step wrote host.json, as its unit would.
	in := fakeincus.New(filepath.Join(t.TempDir(), "incus"))
	ic := incus.NewContainers()
	ic.Connect = func() (incus.Engine, error) { return in, nil }
	go func() {
		for e.Ctx.Err() == nil {
			if _, err := os.Stat(l.Identity); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		d, err := hostd.New(hostd.Options{Layout: l, Version: "test", Log: e.Log, Dial: e.Dial, Ansible: &fakeansible.Ansible{},
			Provisioners: map[string]machine.Provisioner{incus.TypeContainer: ic}})
		if err != nil {
			t.Error(err)
			return
		}
		_ = d.Run(e.Ctx)
	}()

	ctx, cancel := context.WithTimeout(e.Ctx, 40*time.Second)
	defer cancel()
	nest := func(a install.Answers) (string, error) {
		return install.Nest(ctx, install.Options{Answers: a, Socket: sock, NestLayout: &l, System: noCommands{}})
	}
	a := install.Answers{Nest: true, NestName: "box", NestFeatures: []string{"incus/server"}}
	detail, err := nest(a)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(detail, "enrolled as box, applied (job ") {
		t.Fatalf("the first run: %s", detail)
	}
	id, err := hostd.LoadIdentity(l.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if id.Name != "box" || id.Hub != "https://hub.mesh.internal:7443" || id.Pin != strings.Repeat("07", 32) {
		t.Fatalf("host.json: %+v", id)
	}
	if fi, err := os.Stat(l.Credential); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the credential: %v %v", fi, err)
	}

	// The nest offers its provisioner at the hub, as any nest does.
	ada := e.Client(testenv.AdminToken)
	e.Eventually("the self-nest's provisioner at the hub", func() bool { return testenv.Sees(ada, id.Node()+".prov.incus.container") })

	// Rookery pushes the mesh configuration to every host; this one takes
	// its revision and leaves the server's profile as it is.
	revFile := filepath.Join(l.State, "mesh-revision")
	e.Eventually("the mesh configuration's revision", func() bool {
		b, err := os.ReadFile(revFile)
		return err == nil && strings.TrimSpace(string(b)) != "0"
	})
	if after, _ := os.ReadFile(profile); !bytes.Equal(before, after) {
		t.Fatalf("rookeryd changed the server's mesh profile:\n%s", after)
	}
	if _, err := os.Stat(filepath.Join(l.Mesh, "ca.crt")); err == nil {
		t.Fatal("rookeryd wrote the server's CA bundle")
	}
	if _, err := ada.Call(ctx, id.Node(), "Mesh.renew", nil); err == nil {
		t.Fatal("the server's rookeryd renewed the control host's certificate")
	}

	// Again, with --nest or without: nothing changes.
	for _, a := range []install.Answers{a, {}} {
		if detail, err := nest(a); err != nil || detail != "box, online" {
			t.Fatalf("a second run: %q %v", detail, err)
		}
	}

	// `rookery host join` refuses the server.
	if _, err := hostd.Join(ctx, "rkinv1.x", hostd.JoinOptions{Layout: hostd.SingleLayout(filepath.Dir(filepath.Dir(l.Mesh)))}); err == nil ||
		!strings.Contains(err.Error(), "server install --nest") {
		t.Fatalf("host join on the server: %v", err)
	}

	// Removed in Rookery, a plain run drops the files.
	ht := sval.New(ada.Session().PeerFacet("rookery.hosts"))
	res, err := ada.Call(ctx, "rookery.hosts", "Hosts.getByName", "box")
	if err != nil {
		t.Fatal(err)
	}
	hi, _ := ht.Fields("HostInfo", res)
	if _, err := ada.Call(ctx, "rookery.hosts", "Hosts.remove", ht.MustStruct("RemoveHost", map[string]any{"id": hi["id"], "destroyMachine": false})); err != nil {
		t.Fatal(err)
	}
	e.Eventually("the host is gone", func() bool {
		_, err := ada.Call(ctx, "rookery.hosts", "Hosts.getByName", "box")
		return err != nil
	})
	if detail, err := nest(install.Answers{}); err != nil || !strings.Contains(detail, "was removed from Rookery") {
		t.Fatalf("after the removal: %q %v", detail, err)
	}
	if _, err := os.Stat(l.Identity); err == nil {
		t.Fatal("host.json stayed")
	}
}
