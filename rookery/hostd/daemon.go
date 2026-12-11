//go:build linux

package hostd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/filesiface"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/dockerhost"
	"github.com/aiviarium/rookery/rookery/hostassets"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/provision"
)

// Timeouts of the hub link: a redial starts at about half a second and
// doubles up to 30 seconds, with jitter (rookery.network.links.redial).
const (
	DialTimeout = 30 * time.Second
	BackoffMin  = 500 * time.Millisecond
	BackoffMax  = 30 * time.Second
)

// Options configure a Daemon.
type Options struct {
	Layout  Layout
	Version string
	// Commit is the commit the program was built from.
	Commit string
	Log    *slog.Logger
	// Dial, if set, replaces dialing the hub of host.json (tests).
	Dial func(ctx context.Context) (transport.Conn, error)
	// DialURL, if set, replaces hubclient.DialLink, which dials one hub
	// address, for tests of the fallbacks.
	DialURL func(ctx context.Context, url, pin string) (transport.Conn, error)
	// Link, if set, tunes hubclient.DialLink (tests: a short QUIC timeout,
	// the WebSocket fallback's port).
	Link hubclient.LinkOptions
	// Holder, if set, starts a role's terminal holder of a build serving
	// in dir instead of the rookery program as the account: tests serve
	// one in their own process, where terminals outlive the Daemon but not
	// the process.
	Holder func(role, dir, build string) error
	// TemplateDir, if set, replaces TemplateDir, where the templates
	// terminals start as are declared (tests).
	TemplateDir string
	// Settle, if set, replaces SettleAfter: how long a terminal is quiet
	// before its program counts as idle (tests).
	Settle time.Duration
	// Credential, if set, replaces the credential file (tests).
	Credential []byte
	// Identity, if set, replaces host.json (tests).
	Identity *Identity
	// Self is the program for helpers that run as another account
	// (default: this executable). Empty in Single mode runs them in
	// process.
	Self string
	// RenewEvery is how often the certificate's age is checked (default
	// a minute).
	RenewEvery time.Duration
	Now        func() time.Time
	// Ansible, if set, replaces ansible-playbook (tests).
	Ansible provision.Ansible
	// Provisioners, if set, are the engines behind the provisioner types
	// the nest offers, by type (tests, with fake engines); else Incus and
	// Docker on their local sockets.
	Provisioners map[string]machine.Provisioner
	// Update, if set, is the script Host.update runs (tests); else apt's
	// upgrade.
	Update string
	// Scripts, if set, is where the features' scripts are (tests); else
	// where the role installs them, provision.ScriptPath.
	Scripts string
	// Program, if set, is the program an update replaces and whose
	// SHA-256 is the build (tests); else the executable rookeryd runs
	// from. A rookeryd in single mode updates only with one set.
	Program string
	// Restart, if set, replaces having systemd restart rookeryd after an
	// update (tests).
	Restart func() error
	// Docker, if set, replaces the docker command the Docker service
	// runs (tests, with dockerfake).
	Docker dockerhost.Runner
	// ProbeAfter is how long after Mesh.configure the hub is first probed
	// over the new configuration: the mesh daemon picks up changed files
	// within its poll of 2 s. Default 3 s.
	ProbeAfter time.Duration
	// BackoffMin and BackoffMax, if set, replace BackoffMin and
	// BackoffMax on the hub link's reconnects (tests).
	BackoffMin time.Duration
	BackoffMax time.Duration
	// ServiceBackoff, if set, replaces ServiceBackoff before a feature's
	// service restarts after exiting (tests).
	ServiceBackoff time.Duration
	// RestartDelay, if set, replaces how long SelfUpdate waits before
	// calling Restart so the answer leaves first (tests).
	RestartDelay time.Duration
	// PasteSettle and TypingPause, if set, replace pasteSettle and
	// typingPause on terminal input (tests).
	PasteSettle time.Duration
	TypingPause time.Duration
	// CPUSample, if set, replaces how long cpuUse samples when no prior
	// reading exists (tests).
	CPUSample time.Duration
	// StorageEvery, if set, replaces how often the low-disk watch reads
	// (StorageEvery), Statfs and Quota what it reads (tests), and RunTmp the
	// folder of the actions' temporary files (/var/lib/rookery/tmp).
	StorageEvery time.Duration
	Statfs       func(path string) (free, total uint64, err error)
	Quota        func(ctx context.Context) (used, limit uint64, path string, ok bool)
	RunTmp       string
}

