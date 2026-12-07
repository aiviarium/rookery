package state_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

// These began as the checks of the platform's apitest, as they hold for the
// store on SQLite: the same behaviour of hosts, hub links, grants, the mesh,
// jobs, stored values, secrets, grants on resources and the audit record,
// with what Rookery's own state leaves out (leases, topics, people,
// parents, other scopes) taken away.

func ctx(t testing.TB) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return c
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func is(t testing.TB, err, want error, what string) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: got %v, want %v", what, err, want)
	}
}

// signalled reports whether a subscription has a value waiting. A store
// tells its subscribers before a write returns, so there is nothing to wait for.
func signalled(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestHosts(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	h := statetest.New(t).Hosts()
	page, err := h.List(c, rk.HostQuery{})
	must(t, err)
	if len(page.Hosts) != 0 || page.Next != "" {
		t.Fatalf("a new state has hosts: %+v", page)
	}
	if _, err := h.Create(c, rk.Host{Name: "x", Type: "toaster"}); !errors.Is(err, rk.ErrInvalid) {
		t.Fatalf("a bad type: %v", err)
	}
	var made []rk.Host
	for i, n := range []string{"delta", "alpha", "charlie", "bravo", "echo"} {
		typ := rk.HostManaged
		if i%2 == 1 {
			typ = rk.HostNest
		}
		hh, err := h.Create(c, rk.Host{Name: n, Type: typ, Labels: map[string]string{"n": fmt.Sprint(i % 2)}})
		must(t, err)
		if hh.ID == ([16]byte{}) || hh.CreatedAt.IsZero() {
			t.Fatalf("create fills in no id or time: %+v", hh)
		}
		if hh.ID[6]>>4 != 7 {
			t.Fatalf("the id is not a UUIDv7: %x", hh.ID)
		}
		made = append(made, hh)
	}
	if _, err := h.Create(c, rk.Host{Name: "alpha", Type: rk.HostManaged}); !errors.Is(err, rk.ErrExists) {
		t.Fatalf("a second alpha: %v", err)
	}
	var names []string
	q := rk.HostQuery{Limit: 2}
	for {
		pg, err := h.List(c, q)
		must(t, err)
		for _, x := range pg.Hosts {
			names = append(names, x.Name)
		}
		if pg.Next == "" {
			break
		}
		q.After = pg.Next
	}
	if fmt.Sprint(names) != "[alpha bravo charlie delta echo]" {
		t.Fatalf("pages by name: %v", names)
	}
	pg, err := h.List(c, rk.HostQuery{Types: []rk.HostType{rk.HostNest}})
	must(t, err)
	if len(pg.Hosts) != 2 || pg.Hosts[0].Name != "alpha" {
		t.Fatalf("by type: %+v", pg.Hosts)
	}
	pg, err = h.List(c, rk.HostQuery{Text: "HAR"})
	must(t, err)
	if len(pg.Hosts) != 1 || pg.Hosts[0].Name != "charlie" {
		t.Fatalf("by text: %+v", pg.Hosts)
	}
	pg, err = h.List(c, rk.HostQuery{Labels: map[string]string{"n": "0"}})
	must(t, err)
	if len(pg.Hosts) != 3 {
		t.Fatalf("by label: %+v", pg.Hosts)
	}
	got, err := h.Get(c, made[0].ID)
	must(t, err)
	if got.Name != "delta" || got.Labels["n"] != "0" || !got.CreatedAt.Equal(made[0].CreatedAt) {
		t.Fatalf("get: %+v, made %+v", got, made[0])
	}
	got, err = h.GetByName(c, "echo")
	must(t, err)
	if got.ID != made[4].ID {
		t.Fatalf("by name: %+v", got)
	}
	if got.LastSeenAt != nil {
		t.Fatalf("a new host was seen: %v", got.LastSeenAt)
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	n, err := h.Seen(c, map[[16]byte]time.Time{made[0].ID: at, made[1].ID: at.Add(-time.Hour), {1}: at})
	must(t, err)
	if n != 2 {
		t.Fatalf("seen changed %d hosts, want 2", n)
	}
	n, err = h.Seen(c, map[[16]byte]time.Time{made[0].ID: at.Add(-time.Minute), made[1].ID: at})
	must(t, err)
	if n != 1 {
		t.Fatalf("an earlier time moved a host back: %d changed", n)
	}
	got, err = h.Get(c, made[0].ID)
	must(t, err)
	if got.LastSeenAt == nil || !got.LastSeenAt.Equal(at) {
		t.Fatalf("last seen %v, want %v", got.LastSeenAt, at)
	}
	up, err := h.Update(c, rk.Host{ID: made[0].ID, Name: "foxtrot", Labels: map[string]string{"n": "9"}})
	must(t, err)
	if up.Name != "foxtrot" || up.Labels["n"] != "9" || up.Type != made[0].Type || !up.CreatedAt.Equal(made[0].CreatedAt) || up.LastSeenAt == nil {
		t.Fatalf("update: %+v", up)
	}
	if _, err := h.Update(c, rk.Host{ID: made[0].ID, Name: "echo"}); !errors.Is(err, rk.ErrExists) {
		t.Fatalf("renaming to a name in use: %v", err)
	}
	if _, err := h.Update(c, rk.Host{ID: [16]byte{1}, Name: "golf"}); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("updating no host: %v", err)
	}
	must(t, h.Remove(c, made[4].ID))
	if _, err := h.Get(c, made[4].ID); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("a removed host: %v", err)
	}
	if err := h.Remove(c, made[4].ID); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("removing twice: %v", err)
	}
}

func TestHubLinks(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	l := statetest.New(t).HubLinks()
	if _, err := l.Get(c, "rookery"); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("missing link: %v", err)
	}
	must(t, l.Put(c, rk.HubLink{Node: "rookery", SecretName: "rk-1", Credential: []byte("c1")}))
	must(t, l.Put(c, rk.HubLink{Node: "host.ab", SecretName: "rk-2", Credential: []byte("c2")}))
	if err := l.Put(c, rk.HubLink{Node: "host.cd", SecretName: "rk-1", Credential: []byte("c3")}); !errors.Is(err, rk.ErrExists) {
		t.Fatalf("a secret name used twice: %v", err)
	}
	must(t, l.Put(c, rk.HubLink{Node: "rookery", SecretName: "rk-3", Credential: []byte("c4")}))
	got, err := l.Get(c, "rookery")
	must(t, err)
	if got.SecretName != "rk-3" || !bytes.Equal(got.Credential, []byte("c4")) || got.CreatedAt.IsZero() {
		t.Fatalf("replaced link: %+v", got)
	}
	all, err := l.List(c)
	must(t, err)
	if len(all) != 2 || all[0].Node != "host.ab" {
		t.Fatalf("list: %+v", all)
	}
	must(t, l.Remove(c, "host.ab"))
	if err := l.Remove(c, "host.ab"); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("removing twice: %v", err)
	}
	is(t, l.Put(c, rk.HubLink{Node: "x"}), rk.ErrInvalid, "a link with nothing in it")
}

