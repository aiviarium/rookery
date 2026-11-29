package authority_test

import (
	"context"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
	"github.com/aiviarium/rookery/rookery/internal/race"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/meshnet"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
)

type env struct {
	t   *testing.T
	ctx context.Context
	p   api.Platform
	a   *authority.Authority
	m   *meshtest.Mesh
}

func newEnv(t *testing.T) *env {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	t.Cleanup(cancel)
	online, err := pki.NewCA("rookery-online", nebcfg.OnlineGroups, []netip.Prefix{meshtest.Network}, 40*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	offline, err := pki.NewCA("rookery-offline", nebcfg.OfflineGroups, []netip.Prefix{meshtest.Network}, 80*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	files := authority.ImportFiles{OnlineCert: write("online.crt", online.CertPEM()), OnlineKey: write("online.key", online.KeyPEM()),
		OfflineCert: write("offline.crt", offline.CertPEM())}
	m := meshtest.With(t, online, offline)
	e := &env{t: t, ctx: ctx, p: platformfake.New().Open(), m: m}
	cfg := authority.Config{Network: meshtest.Network, Lighthouses: m.Lighthouses(), HubPort: meshtest.HubPort,
		Hub: func() (authority.HubAccess, error) {
			return authority.HubAccess{URL: "https://hub.mesh.internal:7443/sparrow/wt", Pin: []byte{1, 2, 3}}, nil
		},
		TLSCA: []byte("tls-ca"), Identity: &authority.Identity{Issuer: "https://id.mesh.internal", ClientID: "cli"},
		Import: files, RetireAfter: 50 * time.Millisecond}
	e.a, err = authority.Load(ctx, e.p, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// The online CA's key is in the database now, not on disk.
	if _, err := os.Stat(files.OnlineKey); !os.IsNotExist(err) {
		t.Fatalf("the imported key file is still there: %v", err)
	}
	// A second start reads the CAs from the platform, not the files.
	cfg.Import = authority.ImportFiles{}
	if _, err := authority.Load(ctx, e.p, cfg); err != nil {
		t.Fatalf("a second start: %v", err)
	}
	echo(t, m.Control, meshtest.HubPort)
	echo(t, m.Control, 443)
	return e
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

func reach(n *meshnet.Net, addr string, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c, err := n.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(limit))
	if _, err := c.Write([]byte("ping")); err != nil {
		return err
	}
	b := make([]byte, 4)
	if _, err := io.ReadFull(c, b); err != nil {
		return err
	}
	return nil
}

// start runs a member with a profile adapted to the test's loopback mesh.
func (e *env) start(p *nebcfg.Profile, f *nebcfg.Files) *meshnet.Net {
	p.Listen, p.Timers, p.Log = "127.0.0.1:0", 1, "error"
	return e.m.Start(p, f)
}

func (e *env) gone(n *meshnet.Net, addr, what string) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for reach(n, addr, time.Second) == nil {
		if time.Now().After(deadline) {
			e.t.Fatalf("%s still reaches %s 10 s after the blocklist reloaded", what, addr)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (e *env) pushBlocklist() {
	e.t.Helper()
	bl, err := e.a.Blocklist(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.m.Control.Reload(nil, bl); err != nil {
		e.t.Fatal(err)
	}
}

var hub = fmt.Sprintf("%s:%d", nebcfg.HubName, meshtest.HubPort)

func TestPersonJoinsRenewsAndIsRevoked(t *testing.T) {
	race.SkipNebula(t)
	e := newEnv(t)
	inv, err := e.a.NewInvite(e.ctx, authority.InviteRequest{Kind: "person", Label: "Ada's laptop", By: "user:ada"})
	if err != nil {
		t.Fatal(err)
	}
	if got := inv.ExpiresAt.Sub(inv.CreatedAt); got != authority.MaxInviteLife {
		t.Fatalf("a person's invite works for %v; want a day", got)
	}
	tok, err := authority.ParseToken(inv.Token)
	if err != nil {
		t.Fatal(err)
	}
	// The bootstrap certificate reaches the hub and nothing else.
	boot := e.start(tok.Profile(), tok.Files())
	if err := reach(boot, hub, 10*time.Second); err != nil {
		t.Fatalf("the invite's certificate does not reach the hub: %v", err)
	}
	if err := reach(boot, nebcfg.IdentityName+":443", time.Second); err == nil {
		t.Fatal("the invite's certificate reaches the sign-in pages")
	}

	kp, _ := pki.NewKeyPair()
	j, err := e.a.Join(e.ctx, authority.JoinRequest{Token: inv.Token, PublicKey: kp.Public, Hostname: "Ada's Laptop"})
	if err != nil {
		t.Fatal(err)
	}
	if j.Identity == nil || j.Hub.URL == "" || j.Names[nebcfg.HubName] != meshtest.ControlAddr.String() || string(j.TLSCA) != "tls-ca" {
		t.Fatalf("joined: %+v", j)
	}
	rec := j.Issued.Record
	if rec.Principal != "" || rec.Name != "adas-laptop" || !meshtest.Network.Contains(rec.Address) || rec.Address.As4()[2] == 0 {
		t.Fatalf("the machine's certificate: %+v", rec)
	}
	if _, err := e.a.Join(e.ctx, authority.JoinRequest{Token: inv.Token, PublicKey: kp.Public}); authority.KindOf(err) != authority.Denied && authority.KindOf(err) != authority.Exhausted {
		t.Fatalf("a used invite joined again: %v", err)
	}

	f := &nebcfg.Files{CA: e.a.CABundle(), Cert: j.Issued.PEM, Key: kp.PrivatePEM()}
	laptop := e.start(tok.Profile(), f)
	if err := reach(laptop, nebcfg.IdentityName+":443", 10*time.Second); err != nil {
		t.Fatalf("a person's machine does not reach the sign-in pages: %v", err)
	}

	// The used-up invite's certificate goes on the blocklist.
	deadline := time.Now().Add(5 * time.Second)
	for {
		bl, _ := e.a.Blocklist(e.ctx)
		if len(bl) == 1 && bl[0] == inv.Fingerprint {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the used invite's certificate is not blocked: %v", bl)
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.pushBlocklist()
	e.gone(boot, hub, "the used invite's certificate")

	// The first renewal claims the machine for the person who signed in.
	kp2, _ := pki.NewKeyPair()
	r, err := e.a.Renew(e.ctx, authority.RenewRequest{Principal: "user:ada", PublicKey: kp2.Public, Current: rec.Fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	if r.Address != rec.Address || r.Record.Principal != "user:ada" {
		t.Fatalf("renewed: %+v", r.Record)
	}
	if _, err := e.a.Renew(e.ctx, authority.RenewRequest{Principal: "user:mallory", PublicKey: kp2.Public, Current: rec.Fingerprint}); authority.KindOf(err) != authority.Denied {
		t.Fatalf("someone else renewed Ada's machine: %v", err)
	}
	// Groups and addresses come from the records; a person cannot renew
	// a host's certificate either.
	if _, err := e.a.Renew(e.ctx, authority.RenewRequest{Principal: "user:ada", PublicKey: kp2.Public, Current: inv.Fingerprint}); authority.KindOf(err) != authority.Denied {
		t.Fatalf("renewed an invite's certificate: %v", err)
	}
	// The rate limit: four certificates an hour per machine.
	var lastErr error
	n := 0
	for i := 0; i < 6 && lastErr == nil; i++ {
		k, _ := pki.NewKeyPair()
		_, lastErr = e.a.Renew(e.ctx, authority.RenewRequest{Principal: "user:ada", PublicKey: k.Public, Current: r.Record.Fingerprint})
		n++
	}
	if authority.KindOf(lastErr) != authority.Exhausted {
		t.Fatalf("no rate limit after %d renewals: %v", n, lastErr)
	}

	// Revoking the person blocks every certificate of theirs.
	rs, err := e.a.Revoke(e.ctx, authority.Target{Principal: "user:ada"}, "user:root", "lost laptop")
	if err != nil || len(rs) == 0 {
		t.Fatalf("revoke: %v %v", rs, err)
	}
	// The unclaimed join certificate is the machine's, not the person's,
	// so revoke it by fingerprint.
	if _, err := e.a.Revoke(e.ctx, authority.Target{Fingerprint: rec.Fingerprint}, "user:root", "lost laptop"); err != nil {
		t.Fatal(err)
	}
	e.pushBlocklist()
	e.gone(laptop, nebcfg.IdentityName+":443", "a revoked laptop")
	if _, err := e.a.Renew(e.ctx, authority.RenewRequest{Principal: "user:ada", PublicKey: kp2.Public, Current: r.Record.Fingerprint}); authority.KindOf(err) != authority.Denied {
		t.Fatalf("a revoked certificate renewed: %v", err)
	}
}

func TestHostJoinsAndRenews(t *testing.T) {
	race.SkipNebula(t)
	e := newEnv(t)
	h, err := e.p.Hosts().Create(e.ctx, api.Host{Name: "web-1", Type: api.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	id := h.ID
	inv, err := e.a.NewInvite(e.ctx, authority.InviteRequest{Kind: "host", Host: &id, By: "user:ada"})
	if err != nil {
		t.Fatal(err)
	}
	if got := inv.ExpiresAt.Sub(inv.CreatedAt); got != authority.HostInviteLife {
		t.Fatalf("a host invite works for %v", got)
	}
	kp, _ := pki.NewKeyPair()
	j, err := e.a.Join(e.ctx, authority.JoinRequest{Token: inv.Token, PublicKey: kp.Public})
	if err != nil {
		t.Fatal(err)
	}
	if j.Host == nil || *j.Host != id || j.Identity != nil {
		t.Fatalf("joined: %+v", j)
	}
	rec := j.Issued.Record
	if rec.Principal != "node:"+authority.HostNode(id) || len(rec.Groups) != 2 || rec.Name != "web-1" {
		t.Fatalf("the host's certificate: %+v", rec)
	}
	if got := rec.NotAfter.Sub(rec.NotBefore); got < authority.HostLife || got > authority.HostLife+2*time.Minute {
		t.Fatalf("a host certificate lives %v", got)
	}
	kp2, _ := pki.NewKeyPair()
	r, err := e.a.Renew(e.ctx, authority.RenewRequest{Principal: rec.Principal, PublicKey: kp2.Public})
	if err != nil {
		t.Fatal(err)
	}
	if r.Address != rec.Address || r.Record.Fingerprint == rec.Fingerprint {
		t.Fatalf("renewed: %+v", r.Record)
	}
	other, _ := e.p.Hosts().Create(e.ctx, api.Host{Name: "web-2", Type: api.HostManaged})
	if _, err := e.a.Renew(e.ctx, authority.RenewRequest{Principal: "node:" + authority.HostNode(other.ID), PublicKey: kp2.Public}); authority.KindOf(err) != authority.Denied {
		t.Fatalf("a host that never joined renewed: %v", err)
	}
	if _, err := e.a.Renew(e.ctx, authority.RenewRequest{Principal: "node:rookery", PublicKey: kp2.Public}); authority.KindOf(err) != authority.Denied {
		t.Fatalf("node rookery renewed: %v", err)
	}

	host := e.start(&nebcfg.Profile{Role: "host", CA: "ca.crt", Cert: "host.crt", Key: "host.key", Lighthouses: e.m.Lighthouses(),
		Names: e.a.Names(), Firewall: nebcfg.Policy("host", meshtest.HubPort)}, &nebcfg.Files{CA: e.a.CABundle(), Cert: r.PEM, Key: kp2.PrivatePEM()})
	if err := reach(host, hub, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	rs, err := e.a.Revoke(e.ctx, authority.Target{Host: &id}, "user:ada", "")
	if err != nil || len(rs) != 2 {
		t.Fatalf("revoking a host: %d %v", len(rs), err)
	}
	e.pushBlocklist()
	e.gone(host, hub, "a revoked host")
	hc, err := e.a.HostConfig(e.ctx)
	if err != nil || len(hc.Blocklist) < 2 || len(hc.CAs) != 2 {
		t.Fatalf("host config: %+v %v", hc, err)
	}
}

func TestInvites(t *testing.T) {
	race.SkipNebula(t)
	e := newEnv(t)
	if _, err := e.a.NewInvite(e.ctx, authority.InviteRequest{Kind: "person", Life: 25 * time.Hour}); authority.KindOf(err) != authority.Invalid {
		t.Fatalf("an invite for more than a day: %v", err)
	}
	inv, err := e.a.NewInvite(e.ctx, authority.InviteRequest{Kind: "person", Label: "x", Uses: 2})
	if err != nil {
		t.Fatal(err)
	}
	list, _ := e.a.Invites(e.ctx)
	if len(list) != 1 || list[0].Uses != 2 {
		t.Fatalf("invites: %+v", list)
	}
	if err := e.a.RevokeInvite(e.ctx, inv.ID, "user:ada"); err != nil {
		t.Fatal(err)
	}
	kp, _ := pki.NewKeyPair()
	if _, err := e.a.Join(e.ctx, authority.JoinRequest{Token: inv.Token, PublicKey: kp.Public}); authority.KindOf(err) != authority.Denied {
		t.Fatalf("a revoked invite joined: %v", err)
	}
	bl, _ := e.a.Blocklist(e.ctx)
	if len(bl) != 1 || bl[0] != inv.Fingerprint {
		t.Fatalf("a revoked invite's certificate is not blocked: %v", bl)
	}
	if _, err := authority.ParseToken("rkinv1.bad"); authority.KindOf(err) != authority.Invalid {
		t.Fatalf("a damaged token: %v", err)
	}
	// A forged secret with a real invite's id is refused.
	inv2, _ := e.a.NewInvite(e.ctx, authority.InviteRequest{Kind: "person"})
	tok, _ := authority.ParseToken(inv2.Token)
	tok.Secret = make([]byte, 24)
	if _, err := e.a.Join(e.ctx, authority.JoinRequest{Token: tok.Encode(), PublicKey: kp.Public}); authority.KindOf(err) != authority.Denied {
		t.Fatalf("a forged secret joined: %v", err)
	}
	if err := e.a.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	st, err := e.a.Status(e.ctx)
	if err != nil || st.Revoked != 1 || st.Issued != 1 {
		t.Fatalf("status %+v %v", st, err)
	}
}
