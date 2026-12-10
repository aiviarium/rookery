// Package hubctl is Rookery as the hub's controller: it
// bootstraps the hub as its bootstrap administrator, then dials in as
// node rookery and keeps the hub's document equal to the one computed
// from the platform's state.
//
// Every commit is made with confirmWithinMs and confirmed only after the
// link it was made on still works and a new session reaches the hub, so a
// commit that cuts Rookery off rolls back by itself. The window covers
// the whole confirmation, which is retried within it, since the hub rolls
// back a revision that is still being confirmed, and rolling back one that
// added a host's node cuts off a host that has already linked. Commits are batched to
// at most one per MinInterval, and a watch on the hub brings back the
// computed document whenever someone else commits.
package hubctl

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/interfaces"
	mstore "github.com/aiviarium/rookery/rookery/machines/store"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Dial opens a connection to the hub.
type Dial func(ctx context.Context) (transport.Conn, error)

// Options configure a Controller.
type Options struct {
	State rk.State
	Dial  Dial
	// BootstrapCredential is the bootstrap administrator's bearer
	// credential.
	BootstrapCredential string
	// Facets are published by node rookery.
	Facets []*node.Facet
	// Dynamic, if set, are more facets of node rookery that come and go
	// while it is dialed in (the plugins'), and document extensions and
	// interface documents that go with them (ref.web).
	Dynamic Dynamic
	// IssuerID is the identity provider's ID at the hub (hub.oidc's id),
	// which qualifies its groups (group:admin@<IssuerID>). Empty when
	// people do not sign in.
	IssuerID string
	// ConfirmWithin is the confirmWithinMs of every commit: at least
	// ConfirmSteps times Timeout, the most a confirmation takes (default
	// that).
	ConfirmWithin time.Duration
	// MinInterval is the least time between two commits (default 1 s).
	MinInterval time.Duration
	// Resync is how often the document is checked with nothing changed
	// (default 30 s).
	Resync time.Duration
	// Timeout bounds one dial, handshake or admin call (default 10 s).
	Timeout time.Duration
	// Session adjusts the configuration of the controller's sessions.
	Session func(*session.Config)
	Log     *slog.Logger
	// Mutate, for tests, changes the computed document before a commit.
	Mutate func(*admin.Config)
	// EnrolledSecret reads the value of a secret the hub's enrolment
	// stored in Rookery's slice, so that a hub link it adopts keeps its
	// credential in Rookery's state, and a server restored elsewhere
	// stores it at its new hub again. Nil, or a secret it can't read,
	// keeps the link without it.
	EnrolledSecret func(name string) ([]byte, bool)
}

// Dynamic are facets that change while node rookery is dialed in.
type Dynamic interface {
	// Facets are the facets now. One that did not change is the same
	// *node.Facet as before.
	Facets() []*node.Facet
	// Changed is closed when Facets change.
	Changed() <-chan struct{}
}

// Controller runs the hub link.
type Controller struct {
	o    Options
	log  *slog.Logger
	kick chan struct{}

	mu       sync.Mutex
	node     *node.Node
	nodes    map[string]nodeState
	ours     map[uint64]bool // revisions this controller committed
	revision uint64          // the hub's last confirmed revision
	commits  int
	linked   bool
	ready    chan struct{}
	dynamic  []string // the dynamic facets the last dial published
	// enrolled are the enrolment secrets of hub links this controller
	// has seen: only those are removed once nothing refers to them, so
	// a secret the hub's enrolment stored just before committing its
	// node is never taken away.
	enrolled map[string]bool
}

// QuarantinedFacet is a facet of a node that the hub quarantined rather
// than admitting, and why.
type QuarantinedFacet struct {
	Facet  string
	Reason string
	// Implements is the interface hash the facet claims, when it does.
	Implements []byte
}

type nodeState struct {
	state       string
	lastSeen    time.Time
	quarantined []QuarantinedFacet
}

// ConfirmSteps is how many calls a confirmation makes, each bounded by
// Timeout: a read of the document on node rookery's session, a new
// session, and the confirm.
const ConfirmSteps = 3