func TestGrants(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	g := statetest.New(t).Grants()
	must(t, g.Put(c, rk.Grant{Principal: "user:a", Facet: "rookery.hosts", Level: "use"}))
	must(t, g.Put(c, rk.Grant{Principal: "group:ops", Facet: "host.*", Level: "manage"}))
	must(t, g.Put(c, rk.Grant{Principal: "user:a", Facet: "rookery.hosts", Level: "view"}))
	if err := g.Put(c, rk.Grant{Principal: "user:a", Facet: "x", Level: "own"}); !errors.Is(err, rk.ErrInvalid) {
		t.Fatalf("a bad level: %v", err)
	}
	all, err := g.List(c)
	must(t, err)
	if len(all) != 2 || all[0].Principal != "group:ops" || all[1].Level != "view" {
		t.Fatalf("list: %+v", all)
	}
	must(t, g.Remove(c, rk.Grant{Principal: "user:a", Facet: "rookery.hosts"}))
	if err := g.Remove(c, rk.Grant{Principal: "user:a", Facet: "rookery.hosts"}); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("removing twice: %v", err)
	}
}

// Changes: every write to what the hub's document is computed from tells
// the subscribers once it committed, and nothing else does.
func TestChanges(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	s := statetest.New(t)
	ch := s.Changes().Subscribe(c)
	if signalled(ch) {
		t.Fatal("a signal before any change")
	}
	steps := []struct {
		what string
		do   func() error
	}{
		{"a host", func() error {
			_, err := s.Hosts().Create(c, rk.Host{ID: [16]byte{7}, Name: "studio", Type: rk.HostManaged})
			return err
		}},
		{"a host's seen time", func() error {
			_, err := s.Hosts().Seen(c, map[[16]byte]time.Time{{7}: time.Now()})
			return err
		}},
		{"a host's update", func() error { _, err := s.Hosts().Update(c, rk.Host{ID: [16]byte{7}, Name: "loft"}); return err }},
		{"a hub link", func() error {
			return s.HubLinks().Put(c, rk.HubLink{Node: "rookery", SecretName: "rk-1", Credential: []byte("c")})
		}},
		{"a hub grant", func() error { return s.Grants().Put(c, rk.Grant{Principal: "user:x", Facet: "f", Level: "use"}) }},
		// A grant on a resource goes into the hub's document too (a host's
		// grants are its node's policy), and so does an owner.
		{"a resource grant", func() error {
			_, err := s.Access().Grant(c, rk.ResourceGrant{Resource: "host://0123", Principal: "user:x", Level: rk.LevelView})
			return err
		}},
		{"an owner", func() error { return s.Access().SetOwner(c, "host://0123", "user:x") }},
		{"a revoked grant", func() error { return s.Access().Revoke(c, "host://0123", "user:x") }},
		{"a forgotten resource", func() error { return s.Access().Forget(c, "host://0123") }},
		{"a removed hub link", func() error { return s.HubLinks().Remove(c, "rookery") }},
		{"a removed host", func() error { return s.Hosts().Remove(c, [16]byte{7}) }},
	}
	for _, st := range steps {
		must(t, st.do())
		if !signalled(ch) {
			t.Fatalf("%s: no change was told", st.what)
		}
	}
	// What changes nothing, or fails, tells no one.
	quiet := []struct {
		what string
		do   func() error
	}{
		{"a seen time of no host", func() error {
			_, err := s.Hosts().Seen(c, map[[16]byte]time.Time{{9}: time.Now()})
			return err
		}},
		{"a failed create", func() error { _, err := s.Hosts().Create(c, rk.Host{Name: "x", Type: "toaster"}); return err }},
		{"a removal of no host", func() error { return s.Hosts().Remove(c, [16]byte{9}) }},
		{"a stored value", func() error { _, err := s.Storage().Set(c, gkey("k"), "v", nil); return err }},
		{"a job", func() error { _, err := s.Jobs().Enqueue(c, rk.NewJob{Kind: "a.b"}); return err }},
	}
	for _, st := range quiet {
		_ = st.do()
		if signalled(ch) {
			t.Fatalf("%s told a change", st.what)
		}
	}
	// Coalesced: many changes leave one value.
	for i := range 3 {
		must(t, s.Grants().Put(c, rk.Grant{Principal: "user:x", Facet: fmt.Sprintf("f%d", i), Level: "use"}))
	}
	if !signalled(ch) || signalled(ch) {
		t.Fatal("three changes are one value")
	}
}

func TestMeshAddresses(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	m := statetest.New(t).Mesh()
	r := rk.MeshRange{First: netip.MustParseAddr("10.42.1.1"), Last: netip.MustParseAddr("10.42.1.4")}
	a, err := m.Allocate(c, rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: "a"}, r)
	must(t, err)
	if a.Address != r.First || a.CreatedAt.IsZero() {
		t.Fatalf("the first allocation is not the lowest address: %+v", a)
	}
	again, err := m.Allocate(c, rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: "a"}, r)
	must(t, err)
	if again.Address != a.Address {
		t.Fatalf("an owner got a second address: %v then %v", a.Address, again.Address)
	}
	// Owners of different kinds with the same id are different owners.
	b, err := m.Allocate(c, rk.MeshOwner{Kind: rk.MeshOwnerMachine, ID: "a"}, r)
	must(t, err)
	if b.Address != netip.MustParseAddr("10.42.1.2") {
		t.Fatalf("the second owner got %v", b.Address)
	}
	// Owners allocating at once get distinct addresses.
	var wg sync.WaitGroup
	got := make([]netip.Addr, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			x, err := m.Allocate(c, rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: fmt.Sprint("p", i)}, r)
			got[i], errs[i] = x.Address, err
		}(i)
	}
	wg.Wait()
	must(t, errors.Join(errs...))
	if got[0] == got[1] {
		t.Fatalf("two owners share %v", got[0])
	}
	if _, err := m.Allocate(c, rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: "full"}, r); !errors.Is(err, rk.ErrFull) {
		t.Fatalf("a full range: %v", err)
	}
	must(t, m.Release(c, rk.MeshOwner{Kind: rk.MeshOwnerMachine, ID: "a"}))
	if err := m.Release(c, rk.MeshOwner{Kind: rk.MeshOwnerMachine, ID: "a"}); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("a second release: %v", err)
	}
	if _, err := m.Address(c, rk.MeshOwner{Kind: rk.MeshOwnerMachine, ID: "a"}); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("a released address: %v", err)
	}
	re, err := m.Allocate(c, rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: "full"}, r)
	must(t, err)
	if re.Address != netip.MustParseAddr("10.42.1.2") {
		t.Fatalf("a freed address is not reused first: %v", re.Address)
	}
	all, err := m.Addresses(c)
	must(t, err)
	if len(all) != 4 {
		t.Fatalf("%d addresses, want 4", len(all))
	}
	got1, err := m.Address(c, rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: "a"})
	must(t, err)
	if got1.Address != a.Address || got1.Owner != a.Owner {
		t.Fatalf("Address: %+v", got1)
	}
	// Ranges of the two families keep apart, and a bad one is refused.
	v6 := rk.MeshRange{First: netip.MustParseAddr("fd00::1"), Last: netip.MustParseAddr("fd00::2")}
	x, err := m.Allocate(c, rk.MeshOwner{Kind: rk.MeshOwnerInfra, ID: "control"}, v6)
	must(t, err)
	if x.Address != v6.First {
		t.Fatalf("an IPv6 range: %v", x.Address)
	}
	_, err = m.Allocate(c, rk.MeshOwner{Kind: rk.MeshOwnerInfra, ID: "x"}, rk.MeshRange{First: r.First, Last: v6.Last})
	is(t, err, rk.ErrInvalid, "a range of two families")
	_, err = m.Allocate(c, rk.MeshOwner{Kind: "toaster", ID: "x"}, v6)
	is(t, err, rk.ErrInvalid, "an owner of no kind")
}