// Daemon is a running rookeryd.
type Daemon struct {
	o      Options
	layout Layout
	log    *slog.Logger
	id     *Identity
	t      *sval.Types
	manage map[uint64]bool // method IDs that need manage

	mu          sync.Mutex
	hub         *node.Node
	quarantined map[string]string
	// viewed is what of its workspace the host's facet at the hub shows,
	// which the features applied call for.
	viewed   viewed
	started  time.Time
	sessions *sessions
	terms    *terminals
	queue    *queue
	urls     *urlStore
	// linked is how the hub link runs now; nil while it is down.
	linked *linkInfo
	// relink ends the current link so that the next dial uses a new hub
	// address (set_hub).
	relink context.CancelFunc
	cpu    cpuSample
	apl    applyState
	self   selfState
	svcs   services
	stor   storageState
	wins   windowsState

	accountMu   sync.Mutex
	accountSeen map[string]AccountSeen

	dockerOnce sync.Once
	docker     *dockerhost.Engine
}

// New makes a daemon from its layout; Run starts it.
func New(o Options) (*Daemon, error) {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.RenewEvery == 0 {
		o.RenewEvery = time.Minute
	}
	id := o.Identity
	if id == nil {
		var err error
		if id, err = LoadIdentity(o.Layout.Identity); err != nil {
			return nil, err
		}
	}
	d := &Daemon{o: o, layout: o.Layout, log: o.Log, id: id, started: o.Now(), manage: map[uint64]bool{}, accountSeen: map[string]AccountSeen{}}
	d.t = sval.New(conform.Facet(interfaces.Host, id.Node()))
	for _, s := range d.t.Facet().Services {
		for _, m := range s.Methods {
			if lv, ok := m.Annotations[interfaces.LevelKey]; ok {
				if txt, err := cbor.NewDecoder(lv).Text(); err == nil && txt == "manage" {
					d.manage[m.ID] = true
				}
			}
		}
	}
	if err := os.MkdirAll(d.layout.State, 0o700); err != nil {
		return nil, err
	}
	rec, err := ReadRecord(d.layout)
	if err != nil {
		return nil, err
	}
	d.apl.rec = rec
	d.sessions = newSessions(d)
	d.terms = newTerminals(d)
	d.queue = newQueue(d.layout.Queue, d.log, d.o.Now)
	d.urls = newURLs(d.layout.OpenRules, d.log, d.o.Now)
	return d, nil
}

// systemd reports whether systemd is there to ask: not in single mode.
func (d *Daemon) systemd() bool { return !d.layout.Single }

// Node is the host's node at the hub.
func (d *Daemon) Node() string { return d.id.Node() }

// hostName is what people call this host: the name it was enrolled by, else
// the start of its id. Its facets are titled by it, so that those of
// different hosts are told apart (rookery.clients.views.instances_titled).
func (d *Daemon) hostName() string {
	if d.id.Name != "" {
		return d.id.Name
	}
	return "host " + d.id.ID[:min(8, len(d.id.ID))]
}

// Quarantined returns the facets the hub currently quarantines for this
// host and why, keyed by facet name.
func (d *Daemon) Quarantined() map[string]string {
	d.mu.Lock()
	hub := d.hub
	q := maps.Clone(d.quarantined)
	d.mu.Unlock()
	if hub != nil {
		if live := hub.Quarantined(); len(live) > 0 {
			return live
		}
		if hub.Session() != nil {
			return nil
		}
	}
	return q
}

func (d *Daemon) setQuarantined(q map[string]string) {
	d.mu.Lock()
	prev := d.quarantined
	d.quarantined = maps.Clone(q)
	d.mu.Unlock()

	added := make([]string, 0, len(q))
	for name, reason := range q {
		if prev[name] != reason {
			added = append(added, name)
		}
	}
	sort.Strings(added)
	for _, name := range added {
		d.log.Warn("the hub quarantined a facet", "facet", name, "reason", q[name])
	}

	healed := make([]string, 0, len(prev))
	for name := range prev {
		if _, ok := q[name]; !ok {
			healed = append(healed, name)
		}
	}
	sort.Strings(healed)
	for _, name := range healed {
		d.log.Info("a quarantined facet was admitted by the hub", "facet", name)
	}
}

