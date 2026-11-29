package hostd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/interfaces/idl"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/provision"
)

// Timeouts of the hub link.
const (
	DialTimeout = 30 * time.Second
	BackoffMin  = time.Second
	BackoffMax  = 30 * time.Second
)

// Options configure a Daemon.
type Options struct {
	Layout  Layout
	Version string
	Log     *slog.Logger
	// Dial, if set, replaces dialing the hub of host.json (tests).
	Dial func(ctx context.Context) (transport.Conn, error)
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
	// the node offers, by type (tests, with fake engines); else Incus and
	// Docker on their local sockets.
	Provisioners map[string]machine.Provisioner
}

// Daemon is a running rookeryd.
type Daemon struct {
	o      Options
	layout Layout
	log    *slog.Logger
	id     *Identity
	t      *sval.Types
	manage map[uint64]bool // method IDs that need manage

	smu      sync.Mutex // secrets.json and registries.json
	mu       sync.Mutex
	set      Settings
	hub      *node.Node
	started  time.Time
	sessions *sessions
	channel  *channel
	services *services
	mesh     *meshState
	cpu      cpuSample
	apl      applyState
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
	d := &Daemon{o: o, layout: o.Layout, log: o.Log, id: id, started: o.Now(), manage: map[uint64]bool{}}
	d.t = sval.New(conform.Facet(interfaces.Host, id.Node()))
	for _, s := range d.t.Facet().Services {
		for _, m := range s.Methods {
			if lv, ok := m.Annotations[idl.LevelKey]; ok {
				if txt, err := cbor.NewDecoder(lv).Text(); err == nil && txt == string(idl.Manage) {
					d.manage[m.ID] = true
				}
			}
		}
	}
	if err := d.Reload(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(d.layout.State, 0o700); err != nil {
		return nil, err
	}
	d.sessions = newSessions(d)
	var err error
	if d.channel, err = d.openChannel(); err != nil {
		return nil, err
	}
	d.services = newServices(d)
	d.mesh = newMeshState(d)
	d.loadApplied()
	return d, nil
}

// Reload reads rookeryd.json again (SIGHUP).
func (d *Daemon) Reload() error {
	s, err := LoadSettings(d.layout.Settings)
	if err != nil {
		return err
	}
	if d.layout.Single && s.Systemd == nil {
		off := false
		s.Systemd = &off
	}
	d.mu.Lock()
	d.set = s
	d.mu.Unlock()
	return nil
}

func (d *Daemon) settings() Settings {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.set
}

// systemd reports whether systemd is there to ask.
func (d *Daemon) systemd() bool {
	if s := d.settings().Systemd; s != nil {
		return *s
	}
	return !d.layout.Single
}

// Node is the host's node at the hub.
func (d *Daemon) Node() string { return d.id.Node() }

// Run serves until ctx ends: the local socket, the hub link with its
// reconnects, and the certificate's renewal.
func (d *Daemon) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hostFacet, err := d.facet(d.hubCaller)
	if err != nil {
		return err
	}
	auth, err := d.auth()
	if err != nil {
		return err
	}
	hub := node.New(node.Options{ID: d.Node(), Auth: auth, Session: bulk.Configure, Logger: d.log, SchemaName: d.Node(), Version: d.o.Version})
	if _, err := hub.Add(ctx, hostFacet); err != nil {
		return err
	}
	d.mu.Lock()
	d.hub = hub
	d.mu.Unlock()
	d.publishOffers(ctx)
	if d.layout.Socket != "" {
		ln, err := d.listenLocal()
		if err != nil {
			return fmt.Errorf("the local socket %s: %w", d.layout.Socket, err)
		}
		defer ln.Close()
		go d.serveLocal(ctx, ln)
	}
	go d.sessions.tidy(ctx)
	go d.mesh.run(ctx)
	defer d.sessions.shutdown()
	return d.link(ctx, hub)
}