// New makes a controller. Run starts it.
func New(o Options) *Controller {
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Second
	}
	// A shorter window would have the hub roll back a revision the
	// controller is still confirming in time.
	if least := ConfirmSteps * o.Timeout; o.ConfirmWithin < least {
		o.ConfirmWithin = least
	}
	if o.MinInterval <= 0 {
		o.MinInterval = time.Second
	}
	if o.Resync <= 0 {
		o.Resync = 30 * time.Second
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Controller{o: o, log: log, kick: make(chan struct{}, 1), nodes: map[string]nodeState{}, ours: map[uint64]bool{}, ready: make(chan struct{})}
}

// Kick asks for a reconcile soon (batched).
func (c *Controller) Kick() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// Node returns a node's state as the hub last reported it.
func (c *Controller) Node(id string) (string, time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.nodes[id]
	return s.state, s.lastSeen, ok
}

// Quarantined returns the facets the hub currently quarantines for node id.
func (c *Controller) Quarantined(id string) []QuarantinedFacet {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.nodes[id]
	if !ok || len(s.quarantined) == 0 {
		return nil
	}
	return append([]QuarantinedFacet(nil), s.quarantined...)
}

// Status is what `rookery server status` shows of the hub link.
type Status struct {
	Linked   bool   // node rookery is dialed in
	Revision uint64 // the hub's last confirmed revision
	Commits  int    // commits this controller made
}

// Status reports the link.
func (c *Controller) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Status{Linked: c.linked, Revision: c.revision, Commits: c.commits}
}

// Ready is closed once node rookery is dialed in and the first reconcile
// is done.
func (c *Controller) Ready() <-chan struct{} { return c.ready }

// Session returns the hub session of node rookery, or nil.
func (c *Controller) Session() *session.Session {
	c.mu.Lock()
	n := c.node
	c.mu.Unlock()
	if n == nil {
		return nil
	}
	return n.Session()
}

// NodeHandle returns node rookery, once Run made it.
func (c *Controller) NodeHandle() *node.Node {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.node
}

func (c *Controller) call(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, c.o.Timeout)
}

// Run holds the hub link until ctx ends: it bootstraps when it must,
// dials in as node rookery, reconciles, and dials again when the link
// breaks. End ctx to stop it.
func (c *Controller) Run(ctx context.Context) error {
	backoff := 200 * time.Millisecond
	for ctx.Err() == nil {
		err := c.runLink(ctx)
		c.mu.Lock()
		c.linked = false
		c.mu.Unlock()
		if ctx.Err() != nil {
			break
		}
		c.log.Warn("the hub link ended; dialing again", "err", err, "in", backoff)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		if backoff *= 2; backoff > 5*time.Second {
			backoff = 5 * time.Second
		}
	}
	if n := c.NodeHandle(); n != nil {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		n.Shutdown(sctx)
		cancel()
	}
	return ctx.Err()
}

func isUnauthenticated(err error) bool {
	return session.Code(err) == status.Unauthenticated
}

// runLink makes one hub link and serves it until it ends.
func (c *Controller) runLink(ctx context.Context) error {
	link, err := EnsureLink(ctx, c.o.State, RookeryNode)
	if err != nil {
		return fmt.Errorf("the hub link of node rookery: %w", err)
	}
	// The hub's document holds Rookery's slice and grants before node
	// rookery dials in: they may be missing (a new hub, a hub Rookery
	// controlled whole before), or stale (another issuer).
	if err := c.ensureHub(ctx); err != nil {
		return fmt.Errorf("the hub's document: %w", err)
	}
	n, err := c.dialNode(ctx, link)
	if isUnauthenticated(err) || session.Code(err) == status.SchemaMismatch {
		// The slice does not hold node rookery, or not the interfaces of
		// this release (after an upgrade): commit the computed slice
		// document as the bootstrap administrator.
		c.log.Info("the hub does not know node rookery or its interfaces yet; bootstrapping as its bootstrap administrator", "err", err)
		if err := c.Bootstrap(ctx); err != nil {
			return fmt.Errorf("bootstrap: %w", err)
		}
		n, err = c.dialNode(ctx, link)
	}
	if err != nil {
		return fmt.Errorf("dial in as node rookery: %w", err)
	}
	sess := n.Session()
	ac, err := admin.NewClient(sess, SliceFacet)
	if err != nil {
		n.Close()
		return fmt.Errorf("node rookery cannot reach %s: %w", SliceFacet, err)
	}
	c.mu.Lock()
	c.linked = true
	c.mu.Unlock()
	c.log.Info("dialed in to the hub as node rookery")

	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-sess.Done():
			cancel()
		case <-lctx.Done():
		}
	}()
	go c.watch(lctx, ac)
	if c.o.Dynamic != nil {
		go c.syncDynamic(lctx, n)
	}
	return c.loop(lctx, ac)
}

