//go:build linux

package hostd_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/serve"
)

// program writes a stand-in for the rookery program: a script whose
// version command prints version.
func program(t *testing.T, dir, version string) string {
	t.Helper()
	p := filepath.Join(dir, "rookery")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho rookery "+version+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

type updating struct {
	*host
	serverProgram string
	hostProgram   string
	restarts      atomic.Int32
}

// startUpdating starts serve offering version 2 of the program and a host
// running version 1 from a temporary folder, never /usr/local/bin, whose
// restarts are counted (and, with restart, done for real).
func startUpdating(t *testing.T, auto, restart bool) *updating {
	u := &updating{}
	u.serverProgram = program(t, t.TempDir(), "2.0.0")
	rel := release.New("2.0.0", u.serverProgram, t.TempDir())
	u.host = startServing(t, func(o *serve.Options) {
		o.Release = rel
		o.AgentsEvery = 20 * time.Millisecond
		if !auto {
			if err := release.SetAutoUpdate(context.Background(), o.Platform, false); err != nil {
				t.Fatal(err)
			}
		}
	}, func(h *host, o *hostd.Options) {
		u.hostProgram = program(t, filepath.Join(h.dir, "bin"), "1.0.0")
		o.Program = u.hostProgram
		o.Restart = func() error {
			u.restarts.Add(1)
			if restart {
				go h.restart()
			}
			return nil
		}
	})
	return u
}

func (u *updating) runs(t *testing.T, version string) bool {
	t.Helper()
	b, err := os.ReadFile(u.hostProgram)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(b), "rookery "+version)
}

// Host.updateRookeryd fetches the server's program through the hub,
// checks it, puts it in place of its own and has systemd restart it;
// again it changes nothing.
func TestUpdateRookerydReplacesTheProgram(t *testing.T) {
	u := startUpdating(t, false, false)
	in := u.t.MustStruct("RookerydUpdate", map[string]any{"force": false})
	f := u.fields(t, "RookerydUpdated", u.must(t, "Host.updateRookeryd", in))
	if ok, _ := f["updated"].(bool); !ok {
		t.Fatalf("not updated: %v", f)
	}
	if f["version"] != "2.0.0" {
		t.Errorf("version %v", f["version"])
	}
	want, _ := os.ReadFile(u.serverProgram)
	got, _ := os.ReadFile(u.hostProgram)
	if !bytes.Equal(got, want) {
		t.Fatalf("the host's program is %q, not the server's", got)
	}
	if st, err := os.Stat(u.hostProgram); err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("the new program's mode: %v %v", st, err)
	}
	u.e.Eventually("rookeryd restarts", func() bool { return u.restarts.Load() == 1 })
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(u.hostProgram), ".rookery.new.*"))
	if len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	// Until it restarts, the build that runs is still the old one, and a
	// second update in the meantime is refused.
	if _, err := u.call("Host.updateRookeryd", in); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("a second update while the first restarts: %v", err)
	}
}

// A program whose bytes are not those the server named is refused, and
// nothing is replaced.
func TestUpdateRookerydRefusesABadProgram(t *testing.T) {
	u := startUpdating(t, false, false)
	// The server hashed its program; then it changes in place, with the
	// same size and time, so the server still names the old hash.
	st, err := os.Stat(u.serverProgram)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(u.e.Ctx, 10*time.Second)
	defer cancel()
	if _, err := u.ada.Call(ctx, hosts.ReleaseName, "Release.current", nil); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(u.serverProgram)
	bad := bytes.Replace(b, []byte("2.0.0"), []byte("6.6.6"), 1)
	// Written beside it with the old time, then renamed over it, so the server never
	// sees the new bytes under a new time and hashes them.
	tmp := u.serverProgram + ".bad"
	if err := os.WriteFile(tmp, bad, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, u.serverProgram); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(u.hostProgram)
	_, err = u.call("Host.updateRookeryd", u.t.MustStruct("RookerydUpdate", map[string]any{"force": false}))
	if session.Code(err) != status.DataLoss || !strings.Contains(err.Error(), "nothing was replaced") {
		t.Fatalf("a program that does not match its hash: %v", err)
	}
	after, _ := os.ReadFile(u.hostProgram)
	if !bytes.Equal(before, after) || u.restarts.Load() != 0 {
		t.Fatalf("the program changed (%q) or rookeryd restarted (%d)", after, u.restarts.Load())
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(u.hostProgram), ".rookery.new.*"))
	if len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

// Rookery reads a host's build as it links, shows it behind, and
// Actions.updateRookeryd's job updates it and waits until it is back on
// the new program.
func TestUpdateRookerydJob(t *testing.T) {
	u := startUpdating(t, false, true)
	ht := sval.New(u.ada.Session().PeerFacet(hosts.Name))
	ctx, cancel := context.WithTimeout(u.e.Ctx, 30*time.Second)
	defer cancel()
	id := value.UUID(hexID(t, strings.TrimPrefix(u.name, "host.")))
	info := func() map[string]any {
		v, err := u.ada.Call(ctx, hosts.Name, "Hosts.get", id)
		if err != nil {
			t.Fatal(err)
		}
		f, _ := ht.Fields("HostInfo", v)
		return f
	}
	u.e.Eventually("the host shows behind", func() bool { b, _ := info()["behind"].(bool); return b })
	if v := info()["version"]; v != "test" {
		t.Errorf("version %v", v)
	}
	res, err := u.ada.Call(ctx, hosts.Name, "Actions.updateRookeryd", ht.MustStruct("RookerydUpdateRequest", map[string]any{"hosts": []any{id}, "force": false}))
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := ht.Fields("JobRef", res)
	jid, _ := ref["id"].(value.UUID)
	p := u.e.Backend.Open()
	var j api.Job
	u.e.Eventually("the update job ends", func() bool {
		j, err = p.Jobs().Get(ctx, jid)
		return err == nil && j.State.Done()
	})
	if j.State != api.JobSucceeded {
		// The job's log says what went wrong with each host.
		var log []string
		items, _ := p.Jobs().Log(ctx, jid, 0, 0)
		for _, l := range items {
			log = append(log, l.Level+": "+l.Text)
		}
		t.Fatalf("the update job %s: %+v\n%s", j.State, j.Failure, strings.Join(log, "\n"))
	}
	if !u.runs(t, "2.0.0") {
		t.Fatal("the host's program was not replaced")
	}
	if b, _ := info()["behind"].(bool); b {
		t.Fatal("the host is still behind")
	}
}

// With updates as hosts link on (the default), a host that is behind is
// updated without anyone asking.
func TestUpdateRookerydOnLink(t *testing.T) {
	u := startUpdating(t, true, true)
	u.e.Eventually("the host is updated", func() bool { return u.runs(t, "2.0.0") })
	u.e.Eventually("rookeryd restarts", func() bool { return u.restarts.Load() >= 1 })
}

func hexID(t *testing.T, s string) [16]byte {
	t.Helper()
	var id [16]byte
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		t.Fatalf("host id %q: %v", s, err)
	}
	copy(id[:], b)
	return id
}
