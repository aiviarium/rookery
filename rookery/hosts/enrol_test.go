package hosts_test

import (
	"bytes"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"
	"golang.org/x/crypto/ssh"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hostadd"
	"github.com/aiviarium/rookery/rookery/hostadd/hostaddtest"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
)

// newEnrolWorld is a world whose serve has a state directory and a mesh
// authority, without Nebula: invites are made, never redeemed.
func newEnrolWorld(t *testing.T) (*world, string) {
	t.Helper()
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	o.StateDir = t.TempDir()
	net := []netip.Prefix{meshtest.Network}
	online, err := pki.NewCA("rookery-online", nebcfg.OnlineGroups, net, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	offline, err := pki.NewCA("rookery-offline", nebcfg.OfflineGroups, net, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	m := &meshtest.Mesh{T: t, Online: online, Offline: offline, LighthouseListen: "127.0.0.1:4242"}
	o.Mesh = e.MeshOptions(m, authority.HubAccess{URL: "https://hub.mesh.internal:7443/sparrow/wt", Pin: []byte("pin")})
	e.Serve(o, true)
	return &world{e: e, p: o.Platform, ada: e.Client(testenv.AdminToken), fake: &fakeansible.Ansible{}}, o.StateDir
}

func TestAddOverSSH(t *testing.T) {
	w, state := newEnrolWorld(t)
	ht := sval.New(w.ada.Session().PeerFacet(hosts.Name))
	const password = "correct horse battery staple"
	srv := hostaddtest.New(t, hostaddtest.Signer(t), password)
	joins := make(chan string, 1)
	srv.OnJoin = func(cmd, token string) (string, uint32) {
		joins <- token
		return "Enrolled.\n", 0
	}

	// The server's key, made once and the same after.
	out, err := w.call(w.ada, hosts.Name, "Hosts.sshKey", func(*sval.Types) any { return nil })
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ht.Fields("ServerSshKey", out)
	if !strings.HasPrefix(sval.String(key, "publicKey"), "ssh-ed25519 ") || !strings.HasPrefix(sval.String(key, "fingerprint"), "SHA256:") {
		t.Fatalf("the server's key: %v", key)
	}
	if _, err := os.Stat(filepath.Join(state, "ssh", hostadd.KeyName)); err != nil {
		t.Fatal(err)
	}

	// The host key, read without logging in.
	target := func(t *sval.Types) value.Struct {
		return t.MustStruct("SshTarget", map[string]any{"address": srv.Addr})
	}
	out, err = w.call(w.ada, hosts.Name, "Hosts.probe", func(t *sval.Types) any { return target(t) })
	if err != nil {
		t.Fatal(err)
	}
	hk, _ := ht.Fields("SshHostKey", out)
	fp := ssh.FingerprintSHA256(srv.HostKey.PublicKey())
	if hk["fingerprint"] != fp || hk["known"] != false || hk["changed"] != false || hk["algorithm"] != "ssh-ed25519" {
		t.Fatalf("probe: %v", hk)
	}
	if _, err := w.call(w.ada, hosts.Name, "Hosts.probe", func(t *sval.Types) any {
		return t.MustStruct("SshTarget", map[string]any{"address": "127.0.0.1:1"})
	}); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("a probe of nothing: %v", err)
	}

	req := func(name, hostKey string, pw []byte) func(t *sval.Types) any {
		return func(t *sval.Types) any {
			f := map[string]any{"name": name, "type": t.Enum("HostType.managed"), "features": []any{}, "labels": map[string]any{"env": "test"},
				"target": target(t), "user": "ops", "hostKey": hostKey}
			if pw != nil {
				f["password"] = pw
			}
			return t.MustStruct("HostAddRequest", f)
		}
	}
	// A host key not confirmed is refused before anything is added.
	if _, err := w.call(w.ada, hosts.Name, "Hosts.add", req("web-1", "", nil)); session.Code(err) != status.InvalidArgument {
		t.Fatalf("no host key: %v", err)
	}

	// A wrong fingerprint: the job fails, records nothing, and the host
	// goes again.
	wrong := ssh.FingerprintSHA256(hostaddtest.Signer(t).PublicKey())
	out, err = w.call(w.ada, hosts.Name, "Hosts.add", req("web-1", wrong, []byte(password)))
	if err != nil {
		t.Fatal(err)
	}
	added, _ := ht.Fields("HostAdded", out)
	j := w.waitJob(t, jobID(t, ht, added["job"]))
	if j.State != api.JobFailed || j.Failure == nil || !strings.Contains(j.Failure.Message, "not the "+wrong+" confirmed") {
		t.Fatalf("a wrong host key: %+v %+v", j.State, j.Failure)
	}
	if _, err := w.p.Hosts().GetByName(w.e.Ctx, "web-1"); err == nil {
		t.Fatal("a host that did not join stayed")
	}
	if b, _ := os.ReadFile(filepath.Join(state, "ssh", hostadd.KnownHostsName)); len(b) != 0 {
		t.Fatalf("a key not confirmed was recorded: %s", b)
	}
	if len(srv.Passwords()) != 0 {
		t.Fatal("the password went to a host whose key was not confirmed")
	}

	// The right one: the server logs in with the password, installs its
	// key, copies rookery and joins with the invite; then the host comes
	// online.
	out, err = w.call(w.ada, hosts.Name, "Hosts.add", req("web-1", fp, []byte(password)))
	if err != nil {
		t.Fatal(err)
	}
	added, _ = ht.Fields("HostAdded", out)
	hi, _ := ht.Fields("HostInfo", added["host"])
	if ht.EnumName(hi["state"]) != "pending" || hi["name"] != "web-1" {
		t.Fatalf("added: %v", hi)
	}
	id := jobID(t, ht, added["job"])
	var token string
	select {
	case token = <-joins:
	case <-time.After(30 * time.Second):
		t.Fatal("the host did not join within 30 s")
	}
	if !strings.HasPrefix(token, "rk") || len(token) < 20 {
		t.Fatalf("the invite: %q", token)
	}
	x, err := w.p.Hosts().GetByName(w.e.Ctx, "web-1")
	if err != nil {
		t.Fatal(err)
	}
	w.start(t, x)
	j = w.waitJob(t, id)
	if j.State != api.JobSucceeded {
		t.Fatalf("the job: %v %+v", j.State, j.Failure)
	}
	if got := srv.Joined(); !strings.HasPrefix(got, hostadd.RemoteBinary+" host join --agent 'ops' --name 'web-1' - < ") {
		t.Fatalf("joined: %q", got)
	}
	if string(srv.Binary()) != "the binary" || len(srv.Keys()) != 1 {
		t.Fatalf("binary %q, keys %d", srv.Binary(), len(srv.Keys()))
	}
	if pws := srv.Passwords(); len(pws) == 0 || pws[len(pws)-1] != password {
		t.Fatalf("the passwords tried: %d", len(pws))
	}

	// The password is nowhere: not in a command, the job's parameters, its
	// log or its result, nor on disk in the state directory.
	for _, c := range srv.Commands() {
		if strings.Contains(c, password) {
			t.Fatalf("the password is in a command: %q", c)
		}
	}
	log, err := w.p.Jobs().Log(w.e.Ctx, id, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, l := range log {
		all.WriteString(l.Text + "\n")
	}
	fmt.Fprintf(&all, "%v %v", j.Params, j.Result)
	if strings.Contains(all.String(), password) || strings.Contains(all.String(), token) {
		t.Fatalf("the password or the invite is in the job:\n%s", all.String())
	}
	if !strings.Contains(all.String(), "Recorded") || !strings.Contains(all.String(), "is at the hub") {
		t.Fatalf("the log:\n%s", all.String())
	}
	_ = filepath.Walk(state, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(password)) {
				t.Errorf("the password is in %s", p)
			}
		}
		return nil
	})

	// The host key is recorded now.
	out, err = w.call(w.ada, hosts.Name, "Hosts.probe", func(t *sval.Types) any { return target(t) })
	if err != nil {
		t.Fatal(err)
	}
	if hk, _ := ht.Fields("SshHostKey", out); hk["known"] != true {
		t.Fatalf("after: %v", hk)
	}
}