func (c *Controller) dialNode(ctx context.Context, link rk.HubLink) (*node.Node, error) {
	n := node.New(node.Options{ID: RookeryNode, Auth: &wire.Auth{Scheme: "link", Credentials: cbor.AppendText(nil, string(link.Credential))},
		Session: c.o.Session, Logger: c.log,
		// The hub's document holds no interface documents: the node brings
		// those of the facets it publishes.
		Interfaces: interfaces.Docs(append(interfaces.Rookery(), interfaces.Platform()...)...)})
	for _, f := range c.o.Facets {
		if _, err := n.Add(ctx, f); err != nil {
			return nil, err
		}
	}
	if c.o.Dynamic != nil {
		var added []string
		for _, f := range c.o.Dynamic.Facets() {
			if _, err := n.Add(ctx, f); err != nil {
				c.log.Warn("cannot publish a facet", "facet", f.Def.Name, "err", err)
				continue
			}
			added = append(added, f.Def.Name)
		}
		c.mu.Lock()
		c.dynamic = added
		c.mu.Unlock()
	}
	dctx, cancel := c.call(ctx)
	defer cancel()
	conn, err := c.o.Dial(dctx)
	if err != nil {
		return nil, err
	}
	if err := n.Connect(dctx, conn, true); err != nil {
		_ = conn.Close(status.Cancelled, "handshake failed")
		return nil, err
	}
	c.mu.Lock()
	c.node = n
	c.mu.Unlock()
	return n, nil
}

// adminSession opens a new session as the bootstrap administrator, with a
// client of facet: the slice's, or "" for the hub's document.
func (c *Controller) adminSession(ctx context.Context, facet string) (*node.Node, *admin.Client, error) {
	n := node.New(node.Options{Auth: &wire.Auth{Scheme: "bearer", Credentials: cbor.AppendText(nil, c.o.BootstrapCredential)},
		Session: c.o.Session, Logger: c.log})
	dctx, cancel := c.call(ctx)
	defer cancel()
	conn, err := c.o.Dial(dctx)
	if err != nil {
		return nil, nil, err
	}
	if err := n.Connect(dctx, conn, false); err != nil {
		_ = conn.Close(status.Cancelled, "handshake failed")
		if isUnauthenticated(err) {
			return nil, nil, fmt.Errorf("the hub refuses the bootstrap credential; check that rookery serve and the hub read the same credential file: %w", err)
		}
		return nil, nil, err
	}
	ac, err := admin.NewClient(n.Session(), facet)
	if err != nil {
		n.Close()
		return nil, nil, err
	}
	return n, ac, nil
}