func TestMeshCertificates(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	m := statetest.New(t).Mesh()
	now := time.Now().UTC().Truncate(time.Second)
	host := rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: "h1"}
	cert := func(fp string, owner rk.MeshOwner, notBefore time.Time, life time.Duration) rk.MeshCertificate {
		return rk.MeshCertificate{Fingerprint: fp, Owner: owner, Name: "n-" + fp, Address: netip.MustParseAddr("10.42.1.9"),
			Groups: []string{"host"}, CA: "ca1", NotBefore: notBefore, NotAfter: notBefore.Add(life)}
	}
	must(t, m.PutCertificate(c, cert("aa", host, now.Add(-2*time.Hour), time.Hour)))      // expired
	must(t, m.PutCertificate(c, cert("bb", host, now.Add(-time.Hour), 7*24*time.Hour)))   // valid
	must(t, m.PutCertificate(c, cert("cc", host, now.Add(-time.Minute), 7*24*time.Hour))) // newest
	machine := rk.MeshOwner{Kind: rk.MeshOwnerMachine, ID: "m1"}
	must(t, m.PutCertificate(c, cert("dd", machine, now.Add(-time.Minute), 30*24*time.Hour)))
	if err := m.PutCertificate(c, cert("bb", host, now, time.Hour)); !errors.Is(err, rk.ErrExists) {
		t.Fatalf("a fingerprint twice: %v", err)
	}
	got, err := m.Certificate(c, "bb")
	must(t, err)
	if got.Owner != host || got.Address != netip.MustParseAddr("10.42.1.9") || len(got.Groups) != 1 || !got.NotBefore.Equal(now.Add(-time.Hour)) {
		t.Fatalf("Certificate: %+v", got)
	}
	if _, err := m.Certificate(c, "zz"); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("an unknown certificate: %v", err)
	}
	fps := func(pg rk.MeshCertPage) string {
		var b bytes.Buffer
		for _, x := range pg.Certificates {
			b.WriteString(x.Fingerprint + " ")
		}
		return b.String()
	}
	pg, err := m.Certificates(c, rk.MeshCertQuery{Owner: &host})
	must(t, err)
	if fps(pg) != "cc bb " {
		t.Fatalf("a host's valid certificates, newest first: %q", fps(pg))
	}
	pg, err = m.Certificates(c, rk.MeshCertQuery{Owner: &host, Expired: true})
	must(t, err)
	if fps(pg) != "cc bb aa " {
		t.Fatalf("with the expired: %q", fps(pg))
	}
	pg, err = m.Certificates(c, rk.MeshCertQuery{Owner: &host, Since: now.Add(-10 * time.Minute)})
	must(t, err)
	if fps(pg) != "cc " {
		t.Fatalf("since: %q", fps(pg))
	}
	// Paging: newest first, by fingerprint within a time, none twice.
	var seen string
	q := rk.MeshCertQuery{Expired: true, Limit: 2}
	for {
		pg, err := m.Certificates(c, q)
		must(t, err)
		seen += fps(pg)
		if pg.Next == "" {
			break
		}
		q.After = pg.Next
	}
	if seen != "dd cc bb aa " {
		t.Fatalf("pages: %q", seen)
	}
	// Claiming.
	cl, err := m.Claim(c, "dd", "user:ada")
	must(t, err)
	if cl.Principal != "user:ada" {
		t.Fatalf("claim: %+v", cl)
	}
	if _, err := m.Claim(c, "dd", "user:ada"); err != nil {
		t.Fatalf("claiming one's own again: %v", err)
	}
	if _, err := m.Claim(c, "dd", "user:eve"); !errors.Is(err, rk.ErrExists) {
		t.Fatalf("claiming another's: %v", err)
	}
	if _, err := m.Claim(c, "nope", "user:eve"); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("claiming no certificate: %v", err)
	}
	pg, err = m.Certificates(c, rk.MeshCertQuery{Principal: "user:ada"})
	must(t, err)
	if fps(pg) != "dd " {
		t.Fatalf("by principal: %q", fps(pg))
	}
	// Revoking: only valid certificates stay on the blocklist.
	rv, err := m.Revoke(c, []string{"aa", "bb", "nope"}, now, "user:ada", "lost")
	must(t, err)
	if len(rv) != 2 {
		t.Fatalf("revoked %d, want 2", len(rv))
	}
	if rv, err := m.Revoke(c, []string{"bb"}, now, "user:ada", "again"); err != nil || len(rv) != 0 {
		t.Fatalf("revoking again: %v %d", err, len(rv))
	}
	got, err = m.Certificate(c, "bb")
	must(t, err)
	if got.RevokedAt == nil || got.RevokedBy != "user:ada" || got.Reason != "lost" {
		t.Fatalf("a revoked certificate: %+v", got)
	}
	bl, err := m.Blocklist(c, now)
	must(t, err)
	if len(bl) != 1 || bl[0].Fingerprint != "bb" {
		t.Fatalf("blocklist: %+v", bl)
	}
	// Pruning forgets what expired before the time, revoked or not.
	n, err := m.PruneCertificates(c, now)
	must(t, err)
	if n != 1 {
		t.Fatalf("pruned %d, want 1", n)
	}
	if _, err := m.Certificate(c, "aa"); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("a pruned certificate: %v", err)
	}
}

func TestMeshInvites(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	m := statetest.New(t).Mesh()
	now := time.Now().UTC().Truncate(time.Second)
	host := [16]byte{9}
	inv := rk.MeshInvite{ID: [16]byte{1}, TokenHash: []byte("hash-1"), Kind: "person", Label: "ada's laptop",
		CreatedAt: now, CreatedBy: "user:ada", ExpiresAt: now.Add(24 * time.Hour), Uses: 2, Fingerprint: "f1"}
	must(t, m.PutInvite(c, inv))
	must(t, m.PutInvite(c, rk.MeshInvite{ID: [16]byte{2}, TokenHash: []byte("hash-2"), Kind: "host", Label: "web", Host: &host,
		CreatedAt: now.Add(-2 * time.Hour), CreatedBy: "user:ada", ExpiresAt: now.Add(-time.Hour), Uses: 1, Fingerprint: "f2"}))
	if err := m.PutInvite(c, inv); !errors.Is(err, rk.ErrExists) {
		t.Fatalf("an invite twice: %v", err)
	}
	got, err := m.InviteByToken(c, []byte("hash-1"))
	must(t, err)
	if got.ID != inv.ID || got.Uses != 2 || got.Label != inv.Label || got.Host != nil || !got.ExpiresAt.Equal(inv.ExpiresAt) {
		t.Fatalf("InviteByToken: %+v", got)
	}
	h, err := m.Invite(c, [16]byte{2})
	must(t, err)
	if h.Host == nil || *h.Host != host {
		t.Fatalf("a host invite: %+v", h)
	}
	list, err := m.Invites(c, now)
	must(t, err)
	if len(list) != 1 || list[0].ID != inv.ID {
		t.Fatalf("Invites lists expired ones: %+v", list)
	}
	if _, err := m.UseInvite(c, [16]byte{2}, now); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("using an expired invite: %v", err)
	}
	// Two uses at once take both; a third finds none.
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range 3 {
		wg.Add(1)
		go func(i int) { defer wg.Done(); _, errs[i] = m.UseInvite(c, inv.ID, now) }(i)
	}
	wg.Wait()
	ok, gone := 0, 0
	for _, e := range errs {
		switch {
		case e == nil:
			ok++
		case errors.Is(e, rk.ErrNotFound):
			gone++
		default:
			t.Fatal(e)
		}
	}
	if ok != 2 || gone != 1 {
		t.Fatalf("uses: %d taken, %d refused", ok, gone)
	}
	list, err = m.Invites(c, now)
	must(t, err)
	if len(list) != 0 {
		t.Fatalf("a used-up invite is listed: %+v", list)
	}
	must(t, m.RemoveInvite(c, inv.ID))
	if _, err := m.Invite(c, inv.ID); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("a removed invite: %v", err)
	}
	if err := m.RemoveInvite(c, inv.ID); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("removing twice: %v", err)
	}
}

