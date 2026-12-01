package hosts_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/interfaces/idl"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/release"
)

// bindRaw binds handlers by name to a facet definition, as conform.Bind
// does, for an interface document that is not the current one.
func bindRaw(t *testing.T, def *schema.Facet, hs map[string]session.Handler) *node.Facet {
	t.Helper()
	ids := map[string]uint64{}
	for _, s := range def.Services {
		for _, m := range s.Methods {
			ids[s.Name+"."+m.Name] = m.ID
		}
	}
	b := node.NewFacet(def.Name, def.Version)
	svc := b.Service("bind")
	names := make([]string, 0, len(hs))
	for n := range hs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		id, ok := ids[n]
		if !ok {
			t.Fatalf("%s has no method %s", def.Name, n)
		}
		svc.RawMethod(n, idl.Unit, idl.Unit, hs[n], node.MethodID(id))
	}
	f, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	f.Def = *def
	return f
}

// legacyHost is a host whose rookeryd predates Host.updateRookeryd: it
// claims an earlier rookery.host@1, and takes the program into a root
// process. When it has the program it "restarts" on it: it links again
// with the current interface and reports the program's SHA-256 as its
// build.
type legacyHost struct {
	t       *testing.T
	e       *testenv.Env
	nodeID  string
	cred    []byte
	mu      sync.Mutex
	command []string
	got     []byte
	old     *node.Node
}

func oldHostDoc(t *testing.T) *schema.Interface {
	t.Helper()
	prev, err := interfaces.Previous()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range prev {
		if p.Name == interfaces.Host.Name && hasMethod(p, "Host", "status") && !hasMethod(p, "Host", "updateRookeryd") {
			return p
		}
	}
	t.Fatal("no earlier rookery.host@1 without Host.updateRookeryd")
	return nil
}

func hasMethod(i *schema.Interface, svc, m string) bool {
	for _, s := range i.Services {
		if s.Name == svc {
			for _, x := range s.Methods {
				if x.Name == m {
					return true
				}
			}
		}
	}
	return false
}

func (l *legacyHost) status(ts *sval.Types, build []byte) session.Handler {
	return session.HandlerFunc(func(context.Context, *session.ServerCall) (any, error) {
		f := map[string]any{"id": value.UUID(hexID(l.t, strings.TrimPrefix(l.nodeID, "host."))), "hostname": "old", "version": "0.1.0",
			"os":       ts.MustStruct("OsInfo", map[string]any{"name": "ubuntu", "version": "24.04", "arch": runtime.GOARCH, "kernel": "6.8"}),
			"bootedAt": time.Unix(0, 0).UTC(), "type": ts.Enum("HostType.managed"), "features": []any{}, "roots": []any{}, "sessions": uint64(0)}
		if build != nil {
			f["build"] = build
		}
		return ts.MustStruct("HostStatus", f), nil
	})
}

func (l *legacyHost) link(t *testing.T) {
	iface := oldHostDoc(t)
	claim, err := iface.Hash()
	if err != nil {
		t.Fatal(err)
	}
	def := (&schema.Facet{Name: l.nodeID, Version: iface.Version, Types: iface.Types, Services: iface.Services, Sigils: iface.Sigils,
		Implements: claim, Retired: []schema.Retired{}, Annotations: schema.Annotations{}}).Canonical()
	ts := sval.New(def)
	sessionValue := func(state string, code *int64) value.Struct {
		f := map[string]any{"id": value.UUID{1}, "kind": ts.Enum("SessionKind.process"), "command": []any{}, "account": "root",
			"owner": "node:rookery", "participants": []any{}, "state": ts.Enum("SessionState." + state), "startedAt": time.Unix(0, 0).UTC(),
			"outputBytes": uint64(0)}
		if code != nil {
			f["exitCode"] = *code
		}
		return ts.MustStruct("Session", f)
	}
	f := bindRaw(t, def, map[string]session.Handler{
		"Host.status": l.status(ts, nil),
		"Sessions.openPrivileged": session.HandlerFunc(func(_ context.Context, call *session.ServerCall) (any, error) {
			in, _ := call.Input()
			r, _ := ts.Fields("OpenSessionAs", in)
			s, _ := ts.Fields("OpenSession", r["session"])
			l.mu.Lock()
			for _, a := range sval.List(s, "command") {
				l.command = append(l.command, a.(string))
			}
			l.mu.Unlock()
			return sessionValue("running", nil), nil
		}),
		"Sessions.attach": session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
			in, _ := call.Input()
			r, _ := ts.Fields("AttachRequest", in)
			tok, _ := r["input"].(value.Token)
			if err := call.Respond(ctx, ts.MustStruct("Attached", map[string]any{"session": sessionValue("running", nil), "offset": uint64(0), "output": value.Token(2)})); err != nil {
				return nil, err
			}
			got, err := io.ReadAll(call.Reader(uint64(tok)))
			if err != nil {
				return nil, err
			}
			l.mu.Lock()
			l.got = got
			l.mu.Unlock()
			w := call.Writer(ctx, 2)
			_, _ = w.Write([]byte("replaced\n"))
			if err := w.Close(); err != nil {
				return nil, err
			}
			// It restarts on the new program, which knows its build.
			go l.relink(t, got)
			return nil, nil
		}),
		"Sessions.get": session.HandlerFunc(func(context.Context, *session.ServerCall) (any, error) {
			return sessionValue("exited", new(int64)), nil
		}),
		"Sessions.close": session.HandlerFunc(func(context.Context, *session.ServerCall) (any, error) { return nil, nil }),
	})
	n, err := l.e.DialIn(l.nodeID, l.cred, f)
	if err != nil {
		t.Fatalf("the older host does not link: %v", err)
	}
	l.mu.Lock()
	l.old = n
	l.mu.Unlock()
}

