package services_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/dockerhost/dockerfake"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/services"
)

func TestImplementsServicesInterface(t *testing.T) {
	f, err := services.Build(facet.Deps{Platform: platformfake.New().Open()})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Services)
}

// world is rookery serve with a host whose rookeryd runs in this process
// on a fake docker.
type world struct {
	e    *testenv.Env
	p    api.Platform
	ada  *node.Node
	t    *sval.Types
	host api.Host
	dir  string
	fake *dockerfake.Fake
}

func newWorld(t *testing.T, docker bool) *world {
	t.Helper()
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	e.Serve(o, true)
	h, err := o.Platform.Hosts().Create(e.Ctx, api.Host{Name: "studio", Type: api.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.Platform.Mesh().Allocate(e.Ctx, api.MeshOwner{Kind: api.MeshOwnerHost, ID: hexID(h.ID)},
		api.MeshRange{First: netip.MustParseAddr("100.64.0.7"), Last: netip.MustParseAddr("100.64.0.7")}); err != nil {
		t.Fatal(err)
	}
	nodeID := authority.HostNode(h.ID)
	link, err := hubctl.EnsureLink(e.Ctx, o.Platform, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	l := hostd.SingleLayout(dir)
	if docker {
		if err := hostd.WriteAppliedRecord(l, "managed", "docker/engine"); err != nil {
			t.Fatal(err)
		}
	}
	fake := dockerfake.New(t.TempDir())
	id := &hostd.Identity{ID: strings.TrimPrefix(nodeID, "host."), Name: "studio"}
	d, err := hostd.New(hostd.Options{Layout: l, Version: "test", Log: e.Log, Identity: id, Credential: link.Credential, Dial: e.Dial,
		Docker: fake, Provisioners: map[string]machine.Provisioner{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(e.Ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("rookeryd did not stop within 10 s")
		}
	})
	ada := e.Client(testenv.AdminToken)
	e.Eventually("ada sees the services and the host", func() bool { return testenv.Sees(ada, services.Name) && testenv.Sees(ada, nodeID) })
	w := &world{e: e, p: o.Platform, ada: ada, t: sval.New(ada.Session().PeerFacet(services.Name)), host: h, dir: dir, fake: fake}
	// rookery serve has its own session at the hub, which learns of the host's rookeryd on its own time.
	e.Eventually("rookery serve sees the host", func() bool {
		_, err := w.call("Volumes.get", w.t.MustStruct("VolumeRef", map[string]any{"host": value.UUID(h.ID), "name": "none"}))
		return code(err) != status.Unavailable
	})
	return w
}

func hexID(id [16]byte) string {
	const digits = "0123456789abcdef"
	b := make([]byte, 32)
	for i, x := range id {
		b[2*i], b[2*i+1] = digits[x>>4], digits[x&15]
	}
	return string(b)
}

func (w *world) call(method string, in any) (any, error) {
	ctx, cancel := context.WithTimeout(w.e.Ctx, 15*time.Second)
	defer cancel()
	return w.ada.Call(ctx, services.Name, method, in)
}

func (w *world) must(t *testing.T, method string, in any) map[string]any {
	t.Helper()
	out, err := w.call(method, in)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	if out == nil {
		return nil
	}
	if m, ok := out.(value.Struct); ok {
		return sval.AnyMap(sval.ToPlain(w.t.Facet(), typeOf(w.t, method), m))
	}
	return map[string]any{"value": out}
}

// typeOf is a method's output type.
func typeOf(t *sval.Types, method string) schema.TypeRef {
	svc, m, _ := strings.Cut(method, ".")
	for _, s := range t.Facet().Services {
		if s.Name != svc {
			continue
		}
		for _, x := range s.Methods {
			if x.Name == m {
				return x.Output
			}
		}
	}
	panic(method)
}

func (w *world) spec(t *testing.T, plain map[string]any) any {
	t.Helper()
	s, err := services.SpecFromPlain(plain)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Value(w.t)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// job waits for a job to end and answers its state.
func (w *world) job(t *testing.T, ref map[string]any) api.Job {
	t.Helper()
	id, err := parseHex(ref["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	var j api.Job
	w.e.Eventually("the job ends", func() bool {
		j, err = w.p.Jobs().Get(w.e.Ctx, id)
		return err == nil && j.State.Done()
	})
	return j
}

func (w *world) jobLog(t *testing.T, j api.Job) string {
	items, err := w.p.Jobs().Log(w.e.Ctx, j.ID, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, it := range items {
		b.WriteString(it.Text + "\n")
	}
	return b.String()
}

func parseHex(s string) ([16]byte, error) {
	var out [16]byte
	if len(s) != 32 {
		return out, errors.New("not 32 hex digits")
	}
	for i := 0; i < 16; i++ {
		var v byte
		for _, c := range s[2*i : 2*i+2] {
			v <<= 4
			switch {
			case c >= '0' && c <= '9':
				v |= byte(c - '0')
			case c >= 'a' && c <= 'f':
				v |= byte(c-'a') + 10
			default:
				return out, errors.New("not hex")
			}
		}
		out[i] = v
	}
	return out, nil
}

func code(err error) status.Code {
	var se *session.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return 0
}

func webSpec() map[string]any {
	return map[string]any{"image": "nginx:1.27", "command": []any{}, "entrypoint": []any{},
		"env": []any{
			map[string]any{"name": "GREETING", "value": map[string]any{"literal": "hi"}},
			map[string]any{"name": "TOKEN", "value": map[string]any{"secret": map[string]any{"name": "web-token"}}},
		},
		"ports":  []any{map[string]any{"container": 80, "host": 8080}},
		"mounts": []any{map[string]any{"kind": "named", "target": "/data", "volume": "web-data", "readOnly": false}},
		"files":  []any{map[string]any{"path": "/etc/nginx/conf.d/site.conf", "content": "server {}"}}}
}

func TestServiceLifecycle(t *testing.T) {
	w := newWorld(t, true)
	host := value.UUID(w.host.ID)

	// Create, then a second revision.
	svc := w.must(t, "Services.create", w.t.MustStruct("CreateService", map[string]any{"name": "web", "host": host, "spec": w.spec(t, webSpec())}))
	if svc["revision"] != uint64(1) || svc["state"] != "draft" || svc["level"] != "manage" {
		t.Fatalf("%v", svc)
	}
	id, _ := parseHex(svc["id"].(string))
	sid := value.UUID(id)
	if _, err := w.call("Services.create", w.t.MustStruct("CreateService", map[string]any{"name": "web", "host": host, "spec": w.spec(t, webSpec())})); code(err) != status.AlreadyExists {
		t.Fatal(err)
	}
	bad := webSpec()
	bad["ports"] = []any{map[string]any{"container": 0}}
	if _, err := w.call("Services.create", w.t.MustStruct("CreateService", map[string]any{"name": "bad", "host": host, "spec": w.spec(t, bad)})); code(err) != status.InvalidArgument {
		t.Fatal(err)
	}
	two := webSpec()
	two["image"] = "nginx:1.28"
	rev := w.must(t, "Services.put", w.t.MustStruct("PutSpec", map[string]any{"id": sid, "base": uint64(1), "spec": w.spec(t, two), "note": "newer nginx"}))
	if rev["revision"] != uint64(2) || rev["by"] != "user:ada" {
		t.Fatalf("%v", rev)
	}
	if _, err := w.call("Services.put", w.t.MustStruct("PutSpec", map[string]any{"id": sid, "base": uint64(1), "spec": w.spec(t, two)})); code(err) != status.Aborted {
		t.Fatal(err)
	}
	revs, err := w.call("Services.revisions", w.t.MustStruct("RevisionQuery", map[string]any{"id": sid}))
	if err != nil || len(revs.([]any)) != 2 {
		t.Fatalf("%v %v", err, revs)
	}

	// A deploy without the secret fails and says why.
	ref := w.must(t, "Deploys.deploy", w.t.MustStruct("DeployRequest", map[string]any{"id": sid, "pull": false}))
	j := w.job(t, ref)
	if j.State != api.JobFailed || !strings.Contains(j.Failure.Message, "web-token") {
		t.Fatalf("%+v", j)
	}
	if err := w.p.Secrets().Set(w.e.Ctx, api.SecretKey{Namespace: services.SecretNamespace, Name: "web-token"}, []byte("t0ken$"), "user:ada"); err != nil {
		t.Fatal(err)
	}
	ref = w.must(t, "Deploys.deploy", w.t.MustStruct("DeployRequest", map[string]any{"id": sid, "pull": true}))
	if j = w.job(t, ref); j.State != api.JobSucceeded {
		t.Fatalf("%+v\n%s", j, w.jobLog(t, j))
	}
	if log := w.jobLog(t, j); !strings.Contains(log, "made the volume web-data") || !strings.Contains(log, "Started") || strings.Contains(log, "t0ken") {
		t.Fatal(log)
	}
	idHex := hexID(id)
	compose, err := os.ReadFile(filepath.Join(w.dir, "services", idHex, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), "image: nginx:1.28") || !strings.Contains(string(compose), "host_ip: 100.64.0.7") || strings.Contains(string(compose), "t0ken") {
		t.Fatal(string(compose))
	}
	ctr := w.fake.Containers()["rookery-"+idHex+"-app-1"]
	if len(ctr.Env) != 1 || ctr.Env[0] != "TOKEN=t0ken$" {
		t.Fatalf("%+v", ctr)
	}
	got := w.must(t, "Services.get", sid)
	if got["state"] != "running" || got["deployed"].(map[string]any)["revision"] != uint64(2) {
		t.Fatalf("%v", got)
	}
	st := w.must(t, "Deploys.status", sid)
	if st["state"] != "running" || len(st["containers"].([]any)) != 1 {
		t.Fatalf("%v", st)
	}
	port := st["containers"].([]any)[0].(map[string]any)["ports"].([]any)[0].(map[string]any)
	if port["reach"] != "100.64.0.7" || port["host"] != uint64(8080) {
		t.Fatalf("%v", port)
	}
	term := w.must(t, "Deploys.terminal", w.t.MustStruct("TerminalRequest", map[string]any{"id": sid}))
	if term["container"] != "rookery-"+idHex+"-app-1" || term["facet"] != "host."+hexID(w.host.ID) {
		t.Fatalf("%v", term)
	}

	// Logs.
	ctx, cancel := context.WithTimeout(w.e.Ctx, 10*time.Second)
	defer cancel()
	cc, err := w.ada.Open(ctx, services.Name, "Deploys.logs", w.t.MustStruct("ServiceLogs", map[string]any{"id": sid, "follow": false}), nil)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for {
		v, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err, cc.Wait(ctx))
		}
		li, _ := w.t.Fields("LogItem", v)
		lines = append(lines, sval.String(li, "text"))
	}
	if err := cc.Wait(ctx); err != nil || len(lines) != 1 || lines[0] != "hello from app" {
		t.Fatalf("%v %q", err, lines)
	}

	// Stop, then roll back to revision 1.
	if j = w.job(t, w.must(t, "Deploys.stop", sid)); j.State != api.JobSucceeded {
		t.Fatalf("%+v", j)
	}
	if got = w.must(t, "Services.get", sid); got["state"] != "stopped" {
		t.Fatalf("%v", got)
	}
	if j = w.job(t, w.must(t, "Deploys.rollback", w.t.MustStruct("RollbackRequest", map[string]any{"id": sid}))); j.State != api.JobSucceeded {
		t.Fatalf("%+v", j)
	}
	if got = w.must(t, "Services.get", sid); got["deployed"].(map[string]any)["revision"] != uint64(1) || got["image"] != "nginx:1.28" {
		t.Fatalf("%v", got)
	}

	// Volumes: the service's is in use; another is made, kept off, pruned.
	vols, err := w.call("Volumes.list", w.t.MustStruct("VolumeQuery", map[string]any{"host": host, "all": false, "sizes": true}))
	if err != nil || len(vols.([]any)) != 1 {
		t.Fatalf("%v %v", err, vols)
	}
	v := sval.AnyMap(sval.ToPlain(w.t.Facet(), typeOf(w.t, "Volumes.get"), vols.([]any)[0]))
	if v["name"] != "web-data" || v["managed"] != true || v["keep"] != true || len(v["services"].([]any)) != 1 {
		t.Fatalf("%v", v)
	}
	if _, err := w.call("Volumes.remove", w.t.MustStruct("VolumeRef", map[string]any{"host": host, "name": "web-data"})); code(err) != status.FailedPrecondition {
		t.Fatal(err)
	}
	// The fake engine chowns for real, which an unprivileged test can only
	// do to its own user.
	owner := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	nv := w.must(t, "Volumes.create", w.t.MustStruct("CreateVolume", map[string]any{"host": host, "name": "scratch", "owner": owner, "labels": map[string]any{}}))
	if nv["owner"] != owner || nv["keep"] != true {
		t.Fatalf("%v", nv)
	}
	pruned, err := w.call("Volumes.prune", w.t.MustStruct("PruneVolumes", map[string]any{"host": host, "dryRun": true}))
	if err != nil || len(pruned.([]any)) != 1 || pruned.([]any)[0] != "scratch" {
		t.Fatalf("%v %v", err, pruned)
	}
	if _, err := w.call("Volumes.prune", w.t.MustStruct("PruneVolumes", map[string]any{"host": host, "dryRun": false})); err != nil {
		t.Fatal(err)
	}
	if _, err := w.call("Volumes.get", w.t.MustStruct("VolumeRef", map[string]any{"host": host, "name": "scratch"})); code(err) != status.NotFound {
		t.Fatal(err)
	}

	// Remove: the volume is kept by default; the folder and record go.
	if j = w.job(t, w.must(t, "Services.remove", w.t.MustStruct("RemoveService", map[string]any{"id": sid}))); j.State != api.JobSucceeded {
		t.Fatalf("%+v\n%s", j, w.jobLog(t, j))
	}
	if _, err := w.call("Services.get", sid); code(err) != status.NotFound {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.dir, "services", idHex)); !os.IsNotExist(err) {
		t.Fatal("the project's folder stayed")
	}
	if _, err := w.call("Volumes.get", w.t.MustStruct("VolumeRef", map[string]any{"host": host, "name": "web-data"})); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveDropsVolumesWhenAsked(t *testing.T) {
	w := newWorld(t, true)
	host := value.UUID(w.host.ID)
	spec := map[string]any{"image": "redis:7", "command": []any{}, "entrypoint": []any{}, "env": []any{}, "ports": []any{}, "files": []any{},
		"mounts": []any{map[string]any{"kind": "named", "target": "/data", "volume": "cache", "readOnly": false}}}
	svc := w.must(t, "Services.create", w.t.MustStruct("CreateService", map[string]any{"name": "cache", "host": host, "spec": w.spec(t, spec)}))
	id, _ := parseHex(svc["id"].(string))
	if j := w.job(t, w.must(t, "Deploys.deploy", w.t.MustStruct("DeployRequest", map[string]any{"id": value.UUID(id), "pull": false}))); j.State != api.JobSucceeded {
		t.Fatalf("%+v", j)
	}
	if j := w.job(t, w.must(t, "Services.remove", w.t.MustStruct("RemoveService", map[string]any{"id": value.UUID(id), "keepVolumes": false}))); j.State != api.JobSucceeded {
		t.Fatalf("%+v\n%s", j, w.jobLog(t, j))
	}
	if _, err := w.call("Volumes.get", w.t.MustStruct("VolumeRef", map[string]any{"host": host, "name": "cache"})); code(err) != status.NotFound {
		t.Fatal(err)
	}
}

func TestDeployNeedsDockerEngine(t *testing.T) {
	w := newWorld(t, false)
	svc := w.must(t, "Services.create", w.t.MustStruct("CreateService", map[string]any{"name": "web", "host": value.UUID(w.host.ID),
		"spec": w.spec(t, map[string]any{"image": "nginx"})}))
	id, _ := parseHex(svc["id"].(string))
	_, err := w.call("Deploys.deploy", w.t.MustStruct("DeployRequest", map[string]any{"id": value.UUID(id), "pull": false}))
	if code(err) != status.FailedPrecondition || !strings.Contains(err.Error(), "docker/engine") {
		t.Fatal(err)
	}
}

func TestMembersSeeOnlyTheirServices(t *testing.T) {
	w := newWorld(t, true)
	svc := w.must(t, "Services.create", w.t.MustStruct("CreateService", map[string]any{"name": "web", "host": value.UUID(w.host.ID),
		"spec": w.spec(t, map[string]any{"image": "nginx"})}))
	mo := w.e.Client(testenv.MemberToken)
	w.e.Eventually("mo sees the facet", func() bool { return testenv.Sees(mo, services.Name) })
	ctx, cancel := context.WithTimeout(w.e.Ctx, 10*time.Second)
	defer cancel()
	page, err := mo.Call(ctx, services.Name, "Services.list", w.t.MustStruct("ServiceQuery", map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := w.t.Fields("ServicePage", page)
	if len(sval.List(p, "services")) != 0 {
		t.Fatalf("%v", p)
	}
	id, _ := parseHex(svc["id"].(string))
	if _, err := mo.Call(ctx, services.Name, "Services.get", value.UUID(id)); code(err) != status.NotFound {
		t.Fatal(err)
	}
	if _, err := mo.Call(ctx, services.Name, "Services.create", w.t.MustStruct("CreateService", map[string]any{"name": "x", "host": value.UUID(w.host.ID),
		"spec": w.spec(t, map[string]any{"image": "nginx"})})); code(err) != status.PermissionDenied {
		t.Fatal(err)
	}
	if _, err := w.p.Access().Grant(ctx, api.ResourceGrant{Principal: "user:mo", Resource: services.URI(id), Level: api.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if _, err := mo.Call(ctx, services.Name, "Services.get", value.UUID(id)); err != nil {
		t.Fatal(err)
	}
	if _, err := mo.Call(ctx, services.Name, "Deploys.start", value.UUID(id)); code(err) != status.PermissionDenied {
		t.Fatal(err)
	}
}

func TestHostsForServices(t *testing.T) {
	w := newWorld(t, false)
	list := func() []any {
		out, err := w.call("Services.hosts", nil)
		if err != nil {
			t.Fatal(err)
		}
		return out.([]any)
	}
	if n := len(list()); n != 0 {
		t.Fatalf("%d hosts before docker/engine is in the profile", n)
	}
	if _, err := (profiles.Store{P: w.p}).Put(w.e.Ctx, w.host, 0, provision.Profile{Type: "managed",
		Features: []provision.FeatureUse{{Feature: "docker/engine", Config: map[string]any{}}}}, "user:ada"); err != nil {
		t.Fatal(err)
	}
	hs := list()
	if len(hs) != 1 {
		t.Fatalf("%v", hs)
	}
	if h, _ := w.t.Fields("ServiceHost", hs[0]); h["name"] != "studio" {
		t.Fatalf("%v", h)
	}
}