// awaitJob waits until cond holds for the job, as its changes tell, and
// returns the job as it was then.
func awaitJob(t testing.TB, c context.Context, j rk.Jobs, id [16]byte, what string, cond func(rk.Job) bool) rk.Job {
	t.Helper()
	wctx, cancel := context.WithCancel(c)
	defer cancel()
	changed := j.Changed(wctx, id)
	for {
		cur, err := j.Get(c, id)
		must(t, err)
		if cond(cur) {
			return cur
		}
		select {
		case <-changed:
		case <-c.Done():
			t.Fatalf("not in time: %s (job %+v)", what, cur)
		}
	}
}

func done(j rk.Job) bool { return j.State.Done() }

func TestJobs(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	j := statetest.New(t).Jobs()
	_, err := j.Enqueue(c, rk.NewJob{Kind: "bad kind!"})
	is(t, err, rk.ErrInvalid, "a bad kind")
	_, err = j.Enqueue(c, rk.NewJob{Kind: "x.y", Subject: "nope"})
	is(t, err, rk.ErrInvalid, "a bad subject")
	a, err := j.Enqueue(c, rk.NewJob{Kind: "x.y", Subject: "host://ab", Params: rk.Values{"n": int64(1), "at": time.Unix(5, 0).UTC()}, CreatedBy: "user:a"})
	must(t, err)
	if a.State != rk.JobQueued || a.MaxAttempts != 1 || a.Attempt != 0 || a.ID[6]>>4 != 7 || a.CreatedBy != "user:a" {
		t.Fatalf("enqueued: %+v", a)
	}
	got, err := j.Get(c, a.ID)
	must(t, err)
	if got.Params["n"] != int64(1) || !got.Params["at"].(time.Time).Equal(time.Unix(5, 0)) || got.Subject != "host://ab" {
		t.Fatalf("get: %+v", got)
	}
	_, err = j.Get(c, [16]byte{1})
	is(t, err, rk.ErrNotFound, "a missing job")
	// The same idempotency key gives the first job.
	k1, err := j.Enqueue(c, rk.NewJob{Kind: "x.z", IdempotencyKey: "k"})
	must(t, err)
	k2, err := j.Enqueue(c, rk.NewJob{Kind: "x.z", IdempotencyKey: "k"})
	must(t, err)
	if k1.ID != k2.ID {
		t.Fatal("an idempotency key made a second job")
	}
	// Newest first, in pages.
	var seen [][16]byte
	q := rk.JobQuery{Limit: 1}
	for {
		p, err := j.List(c, q)
		must(t, err)
		for _, x := range p.Jobs {
			seen = append(seen, x.ID)
		}
		if p.Next == "" {
			break
		}
		q.After = p.Next
	}
	if len(seen) != 2 || seen[0] != k1.ID || seen[1] != a.ID {
		t.Fatalf("pages: %x", seen)
	}
	p, err := j.List(c, rk.JobQuery{Subject: "host://ab", CreatedBy: "user:a", States: []rk.JobState{rk.JobQueued}})
	must(t, err)
	if len(p.Jobs) != 1 || p.Jobs[0].ID != a.ID {
		t.Fatalf("by subject: %+v", p)
	}
	// Cancelling a queued job ends it; retrying it makes a new one.
	_, err = j.Retry(c, a.ID, "user:b")
	is(t, err, rk.ErrPrecondition, "retrying a queued job")
	cj, err := j.Cancel(c, a.ID)
	must(t, err)
	if cj.State != rk.JobCancelled || !cj.CancelRequested || cj.FinishedAt == nil {
		t.Fatalf("cancelled: %+v", cj)
	}
	r, err := j.Retry(c, a.ID, "user:b")
	must(t, err)
	if r.ID == a.ID || r.State != rk.JobQueued || r.Kind != "x.y" || r.Params["n"] != int64(1) || r.CreatedBy != "user:b" {
		t.Fatalf("retried: %+v", r)
	}
	items, err := j.Log(c, a.ID, 0, 0)
	must(t, err)
	if len(items) != 0 {
		t.Fatalf("a log before it ran: %+v", items)
	}
	_, err = j.Cancel(c, [16]byte{1})
	is(t, err, rk.ErrNotFound, "cancelling no job")
	_, err = j.Log(c, [16]byte{1}, 0, 0)
	is(t, err, rk.ErrNotFound, "the log of no job")
}

// JobsSteps: a step is an upsert numbered in the order it was first
// reported, refused at a stale fence, cleared by the next attempt, and
// named by the log lines that belong to it.
func TestJobsSteps(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	s := statetest.New(t)
	q := state.Queue(s)
	job, err := q.Insert(c, rk.NewJob{Kind: "x.y", MaxAttempts: 2})
	must(t, err)
	claimed, err := q.Claim(c, []string{"x.y"}, "test", time.Minute)
	must(t, err)
	if claimed == nil {
		t.Fatal("no claim")
	}
	at := time.Now().UTC()
	must(t, q.SetStep(c, job.ID, claimed.Fence, rk.Step{ID: "connect", Name: "Connect", State: rk.StepRunning, StartedAt: &at}))
	must(t, q.SetStep(c, job.ID, claimed.Fence, rk.Step{ID: "play:a", Name: "a", State: rk.StepRunning}))
	// The same id replaces a step; it does not take a new ordinal.
	must(t, q.SetStep(c, job.ID, claimed.Fence, rk.Step{ID: "connect", Name: "Connect", State: rk.StepSucceeded,
		Summary: "done", StartedAt: &at, EndedAt: &at}))
	got, err := q.Get(c, job.ID)
	must(t, err)
	if len(got.Steps) != 2 {
		t.Fatalf("steps: %+v", got.Steps)
	}
	if s := got.Steps[0]; s.ID != "connect" || s.Ordinal != 1 || s.State != rk.StepSucceeded || s.Summary != "done" ||
		s.StartedAt == nil || s.EndedAt == nil {
		t.Fatalf("the replaced step: %+v", s)
	}
	if s := got.Steps[1]; s.ID != "play:a" || s.Ordinal != 2 {
		t.Fatalf("the second step: %+v", s)
	}
	// Bad input is refused as invalid.
	for _, bad := range []rk.Step{
		{Name: "no id", State: rk.StepRunning},
		{ID: "no name", State: rk.StepRunning},
		{ID: "no state", Name: "x"},
		{ID: "bad state", Name: "x", State: "done"},
		{ID: "long summary", Name: "x", State: rk.StepRunning, Summary: strings.Repeat("x", 501)},
	} {
		var fe *rk.FailureError
		if err := q.SetStep(c, job.ID, claimed.Fence, bad); !errors.As(err, &fe) || fe.Failure.Code != 3 ||
			fe.Failure.Reason != "jobs.step_invalid" {
			t.Errorf("%q: %v", bad.ID, err)
		}
	}
	// A log line keeps the step it names.
	must(t, q.Append(c, job.ID, claimed.Fence, []rk.LogLine{{Level: rk.LogInfo, Text: "in connect", Step: "connect"}}))
	items, err := q.Log(c, job.ID, 0, 1000)
	must(t, err)
	if len(items) != 1 || items[0].Step != "connect" {
		t.Fatalf("a log line's step: %+v", items)
	}
	// A stale fence is refused, whether it would add or replace.
	for _, st := range []rk.Step{{ID: "connect", Name: "Connect", State: rk.StepFailed}, {ID: "late", Name: "Late", State: rk.StepRunning}} {
		if err := q.SetStep(c, job.ID, claimed.Fence+1, st); !errors.Is(err, rk.ErrConflict) {
			t.Fatalf("%s at a stale fence: %v", st.ID, err)
		}
	}
	// The next attempt starts with no steps.
	_, err = q.Finish(c, job.ID, claimed.Fence, nil, &rk.Failure{Code: 13, Message: "again"}, 0)
	must(t, err)
	next, err := q.Claim(c, []string{"x.y"}, "test", time.Minute)
	must(t, err)
	if next == nil || next.Job.ID != job.ID || next.Fence == claimed.Fence {
		t.Fatalf("the next claim: %+v", next)
	}
	got, err = q.Get(c, job.ID)
	must(t, err)
	if len(got.Steps) != 0 {
		t.Fatalf("the new attempt's steps: %+v", got.Steps)
	}
}

