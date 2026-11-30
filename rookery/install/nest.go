package install

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/localsock"
)

// The server as a nest of its own (--nest): a host whose rookeryd runs
// beside the hub and rookery serve, on the server's own Nebula, so a
// one-machine set-up can make machines.

// DefaultNestFeatures are the self-nest's features unless --nest-feature
// names others.
var DefaultNestFeatures = []string{"incus/server", "docker/engine"}

// NestApplyTimeout bounds the self-nest's first apply, which installs
// the engines.
const NestApplyTimeout = 15 * time.Minute

// nest reports whether the server is, or becomes, a nest of its own.
func (i *Installer) nest() bool {
	if i.a.Nest {
		return true
	}
	_, err := os.Stat(i.layout().Identity)
	return err == nil
}

func (i *Installer) layout() hostd.Layout {
	if i.o.NestLayout != nil {
		return *i.o.NestLayout
	}
	return hostd.SystemLayout()
}

// NestName is the self-nest's name: --nest-name, else the first label of
// the server's host name.
func (a *Answers) nestName() string {
	if a.NestName != "" {
		return a.NestName
	}
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(h, ".")
	return h
}

func (a *Answers) nestFeatures() []string {
	if len(a.NestFeatures) > 0 {
		return a.NestFeatures
	}
	return DefaultNestFeatures
}

func (i *Installer) nestPlan() string {
	if !i.a.Nest {
		return "keep this server's own host and its rookeryd (" + HostdUnit + ") as they are"
	}
	return "this server as the nest " + i.a.nestName() + " with " + strings.Join(i.a.nestFeatures(), ", ") +
		", its rookeryd (" + HostdUnit + ") on the server's Nebula, applied once"
}

// local is a session on rookery serve's local socket.
type local struct {
	n *node.Node
}

func (l *local) types(facet string) (*sval.Types, error) {
	f := l.n.Session().PeerFacet(facet)
	if f == nil {
		return nil, fmt.Errorf("rookery serve publishes no %s on its local socket", facet)
	}
	return sval.New(f), nil
}

func (l *local) call(ctx context.Context, facet, method string, in any) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, localsock.Timeout)
	defer cancel()
	return l.n.Call(ctx, facet, method, in)
}

// host is the host's HostInfo, or nil when Rookery has no such host.
func (l *local) host(ctx context.Context, id [16]byte) (map[string]any, *sval.Types, error) {
	t, err := l.types("rookery.hosts")
	if err != nil {
		return nil, nil, err
	}
	res, err := l.call(ctx, "rookery.hosts", "Hosts.get", value.UUID(id))
	if session.Code(err) == status.NotFound {
		return nil, t, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("the host: %w", err)
	}
	f, err := t.Fields("HostInfo", res)
	return f, t, err
}

// Nest runs the nest step alone, against the local socket and the
// layout of o: what a test of the self-nest runs.
func Nest(ctx context.Context, o Options) (string, error) {
	if o.System == nil {
		o.System = Exec{}
	}
	i := &Installer{o: o, a: o.Answers, sys: o.System, out: io.Discard}
	return i.nestStep(ctx)
}

func (i *Installer) nestStep(ctx context.Context) (string, error) {
	l := i.layout()
	n, err := localsock.Dial(ctx, i.socket())
	if err != nil {
		return "", err
	}
	defer n.Close()
	ls := &local{n}
	id, err := hostd.LoadIdentity(l.Identity)
	if err != nil {
		if _, serr := os.Stat(l.Identity); serr == nil {
			return "", err
		}
		id = nil
	}
	var info map[string]any
	if id != nil {
		hid, _ := hex.DecodeString(id.ID)
		var key [16]byte
		copy(key[:], hid)
		if info, _, err = ls.host(ctx, key); err != nil {
			return "", err
		}
		if info == nil {
			// Removed in Rookery: the files name a host that is gone.
			if err := i.dropNest(ctx, l); err != nil {
				return "", err
			}
			if !i.a.Nest {
				return "the host " + id.Name + " was removed from Rookery; its rookeryd is stopped", nil
			}
			id = nil
		}
	}
	enrolled := false
	if id == nil {
		if id, err = i.enrolNest(ctx, ls, l); err != nil {
			return "", err
		}
		enrolled = true
	}
	changed, err := i.hostdUnit(ctx, enrolled)
	if err != nil {
		return "", err
	}
	var key [16]byte
	hid, _ := hex.DecodeString(id.ID)
	copy(key[:], hid)
	var t *sval.Types
	if err := poll(ctx, "the host "+id.Name+" online at the hub", ReadyTimeout, time.Second, func(ctx context.Context) error {
		var err error
		if info, t, err = ls.host(ctx, key); err != nil {
			return err
		}
		if info == nil {
			return errors.New("the host is gone")
		}
		if st := t.EnumName(info["state"]); st != "online" {
			return errors.New(st)
		}
		return nil
	}); err != nil {
		return "", fmt.Errorf("%w; see journalctl -u %s", err, HostdUnit)
	}
	detail := "enrolled as " + id.Name
	if !enrolled {
		detail = id.Name + ", online"
		if changed {
			detail += ", rookeryd restarted"
		}
	}
	applied := false
	if a, ok := info["applied"]; ok && a != nil {
		af, _ := t.Fields("AppliedInfo", a)
		applied, _ = af["ok"].(bool)
	}
	if applied || !i.a.Nest {
		return detail, nil
	}
	job, err := i.applyNest(ctx, ls, t, key)
	if err != nil {
		return "", err
	}
	return detail + ", applied (job " + job + ")", nil
}