// Run serves until ctx ends: the local socket, the hub link with its
// reconnects, and the certificate's renewal.
func (d *Daemon) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d.mu.Lock()
	d.viewed = d.shownNow()
	d.mu.Unlock()
	hostFacet, err := d.facet(d.hubCaller)
	if err != nil {
		return err
	}
	conform.Titled(&hostFacet.Def, d.hostName(), "")
	auth, err := d.auth()
	if err != nil {
		return err
	}
	hub := node.New(node.Options{
		ID:           d.Node(),
		Auth:         auth,
		Session:      d.hubSession,
		Logger:       d.log,
		SchemaName:   d.Node(),
		Version:      d.o.Version,
		OnQuarantine: d.setQuarantined,
		// The hub holds no interface documents of its own for the host's
		// facets: the node brings those of the interfaces it implements.
		Interfaces: append(interfaces.Docs(interfaces.HostSide()...), filesiface.Interface()),
	})
	if _, err := hub.Add(ctx, hostFacet); err != nil {
		return err
	}
	files, err := d.filesFacet()
	if err != nil {
		return err
	}
	conform.Titled(&files.Def, d.hostName()+": files", "")
	if _, err := hub.Add(ctx, files); err != nil {
		return err
	}
	packagesFacet, err := d.packagesFacet()
	if err != nil {
		return err
	}
	conform.Titled(&packagesFacet.Def, d.hostName()+": packages", "")
	if _, err := hub.Add(ctx, packagesFacet); err != nil {
		return err
	}
	d.mu.Lock()
	d.hub = hub
	d.mu.Unlock()
	// Before the link: a facet added while the node connects can miss
	// the session's schema.
	d.svcs.mu.Lock()
	d.svcs.ctx = ctx
	d.svcs.mu.Unlock()
	defer d.stopServices()
	d.publishFeatures(ctx)
	if d.layout.Socket != "" {
		ln, err := d.listenLocal()
		if err != nil {
			return fmt.Errorf("the local socket %s: %w", d.layout.Socket, err)
		}
		defer ln.Close()
		go d.serveLocal(ctx, ln)
	}
	go d.sessions.tidy(ctx)
	go d.watchStorage(ctx)
	go func() { _, _ = d.build() }() // Host.status reports it
	defer d.sessions.shutdown()
	defer d.terms.shutdown()
	return d.link(ctx, hub)
}

// auth is the hub link's credential, ["link", credential].
func (d *Daemon) auth() (*wire.Auth, error) {
	cred := d.o.Credential
	if cred == nil {
		b, err := os.ReadFile(d.layout.Credential)
		if err != nil {
			return nil, fmt.Errorf("the hub credential: %w; enrol again with `rookery host join`", err)
		}
		cred = []byte(strings.TrimSpace(string(b)))
	}
	return &wire.Auth{Scheme: "link", Credentials: cbor.AppendText(nil, string(cred))}, nil
}

// link keeps the hub link up, redialing with backoff.
func (d *Daemon) link(ctx context.Context, n *node.Node) error {
	bmin, bmax := BackoffMin, BackoffMax
	if d.o.BackoffMin > 0 {
		bmin = d.o.BackoffMin
	}
	if d.o.BackoffMax > 0 {
		bmax = d.o.BackoffMax
	}
	backoff := bmin
	for ctx.Err() == nil {
		start := time.Now()
		err := d.connect(ctx, n)
		if ctx.Err() != nil {
			break
		}
		if errors.Is(err, errRelink) {
			d.log.Info(err.Error())
			backoff = bmin
			continue
		}
		if time.Since(start) > bmax {
			backoff = bmin
		}
		wait := jitter(backoff)
		d.log.Warn("the hub link is down; dialing again", "in", wait, "err", err)
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		backoff = min(backoff*2, bmax)
	}
	n.Close()
	return nil
}

// hubSession configures the hub link's session: after the hub's schema
// changes, every service is offered the hub facets its feature uses now.
func (d *Daemon) hubSession(c *session.Config) {
	bulk.Configure(c)
	prev := c.OnPeerSchemaUpdate
	c.OnPeerSchemaUpdate = func(ctx context.Context, ss *session.Session, u *session.PeerSchemaUpdate) error {
		if prev != nil {
			if err := prev(ctx, ss, u); err != nil {
				return err
			}
		}
		go d.offerUsesAll(context.WithoutCancel(ctx))
		return nil
	}
}

// jitter spreads a wait over 75% to 125% of d, so hosts that lost the
// hub together do not all dial at the same moment.
func jitter(d time.Duration) time.Duration {
	return d*3/4 + rand.N(d/2+1)
}