// work runs the jobs of j's handlers until the test ends.
func work(t testing.TB, c context.Context, j rk.Jobs) (stop func()) {
	t.Helper()
	wctx, cancel := context.WithCancel(c)
	finished := make(chan struct{})
	go func() { defer close(finished); _ = j.Work(wctx) }()
	var once sync.Once
	stop = func() { once.Do(func() { cancel(); <-finished }) }
	t.Cleanup(stop)
	return stop
}

// JobsRun: handlers in the process run jobs, log, retry with backoff, and
// stop when cancelled.
func TestJobsRun(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	j := statetest.New(t).Jobs()
	var tries atomic.Int32
	j.Handle("t.flaky", rk.JobHandlerFunc(func(ctx context.Context, r rk.JobRun) (rk.Value, error) {
		must(t, r.Log(ctx, rk.LogLine{Text: fmt.Sprintf("try %d", r.Job().Attempt), Fields: rk.Values{"a": int64(r.Job().Attempt)}}))
		must(t, r.Progress(ctx, rk.Progress{Done: 1, Total: 2, Note: "half"}))
		if tries.Add(1) < 2 {
			return nil, errors.New("not yet")
		}
		return rk.Values{"ok": true}, nil
	}), rk.HandlerOptions{MaxAttempts: 3})
	j.Handle("t.bad", rk.JobHandlerFunc(func(ctx context.Context, r rk.JobRun) (rk.Value, error) {
		return nil, fmt.Errorf("never: %w", rk.ErrInvalid)
	}), rk.HandlerOptions{MaxAttempts: 3})
	started := make(chan struct{})
	j.Handle("t.slow", rk.JobHandlerFunc(func(ctx context.Context, r rk.JobRun) (rk.Value, error) {
		close(started)
		<-ctx.Done()
		return "late", nil
	}), rk.HandlerOptions{})
	if !j.Handles("t.slow") || j.Handles("t.none") {
		t.Fatal("Handles")
	}
	work(t, c, j)

	flaky, err := j.Enqueue(c, rk.NewJob{Kind: "t.flaky"})
	must(t, err)
	if flaky.MaxAttempts != 3 {
		t.Fatalf("the handler's attempts: %d", flaky.MaxAttempts)
	}
	changed := j.Changed(c, flaky.ID)
	end := awaitJob(t, c, j, flaky.ID, "the flaky job succeeds on its second attempt", done)
	if !signalled(changed) {
		t.Fatal("no change was told")
	}
	if end.State != rk.JobSucceeded || end.Attempt != 2 || end.Result.(map[string]any)["ok"] != true || end.Failure != nil ||
		end.LogSize != 2 || end.Progress == nil || end.Progress.Note != "half" || end.FinishedAt == nil {
		t.Fatalf("flaky: %+v", end)
	}
	items, err := j.Log(c, flaky.ID, 1, 0)
	must(t, err)
	if len(items) != 1 || items[0].Seq != 2 || items[0].Text != "try 2" || items[0].Attempt != 2 || items[0].Level != rk.LogInfo ||
		items[0].Fields["a"] != int64(2) || items[0].At.IsZero() {
		t.Fatalf("log after 1: %+v", items)
	}

	bad, err := j.Enqueue(c, rk.NewJob{Kind: "t.bad"})
	must(t, err)
	end = awaitJob(t, c, j, bad.ID, "the bad job fails at once", done)
	if end.State != rk.JobFailed || end.Attempt != 1 || end.Failure == nil || end.Failure.Code != 3 {
		t.Fatalf("a permanent error is not tried again: %+v", end)
	}

	slow, err := j.Enqueue(c, rk.NewJob{Kind: "t.slow"})
	must(t, err)
	<-started
	if cur, _ := j.Get(c, slow.ID); cur.State != rk.JobRunning || cur.StartedAt == nil {
		t.Fatalf("running: %+v", cur)
	}
	_, err = j.Cancel(c, slow.ID)
	must(t, err)
	end = awaitJob(t, c, j, slow.ID, "the slow job ends cancelled", done)
	if end.State != rk.JobCancelled || end.Result != nil {
		t.Fatalf("cancelled: %+v", end)
	}
}

// JobsRecover: an attempt a stopped server left running is queued again,
// or failed for a kind that runs once, by the server that opens the file next.
func TestJobsRecover(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	path := t.TempDir() + "/rookery.db"
	a := statetest.NewAt(t, path)
	started := make(chan string, 2)
	block := func(kind string) rk.JobHandler {
		return rk.JobHandlerFunc(func(ctx context.Context, r rk.JobRun) (rk.Value, error) {
			started <- kind
			<-ctx.Done()
			return nil, ctx.Err()
		})
	}
	a.Jobs().Handle("t.again", block("again"), rk.HandlerOptions{MaxAttempts: 2})
	a.Jobs().Handle("t.once", block("once"), rk.HandlerOptions{Once: true})
	again, err := a.Jobs().Enqueue(c, rk.NewJob{Kind: "t.again"})
	must(t, err)
	once, err := a.Jobs().Enqueue(c, rk.NewJob{Kind: "t.once"})
	must(t, err)
	stop := work(t, c, a.Jobs())
	<-started
	<-started
	stop() // the server stops: its attempts stay running
	if x, _ := a.Jobs().Get(c, again.ID); x.State != rk.JobRunning {
		t.Fatalf("a stopped server ended its attempt: %+v", x)
	}
	a.Close()

	b := statetest.NewAt(t, path)
	for _, id := range [][16]byte{again.ID, once.ID} {
		if x, err := b.Jobs().Get(c, id); err != nil || x.State != rk.JobRunning {
			t.Fatalf("after a restart: %+v %v", x, err)
		}
	}
	ran := make(chan struct{}, 1)
	b.Jobs().Handle("t.again", rk.JobHandlerFunc(func(ctx context.Context, r rk.JobRun) (rk.Value, error) {
		ran <- struct{}{}
		return "done", nil
	}), rk.HandlerOptions{MaxAttempts: 2})
	b.Jobs().Handle("t.once", block("once"), rk.HandlerOptions{Once: true})
	work(t, c, b.Jobs())
	x := awaitJob(t, c, b.Jobs(), again.ID, "the new server recovers the retryable job", done)
	y := awaitJob(t, c, b.Jobs(), once.ID, "the new server fails the once job", done)
	<-ran
	if x.State != rk.JobSucceeded || x.Attempt != 2 {
		t.Fatalf("a recovered job: %+v", x)
	}
	if y.State != rk.JobFailed || y.Failure == nil || y.Failure.Reason != "job.interrupted" {
		t.Fatalf("an interrupted once job: %+v", y)
	}
}