// ensureHub puts Rookery's part into the hub's document (HubDocument) as
// the bootstrap administrator, when it is not there, and confirms it over
// a second, new session.
func (c *Controller) ensureHub(ctx context.Context) error {
	n, ac, err := c.adminSession(ctx, "")
	if err != nil {
		return err
	}
	defer n.Close()
	cctx, cancel := c.call(ctx)
	defer cancel()
	snap, err := ac.Get(cctx)
	if err != nil {
		return err
	}
	if snap.State == admin.Pending {
		return errPending
	}
	want := HubDocument(snap.Config, c.o.IssuerID)
	if want == nil {
		return nil
	}
	deadline := time.Now().Add(c.o.ConfirmWithin)
	rev, err := ac.Commit(cctx, snap.Revision, want, uint64(c.o.ConfirmWithin/time.Millisecond))
	if err != nil {
		if ps := admin.ProblemsOf(err); len(ps) > 0 {
			return fmt.Errorf("the hub refuses its document with Rookery's slice: %v", ps)
		}
		return err
	}
	if err := c.confirmBy(ctx, deadline, rev, func(ctx context.Context, rev uint64) error {
		n2, ac2, err := c.adminSession(ctx, "")
		if err != nil {
			return err
		}
		defer n2.Close()
		cctx, cancel := c.call(ctx)
		defer cancel()
		return ac2.Confirm(cctx, rev)
	}); err != nil {
		return fmt.Errorf("the hub's revision %d was not confirmed and rolls back: %w", rev, err)
	}
	c.log.Info("put Rookery's slice into the hub's document", "revision", rev)
	// The links' credentials move to the slice's secrets.
	c.cleanSecrets(ctx, ac, want)
	return nil
}

// Bootstrap commits the computed slice document as the bootstrap
// administrator and confirms it over a second, new session. It is also how
// a slice document that locked node rookery out is put right.
func (c *Controller) Bootstrap(ctx context.Context) error {
	n, ac, err := c.adminSession(ctx, SliceFacet)
	if err != nil {
		return err
	}
	defer n.Close()
	_, err = c.commit(ctx, ac, func(ctx context.Context, rev uint64) error {
		n2, ac2, err := c.adminSession(ctx, SliceFacet)
		if err != nil {
			return err
		}
		defer n2.Close()
		cctx, cancel := c.call(ctx)
		defer cancel()
		return ac2.Confirm(cctx, rev)
	})
	return err
}