// linkInfo is how the hub link runs: the hub address it reached, its
// transport and its key exchange group (rookery.network.links.link_status).
type linkInfo struct {
	hub       string
	transport string
	group     string
	since     time.Time
}

// linkNow answers how the hub link runs now, nil while it is down.
func (d *Daemon) linkNow() *linkInfo {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.linked == nil {
		return nil
	}
	l := *d.linked
	return &l
}

// connect dials the hub once and holds the session until it ends.
func (d *Daemon) connect(ctx context.Context, n *node.Node) error {
	dctx, cancel := context.WithTimeout(ctx, DialTimeout)
	defer cancel()
	conn, li, err := d.dialLink(dctx)
	if err != nil {
		return err
	}
	// The node keeps its facets across sessions; each new session
	// carries them.
	if err := n.Connect(dctx, conn, true); err != nil {
		_ = conn.Close(status.Unavailable, "handshake failed")
		return fmt.Errorf("the hub refused the link: %w", err)
	}
	lctx, relink := context.WithCancel(ctx)
	defer relink()
	d.mu.Lock()
	d.linked, d.relink = li, relink
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.linked, d.relink = nil, nil
		d.mu.Unlock()
	}()
	// A reconnect carries the hub's schema again: the services' offers
	// follow it.
	d.offerUsesAll(ctx)
	d.log.Info("linked to the hub", "node", d.Node(), "hub", li.hub, "transport", li.transport, "group", li.group)
	if li.group != "" && !strings.Contains(li.group, "MLKEM") {
		d.log.Warn("the hub link settled on a classical key exchange", "group", li.group, "hub", li.hub)
	}
	err = n.Wait(lctx)
	if ctx.Err() == nil && lctx.Err() != nil {
		// set_hub asked for a new link: the next dial uses the new
		// address at once.
		n.Close()
		return errRelink
	}
	return err
}

// errRelink ends a link that set_hub replaced.
var errRelink = errors.New("the hub address changed; linking again")

// dialHub opens a transport connection to the hub of host.json, as
// dialLink does.
func (d *Daemon) dialHub(ctx context.Context) (transport.Conn, error) {
	c, _, err := d.dialLink(ctx)
	return c, err
}

// dialLink opens a transport connection to the hub of host.json: QUIC
// first, then WebSocket, as rookery.network.links says. It tries the
// primary address, then each fallback in order; a host that reached a
// fallback keeps the identity it has and does not reorder anything.
func (d *Daemon) dialLink(ctx context.Context) (transport.Conn, *linkInfo, error) {
	if d.o.Dial != nil {
		c, err := d.o.Dial(ctx)
		return c, &linkInfo{transport: "test", since: time.Now()}, err
	}
	d.mu.Lock()
	hub, fallbacks, pin := d.id.Hub, append([]string(nil), d.id.HubFallbacks...), d.id.Pin
	d.mu.Unlock()
	p, err := tlspin.Parse(pin)
	if err != nil {
		return nil, nil, fmt.Errorf("the hub's pin in host.json: %w", err)
	}
	dial := func(ctx context.Context, u string) (transport.Conn, *linkInfo, error) {
		if d.o.DialURL != nil {
			c, err := d.o.DialURL(ctx, u, pin)
			return c, &linkInfo{hub: u, transport: "test", since: time.Now()}, err
		}
		l, err := hubclient.DialLink(ctx, u, p, d.o.Link)
		if err != nil {
			return nil, nil, err
		}
		return l.Conn, &linkInfo{hub: u, transport: l.Transport, group: l.Group, since: time.Now()}, nil
	}
	var last error
	for _, u := range append([]string{hub}, fallbacks...) {
		if u == "" {
			continue
		}
		conn, li, err := dial(ctx, u)
		if err == nil {
			if u != hub {
				d.log.Info("reached the hub at a fallback", "hub", u)
			}
			return conn, li, nil
		}
		// A key that is not the pin is logged with the key it was shown
		// (in err), and the next address is tried.
		d.log.Warn("cannot link to the hub at this address", "hub", u, "err", err)
		last = err
	}
	if last == nil {
		last = errors.New("host.json names no hub address")
	}
	return nil, nil, last
}

// caller is who a call acts for.
type caller struct {
	// Principal is the hub's (user:…, node:…), or local:<account> on the
	// local socket.
	Principal string
	Groups    []string
	// Local is set on the local socket; Manage then says whether the
	// peer is root.
	Local  bool
	Manage bool
	UID    uint32
	PID    int32
}