// Waiting: a job of a kind nobody handles waits, also once its handler is
// gone, and FailQueued fails the queued jobs of a kind prefix only.
func TestJobsWaiting(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	j := statetest.New(t).Jobs()
	j.Handle("t.waiting.run", rk.JobHandlerFunc(func(context.Context, rk.JobRun) (rk.Value, error) { return nil, nil }), rk.HandlerOptions{})
	j.Unhandle("t.waiting.run")
	if j.Handles("t.waiting.run") {
		t.Fatal("a kind is still handled after Unhandle")
	}
	a, err := j.Enqueue(c, rk.NewJob{Kind: "t.waiting.run"})
	must(t, err)
	b, err := j.Enqueue(c, rk.NewJob{Kind: "t.waiting.other"})
	must(t, err)
	keep, err := j.Enqueue(c, rk.NewJob{Kind: "t.waitingkeep"})
	must(t, err)
	_, err = j.FailQueued(c, "", rk.Failure{Code: 9, Message: "x"})
	is(t, err, rk.ErrInvalid, "an empty prefix")
	n, err := j.FailQueued(c, "t.waiting.", rk.Failure{Code: 9, Message: "the plugin was uninstalled", Reason: "plugin.uninstalled"})
	must(t, err)
	if n != 2 {
		t.Fatalf("failed %d jobs, want 2", n)
	}
	for _, id := range [][16]byte{a.ID, b.ID} {
		x, err := j.Get(c, id)
		must(t, err)
		if x.State != rk.JobFailed || x.Failure == nil || x.Failure.Reason != "plugin.uninstalled" || x.FinishedAt == nil {
			t.Fatalf("a failed waiting job: %+v", x)
		}
	}
	if x, _ := j.Get(c, keep.ID); x.State != rk.JobQueued {
		t.Fatalf("a job of another kind: %+v", x)
	}
}

func gkey(key string) rk.StorageKey {
	return rk.StorageKey{Namespace: "ns", Scope: rk.StorageGlobal, Key: key}
}

func TestStorage(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	s := statetest.New(t).Storage()
	k := gkey("a/1")
	if e, err := s.Get(c, k); err != nil || e != nil {
		t.Fatalf("missing: %+v %v", e, err)
	}
	// Rookery keeps global values alone.
	for _, bad := range []rk.StorageKey{
		{Namespace: "ns", Scope: rk.StorageUser, Owner: "user:ada", Key: "x"},
		{Namespace: "ns", Scope: rk.StorageSpace, Owner: "ab", Key: "x"},
		{Namespace: "ns", Scope: "", Key: "x"},
		{Namespace: "ns", Scope: rk.StorageGlobal, Owner: "user:ada", Key: "x"},
		{Namespace: "", Scope: rk.StorageGlobal, Key: "x"},
		{Namespace: "ns", Scope: rk.StorageGlobal, Key: ""},
	} {
		_, err := s.Get(c, bad)
		is(t, err, rk.ErrInvalid, fmt.Sprintf("Get %+v", bad))
		_, err = s.Set(c, bad, "v", nil)
		is(t, err, rk.ErrInvalid, fmt.Sprintf("Set %+v", bad))
		_, err = s.Delete(c, bad, nil)
		is(t, err, rk.ErrInvalid, fmt.Sprintf("Delete %+v", bad))
	}
	_, _, err := s.List(c, rk.StorageList{Namespace: "ns", Scope: rk.StorageUser, Owner: "user:ada"})
	is(t, err, rk.ErrInvalid, "listing another scope")
	one := uint64(1)
	zero := uint64(0)
	_, err = s.Set(c, k, "x", &one)
	is(t, err, rk.ErrConflict, "a revision for a new key")
	r, err := s.Set(c, k, rk.Values{"v": int64(1)}, &zero)
	must(t, err)
	if r != 1 {
		t.Fatalf("revision %d", r)
	}
	_, err = s.Set(c, k, "x", &zero)
	is(t, err, rk.ErrConflict, "revision 0 for an existing key")
	r, err = s.Set(c, k, rk.Values{"v": int64(2)}, nil)
	must(t, err)
	if r != 2 {
		t.Fatalf("revision %d", r)
	}
	r, err = s.Set(c, k, rk.Values{"v": int64(3)}, &r)
	must(t, err)
	if r != 3 {
		t.Fatalf("revision %d after a conditional set", r)
	}
	e, err := s.Get(c, k)
	must(t, err)
	if e == nil || e.Revision != 3 || e.Value.(map[string]any)["v"] != int64(3) || e.UpdatedAt.IsZero() {
		t.Fatalf("entry: %+v", e)
	}
	other := k
	other.Namespace = "other"
	if e, _ := s.Get(c, other); e != nil {
		t.Fatal("another namespace's value is the same")
	}
	for _, key := range []string{"a/2", "a/3", "b/1"} {
		_, err := s.Set(c, gkey(key), key, nil)
		must(t, err)
	}
	var keys []string
	l := rk.StorageList{Namespace: "ns", Scope: rk.StorageGlobal, Prefix: "a/", Limit: 2}
	for {
		es, next, err := s.List(c, l)
		must(t, err)
		for _, e := range es {
			keys = append(keys, e.Key)
		}
		if next == "" {
			break
		}
		l.After = next
	}
	if fmt.Sprint(keys) != "[a/1 a/2 a/3]" {
		t.Fatalf("list: %v", keys)
	}
	_, err = s.Delete(c, k, &one)
	is(t, err, rk.ErrConflict, "deleting at an old revision")
	ok, err := s.Delete(c, k, nil)
	must(t, err)
	if !ok {
		t.Fatal("delete found nothing")
	}
	if ok, _ := s.Delete(c, k, nil); ok {
		t.Fatal("deleting twice")
	}
	if ok, err := s.Delete(c, k, &zero); ok || err != nil {
		t.Fatalf("deleting a missing key at revision 0: %v %v", ok, err)
	}
	_, err = s.Delete(c, k, &one)
	is(t, err, rk.ErrConflict, "deleting a missing key at a revision")
	if _, err := s.Set(c, gkey("nil"), nil, nil); err != nil {
		t.Fatal(err)
	}
	_, err = s.Set(c, gkey("big"), string(make([]byte, 1<<20)), nil)
	is(t, err, rk.ErrInvalid, "a value over 1 MiB")
}