// auth is the hub link's credential, ["link", credential].
func (d *Daemon) auth() (*wire.Auth, error) {
	cred := d.o.Credential
	if cred == nil {
		path := d.id.CredentialFile
		if path == "" {
			path = d.layout.Credential
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("the hub credential: %w; enrol again with `rookery host join`", err)
		}
		cred = []byte(strings.TrimSpace(string(b)))
	}
	return &wire.Auth{Scheme: "link", Credentials: cbor.AppendText(nil, string(cred))}, nil
}

// link keeps the hub link up, redialing with backoff.
func (d *Daemon) link(ctx context.Context, n *node.Node) error {
	backoff := BackoffMin
	for ctx.Err() == nil {
		start := time.Now()
		err := d.connect(ctx, n)
		if ctx.Err() != nil {
			break
		}
		if time.Since(start) > BackoffMax {
			backoff = BackoffMin
		}
		d.log.Warn("the hub link is down; dialing again", "in", backoff, "err", err)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, BackoffMax)
	}
	n.Close()
	return nil
}

// connect dials the hub once and holds the session until it ends.
func (d *Daemon) connect(ctx context.Context, n *node.Node) error {
	dctx, cancel := context.WithTimeout(ctx, DialTimeout)
	defer cancel()
	var conn transport.Conn
	var err error
	if d.o.Dial != nil {
		conn, err = d.o.Dial(dctx)
	} else {
		var pin []byte
		if pin, err = tlspin.Parse(d.id.Pin); err != nil {
			return fmt.Errorf("the hub's pin in host.json: %w", err)
		}
		conn, err = hubclient.Dial(dctx, d.id.Hub, pin, nil)
	}
	if err != nil {
		return err
	}
	// The node keeps its facets across sessions; each new session
	// carries them.
	if err := n.Connect(dctx, conn, true); err != nil {
		_ = conn.Close(status.Unavailable, "handshake failed")
		return fmt.Errorf("the hub refused the link: %w", err)
	}
	d.log.Info("linked to the hub", "node", d.Node())
	return n.Wait(ctx)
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
	return conform.Bind(interfaces.Host, d.Node(), hs)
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
		"Host.status":     d.status,
		"Host.stats":      d.stats,
		"Host.power":      d.power,
		"Host.screenshot": d.screenshot,

		"Actions.list":          d.listActions,
		"Actions.run":           d.runAction(false),
		"Actions.runPrivileged": d.runAction(true),
		"Actions.choices":       d.actionChoices,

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

		"Files.stat":   d.fileStat,
		"Files.list":   d.fileList,
		"Files.read":   d.fileRead,
		"Files.write":  d.fileWrite,
		"Files.remove": d.fileRemove,

		"Units.list": d.listUnits,
		"Units.get":  d.getUnit,
		"Units.act":  d.actUnit,
		"Logs.read":  d.readLogs,

		"Logs.follow": d.followLogs,

		"Processes.list":   d.listProcesses,
		"Processes.signal": d.signalProcess,

		"Secrets.put":       d.putSecrets,
		"Secrets.list":      d.listSecrets,
		"Secrets.remove":    d.removeSecrets,
		"Registries.put":    d.putRegistries,
		"Registries.list":   d.listRegistries,
		"Registries.remove": d.removeRegistries,

		"Apply.apply": d.apply,

		"Mesh.status":    d.meshStatus,
		"Mesh.configure": d.meshConfigure,
		"Mesh.confirm":   d.meshConfirm,
		"Mesh.renew":     d.meshRenew,

		"Services.list": d.listServices,

		"Network.listeners": d.listeners,
		"Network.connect":   d.connectPort,
		"Network.dial":      d.dialEndpoint,

		"Channel.read":    d.readChannel,
		"Channel.listen":  d.listenChannel,
		"Channel.publish": d.publishChannel,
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
		return d.precondition("host.no_account", na.Error(), "apply the host's profile, or name the account in "+d.layout.Settings)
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