// confirmBy confirms revision rev before deadline, trying again after a
// failure that may pass, such as a dial or call that ran out of time.
func (c *Controller) confirmBy(ctx context.Context, deadline time.Time, rev uint64, confirm func(context.Context, uint64) error) error {
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	for {
		err := confirm(ctx, rev)
		if err == nil || !mayPass(err) {
			return err
		}
		c.log.Debug("confirming again", "revision", rev, "err", err)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// mayPass reports whether a failed confirmation may succeed if tried
// again: one that ran out of time or found the hub busy, not one refused.
func mayPass(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	switch session.Code(err) {
	case status.DeadlineExceeded, status.Unavailable, status.ResourceExhausted:
		return true
	}
	return false
}

// rollback rolls a revision that failed its confirmation back now, as the
// bootstrap administrator, rather than leaving it in place until its
// window ends. The hub rolls it back by itself anyway, so a failure here
// is only logged.
func (c *Controller) rollback(ctx context.Context, rev uint64) {
	n, ac, err := c.adminSession(ctx, SliceFacet)
	if err != nil {
		c.log.Warn("cannot roll back an unconfirmed revision; the hub will at its deadline", "revision", rev, "err", err)
		return
	}
	defer n.Close()
	cctx, cancel := c.call(ctx)
	defer cancel()
	if _, err := ac.Rollback(cctx, rev); err != nil && session.Code(err) != status.NotFound {
		c.log.Warn("cannot roll back an unconfirmed revision; the hub will at its deadline", "revision", rev, "err", err)
	}
}

// errPending means the hub holds a pending commit; try again soon.
var errPending = errors.New("the hub has a pending commit")

// commit makes the slice's document the computed one, if it is not, and
// confirms it with confirm. It returns the revision, or 0 when nothing
// changed.
func (c *Controller) commit(ctx context.Context, ac *admin.Client, confirm func(context.Context, uint64) error) (uint64, error) {
	cctx, cancel := c.call(ctx)
	defer cancel()
	snap, err := ac.Get(cctx)
	if err != nil {
		return 0, fmt.Errorf("get: %w", err)
	}
	if snap.State == admin.Pending {
		return 0, errPending
	}
	// Before computing the document: a host the hub's enrolment added
	// must be in it, or this commit would take it out again.
	if err := c.adoptEnrolled(ctx, snap.Config); err != nil {
		return 0, err
	}
	want, err := Desired(ctx, c.o.State, c.o.IssuerID)
	if err != nil {
		return 0, err
	}
	if c.o.Mutate != nil {
		c.o.Mutate(want)
	}
	if snap.Config.Equal(want) {
		c.setRevision(snap.Revision)
		c.cleanSecrets(ctx, ac, want)
		return 0, nil
	}
	if err := c.ensureSecrets(ctx, ac); err != nil {
		return 0, err
	}
	// The hub's window starts when it takes the commit, after this.
	deadline := time.Now().Add(c.o.ConfirmWithin)
	rev, err := ac.Commit(cctx, snap.Revision, want, uint64(c.o.ConfirmWithin/time.Millisecond))
	if err != nil {
		if ps := admin.ProblemsOf(err); len(ps) > 0 {
			return 0, fmt.Errorf("the hub refuses the document: %v", ps)
		}
		if session.Code(err) == status.Aborted {
			return 0, errPending
		}
		return 0, fmt.Errorf("commit: %w", err)
	}
	c.mu.Lock()
	c.ours[rev] = true
	c.commits++
	c.mu.Unlock()
	if err := c.confirmBy(ctx, deadline, rev, confirm); err != nil {
		c.rollback(ctx, rev)
		return rev, fmt.Errorf("revision %d was not confirmed and rolls back: %w", rev, err)
	}
	c.setRevision(rev)
	c.log.Info("committed the hub's document", "revision", rev, "nodes", len(want.Nodes))
	c.cleanSecrets(ctx, ac, want)
	return rev, nil
}

// EnrolledPrefix starts the name of every secret the hub's enrolment
// stores for a node it adopted.
const EnrolledPrefix = "enr-"

// adoptEnrolled takes into Rookery's records each node that the hub's
// enrolment added to the slice with a token Rookery minted for a host it
// keeps: the host gets a hub link with the hub's secret, which every later
// commit keeps (rookery.hosts.enrolment.joined_node_kept). A node no host
// of Rookery's is for stays out of the records, and so out of the next
// commit.
func (c *Controller) adoptEnrolled(ctx context.Context, doc *admin.Config) error {
	if doc == nil {
		return nil
	}
	var ids []string
	for id, nc := range doc.Nodes {
		if nc != nil && strings.HasPrefix(nc.CredentialName(), EnrolledPrefix) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, err := c.o.State.HubLinks().Get(ctx, id); err == nil {
			continue
		} else if !errors.Is(err, rk.ErrNotFound) {
			return err
		}
		hexID, ok := strings.CutPrefix(id, "host.")
		if !ok {
			continue
		}
		hid, err := hex.DecodeString(hexID)
		if err != nil || len(hid) != 16 {
			continue
		}
		if _, err := c.o.State.Hosts().Get(ctx, [16]byte(hid)); err != nil {
			if !errors.Is(err, rk.ErrNotFound) {
				return err
			}
			c.log.Warn("the hub enrolled a node that is no host of Rookery's; the next commit takes it out", "node", id)
			continue
		}
		// A failed machine keeps its host record for its log and a retry
		// (rookery.machines.failed_keeps_resources), but not its hub node:
		// the failed join revoked the invite, and adopting the node again
		// would undo that. A retry mints a fresh invite.
		if m, err := (mstore.Store{P: c.o.State}).OfHost(ctx, [16]byte(hid)); err != nil {
			return err
		} else if m != nil {
			if st, _ := mstore.Standing(ctx, c.o.State, *m); st == mstore.Failed {
				c.log.Warn("the host of a failed machine is not adopted at the hub", "node", id, "machine", m.Name)
				continue
			}
		}
		sec := doc.Nodes[id].CredentialName()
		var cred []byte
		if c.o.EnrolledSecret != nil {
			cred, _ = c.o.EnrolledSecret(sec)
		}
		if len(cred) == 0 {
			c.log.Warn("cannot read an enrolled host's credential from the hub's files; a restore onto another machine has the host join again", "node", id)
		}
		if err := c.o.State.HubLinks().Put(ctx, rk.HubLink{Node: id, SecretName: sec, Credential: cred}); err != nil {
			return err
		}
		c.log.Info("took the host the hub enrolled into Rookery's records", "node", id)
	}
	return nil
}

func (c *Controller) setRevision(rev uint64) {
	c.mu.Lock()
	c.revision = rev
	c.mu.Unlock()
}

// ensureSecrets stores at the hub every link credential it lacks.
func (c *Controller) ensureSecrets(ctx context.Context, ac *admin.Client) error {
	links, err := c.o.State.HubLinks().List(ctx)
	if err != nil {
		return err
	}
	cctx, cancel := c.call(ctx)
	defer cancel()
	have, err := ac.ListSecrets(cctx)
	if err != nil {
		return fmt.Errorf("list secrets: %w", err)
	}
	known := map[string]bool{}
	for _, s := range have {
		known[s] = true
	}
	for _, l := range links {
		if known[l.SecretName] || len(l.Credential) == 0 {
			continue
		}
		if err := ac.SetSecret(cctx, l.SecretName, l.Credential); err != nil && session.Code(err) != status.AlreadyExists {
			return fmt.Errorf("store the credential of %s: %w", l.Node, err)
		}
	}
	return nil
}

// cleanSecrets removes Rookery's hub secrets that the document no longer
// refers to. The hub refuses to delete one still referred to, which is
// fine: it goes on a later pass.
func (c *Controller) cleanSecrets(ctx context.Context, ac *admin.Client, doc *admin.Config) {
	used := admin.References(doc)
	cctx, cancel := c.call(ctx)
	defer cancel()
	have, err := ac.ListSecrets(cctx)
	if err != nil {
		return
	}
	links, err := c.o.State.HubLinks().List(ctx)
	if err != nil {
		return
	}
	c.mu.Lock()
	if c.enrolled == nil {
		c.enrolled = map[string]bool{}
	}
	for _, l := range links {
		if strings.HasPrefix(l.SecretName, EnrolledPrefix) {
			c.enrolled[l.SecretName] = true
		}
	}
	seen := maps.Clone(c.enrolled)
	c.mu.Unlock()
	for _, s := range have {
		gone := strings.HasPrefix(s, SecretPrefix) || strings.HasPrefix(s, EnrolledPrefix) && seen[s]
		if gone && !used[s] {
			if err := ac.DeleteSecret(cctx, s); err == nil {
				c.log.Info("removed a hub secret no document refers to", "secret", s)
			}
		}
	}
}

// confirmLinked confirms a commit made on node rookery's own session: the
// session must still reach the admin facet (the commit did not cut
// Rookery off), and a new session must reach the hub (new connections
// still work, hub-admin 2.3). The new session is the bootstrap
// administrator's, whom no document can lock out, so it tests the hub
// and not the document.
func (c *Controller) confirmLinked(ac *admin.Client) func(context.Context, uint64) error {
	return func(ctx context.Context, rev uint64) error {
		cctx, cancel := c.call(ctx)
		defer cancel()
		snap, err := ac.Get(cctx)
		if err != nil {
			return fmt.Errorf("node rookery lost the admin facet: %w", err)
		}
		if snap.Revision != rev {
			return fmt.Errorf("revision %d is no longer current (%d is)", rev, snap.Revision)
		}
		n, ac2, err := c.adminSession(ctx, SliceFacet)
		if err != nil {
			return fmt.Errorf("a new session: %w", err)
		}
		defer n.Close()
		return ac2.Confirm(cctx, rev)
	}
}

// loop reconciles on every kick, platform change and watch event, at most
// once per MinInterval, and every Resync.
func (c *Controller) loop(ctx context.Context, ac *admin.Client) error {
	changes := c.o.State.Changes().Subscribe(ctx)
	resync := time.NewTicker(c.o.Resync)
	defer resync.Stop()
	var last time.Time
	retry := time.Duration(0)
	first := true
	for {
		if !first {
			var wait <-chan time.Time
			if retry > 0 {
				wait = time.After(retry)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-c.kick:
			case <-changes:
			case <-resync.C:
			case <-wait:
			}
			// Batch: everything that arrives until MinInterval after the
			// last commit goes into one.
			if d := time.Until(last.Add(c.o.MinInterval)); d > 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(d):
				}
			}
			drain(c.kick)
			drain(changes)
		}
		rev, err := c.commit(ctx, ac, c.confirmLinked(ac))
		if rev != 0 {
			last = time.Now()
		}
		retry = 0
		switch {
		case errors.Is(err, errPending):
			retry = 250 * time.Millisecond
		case err != nil:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.log.Warn("reconcile failed", "err", err)
			retry = 2 * time.Second
		}
		first = false
		if err == nil {
			c.markReady()
		}
	}
}

