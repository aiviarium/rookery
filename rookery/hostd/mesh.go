//go:build linux

package hostd

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/meshclient"
)

// The mesh files a configuration changes, kept to revert to.
var meshFiles = []string{nebcfg.FileName, meshclient.CAFile, meshclient.BlocklistFile}

type pendingConfig struct {
	revision uint64
	revertAt time.Time
	backup   map[string][]byte // nil: the file was not there
	timer    *time.Timer
	// reached is set once a new connection to the hub succeeded over
	// the new configuration; Mesh.confirm waits for it.
	reached bool
}

// meshState is the host's mesh configuration and its renewal.
type meshState struct {
	d        *Daemon
	mu       sync.Mutex
	revision uint64
	pending  *pendingConfig
	// ctx ends with the daemon; probes stop with it.
	ctx context.Context
	// control is set on the server itself (`rookery server install
	// --nest`): the mesh profile is the control host's, which the install
	// keeps. rookeryd then leaves Nebula alone: it renews nothing and takes
	// a pushed configuration by its revision only.
	control bool
}

const meshRevisionFile = "mesh-revision"

func newMeshState(d *Daemon) *meshState {
	m := &meshState{d: d, control: ControlHost(d.layout.Mesh)}
	if b, err := os.ReadFile(filepath.Join(d.layout.State, meshRevisionFile)); err == nil {
		_, _ = fmt.Sscan(string(b), &m.revision)
	}
	return m
}

func (m *meshState) dir() string { return m.d.layout.Mesh }

// ControlHost reports whether the mesh directory is the server's own: its
// profile is the control host's, the lighthouse, which the install
// writes and renews.
func ControlHost(dir string) bool {
	if dir == "" {
		return false
	}
	p, err := nebcfg.Load(filepath.Join(dir, nebcfg.FileName))
	return err == nil && p.Role == nebcfg.RoleControl
}

func (m *meshState) cert() (certInfo, error) {
	b, err := os.ReadFile(filepath.Join(m.dir(), meshclient.CertFile))
	if err != nil {
		return certInfo{}, fmt.Errorf("%w: this host has no mesh certificate: %v", errPrecondition, err)
	}
	c, err := pki.ParseCertificate(b)
	if err != nil {
		return certInfo{}, err
	}
	ci := certInfo{fingerprint: pki.Fingerprint(c), groups: c.Groups(), notBefore: c.NotBefore(), notAfter: c.NotAfter()}
	if ns := c.Networks(); len(ns) > 0 {
		ci.address = ns[0].Addr().String()
		ci.network = ns[0].Masked()
	}
	return ci, nil
}

type certInfo struct {
	address             string
	network             netip.Prefix
	fingerprint         string
	groups              []string
	notBefore, notAfter time.Time
}

func (d *Daemon) meshStatus(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	m := d.mesh
	ci, err := m.cert()
	if err != nil {
		return nil, err
	}
	fp, _ := hex.DecodeString(ci.fingerprint)
	cas := []any{}
	if b, err := os.ReadFile(filepath.Join(m.dir(), meshclient.CAFile)); err == nil {
		if cs, err := pki.ParseBundle(b); err == nil {
			for _, c := range cs {
				f, _ := hex.DecodeString(pki.Fingerprint(c))
				cas = append(cas, f)
			}
		}
	}
	blocked := 0
	if b, err := os.ReadFile(filepath.Join(m.dir(), meshclient.BlocklistFile)); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
				blocked++
			}
		}
	}
	groups := []any{}
	for _, g := range ci.groups {
		groups = append(groups, g)
	}
	m.mu.Lock()
	f := map[string]any{"address": ci.address, "groups": groups, "fingerprint": fp, "expiresAt": ci.notAfter.UTC(), "caFingerprints": cas,
		"revision": m.revision, "blocklistSize": uint64(blocked)}
	if p := m.pending; p != nil {
		f["pending"] = d.t.MustStruct("PendingConfig", map[string]any{"revision": p.revision, "revertAt": p.revertAt.UTC()})
	}
	m.mu.Unlock()
	return d.t.MustStruct("MeshStatus", f), nil
}

func (m *meshState) snapshot() map[string][]byte {
	out := map[string][]byte{}
	for _, n := range meshFiles {
		if b, err := os.ReadFile(filepath.Join(m.dir(), n)); err == nil {
			out[n] = b
		} else {
			out[n] = nil
		}
	}
	return out
}

func (m *meshState) restore(files map[string][]byte) {
	for n, b := range files {
		p := filepath.Join(m.dir(), n)
		if b == nil {
			_ = os.Remove(p)
			continue
		}
		mode := os.FileMode(0o644)
		_ = config.WriteFile(p, b, mode)
	}
}

func (m *meshState) saveRevision() {
	_ = writeAtomic(filepath.Join(m.d.layout.State, meshRevisionFile), []byte(fmt.Sprint(m.revision)), 0o600)
}

