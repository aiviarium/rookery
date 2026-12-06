//go:build linux

package hostd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/pipe"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/internal/bulk"
)

// A feature may declare a service: a program rookeryd keeps running while
// the feature is applied, as the account the service names. It speaks
// Sparrow on its standard input and output, as the client (core 4.7), and
// publishes facets in its Hello. rookeryd publishes those its definition
// names under the host's node, as host.<id>.svc.<plugin>.<feature>.<name>,
// with the service's own definitions (an implements claim included, which
// the hub accepts because rookeryd's node lists the interface document,
// from the plugin's declaration or the service's own), and
// passes each call on with the principal, groups and context the hub set.
// The hub's grants on host.<id>.* decide who may call, as for every facet
// of the host.
//
// The service gets the feature's config, without its secrets, as JSON in
// ROOKERY_CONFIG: an object of the config's fields by name, with the values
// the last good apply used. A config that changes starts the service again.
//
// On its session the service may call the host's own facet as the
// account it runs as, as a program on the host's local socket does.
//
// A service that ends is started again after a backoff that grows to
// ServiceBackoffMax and starts over once it ran for a minute. Its facets
// are withdrawn while it is down. A feature that is no longer applied, or
// is applied again with another definition, stops its service (SIGTERM,
// then SIGKILL after ServiceGrace).

const (
	// ServiceBackoff is the first wait before a service that ended starts again.
	ServiceBackoff = time.Second
	// ServiceBackoffMax is the longest wait.
	ServiceBackoffMax = time.Minute
	// ServiceGrace is how long a stopping service may take to exit.
	ServiceGrace = 5 * time.Second
	// serviceHandshake bounds a service's Hello.
	serviceHandshake = 30 * time.Second
)

// ServiceFacet is the name a feature's service facet is published under
// on a node.
func ServiceFacet(node, feature, facet string) string {
	return node + ".svc." + strings.ReplaceAll(feature, "/", ".") + "." + facet
}

// services are the features' running services, by feature.
type services struct {
	mu      sync.Mutex
	ctx     context.Context // rookeryd's; set by Run
	running map[string]*service
}

// service is one feature's running service.
type service struct {
	d      *Daemon
	a      applied
	key    string
	cancel context.CancelFunc
	done   chan struct{}

	mu        sync.Mutex
	node      *node.Node // the service's node, while it runs
	session   *session.Session
	published map[string]string // facet name → its definition, canonical
	offered   map[string]string // hub facet name → its definition, canonical
}

// serviceKey is what a service runs as: another key starts it again.
func serviceKey(a applied) string {
	s := a.f.Service
	return a.version + "\x00" + s.Account + "\x00" + strings.Join(s.Command, "\x00") + "\x00" + strings.Join(s.Facets, "\x00") + "\x00" + strings.Join(s.Uses, "\x00") + "\x00" + serviceConfig(a)
}