// A stored value comes back with its types: whole numbers stay integers,
// bytes, times and UUIDs stay themselves, however deep.
func TestStorageValues(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	s := statetest.New(t).Storage()
	k := gkey("v")
	at := time.Date(2026, 1, 2, 3, 4, 5, 6000000, time.UTC)
	v := rk.Values{"int": int64(3), "float": 2.5, "whole": 4.0, "text": "x", "bytes": []byte{0, 1}, "at": at,
		"id": rk.UUID{1}, "none": nil, "list": []any{int64(1), "a", rk.Values{"deep": int64(-2)}}, "map": rk.Values{"$x": true}}
	_, err := s.Set(c, k, v, nil)
	must(t, err)
	e, err := s.Get(c, k)
	must(t, err)
	got, _ := e.Value.(map[string]any)
	if got["int"] != int64(3) || got["float"] != 2.5 || got["whole"] != 4.0 || got["text"] != "x" || got["id"] != (rk.UUID{1}) || got["none"] != nil {
		t.Fatalf("scalars: %#v", got)
	}
	if b, _ := got["bytes"].([]byte); !bytes.Equal(b, []byte{0, 1}) {
		t.Fatalf("bytes: %#v", got["bytes"])
	}
	if tm, _ := got["at"].(time.Time); !tm.Equal(at) {
		t.Fatalf("time: %#v", got["at"])
	}
	l, _ := got["list"].([]any)
	if len(l) != 3 || l[0] != int64(1) || l[2].(map[string]any)["deep"] != int64(-2) {
		t.Fatalf("list: %#v", got["list"])
	}
	if m, _ := got["map"].(map[string]any); m["$x"] != true {
		t.Fatalf("map: %#v", got["map"])
	}
}

func TestSecrets(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	s := statetest.New(t).Secrets()
	g := rk.SecretKey{Namespace: "notes", Name: "token"}
	ada := rk.SecretKey{Namespace: "notes", Name: "token", Owner: "user:ada"}
	_, err := s.Get(c, g)
	is(t, err, rk.ErrNotFound, "a missing secret")
	must(t, s.Set(c, g, []byte("global-1"), "plugin:notes"))
	must(t, s.Set(c, ada, []byte("ada-1"), "user:ada"))
	must(t, s.Set(c, g, []byte("global-2"), "plugin:notes"))
	must(t, s.Set(c, rk.SecretKey{Namespace: "rookery", Name: "token"}, []byte("other"), "node:rookery"))
	for k, want := range map[rk.SecretKey]string{g: "global-2", ada: "ada-1"} {
		if v, err := s.Get(c, k); err != nil || string(v) != want {
			t.Fatalf("%+v: %q %v", k, v, err)
		}
	}
	list, err := s.List(c, rk.SecretQuery{Namespace: "notes", Owners: []string{"", "user:bo"}})
	must(t, err)
	if len(list) != 1 || !list[0].Key.Global() || list[0].UpdatedBy != "plugin:notes" || list[0].UpdatedAt.IsZero() {
		t.Fatalf("list: %+v", list)
	}
	if all, _ := s.List(c, rk.SecretQuery{}); len(all) != 3 || all[0].Key != g || all[1].Key != ada || all[2].Key.Namespace != "rookery" {
		t.Fatalf("list all: %+v", all)
	}
	if none, _ := s.List(c, rk.SecretQuery{Owners: []string{}}); len(none) != 0 {
		t.Fatalf("no owners: %+v", none)
	}
	must(t, s.Rename(c, ada, "token2", "user:ada"))
	ada2 := rk.SecretKey{Namespace: "notes", Name: "token2", Owner: "user:ada"}
	if v, err := s.Get(c, ada2); err != nil || string(v) != "ada-1" {
		t.Fatalf("after a rename: %q %v", v, err)
	}
	is(t, s.Rename(c, ada, "x", "user:ada"), rk.ErrNotFound, "renaming a missing one")
	must(t, s.Set(c, ada, []byte("again"), "user:ada"))
	is(t, s.Rename(c, ada, "token2", "user:ada"), rk.ErrExists, "renaming onto another")
	is(t, s.Set(c, g, make([]byte, rk.MaxSecret+1), "x"), rk.ErrInvalid, "too big")
	must(t, s.Set(c, g, make([]byte, rk.MaxSecret), "x"))
	is(t, s.Set(c, rk.SecretKey{Namespace: "notes", Name: "a\nb"}, nil, "x"), rk.ErrInvalid, "a bad name")
	is(t, s.Set(c, rk.SecretKey{Name: "x"}, nil, "x"), rk.ErrInvalid, "no namespace")
	if ok, err := s.Delete(c, g); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, _ := s.Delete(c, g); ok {
		t.Fatal("deleting twice")
	}
	_, err = s.Get(c, g)
	is(t, err, rk.ErrNotFound, "after delete")
}

