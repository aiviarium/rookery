package meshfacet_test

import (
	"context"
	"encoding/hex"
	"io"
	"net/netip"
	"os"
	"path/filepath"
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
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
	"github.com/aiviarium/rookery/rookery/internal/race"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/meshnet"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/meshfacet"
	"github.com/aiviarium/rookery/rookery/serve"
)

func TestImplementsMeshInterface(t *testing.T) {
	f, err := meshfacet.Build(facet.Deps{Platform: platformfake.New().Open()})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Mesh)
}

// fakeHost is a host's rookeryd as far as the mesh goes: it takes pushed
// configurations and applies their blocklist to its user-space Nebula.
type fakeHost struct {
	mu        sync.Mutex
	revisions []uint64
	confirmed []uint64
	blocklist []string
	names     map[string]string
}

func (h *fakeHost) facet(t *testing.T, name string) *node.Facet {
	ty := sval.New(conform.Facet(interfaces.Host, name))
	f, err := conform.Bind(interfaces.Host, name, map[string]session.Handler{
		"Mesh.configure": session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
			in, err := call.Input()
			if err != nil {
				return nil, err
			}
			c, err := ty.Fields("MeshConfig", in)
			if err != nil {
				return nil, err
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			h.revisions = append(h.revisions, sval.Uint(c, "revision"))
			h.blocklist = nil
			for _, b := range sval.List(c, "blocklist") {
				h.blocklist = append(h.blocklist, hex.EncodeToString(b.([]byte)))
			}
			h.names = sval.StringMap(c["names"])
			if len(sval.List(c, "caCertificates")) != 2 || len(sval.List(c, "lighthouses")) != 1 || len(sval.List(c, "firewall")) == 0 {
				return nil, &session.Error{Code: status.InvalidArgument, Message: "an incomplete configuration"}
			}
			return nil, nil
		}),
		"Mesh.confirm": session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
			in, _ := call.Input()
			h.mu.Lock()
			h.confirmed = append(h.confirmed, in.(uint64))
			h.mu.Unlock()
			return nil, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (h *fakeHost) blocks(fp string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, b := range h.blocklist {
		if b == fp {
			return true
		}
	}
	return false
}

func types(t *testing.T, n *node.Node) *sval.Types {
	t.Helper()
	f := n.Session().PeerFacet(meshfacet.Name)
	if f == nil {
		t.Fatal("the hub lists no rookery.mesh")
	}
	return sval.New(f)
}

func call(t *testing.T, n *node.Node, method string, in any) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return n.Call(ctx, meshfacet.Name, method, in)
}

func echo(t *testing.T, n *meshnet.Net, port int) {
	ln, err := n.Listen(port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
}

func reach(n *meshnet.Net, addr string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c, err := n.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(time.Second))
	if _, err := c.Write([]byte("x")); err != nil {
		return err
	}
	_, err = io.ReadFull(c, make([]byte, 1))
	return err
}

// TestJoinRenewRevokeThroughTheHub runs the hub, rookery serve with the
// mesh, a person's machine and a fake host in one process, with Nebula in
// user space between the machines and the control host.
func TestJoinRenewRevokeThroughTheHub(t *testing.T) {
	race.SkipNebula(t)
	e := testenv.New(t)
	m := meshtest.New(t)
	echo(t, m.Control, meshtest.HubPort)
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	blocklist := filepath.Join(dir, "blocklist")
	o := e.ServeOptions()
	o.Mesh = &serve.MeshOptions{
		Config: authority.Config{Network: meshtest.Network, Lighthouses: m.Lighthouses(), HubPort: meshtest.HubPort,
			Hub: func() (authority.HubAccess, error) {
				return authority.HubAccess{URL: "https://hub.mesh.internal:7443/sparrow/wt", Pin: make([]byte, 32)}, nil
			},
			Identity:    &authority.Identity{Issuer: "https://id.mesh.internal", ClientID: "cli"},
			RetireAfter: 10 * time.Millisecond,
			Import: authority.ImportFiles{OnlineCert: write("online.crt", m.Online.CertPEM()), OnlineKey: write("online.key", m.Online.KeyPEM()),
				OfflineCert: write("offline.crt", m.Offline.CertPEM())}},
		BlocklistFile: blocklist, Poll: 50 * time.Millisecond, ConfirmWithin: 2 * time.Second,
	}
	s, _ := e.Serve(o, true)

	admin := e.Client(testenv.AdminToken)
	e.Eventually("the admin sees rookery.mesh", func() bool { return testenv.Sees(admin, meshfacet.Name) })
	at := types(t, admin)
	res, err := call(t, admin, "Invites.invite", at.MustStruct("PersonInvite", map[string]any{"name": "Ada's laptop"}))
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := at.Fields("Invite", res)
	token := sval.String(inv, "token")

	// A machine with no identity may join, and do nothing else.
	anon := e.Anonymous()
	e.Eventually("an anonymous client sees rookery.mesh", func() bool { return testenv.Sees(anon, meshfacet.Name) })
	nt := types(t, anon)
	if _, err := call(t, anon, "Ca.status", nil); session.Code(err) != status.PermissionDenied {
		t.Fatalf("an anonymous Ca.status: %v", err)
	}
	if _, err := call(t, anon, "Invites.invite", nt.MustStruct("PersonInvite", map[string]any{})); session.Code(err) != status.PermissionDenied {
		t.Fatalf("an anonymous invite: %v", err)
	}
	kp, _ := pki.NewKeyPair()
	res, err = call(t, anon, "Join.join", nt.MustStruct("JoinRequest", map[string]any{"invite": token, "publicKey": kp.Public, "hostname": "ada-laptop"}))
	if err != nil {
		t.Fatal(err)
	}
	j, _ := nt.Fields("Joined", res)
	crt, _ := nt.Fields("Certificate", j["certificate"])
	if sval.StringMap(j["names"])[nebcfg.HubName] != meshtest.ControlAddr.String() || j["identity"] == nil || len(sval.List(crt, "caCertificates")) != 2 {
		t.Fatalf("joined: %v", j)
	}
	if _, err := call(t, anon, "Join.join", nt.MustStruct("JoinRequest", map[string]any{"invite": token, "publicKey": kp.Public})); session.Code(err) != status.ResourceExhausted && session.Code(err) != status.PermissionDenied {
		t.Fatalf("a used invite: %v", err)
	}

	// Ada signs in and renews: the machine is hers now.
	ada := admin
	kp2, _ := pki.NewKeyPair()
	res, err = call(t, ada, "Join.renew", at.MustStruct("RenewRequest", map[string]any{"publicKey": kp2.Public, "current": crt["fingerprint"]}))
	if err != nil {
		t.Fatal(err)
	}
	ren, _ := at.Fields("Certificate", res)
	if ren["address"] != crt["address"] {
		t.Fatalf("the renewal moved the machine from %v to %v", crt["address"], ren["address"])
	}
	mo := e.Client(testenv.MemberToken)
	e.Eventually("mo sees rookery.mesh", func() bool { return testenv.Sees(mo, meshfacet.Name) })
	if _, err := call(t, mo, "Join.renew", at.MustStruct("RenewRequest", map[string]any{"publicKey": kp2.Public, "current": crt["fingerprint"]})); session.Code(err) != status.PermissionDenied {
		t.Fatalf("mo renewed Ada's machine: %v", err)
	}

	// A host joins with its invite and dials in with the credential.
	h, err := o.Platform.Hosts().Create(e.Ctx, api.Host{Name: "web-1", Type: api.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	id := h.ID
	hinv, err := s.Mesh().NewInvite(e.Ctx, authority.InviteRequest{Kind: "host", Host: &id, By: "user:ada"})
	if err != nil {
		t.Fatal(err)
	}
	hk, _ := pki.NewKeyPair()
	res, err = call(t, anon, "Join.join", nt.MustStruct("JoinRequest", map[string]any{"invite": hinv.Token, "publicKey": hk.Public}))
	if err != nil {
		t.Fatal(err)
	}
	hj, _ := nt.Fields("Joined", res)
	jh, _ := nt.Fields("JoinedHost", hj["host"])
	hcrt, _ := nt.Fields("Certificate", hj["certificate"])
	nodeID := authority.HostNode(id)
	fh := &fakeHost{}
	var hostNode *node.Node
	e.Eventually("the host dials in", func() bool {
		n, err := e.DialIn(nodeID, jh["credential"].([]byte), fh.facet(t, nodeID))
		hostNode = n
		return err == nil
	})
	e.Eventually("rookery pushes the host its mesh configuration", func() bool {
		fh.mu.Lock()
		defer fh.mu.Unlock()
		return len(fh.confirmed) > 0 && fh.names[nebcfg.HubName] == meshtest.ControlAddr.String()
	})

	// The host renews as itself, over its own session.
	e.Eventually("the host sees rookery.mesh", func() bool { return testenv.Sees(hostNode, meshfacet.Name) })
	ht := types(t, hostNode)
	hk2, _ := pki.NewKeyPair()
	res, err = call(t, hostNode, "Join.renew", ht.MustStruct("RenewRequest", map[string]any{"publicKey": hk2.Public}))
	if err != nil {
		t.Fatalf("the host's renewal: %v", err)
	}
	hren, _ := ht.Fields("Certificate", res)
	if hren["address"] != hcrt["address"] {
		t.Fatalf("the host moved from %v to %v", hcrt["address"], hren["address"])
	}
	cert, _ := pki.ParseCertificate(hren["certificate"].([]byte))
	hostNet := m.Start(m.Profile("host"), &nebcfg.Files{CA: m.CABundle(), Cert: hren["certificate"].([]byte), Key: hk2.PrivatePEM()})
	hub := nebcfg.HubName + ":7443"
	e.Eventually("the host reaches the hub over the mesh", func() bool { return reach(hostNet, hub) == nil })

	// An admin revokes the host: the blocklist reaches the host and the
	// control host's file, and the control host drops it.
	tgt := value.Union{Tag: tag(at, "RevokeTarget", "host"), Value: value.UUID(id)}
	if _, err := call(t, admin, "Ca.revoke", at.MustStruct("RevokeRequest", map[string]any{"target": tgt, "reason": "test"})); err != nil {
		t.Fatal(err)
	}
	fp := pki.Fingerprint(cert)
	e.Eventually("the host gets the blocklist", func() bool { return fh.blocks(fp) })
	var bl []string
	e.Eventually("the control host's blocklist file has it", func() bool {
		bl, _ = nebcfg.ReadBlocklist(blocklist)
		for _, b := range bl {
			if b == fp {
				return true
			}
		}
		return false
	})
	if err := m.Control.Reload(nil, bl); err != nil {
		t.Fatal(err)
	}
	e.Eventually("the revoked host loses the hub", func() bool { return reach(hostNet, hub) != nil })

	res, err = call(t, admin, "Ca.revocations", nil)
	if err != nil || len(res.([]any)) < 3 {
		t.Fatalf("revocations: %v %v", res, err)
	}
	if _, err := call(t, admin, "Ca.status", nil); err != nil {
		t.Fatal(err)
	}

}

func tag(t *sval.Types, typ, variant string) uint64 {
	for _, td := range t.Facet().Types {
		if td.Name == typ {
			for _, f := range td.Fields {
				if f.Name == variant {
					return f.Tag
				}
			}
		}
	}
	panic(typ + "." + variant)
}

// probeHost is a host's rookeryd as far as a pushed configuration's
// confirm goes: it takes Mesh.confirm only once its probe of the hub over
// the new configuration succeeded, which it does if reach is set.
type probeHost struct {
	e     *testenv.Env
	id    string
	cred  []byte
	reach bool

	mu         sync.Mutex
	configured bool
	reached    bool
	pending    uint64
	confirmed  []uint64
}

func (h *probeHost) dial(t *testing.T) error {
	f, err := conform.Bind(interfaces.Host, h.id, map[string]session.Handler{
		"Mesh.configure": session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
			in, err := call.Input()
			if err != nil {
				return nil, err
			}
			c, err := sval.New(conform.Facet(interfaces.Host, h.id)).Fields("MeshConfig", in)
			if err != nil {
				return nil, err
			}
			h.mu.Lock()
			h.configured, h.reached, h.pending = true, false, sval.Uint(c, "revision")
			h.mu.Unlock()
			if h.reach {
				time.AfterFunc(200*time.Millisecond, func() {
					h.mu.Lock()
					h.reached = true
					h.mu.Unlock()
				})
			}
			return nil, nil
		}),
		"Mesh.confirm": session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
			in, _ := call.Input()
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.pending != in.(uint64) {
				return nil, &session.Error{Code: status.NotFound, Message: "nothing waits"}
			}
			if !h.reached {
				return nil, &session.Error{Code: status.Unavailable, Message: "the hub is not reached over it yet"}
			}
			h.confirmed = append(h.confirmed, h.pending)
			h.pending = 0
			return nil, nil
		}),
	})
	if err != nil {
		t.Error(err)
		return err
	}
	_, err = h.e.DialIn(h.id, h.cred, f)
	return err
}