// TestAddWithoutPasswordUsesTheServersKey: a host with the server's key
// in authorized_keys takes no password; one that refuses the key fails the
// job, which says so.
func TestAddWithoutPasswordUsesTheServersKey(t *testing.T) {
	w, state := newEnrolWorld(t)
	ht := sval.New(w.ada.Session().PeerFacet(hosts.Name))
	srv := hostaddtest.New(t, hostaddtest.Signer(t), "")
	fp := ssh.FingerprintSHA256(srv.HostKey.PublicKey())
	req := func(name string) func(t *sval.Types) any {
		return func(t *sval.Types) any {
			return t.MustStruct("HostAddRequest", map[string]any{"name": name, "type": t.Enum("HostType.managed"), "features": []any{},
				"labels": map[string]any{}, "target": t.MustStruct("SshTarget", map[string]any{"address": srv.Addr}), "hostKey": fp})
		}
	}
	out, err := w.call(w.ada, hosts.Name, "Hosts.add", req("db-1"))
	if err != nil {
		t.Fatal(err)
	}
	added, _ := ht.Fields("HostAdded", out)
	j := w.waitJob(t, jobID(t, ht, added["job"]))
	if j.State != api.JobFailed || !strings.Contains(j.Failure.Message, "unable to authenticate") {
		t.Fatalf("the key not on the host: %v %+v", j.State, j.Failure)
	}

	line, _, err := hostadd.PublicKey(filepath.Join(state, "ssh"))
	if err != nil {
		t.Fatal(err)
	}
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	srv.Authorize(k)
	out, err = w.call(w.ada, hosts.Name, "Hosts.add", req("db-1"))
	if err != nil {
		t.Fatal(err)
	}
	added, _ = ht.Fields("HostAdded", out)
	w.e.Eventually("db-1 joins", func() bool { return srv.Joined() != "" })
	x, err := w.p.Hosts().GetByName(w.e.Ctx, "db-1")
	if err != nil {
		t.Fatal(err)
	}
	w.start(t, x)
	if j := w.waitJob(t, jobID(t, ht, added["job"])); j.State != api.JobSucceeded {
		t.Fatalf("the job: %v %+v", j.State, j.Failure)
	}
	if !strings.Contains(srv.Joined(), "host join --name 'db-1' - < ") || len(srv.Passwords()) != 0 {
		t.Fatalf("joined %q, passwords %d", srv.Joined(), len(srv.Passwords()))
	}
}