// root reports whether the caller is root on the local socket, who sees
// every session.
func (c *caller) root() bool { return c.Local && c.Manage }

func (d *Daemon) hubCaller(call *session.ServerCall) (*caller, error) {
	d.mu.Lock()
	n := d.hub
	d.mu.Unlock()
	p, ok := n.Principal(call)
	if !ok {
		return nil, &session.Error{Code: status.Unauthenticated, Message: "the call names no principal"}
	}
	return &caller{Principal: p, Groups: n.Groups(call), Manage: true}, nil
}

// handler is a method's body.
type handler func(ctx context.Context, call *session.ServerCall, c *caller) (any, error)

// facet builds the host facet with the callers of one node.
func (d *Daemon) facet(who func(*session.ServerCall) (*caller, error)) (*node.Facet, error) {
	hs := map[string]session.Handler{}
	for name, h := range d.handlers() {
		hs[name] = d.wrap(h, who)
	}
	f, err := conform.Bind(interfaces.Host, d.Node(), hs)
	if err != nil {
		return nil, err
	}
	// The host brings the desktop and terminal assets of its views (rookery.hosts.host_clients.host_views).
	hostassets.AnnotateHost(&f.Def)
	d.showViews(&f.Def)
	return f, nil
}

func (d *Daemon) wrap(h handler, who func(*session.ServerCall) (*caller, error)) session.Handler {
	return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
		c, err := who(call)
		if err != nil {
			return nil, err
		}
		if c.Local && !c.Manage && d.manage[call.MethodID()] {
			return nil, d.t.Error(status.PermissionDenied, "this needs manage on the host: run it as root", "denied", "Denied",
				map[string]any{"need": d.t.Enum("Level.manage")})
		}
		out, err := h(ctx, call, c)
		return out, d.wire(err)
	})
}

// handlers are the methods rookeryd serves, by "Service.method".
func (d *Daemon) handlers() map[string]handler {
	return map[string]handler{
		"Host.status": d.status,
		"Host.stats":  d.stats,
		"Host.power":  d.power,
		"Host.update": d.update,

		"Host.updateRookeryd": d.updateRookeryd,
		"Host.setHub":         d.setHub,
		"Host.watchEvents":    d.watchEvents,

		"Desktop.reportWindow": d.reportWindow,
		"Desktop.watchWindows": d.watchWindows,

		"Sessions.list":           d.listSessions(false),
		"Sessions.listAll":        d.listSessions(true),
		"Sessions.open":           d.openSession(false),
		"Sessions.openPrivileged": d.openSession(true),
		"Sessions.get":            d.getSession,
		"Sessions.attach":         d.attach,
		"Sessions.output":         d.output,
		"Sessions.screen":         d.screen,
		"Sessions.write":          d.write,
		"Sessions.resize":         d.resize,
		"Sessions.signal":         d.signal,
		"Sessions.close":          d.closeSession,
		"Sessions.adopt":          d.adopt,
		"Sessions.exec":           d.exec(false),
		"Sessions.execPrivileged": d.exec(true),
		"Sessions.watch":          d.watchSessions,
		"Sessions.watchOnly":      d.watchOnly,

		"Files.stat":     d.fileStat(false),
		"Files.list":     d.fileList(false),
		"Files.read":     d.fileRead(false),
		"Files.write":    d.fileWrite(false),
		"Files.remove":   d.fileRemove(false),
		"Files.rename":   d.fileRename(false),
		"Files.accounts": d.fileAccounts,
		"Files.statAs":   d.fileStat(true),
		"Files.listAs":   d.fileList(true),
		"Files.readAs":   d.fileRead(true),
		"Files.writeAs":  d.fileWrite(true),
		"Files.removeAs": d.fileRemove(true),
		"Files.renameAs": d.fileRename(true),

		"Units.list": d.listUnits,
		"Units.get":  d.getUnit,
		"Units.act":  d.actUnit,
		"Logs.read":  d.readLogs,

		"Logs.follow": d.followLogs,

		"Processes.list":   d.listProcesses,
		"Processes.signal": d.signalProcess,

		"Apply.apply": d.apply,

		"Network.listeners": d.listeners,
		"Network.connect":   d.connectPort,
		"Network.ports":     d.ports,
		"Network.dial":      d.dialEndpoint,

		"Terminals.status":    d.terminalsStatus,
		"Terminals.templates": d.terminalTemplates,
		"Terminals.run":       d.terminalRun,
		"Terminals.send":      d.terminalSend,
		"Terminals.keys":      d.terminalKeys,
		"Terminals.wait":      d.terminalWait,
		"Terminals.interrupt": d.terminalInterrupt,
		"Terminals.put":       d.terminalPut,
		"Terminals.label":     d.terminalLabel,
		"Terminals.keep":      d.terminalKeep,
		"Terminals.kill":      d.terminalKill,

		"Queue.acquire": d.queueAcquire,
		"Queue.list":    d.queueList,
		"Queue.watch":   d.queueWatch,

		"Urls.open":    d.urlOpen,
		"Urls.pending": d.urlPending,
		"Urls.watch":   d.urlWatch,
		"Urls.dismiss": d.urlDismiss,

		"Docker.deploy":       d.dockerDeploy,
		"Docker.act":          d.dockerAct,
		"Docker.status":       d.dockerStatus,
		"Docker.logs":         d.dockerLogs,
		"Docker.projects":     d.dockerProjects,
		"Docker.volumes":      d.dockerVolumes,
		"Docker.volume":       d.dockerVolume,
		"Docker.createVolume": d.dockerCreateVolume,
		"Docker.removeVolume": d.dockerRemoveVolume,
	}
}