func (h *probeHost) done() []uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]uint64(nil), h.confirmed...)
}

// TestConfirmAfterTheHostReachesTheHub: Rookery keeps asking to confirm a
// host's new mesh configuration, which the host takes once it has reached
// the hub over it; a host that cannot is left to revert.
func TestConfirmAfterTheHostReachesTheHub(t *testing.T) {
	e := testenv.New(t)
	online, err := pki.NewCA("rookery-online", nebcfg.OnlineGroups, []netip.Prefix{meshtest.Network}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	offline, err := pki.NewCA("rookery-offline", nebcfg.OfflineGroups, []netip.Prefix{meshtest.Network}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// No Nebula runs: only the CAs and the lighthouse's address are used.
	m := &meshtest.Mesh{T: t, Online: online, Offline: offline, LighthouseListen: "127.0.0.1:4242"}
	o := e.ServeOptions()
	o.Mesh = e.MeshOptions(m, authority.HubAccess{URL: "https://hub.mesh.internal:7443/sparrow/wt", Pin: make([]byte, 32)})
	window := o.Mesh.ConfirmWithin
	e.Serve(o, true)

	host := func(name string, reach bool) *probeHost {
		h, err := o.Platform.Hosts().Create(e.Ctx, api.Host{Name: name, Type: api.HostManaged})
		if err != nil {
			t.Fatal(err)
		}
		id := authority.HostNode(h.ID)
		l, err := hubctl.EnsureLink(e.Ctx, o.Platform, id)
		if err != nil {
			t.Fatal(err)
		}
		return &probeHost{e: e, id: id, cred: l.Credential, reach: reach}
	}
	back, gone := host("back", true), host("gone", false)
	for _, h := range []*probeHost{back, gone} {
		e.Eventually("the host dials in", func() bool { return h.dial(t) == nil })
	}
	e.Eventually("the host that reached the hub is confirmed", func() bool { return len(back.done()) > 0 })

	gone.mu.Lock()
	configured := gone.configured
	gone.mu.Unlock()
	if !configured {
		e.Eventually("the other host is configured", func() bool {
			gone.mu.Lock()
			defer gone.mu.Unlock()
			return gone.configured
		})
	}
	time.Sleep(window + window/2)
	if c := gone.done(); len(c) != 0 {
		t.Fatalf("a host that never reached the hub was confirmed: %v", c)
	}
}