func (c *Controller) markReady() {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.ready:
	default:
		close(c.ready)
	}
}

func drain(ch <-chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

// watch follows the hub: node states for rookery.hosts, and a kick when a
// revision Rookery did not commit is confirmed, so the computed document
// replaces it.
func (c *Controller) watch(ctx context.Context, ac *admin.Client) {
	w, err := ac.Watch(ctx)
	if err != nil {
		c.log.Warn("cannot watch the hub", "err", err)
		return
	}
	defer w.Close()
	for {
		e, err := w.Next(ctx)
		if err != nil {
			if ctx.Err() == nil {
				c.log.Warn("the hub's watch ended", "err", err)
				c.Kick()
			}
			return
		}
		switch {
		case e.Snapshot != nil:
			c.foreign(e.Snapshot.Revision, e.Snapshot.State)
		case e.Revision != nil:
			c.foreign(e.Revision.Revision, e.Revision.State)
			if e.Revision.State == admin.RolledBack {
				c.log.Warn("the hub rolled a revision back", "revision", e.Revision.Revision)
			}
		case e.Node != nil:
			c.mu.Lock()
			s := c.nodes[e.Node.Node]
			s.state = e.Node.State.String()
			if e.Node.State == admin.Connected {
				s.lastSeen = time.Now()
			}
			if e.Node.State == admin.Removed {
				delete(c.nodes, e.Node.Node)
			} else {
				if len(e.Node.Quarantined) > 0 {
					qs := make([]QuarantinedFacet, len(e.Node.Quarantined))
					for i, q := range e.Node.Quarantined {
						qs[i] = QuarantinedFacet{Facet: q.Facet, Reason: q.Reason, Implements: q.Implements}
					}
					sort.Slice(qs, func(i, j int) bool { return qs[i].Facet < qs[j].Facet })
					s.quarantined = qs
				} else {
					s.quarantined = nil
				}
				c.nodes[e.Node.Node] = s
			}
			c.mu.Unlock()
		}
	}
}

func (c *Controller) foreign(rev uint64, st admin.RevisionState) {
	c.mu.Lock()
	ours := c.ours[rev]
	c.mu.Unlock()
	if !ours && st == admin.Confirmed {
		c.log.Info("someone else committed the hub's document; Rookery's comes back", "revision", rev)
		c.Kick()
	}
	if !ours && st == admin.Pending {
		c.Kick() // once it is decided
	}
}

// syncDynamic keeps node rookery's dynamic facets equal to Dynamic's:
// it adds new and changed ones, removes those gone, and reconciles the
// document for their extensions.
func (c *Controller) syncDynamic(ctx context.Context, n *node.Node) {
	// What dialNode added is checked again: the facets may have changed
	// since.
	have := map[string]*node.Facet{}
	c.mu.Lock()
	for _, name := range c.dynamic {
		have[name] = nil
	}
	c.mu.Unlock()
	for {
		changed := c.o.Dynamic.Changed()
		want := map[string]*node.Facet{}
		for _, f := range c.o.Dynamic.Facets() {
			want[f.Def.Name] = f
		}
		for name, f := range want {
			if have[name] == f {
				continue
			}
			actx, cancel := c.call(ctx)
			_, err := n.Add(actx, f)
			cancel()
			if err != nil {
				c.log.Warn("cannot publish a facet", "facet", name, "err", err)
				continue
			}
			have[name] = f
		}
		for name := range have {
			if _, ok := want[name]; ok {
				continue
			}
			actx, cancel := c.call(ctx)
			err := n.Remove(actx, name)
			cancel()
			if err != nil {
				c.log.Warn("cannot unpublish a facet", "facet", name, "err", err)
			}
			delete(have, name)
		}
		c.Kick()
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}
