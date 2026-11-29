package hostd

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/interfaces/idl"
)

// ServiceDecl is a service a plugin runs on the host, as services.json
// declares it.
type ServiceDecl struct {
	Plugin      string `json:"plugin"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Account is the account whose programs may answer it: agent (the
	// default), operator or root. Root may always.
	Account string `json:"account,omitempty"`
}

// LocalFacet is the name a service's program publishes its facet under
// on the local socket: svc.<plugin>-<name>.
func (s ServiceDecl) LocalFacet() string { return "svc." + s.Plugin + "-" + s.Name }

func (s ServiceDecl) key() string { return s.Plugin + "-" + s.Name }

// live is a service whose program is connected.
type live struct {
	sess    *session.Session
	facetID uint64
	since   time.Time
}

// services relays the hub's calls to services' programs on the local
// socket, each published as host.<id>.svc.<plugin>-<name>.
type services struct {
	d     *Daemon
	mu    sync.Mutex
	up    map[string]*live
	since map[string]time.Time // when each went down
}

func newServices(d *Daemon) *services {
	return &services{d: d, up: map[string]*live{}, since: map[string]time.Time{}}
}

func (d *Daemon) declared() ([]ServiceDecl, error) {
	var out []ServiceDecl
	if err := readJSON(d.layout.Services, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// hubFacet is a service's facet at the hub.
func (d *Daemon) hubFacet(s ServiceDecl) string { return d.Node() + ".svc." + s.key() }

// attach publishes the services a local session answers that it may
// answer, and withdraws them when it ends.
func (ss *services) attach(ctx context.Context, sess *session.Session, c *caller) {
	decls, err := ss.d.declared()
	if err != nil {
		ss.d.log.Warn("services.json", "err", err)
		return
	}
	var mine []ServiceDecl
	for _, s := range decls {
		def := sess.PeerFacet(s.LocalFacet())
		if def == nil {
			continue
		}
		if !ss.may(s, c) {
			ss.d.log.Warn("a program may not answer a service", "service", s.key(), "uid", c.UID)
			continue
		}
		if err := ss.publish(ctx, s, sess, def); err != nil {
			ss.d.log.Warn("cannot publish a service", "service", s.key(), "err", err)
			continue
		}
		mine = append(mine, s)
	}
	if len(mine) == 0 {
		return
	}
	go func() {
		<-sess.Done()
		for _, s := range mine {
			ss.withdraw(s, sess)
		}
	}()
}

func (ss *services) may(s ServiceDecl, c *caller) bool {
	if c.UID == 0 || ss.d.layout.Single {
		return true
	}
	a, err := ss.d.resolve(s.Account)
	return err == nil && a.UID == c.UID
}

func (ss *services) publish(ctx context.Context, s ServiceDecl, sess *session.Session, def *schema.Facet) error {
	ss.d.mu.Lock()
	hub := ss.d.hub
	ss.d.mu.Unlock()
	if hub == nil {
		return fmt.Errorf("rookeryd is not running")
	}
	l := &live{sess: sess, facetID: def.ID, since: time.Now().UTC()}
	f, err := relayFacet(def, ss.d.hubFacet(s), func() *live {
		ss.mu.Lock()
		defer ss.mu.Unlock()
		return ss.up[s.key()]
	})
	if err != nil {
		return err
	}
	ss.mu.Lock()
	old := ss.up[s.key()]
	ss.up[s.key()] = l
	ss.mu.Unlock()
	if old != nil {
		_ = hub.Remove(ctx, ss.d.hubFacet(s))
	}
	if _, err := hub.Add(ctx, f); err != nil {
		ss.mu.Lock()
		if ss.up[s.key()] == l {
			delete(ss.up, s.key())
		}
		ss.mu.Unlock()
		return err
	}
	ss.d.log.Info("a service is up", "facet", ss.d.hubFacet(s))
	return nil
}

func (ss *services) withdraw(s ServiceDecl, sess *session.Session) {
	ss.mu.Lock()
	l := ss.up[s.key()]
	if l == nil || l.sess != sess {
		ss.mu.Unlock()
		return
	}
	delete(ss.up, s.key())
	ss.since[s.key()] = time.Now().UTC()
	ss.mu.Unlock()
	ss.d.mu.Lock()
	hub := ss.d.hub
	ss.d.mu.Unlock()
	if hub != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = hub.Remove(ctx, ss.d.hubFacet(s))
	}
	ss.d.log.Info("a service is down", "facet", ss.d.hubFacet(s))
}

// relayFacet is a copy of a service's facet under another name whose
// every method relays to the program, byte for byte.
func relayFacet(def *schema.Facet, name string, cur func() *live) (*node.Facet, error) {
	b := node.NewFacet(name, def.Version)
	svc := b.Service("relay")
	h := relay{cur: cur}
	n := 0
	for _, s := range def.Services {
		for _, m := range s.Methods {
			svc.RawMethod(fmt.Sprintf("m%d", m.ID), idl.Unit, idl.Unit, h, node.MethodID(m.ID))
			n++
		}
	}
	if n == 0 {
		return nil, fmt.Errorf("the facet %s has no methods", def.Name)
	}
	nf, err := b.Build()
	if err != nil {
		return nil, err
	}
	d := def.Clone()
	d.Name, d.ID = name, 0
	nf.Def = *d
	return nf, nil
}

type relay struct{ cur func() *live }

func (r relay) ServeCall(ctx context.Context, call *session.ServerCall) {
	l := r.cur()
	if l == nil {
		_ = call.Fail(&session.Error{Code: status.Unavailable, Message: "the service's program is not connected"})
		return
	}
	md := wire.Metadata{}
	if p, ok := call.Principal(); ok {
		md.SetPrincipal(p)
		if g, ok := call.Groups(); ok && len(g) > 0 {
			md.SetGroups(g)
		}
	}
	out, err := l.sess.OpenRaw(context.WithoutCancel(ctx), session.ForwardRequest(call, l.facetID, md),
		&session.CallOptions{ManualCredit: true, NoWait: true})
	if err != nil {
		_ = call.Fail(&session.Error{Code: status.Unavailable, Message: "cannot reach the service: " + err.Error()})
		return
	}
	_ = session.Relay(ctx, call, out)
}

func (d *Daemon) listServices(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	decls, err := d.declared()
	if err != nil {
		return nil, err
	}
	sort.Slice(decls, func(i, j int) bool { return decls[i].key() < decls[j].key() })
	out := []any{}
	d.services.mu.Lock()
	defer d.services.mu.Unlock()
	for _, s := range decls {
		f := map[string]any{"plugin": s.Plugin, "name": s.Name, "facet": d.hubFacet(s), "up": false}
		if s.Description != "" {
			f["description"] = s.Description
		}
		if l := d.services.up[s.key()]; l != nil {
			f["up"], f["since"] = true, l.since
		} else if t, ok := d.services.since[s.key()]; ok {
			f["since"] = t
		}
		out = append(out, d.t.MustStruct("HostService", f))
	}
	return out, nil
}