// Errors handlers return, turned into core codes by wire.
var (
	errInvalid      = errors.New("invalid")
	errNotFound     = errors.New("not found")
	errPrecondition = errors.New("precondition")
	errDenied       = errors.New("denied")
	errExists       = errors.New("exists")
	errAborted      = errors.New("aborted")
	errExhausted    = errors.New("exhausted")
	errOutOfRange   = errors.New("out of range")
	errUnavailable  = errors.New("unavailable")
	errDataLoss     = errors.New("data loss")
)

func message(err error, sentinel error) string {
	return strings.TrimPrefix(err.Error(), sentinel.Error()+": ")
}

// wire turns an error into a call error with a core code.
func (d *Daemon) wire(err error) error {
	if err == nil {
		return nil
	}
	var se *session.Error
	if errors.As(err, &se) {
		return se
	}
	var na *errNoAccount
	switch {
	case errors.As(err, &na):
		return d.precondition("host.no_account", na.Error(), "apply the host's profile, which makes its accounts")
	case errors.Is(err, errInvalid):
		return d.t.Invalid(nil, message(err, errInvalid))
	case errors.Is(err, errNotFound):
		return &session.Error{Code: status.NotFound, Message: message(err, errNotFound)}
	case errors.Is(err, errPrecondition):
		return d.precondition("host.state", message(err, errPrecondition), "")
	case errors.Is(err, errDenied):
		return &session.Error{Code: status.PermissionDenied, Message: message(err, errDenied)}
	case errors.Is(err, errExists):
		return &session.Error{Code: status.AlreadyExists, Message: message(err, errExists)}
	case errors.Is(err, errAborted):
		return &session.Error{Code: status.Aborted, Message: message(err, errAborted)}
	case errors.Is(err, errExhausted):
		return &session.Error{Code: status.ResourceExhausted, Message: message(err, errExhausted)}
	case errors.Is(err, errOutOfRange):
		return &session.Error{Code: status.OutOfRange, Message: message(err, errOutOfRange)}
	case errors.Is(err, errUnavailable):
		return &session.Error{Code: status.Unavailable, Message: message(err, errUnavailable)}
	case errors.Is(err, errDataLoss):
		return &session.Error{Code: status.DataLoss, Message: message(err, errDataLoss)}
	case errors.Is(err, context.Canceled):
		return &session.Error{Code: status.Cancelled, Message: "cancelled"}
	case errors.Is(err, context.DeadlineExceeded):
		return &session.Error{Code: status.DeadlineExceeded, Message: "deadline exceeded"}
	}
	d.log.Error("a call failed", "err", err)
	return &session.Error{Code: status.Internal, Message: err.Error()}
}

func (d *Daemon) precondition(reason, msg, fix string) error {
	f := map[string]any{"reason": reason, "message": msg}
	if fix != "" {
		f["fix"] = fix
	}
	return d.t.Error(status.FailedPrecondition, msg, "precondition", "Precondition", f)
}

// input reads a call's input as a struct of type typ.
func (d *Daemon) input(call *session.ServerCall, typ string) (map[string]any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	return d.t.Fields(typ, in)
}