// Access without parents: a principal's level on a resource is manage for
// its owner, and else the highest of the grants to it and to everyone
// signed in; the caller asks for the principal's groups itself.
func TestAccess(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	a := statetest.New(t).Access()
	_, err := a.Grant(c, rk.ResourceGrant{Resource: "host", Principal: "user:ada", Level: rk.LevelUse})
	is(t, err, rk.ErrInvalid, "a bad resource")
	_, err = a.Grant(c, rk.ResourceGrant{Resource: "host://h1", Principal: "ada", Level: rk.LevelUse})
	is(t, err, rk.ErrInvalid, "a bad principal")
	_, err = a.Grant(c, rk.ResourceGrant{Resource: "host://h1", Principal: "user:ada", Level: rk.LevelNone})
	is(t, err, rk.ErrInvalid, "no level")
	_, err = a.Grant(c, rk.ResourceGrant{Resource: "host://h1", Principal: "user:ada", Level: rk.LevelManage + 1})
	is(t, err, rk.ErrInvalid, "a level above manage")
	g, err := a.Grant(c, rk.ResourceGrant{Resource: "host://h1", Principal: "user:ada", Level: rk.LevelUse, CreatedBy: "user:root"})
	must(t, err)
	if g.CreatedAt.IsZero() || g.CreatedBy != "user:root" {
		t.Fatalf("grant: %+v", g)
	}
	_, err = a.Grant(c, rk.ResourceGrant{Resource: "host://h1", Principal: "*", Level: rk.LevelView})
	must(t, err)
	_, err = a.Grant(c, rk.ResourceGrant{Resource: "host://h1", Principal: "group:ops", Level: rk.LevelManage})
	must(t, err)
	// Resources are not inside one another.
	is(t, a.SetParent(c, "host://h1", "space://s"), rk.ErrInvalid, "a parent")
	is(t, a.SetParent(c, "host://h1", ""), rk.ErrInvalid, "no parent")
	level := func(p, r string) rk.Level {
		l, err := a.Level(c, p, r)
		must(t, err)
		return l
	}
	if level("user:ada", "host://h1") != rk.LevelUse || level("user:bob", "host://h1") != rk.LevelView ||
		level("node:rookery", "x://y") != rk.LevelManage || level("user:ada", "host://h2") != rk.LevelNone ||
		level("node:web", "host://h1") != rk.LevelView {
		t.Fatal("levels")
	}
	// Only the grant to the principal itself counts for a group, which the
	// caller asks about, and not the one to everyone.
	if level("group:ops", "host://h1") != rk.LevelManage || level("group:dev", "host://h1") != rk.LevelNone {
		t.Fatal("a group's level")
	}
	must(t, a.SetOwner(c, "host://h2", "user:bob"))
	if level("user:bob", "host://h2") != rk.LevelManage || level("user:ada", "host://h2") != rk.LevelNone {
		t.Fatal("the owner manages")
	}
	got, err := a.Filter(c, "user:ada", []string{"host://h2", "host://h1", "host://h3"}, rk.LevelUse)
	must(t, err)
	if fmt.Sprint(got) != "[host://h1]" {
		t.Fatalf("filter: %v", got)
	}
	got, err = a.Filter(c, "node:rookery", []string{"host://h2", "host://h9"}, rk.LevelManage)
	must(t, err)
	if len(got) != 2 {
		t.Fatalf("filter for Rookery: %v", got)
	}
	_, err = a.Filter(c, "user:ada", make([]string, 1001), rk.LevelUse)
	is(t, err, rk.ErrInvalid, "too many resources")
	gs, err := a.Grants(c, "host://h1")
	must(t, err)
	if len(gs.Grants) != 3 || gs.Grants[0].Principal != "group:ops" || gs.Grants[1].Principal != "user:ada" || gs.Grants[2].Principal != "*" ||
		gs.Inherited == nil || len(gs.Inherited) != 0 {
		t.Fatalf("grants: %+v", gs)
	}
	if gs, _ := a.Grants(c, "host://h2"); gs.Owner != "user:bob" || len(gs.Grants) != 0 || gs.Grants == nil {
		t.Fatalf("owner: %+v", gs)
	}
	// A plugin is granted like a person, but isn't everyone signed in.
	for _, bad := range []string{"plugin:", "plugin:Lint", "plugin:rookery"} {
		_, err = a.Grant(c, rk.ResourceGrant{Resource: "host://h1", Principal: bad, Level: rk.LevelUse})
		is(t, err, rk.ErrInvalid, bad)
	}
	if level("plugin:lint", "host://h1") != rk.LevelNone {
		t.Fatal("a plugin holds the grant of everyone signed in")
	}
	_, err = a.Grant(c, rk.ResourceGrant{Resource: "host://h1", Principal: "plugin:lint", Level: rk.LevelUse, CreatedBy: "user:root"})
	must(t, err)
	if level("plugin:lint", "host://h1") != rk.LevelUse {
		t.Fatal("a plugin's grant is not its own")
	}
	_, err = a.Grant(c, rk.ResourceGrant{Resource: "host://h1", Principal: "peer:hub-b/user:eve", Level: rk.LevelView})
	must(t, err)
	if level("peer:hub-b/user:eve", "host://h1") != rk.LevelView {
		t.Fatal("a guest's grant")
	}
	must(t, a.Revoke(c, "host://h1", "plugin:lint"))
	if level("plugin:lint", "host://h1") != rk.LevelNone {
		t.Fatal("a revoked plugin keeps its level")
	}
	must(t, a.Revoke(c, "host://h1", "*"))
	is(t, a.Revoke(c, "host://h1", "*"), rk.ErrNotFound, "revoking twice")
	if level("user:bob", "host://h1") != rk.LevelNone {
		t.Fatal("a revoked grant to everyone stays")
	}
	must(t, a.SetOwner(c, "host://h2", ""))
	if level("user:bob", "host://h2") != rk.LevelNone {
		t.Fatal("a cleared owner manages")
	}
	must(t, a.SetOwner(c, "host://h2", "user:bob"))
	must(t, a.Forget(c, "host://h2"))
	if level("user:bob", "host://h2") != rk.LevelNone {
		t.Fatal("a forgotten resource keeps its owner")
	}
	must(t, a.Forget(c, "host://h1"))
	if gs, _ := a.Grants(c, "host://h1"); len(gs.Grants) != 0 {
		t.Fatalf("a forgotten resource keeps its grants: %+v", gs)
	}
}

func TestAudit(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	a := statetest.New(t).Audit()
	_, err := a.Record(c, rk.AuditEntry{Action: "x"})
	is(t, err, rk.ErrInvalid, "no actor")
	changed := a.Changed(c)
	if h, err := a.Head(c); err != nil || h != 0 {
		t.Fatalf("head of an empty record: %d %v", h, err)
	}
	var seqs []uint64
	for i, act := range []string{"hosts.add", "hosts.remove", "jobs.cancel"} {
		e := rk.AuditEntry{Actor: "user:ada", Action: act, Subject: fmt.Sprintf("host://%d", i), Details: rk.Values{"i": int64(i)}}
		if i == 1 {
			e.Outcome = &rk.Failure{Code: 7, Message: "no"}
			e.Via = "node:rookery"
		}
		s, err := a.Record(c, e)
		must(t, err)
		seqs = append(seqs, s)
	}
	if !signalled(changed) {
		t.Fatal("recording tells no one")
	}
	if seqs[1] <= seqs[0] || seqs[2] <= seqs[1] {
		t.Fatalf("seqs %v", seqs)
	}
	h, err := a.Head(c)
	must(t, err)
	if h != seqs[2] {
		t.Fatalf("head %d", h)
	}
	p, err := a.List(c, rk.AuditQuery{Actions: []string{"hosts.*"}, Limit: 1})
	must(t, err)
	if len(p.Entries) != 1 || p.Entries[0].Action != "hosts.remove" || p.Next == "" || p.Entries[0].Via != "node:rookery" || p.Entries[0].Outcome == nil ||
		p.Entries[0].At.IsZero() {
		t.Fatalf("page: %+v", p)
	}
	p, _ = a.List(c, rk.AuditQuery{Actions: []string{"hosts.*"}, After: p.Next})
	if len(p.Entries) != 1 || p.Entries[0].Action != "hosts.add" || p.Entries[0].Details["i"] != int64(0) || p.Next != "" {
		t.Fatalf("second page: %+v", p)
	}
	if p, _ := a.List(c, rk.AuditQuery{FailedOnly: true}); len(p.Entries) != 1 {
		t.Fatalf("failed: %+v", p)
	}
	if p, _ := a.List(c, rk.AuditQuery{Subject: "host://2"}); len(p.Entries) != 1 || p.Entries[0].Action != "jobs.cancel" {
		t.Fatalf("by subject: %+v", p)
	}
	if p, _ := a.List(c, rk.AuditQuery{Actions: []string{"jobs.cancel", "hosts.add"}}); len(p.Entries) != 2 {
		t.Fatalf("by names: %+v", p)
	}
	if p, _ := a.List(c, rk.AuditQuery{Actor: "user:eve"}); p.Entries == nil || len(p.Entries) != 0 {
		t.Fatalf("by another actor: %+v", p)
	}
	s, err := a.Since(c, seqs[0], nil, 0)
	must(t, err)
	if len(s) != 2 || s[0].Seq != seqs[1] {
		t.Fatalf("since: %+v", s)
	}
	s, err = a.Since(c, 0, []string{"jobs.*"}, 1)
	must(t, err)
	if len(s) != 1 || s[0].Action != "jobs.cancel" {
		t.Fatalf("since by action: %+v", s)
	}
}