// serviceConfig is the feature's config as ROOKERY_CONFIG holds it: JSON
// with the fields by name, sorted so equal configs are equal text.
func serviceConfig(a applied) string {
	if a.config == nil {
		return "{}"
	}
	b, err := json.Marshal(a.config)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// syncServices runs the services of the last good apply's features and
// stops the others.
func (d *Daemon) syncServices(list []applied) {
	d.svcs.mu.Lock()
	defer d.svcs.mu.Unlock()
	if d.svcs.ctx == nil {
		return
	}
	if d.svcs.running == nil {
		d.svcs.running = map[string]*service{}
	}
	want := map[string]applied{}
	for _, a := range list {
		if a.f.Service != nil {
			want[a.id()] = a
		}
	}
	for id, s := range d.svcs.running {
		if a, ok := want[id]; ok && serviceKey(a) == s.key {
			continue
		}
		s.stop()
		delete(d.svcs.running, id)
	}
	ids := make([]string, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, ok := d.svcs.running[id]; ok {
			continue
		}
		a := want[id]
		ctx, cancel := context.WithCancel(d.svcs.ctx)
		s := &service{d: d, a: a, key: serviceKey(a), cancel: cancel, done: make(chan struct{}), published: map[string]string{}, offered: map[string]string{}}
		d.svcs.running[id] = s
		go s.run(ctx)
	}
}

// stopServices stops every service, for rookeryd's end.
func (d *Daemon) stopServices() {
	d.svcs.mu.Lock()
	running := d.svcs.running
	d.svcs.running = nil
	d.svcs.mu.Unlock()
	for _, s := range running {
		s.stop()
	}
}

// stop ends the service and waits for it, its facets withdrawn.
func (s *service) stop() {
	s.cancel()
	<-s.done
}

func (s *service) run(ctx context.Context) {
	defer close(s.done)
	log := s.d.log.With("feature", s.a.id())
	bmin := ServiceBackoff
	if s.d.o.ServiceBackoff > 0 {
		bmin = s.d.o.ServiceBackoff
	}
	backoff := bmin
	for ctx.Err() == nil {
		started := time.Now()
		err := s.runOnce(ctx)
		s.withdraw()
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > time.Minute {
			backoff = bmin
		}
		log.Warn("a feature's service ended; it starts again", "err", err, "after", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, ServiceBackoffMax)
	}
}

// runOnce runs the service's program until it ends or ctx does.
func (s *service) runOnce(ctx context.Context) error {
	svc := s.a.f.Service
	acct, err := s.d.resolve(svc.Account)
	if err != nil {
		return err
	}
	cmd, err := s.d.command(acct, svc.Account, slices.Clone(svc.Command), "", map[string]string{
		"ROOKERY_FEATURE": s.a.id(), "ROOKERY_NODE": s.d.Node(), "ROOKERY_CONFIG": serviceConfig(s.a)})
	if err != nil {
		return err
	}
	// It goes when rookeryd does, even when rookeryd is killed.
	cmd.SysProcAttr.Setpgid = true
	cmd.SysProcAttr.Pdeathsig = syscall.SIGTERM
	cmd.Stderr = &lineWriter{line: func(l string) { s.d.log.Info("service: "+l, "feature", s.a.id()) }}

	local, err := s.d.facet(func(*session.ServerCall) (*caller, error) {
		return &caller{Principal: "local:" + acct.Name, Local: true, Manage: svc.Account == "root", UID: acct.UID}, nil
	})
	if err != nil {
		return err
	}
	// The service's node has no ID: it also offers the hub's facets under
	// their own names, which the host's node does not own.
	n := node.New(node.Options{SchemaName: s.d.Node() + "-service", Logger: s.d.log, Version: s.d.o.Version,
		Session: func(c *session.Config) {
			bulk.Configure(c)
			prev := c.OnPeerSchemaUpdate
			c.OnPeerSchemaUpdate = func(ctx context.Context, ss *session.Session, u *session.PeerSchemaUpdate) error {
				if prev != nil {
					if err := prev(ctx, ss, u); err != nil {
						return err
					}
				}
				go s.publish(context.WithoutCancel(ctx), ss)
				return nil
			}
		}})
	defer n.Close()
	if _, err := n.Add(ctx, local); err != nil {
		return err
	}
	s.mu.Lock()
	s.node, s.offered = n, map[string]string{}
	s.mu.Unlock()
	s.offerUses(ctx, n)
	conn, err := pipe.Spawn(cmd, &pipe.Options{KillAfter: ServiceGrace})
	if err != nil {
		return fmt.Errorf("start %s: %w", svc.Command[0], err)
	}
	hctx, cancel := context.WithTimeout(ctx, serviceHandshake)
	err = n.Serve(hctx, conn, nil)
	cancel()
	if err != nil {
		_ = conn.Close(status.Internal, "handshake failed")
		_ = conn.Wait()
		return fmt.Errorf("handshake: %w", err)
	}
	ss := n.Session()
	s.d.log.Info("a feature's service runs", "feature", s.a.id(), "pid", cmd.Process.Pid)
	s.mu.Lock()
	s.session = ss
	s.mu.Unlock()
	s.publish(ctx, ss)
	select {
	case <-ss.Done():
	case <-ctx.Done():
		// SIGTERM first, so it can end its own work; the pipe kills it
		// after the grace.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		ss.GoAway(status.Unavailable, "the feature's service stops", nil)
	}
	_ = conn.Close(status.Unavailable, "the service ended")
	werr := conn.Wait()
	s.mu.Lock()
	s.session = nil
	s.mu.Unlock()
	if werr != nil {
		return werr
	}
	return errors.New("it exited")
}

// publish makes the host node's service facets match what the service's
// session publishes now.
func (s *service) publish(ctx context.Context, ss *session.Session) {
	s.d.mu.Lock()
	hub := s.d.hub
	s.d.mu.Unlock()
	if hub == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session != ss && s.session != nil {
		return
	}
	docs := s.documents(ss)
	want := map[string]*schema.Facet{}
	for _, name := range s.a.f.Service.Facets {
		if f := ss.PeerFacet(name); f != nil {
			want[ServiceFacet(s.d.Node(), s.a.id(), name)] = f
		}
	}
	for name := range s.published {
		if _, ok := want[name]; !ok {
			_ = hub.Remove(ctx, name)
			delete(s.published, name)
			s.d.log.Info("a service facet is withdrawn", "facet", name)
		}
	}
	for name, f := range want {
		def := f.Clone()
		def.ID, def.Name = 0, name
		key, err := def.CanonicalBytes()
		if err != nil {
			s.d.log.Warn("a service facet does not encode", "facet", name, "err", err)
			continue
		}
		if s.published[name] == string(key) {
			continue
		}
		nf, err := s.relayFacet(def, f.Name)
		if err != nil {
			s.d.log.Warn("a service facet cannot be relayed", "facet", name, "err", err)
			continue
		}
		// The host's node brings the document of the interface the facet
		// claims, so the hub can check the claim without holding it.
		nf.Interface = docs[string(def.Implements)]
		if _, err := hub.Add(ctx, nf); err != nil {
			s.d.log.Warn("a service facet cannot be published", "facet", name, "err", err)
			continue
		}
		s.published[name] = string(key)
		if reason, quarantined := hub.Quarantined()[name]; quarantined {
			s.d.log.Warn("a service facet was quarantined by the hub", "facet", name, "reason", reason)
			continue
		}
		s.d.log.Info("a service facet is published", "facet", name)
	}
}

// documents are the interface documents the service's facets may claim, by
// interface hash: those its plugin declares (recorded with the feature)
// and those the service lists itself in sparrow.interfaceDocuments.
func (s *service) documents(ss *session.Session) map[string]*schema.Interface {
	out := map[string]*schema.Interface{}
	add := func(b []byte) {
		i, err := schema.DecodeInterface(b)
		if err == nil {
			err = i.Validate()
		}
		if err != nil {
			s.d.log.Warn("an interface document of a service does not decode", "feature", s.a.id(), "err", err)
			return
		}
		if h, err := i.Hash(); err == nil {
			out[string(h)] = i
		}
	}
	for _, b := range s.a.interfaces {
		add(b)
	}
	if ps := ss.PeerSchema(); ps != nil {
		if raw, ok := ps.Schema().Annotations[schema.InterfaceDocumentsAnnotation]; ok {
			for _, b := range schema.DecodeInterfaceDocuments(raw) {
				add(b)
			}
		}
	}
	return out
}

// withdraw takes the service's facets off the host node.
func (s *service) withdraw() {
	s.d.mu.Lock()
	hub := s.d.hub
	s.d.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	for name := range s.published {
		if hub != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = hub.Remove(ctx, name)
			cancel()
		}
		s.d.log.Info("a service facet is withdrawn", "facet", name)
	}
	s.published = map[string]string{}
	// The node goes with runOnce; a recompute must not touch it again.
	s.offered = map[string]string{}
	s.node = nil
}