func (d *Daemon) meshConfigure(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "MeshConfig")
	if err != nil {
		return nil, err
	}
	m := d.mesh
	rev := sval.Uint(f, "revision")
	var cas [][]byte
	for _, x := range sval.List(f, "caCertificates") {
		b, _ := x.([]byte)
		if _, err := pki.ParseBundle(b); err != nil {
			return nil, d.t.Invalid([]string{"caCertificates"}, "a CA is not a Nebula certificate: "+err.Error())
		}
		cas = append(cas, b)
	}
	if len(cas) == 0 {
		return nil, d.t.Invalid([]string{"caCertificates"}, "a mesh trusts at least one CA")
	}
	var block []string
	for _, x := range sval.List(f, "blocklist") {
		b, _ := x.([]byte)
		block = append(block, hex.EncodeToString(b))
	}
	var lhs []nebcfg.Lighthouse
	for _, x := range sval.List(f, "lighthouses") {
		lf, err := d.t.Fields("Lighthouse", x)
		if err != nil {
			return nil, err
		}
		l := nebcfg.Lighthouse{Overlay: sval.String(lf, "overlay")}
		for _, p := range sval.List(lf, "public") {
			s, _ := p.(string)
			l.Public = append(l.Public, s)
		}
		lhs = append(lhs, l)
	}
	in := []nebcfg.Rule{{Port: "any", Proto: "icmp"}}
	for _, x := range sval.List(f, "firewall") {
		rf, err := d.t.Fields("FirewallRule", x)
		if err != nil {
			return nil, err
		}
		proto := "any"
		if p, ok := rf["protocol"]; ok && p != nil {
			proto = d.t.EnumName(p)
		}
		r := nebcfg.Rule{Port: sval.String(rf, "port"), Proto: proto}
		for _, g := range sval.List(rf, "groups") {
			s, _ := g.(string)
			r.Groups = append(r.Groups, s)
		}
		if len(r.Groups) == 0 {
			continue // no one may reach it
		}
		in = append(in, r)
	}
	mtu := int(sval.Uint(f, "mtu"))
	if mtu != 0 && mtu < 1280 {
		return nil, d.t.Invalid([]string{"mtu"}, "the MTU is at least 1280")
	}
	within := time.Duration(sval.Uint(f, "confirmWithinMs")) * time.Millisecond

	m.mu.Lock()
	defer m.mu.Unlock()
	if rev < m.revision || (m.pending != nil && rev < m.pending.revision) {
		return nil, fmt.Errorf("%w: revision %d is older than %d", errAborted, rev, max(m.revision, m.pendingRevision()))
	}
	if rev == m.revision && m.pending == nil {
		return nil, nil
	}
	if m.control {
		// The server's Nebula has its configuration from the install,
		// and the CAs and blocklist from rookery serve itself.
		m.revision = rev
		m.saveRevision()
		return nil, nil
	}
	ppath := filepath.Join(m.dir(), nebcfg.FileName)
	p, err := nebcfg.Load(ppath)
	if err != nil {
		return nil, fmt.Errorf("%w: this host's mesh profile: %v", errPrecondition, err)
	}
	backup := m.snapshot()
	if m.pending != nil {
		// Revert to what was confirmed, not to the pending change.
		backup = m.pending.backup
		m.pending.timer.Stop()
		m.pending = nil
	}
	p.Lighthouses = lhs
	if mtu != 0 {
		p.MTU = mtu
	}
	if names := sval.StringMap(f["names"]); len(names) > 0 {
		p.Names = names
	}
	p.Firewall.Inbound = in
	// A host that joined before relays reaches the edge's port 80 too.
	if !slices.ContainsFunc(p.Firewall.Outbound, func(r nebcfg.Rule) bool { return slices.Equal(r.Groups, nebcfg.EdgeRelayOut.Groups) && r.Port == "80" }) {
		p.Firewall.Outbound = append(p.Firewall.Outbound, nebcfg.EdgeRelayOut)
	}
	p.Blocklist = meshclient.BlocklistFile
	if err := config.WriteFile(filepath.Join(m.dir(), meshclient.CAFile), bytes.Join(cas, nil), 0o644); err != nil {
		return nil, err
	}
	if err := config.WriteFile(filepath.Join(m.dir(), meshclient.BlocklistFile), nebcfg.FormatBlocklist(block), 0o644); err != nil {
		return nil, err
	}
	if err := config.Write(ppath, p, 0o644); err != nil {
		m.restore(backup)
		return nil, err
	}
	if within <= 0 {
		m.revision = rev
		m.saveRevision()
		return nil, nil
	}
	pc := &pendingConfig{revision: rev, revertAt: time.Now().Add(within), backup: backup}
	pc.timer = time.AfterFunc(within, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.pending == pc {
			m.d.log.Warn("the mesh configuration was not confirmed; reverting", "revision", rev)
			m.restore(pc.backup)
			m.pending = nil
		}
	})
	m.pending = pc
	go m.probe(pc)
	return nil, nil
}