func (i *Installer) socket() string {
	if i.o.Socket != "" {
		return i.o.Socket
	}
	return config.SocketPath
}

// enrolNest adds the server as a host on the local socket, and writes
// host.json and the hub credential. The mesh files stay the control
// host's.
func (i *Installer) enrolNest(ctx context.Context, ls *local, l hostd.Layout) (*hostd.Identity, error) {
	t, err := ls.types("rookery.local")
	if err != nil {
		return nil, err
	}
	fl := []any{}
	for _, f := range i.a.nestFeatures() {
		fl = append(fl, f)
	}
	name := i.a.nestName()
	in, err := t.Struct("NestRequest", map[string]any{"name": name, "features": fl})
	if err != nil {
		return nil, err
	}
	res, err := ls.call(ctx, "rookery.local", "Local.enrolNest", in)
	if err != nil {
		if session.Code(err) == status.AlreadyExists {
			return nil, fmt.Errorf("%w: pass --nest-name with another name, or remove that host first (rookery host remove %s)", err, name)
		}
		return nil, fmt.Errorf("enrol this server as a nest: %w", err)
	}
	f, err := t.Fields("Nest", res)
	if err != nil {
		return nil, err
	}
	hid, _ := f["id"].(value.UUID)
	pin, _ := f["pin"].([]byte)
	cred, _ := f["credential"].([]byte)
	hub := sval.String(f, "hub")
	if u, err := url.Parse(hub); err == nil && u.Host != "" {
		hub = "https://" + u.Host
	}
	for _, d := range []string{filepath.Dir(l.Identity), filepath.Dir(l.Credential)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	if err := config.WriteFile(l.Credential, cred, 0o600); err != nil {
		return nil, err
	}
	id := &hostd.Identity{ID: hex.EncodeToString(hid[:]), Name: name, Hub: hub, Pin: hex.EncodeToString(pin)}
	// host.json last: its presence says the host is enrolled.
	if err := config.Write(l.Identity, id, 0o644); err != nil {
		return nil, err
	}
	return id, nil
}

// hostdUnit installs and starts rookeryd, restarting it when its unit,
// the binary or the enrolment changed. Unlike StartHost it leaves the
// mesh's unit alone: that is the server's.
func (i *Installer) hostdUnit(ctx context.Context, enrolled bool) (bool, error) {
	if i.o.NestLayout != nil {
		return false, nil // a test's rookeryd runs in its process
	}
	if _, err := os.Lstat(BoxPath); os.IsNotExist(err) {
		if err := os.Symlink(BinaryPath, BoxPath); err != nil {
			return false, err
		}
	}
	unitChanged, err := writeIfChanged(filepath.Join(UnitDir, HostdUnit), []byte(hostdUnit()), 0o644)
	if err != nil {
		return false, err
	}
	if unitChanged {
		if _, err := i.run(ctx, "systemctl", "daemon-reload"); err != nil {
			return false, err
		}
	}
	if _, err := i.run(ctx, "systemctl", "enable", HostdUnit); err != nil {
		return false, err
	}
	verb := "start"
	restart := unitChanged || i.binaryChanged || enrolled
	if restart {
		verb = "restart"
	}
	if _, err := i.run(ctx, "systemctl", verb, HostdUnit); err != nil {
		return false, fmt.Errorf("%w; see journalctl -u %s", err, HostdUnit)
	}
	return restart, nil
}

// dropNest stops rookeryd and removes the files of a host Rookery no
// longer has.
func (i *Installer) dropNest(ctx context.Context, l hostd.Layout) error {
	if i.o.NestLayout == nil {
		_, _ = i.run(ctx, "systemctl", "disable", "--now", HostdUnit)
	}
	for _, p := range []string{l.Identity, l.Credential} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// applyNest applies the self-nest's profile and waits for the job.
func (i *Installer) applyNest(ctx context.Context, ls *local, t *sval.Types, id [16]byte) (string, error) {
	in, err := t.Struct("ApplyRequest", map[string]any{"host": value.UUID(id), "check": false, "tags": []any{}})
	if err != nil {
		return "", err
	}
	res, err := ls.call(ctx, "rookery.hosts", "Actions.apply", in)
	if err != nil {
		return "", fmt.Errorf("apply this server's profile: %w", err)
	}
	ref, err := t.Fields("JobRef", res)
	if err != nil {
		return "", err
	}
	jid, _ := ref["id"].(value.UUID)
	job := hex.EncodeToString(jid[:])
	jt, err := ls.types("rookery.jobs")
	if err != nil {
		return "", err
	}
	var failure string
	err = poll(ctx, "the apply (job "+job+")", NestApplyTimeout, 2*time.Second, func(ctx context.Context) error {
		res, err := ls.call(ctx, "rookery.jobs", "Jobs.get", jid)
		if err != nil {
			return err
		}
		f, err := jt.Fields("Job", res)
		if err != nil {
			return err
		}
		switch st := jt.EnumName(f["state"]); st {
		case "succeeded":
			return nil
		case "failed", "cancelled":
			failure = st
			if ff, err := jt.Fields("Failure", f["failure"]); err == nil && sval.String(ff, "message") != "" {
				failure = sval.String(ff, "message")
			}
			return nil
		default:
			return errors.New(st)
		}
	})
	if err != nil {
		return "", err
	}
	if failure != "" {
		return "", fmt.Errorf("the apply (job %s) failed: %s; once signed in, rookery job watch %s shows why; the install applies it again when run with --nest", job, failure, job)
	}
	return job, nil
}