// relayFacet is def with every method passed on to the service's facet
// named as.
func (s *service) relayFacet(def *schema.Facet, as string) (*node.Facet, error) {
	b := node.NewFacet(def.Name, def.Version)
	svc := b.Service("relay")
	for i := range def.Services {
		for j := range def.Services[i].Methods {
			mt := &def.Services[i].Methods[j]
			h := &serviceRelay{s: s, facet: as}
			svc.RawMethod(def.Services[i].Name+"."+mt.Name, node.Unit, node.Unit, h, node.MethodID(mt.ID))
		}
	}
	nf, err := b.Build()
	if err != nil {
		return nil, err
	}
	nf.Def = *def
	return nf, nil
}

// serviceRelay passes a call from the hub on to the service (core 10.5),
// with the principal, groups and context the hub set on it.
type serviceRelay struct {
	s     *service
	facet string
}

func (r *serviceRelay) ServeCall(ctx context.Context, c *session.ServerCall) {
	fail := func(err error) {
		if !c.Notification() {
			_ = c.Fail(err)
		}
	}
	r.s.mu.Lock()
	ss := r.s.session
	r.s.mu.Unlock()
	if ss == nil {
		fail(session.Errorf(status.Unavailable, "the service of %s is starting", r.s.a.id()))
		return
	}
	pf := ss.PeerFacet(r.facet)
	if pf == nil {
		fail(session.Errorf(status.Unavailable, "the service of %s does not publish %s now", r.s.a.id(), r.facet))
		return
	}
	md := wire.Metadata{}
	r.s.d.mu.Lock()
	hub := r.s.d.hub
	r.s.d.mu.Unlock()
	if hub != nil {
		if p, ok := hub.Principal(c); ok {
			md.SetPrincipal(p)
			if gs := hub.Groups(c); len(gs) > 0 {
				md.SetGroups(gs)
			}
		}
	}
	if cc, ok := c.CallContext(); ok {
		md.SetContext(cc)
	}
	req := session.ForwardRequest(c, pf.ID, md)
	if c.Notification() {
		_ = ss.NotifyRaw(req)
		return
	}
	if deadline, ok := c.Deadline(); ok {
		md.SetDeadline(uint64(max(time.Until(deadline).Milliseconds(), 1)))
	}
	md.SetCredit(c.CallerCredit())
	req.Metadata = md
	out, err := ss.OpenRaw(context.WithoutCancel(ctx), req, &session.CallOptions{ManualCredit: true})
	if err != nil {
		code := session.Code(err)
		if code != status.MessageTooLarge && code != status.ResourceExhausted {
			code = status.Unavailable
		}
		fail(session.Errorf(code, "cannot reach the service of %s: %v", r.s.a.id(), err))
		return
	}
	_ = session.Relay(ctx, c, out)
}