func (l *legacyHost) relink(t *testing.T, program []byte) {
	time.Sleep(100 * time.Millisecond)
	l.mu.Lock()
	l.old.Close()
	l.mu.Unlock()
	sum := sha256.Sum256(program)
	ts := sval.New(conform.Facet(interfaces.Host, l.nodeID))
	f, err := conform.Bind(interfaces.Host, l.nodeID, map[string]session.Handler{"Host.status": l.status(ts, sum[:])})
	if err != nil {
		t.Error(err)
		return
	}
	if _, err := l.e.DialIn(l.nodeID, l.cred, f); err != nil {
		t.Error(err)
	}
}

func hexID(t *testing.T, s string) [16]byte {
	var id [16]byte
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		t.Fatalf("host id %q", s)
	}
	copy(id[:], b)
	return id
}

// A host whose rookeryd has no Host.updateRookeryd gets the program
// pushed into a root process, checked there against its SHA-256, and the
// job waits until it is back on the new build.
func TestUpdateRookerydPushesToAnOlderHost(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	prog := filepath.Join(t.TempDir(), "rookery")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\necho rookery 2.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := e.ServeOptions()
	o.Release = release.New("2.0.0", prog, t.TempDir())
	if err := release.SetAutoUpdate(e.Ctx, o.Platform, false); err != nil {
		t.Fatal(err)
	}
	h, err := o.Platform.Hosts().Create(e.Ctx, api.Host{Name: "old", Type: api.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	nodeID := hosts.NodeID(h.ID)
	link, err := hubctl.EnsureLink(e.Ctx, o.Platform, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	e.Serve(o, true)
	l := &legacyHost{t: t, e: e, nodeID: nodeID, cred: link.Credential}
	l.link(t)

	ada := e.Client(testenv.AdminToken)
	ht := sval.New(ada.Session().PeerFacet(hosts.Name))
	ctx, cancel := context.WithTimeout(e.Ctx, 30*time.Second)
	defer cancel()
	res, err := ada.Call(ctx, hosts.Name, "Actions.updateRookeryd", ht.MustStruct("RookerydUpdateRequest", map[string]any{"hosts": []any{value.UUID(h.ID)}, "force": false}))
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := ht.Fields("JobRef", res)
	jid, _ := ref["id"].(value.UUID)
	var j api.Job
	e.Eventually("the update job ends", func() bool {
		j, err = o.Platform.Jobs().Get(ctx, jid)
		return err == nil && j.State.Done()
	})
	if j.State != api.JobSucceeded {
		var log []string
		items, _ := o.Platform.Jobs().Log(ctx, jid, 0, 0)
		for _, l := range items {
			log = append(log, l.Level+": "+l.Text)
		}
		t.Fatalf("the update job %s: %+v\n%s", j.State, j.Failure, strings.Join(log, "\n"))
	}
	want, _ := os.ReadFile(prog)
	sum := sha256.Sum256(want)
	l.mu.Lock()
	defer l.mu.Unlock()
	if !bytes.Equal(l.got, want) {
		t.Fatalf("the host got %q", l.got)
	}
	if len(l.command) != 5 || l.command[0] != "/bin/sh" || l.command[4] != hex.EncodeToString(sum[:]) || !strings.Contains(l.command[2], "sha256sum -c") {
		t.Fatalf("the root process: %q", l.command)
	}
}

// With updates on link left on, serve's leader finds an older host that
// reports no build when it links, and updates it on its own, once.
func TestAnOlderHostIsUpdatedWhenItLinks(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	prog := filepath.Join(t.TempDir(), "rookery")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\necho rookery 2.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := e.ServeOptions()
	o.Release = release.New("2.0.0", prog, t.TempDir())
	o.AgentsEvery = 50 * time.Millisecond
	h, err := o.Platform.Hosts().Create(e.Ctx, api.Host{Name: "old", Type: api.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	nodeID := hosts.NodeID(h.ID)
	link, err := hubctl.EnsureLink(e.Ctx, o.Platform, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	e.Serve(o, true)
	l := &legacyHost{t: t, e: e, nodeID: nodeID, cred: link.Credential}
	l.link(t)

	q := api.JobQuery{Kinds: []string{"hosts.updateRookeryd"}}
	var jobs []api.Job
	e.Eventually("the update job is queued and ends", func() bool {
		page, err := o.Platform.Jobs().List(e.Ctx, q)
		jobs = page.Jobs
		return err == nil && len(jobs) > 0 && jobs[0].State.Done()
	})
	if jobs[0].State != api.JobSucceeded {
		t.Fatalf("the update job %s: %+v", jobs[0].State, jobs[0].Failure)
	}
	want, _ := os.ReadFile(prog)
	l.mu.Lock()
	got := l.got
	l.mu.Unlock()
	if !bytes.Equal(got, want) {
		t.Fatalf("the host got %q", got)
	}
	// Back on the new build, it is not updated again.
	time.Sleep(500 * time.Millisecond)
	page, err := o.Platform.Jobs().List(e.Ctx, q)
	if err != nil || len(page.Jobs) != 1 {
		t.Fatalf("update jobs: %d, %v", len(page.Jobs), err)
	}
}