// probe dials the hub afresh, through Nebula as it is after the change,
// until a dial succeeds or the change is no longer pending. The hub
// session stays as it is: calls running over it, such as an apply's
// stream, go on.
func (m *meshState) probe(pc *pendingConfig) {
	after := m.d.o.ProbeAfter
	if after == 0 {
		after = 3 * time.Second
	}
	m.mu.Lock()
	dctx := m.ctx
	m.mu.Unlock()
	if dctx == nil {
		dctx = context.Background()
	}
	wait := after
	for {
		select {
		case <-time.After(wait):
		case <-dctx.Done():
			return
		}
		wait = time.Second
		m.mu.Lock()
		live := m.pending == pc
		m.mu.Unlock()
		if !live || time.Now().After(pc.revertAt) {
			return
		}
		ctx, cancel := context.WithTimeout(dctx, min(DialTimeout, time.Until(pc.revertAt)))
		conn, err := m.d.dialHub(ctx)
		cancel()
		if err != nil {
			m.d.log.Info("the hub is not reachable over the new mesh configuration yet", "revision", pc.revision, "err", err)
			continue
		}
		_ = conn.Close(status.OK, "mesh probe")
		m.mu.Lock()
		if m.pending == pc {
			pc.reached = true
		}
		m.mu.Unlock()
		m.d.log.Info("reached the hub over the new mesh configuration", "revision", pc.revision)
		return
	}
}

func (m *meshState) pendingRevision() uint64 {
	if m.pending == nil {
		return 0
	}
	return m.pending.revision
}

func (d *Daemon) meshConfirm(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	rev, _ := in.(uint64)
	m := d.mesh
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending == nil || m.pending.revision != rev {
		if m.pending == nil && rev == m.revision {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: no mesh configuration %d waits for confirmation", errNotFound, rev)
	}
	if !m.pending.reached {
		return nil, fmt.Errorf("%w: mesh configuration %d has not reached the hub yet", errUnavailable, rev)
	}
	m.pending.timer.Stop()
	m.pending = nil
	m.revision = rev
	m.saveRevision()
	return nil, nil
}

func (d *Daemon) meshRenew(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	if d.mesh.control {
		return nil, fmt.Errorf("%w: this is the server, whose certificate the offline CA signs: run rookery server install again to renew it", errPrecondition)
	}
	ci, err := d.mesh.renew(ctx)
	if err != nil {
		return nil, err
	}
	fp, _ := hex.DecodeString(ci.fingerprint)
	return d.t.MustStruct("Renewed", map[string]any{"fingerprint": fp, "expiresAt": ci.notAfter.UTC()}), nil
}

// renew makes a key pair and gets a certificate for it from rookery.mesh,
// as the host's node. The mesh daemon picks up the files.
func (m *meshState) renew(ctx context.Context) (certInfo, error) {
	m.d.mu.Lock()
	n := m.d.hub
	m.d.mu.Unlock()
	if n == nil || n.Session() == nil {
		return certInfo{}, fmt.Errorf("%w: the host is not linked to the hub", errUnavailable)
	}
	f := n.Session().PeerFacet(meshclient.Facet)
	if f == nil {
		return certInfo{}, fmt.Errorf("%w: the hub lists no rookery.mesh", errUnavailable)
	}
	t := sval.New(f)
	kp, err := pki.NewKeyPair()
	if err != nil {
		return certInfo{}, err
	}
	in, err := t.Struct("RenewRequest", map[string]any{"publicKey": kp.Public})
	if err != nil {
		return certInfo{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := n.Call(cctx, meshclient.Facet, "Join.renew", in)
	if err != nil {
		var se *session.Error
		if errors.As(err, &se) {
			return certInfo{}, fmt.Errorf("%w: rookery.mesh refused to renew: %s", errUnavailable, se.Message)
		}
		return certInfo{}, fmt.Errorf("%w: renew: %v", errUnavailable, err)
	}
	crt, err := t.Fields("Certificate", res)
	if err != nil {
		return certInfo{}, err
	}
	nc, _ := crt["certificate"].([]byte)
	if _, err := pki.ParseCertificate(nc); err != nil {
		return certInfo{}, err
	}
	dir := m.dir()
	key, cert := filepath.Join(dir, meshclient.KeyFile), filepath.Join(dir, meshclient.CertFile)
	if err := config.WriteFile(key+".new", kp.PrivatePEM(), 0o600); err != nil {
		return certInfo{}, err
	}
	if err := config.WriteFile(cert+".new", nc, 0o644); err != nil {
		return certInfo{}, err
	}
	if err := os.Rename(key+".new", key); err != nil {
		return certInfo{}, err
	}
	if err := os.Rename(cert+".new", cert); err != nil {
		return certInfo{}, err
	}
	_ = os.Remove(filepath.Join(dir, "unclaimed"))
	ci, err := m.cert()
	if err == nil {
		m.d.log.Info("renewed the mesh certificate", "expires", ci.notAfter)
	}
	return ci, err
}

// run renews the certificate once it is past half its life.
func (m *meshState) run(ctx context.Context) {
	if m.dir() == "" || m.control {
		return
	}
	t := time.NewTicker(m.d.o.RenewEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		due, err := meshclient.Due(m.dir(), m.d.o.Now())
		if err != nil || !due {
			continue
		}
		if _, err := m.renew(ctx); err != nil {
			m.d.log.Warn("cannot renew the mesh certificate yet", "err", err)
		}
	}
}
