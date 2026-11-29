package hostd_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
)

func demoPlugin(t *testing.T) *provision.Plugin {
	t.Helper()
	p, err := fakeansible.Demo()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func bundle(t *testing.T, p provision.Profile, rev uint64) *provision.Bundle {
	t.Helper()
	plugins, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	plugins["demo"] = demoPlugin(t)
	b, err := provision.Build(p, rev, plugins)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type applied struct {
	tasks  []map[string]any
	logs   []string
	result map[string]any
}

// applyBundle streams a bundle to the host and reads its events.
func (h *host) applyBundle(t *testing.T, data []byte, sum []byte, rev uint64, check bool) (*applied, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(h.e.Ctx, 20*time.Second)
	defer cancel()
	cc, err := h.ada.Open(ctx, h.name, "Apply.apply", h.t.MustStruct("ApplyRequest", map[string]any{"bundle": value.Token(1),
		"sha256": sum, "revision": rev, "check": check, "tags": []any{}}), nil)
	if err != nil {
		return nil, err
	}
	if err := cc.Writer(ctx, 1).WriteAll(data); err != nil {
		return nil, err
	}
	out := &applied{}
	for {
		v, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, err
		}
		name, x := h.t.Variant("ApplyEvent", v)
		switch name {
		case "log":
			out.logs = append(out.logs, sval.String(h.fields(t, "LogItem", x), "text"))
		case "task":
			out.tasks = append(out.tasks, h.fields(t, "TaskEvent", x))
		case "result":
			out.result = h.fields(t, "ApplyResult", x)
		}
	}
	if err := cc.Wait(ctx); err != nil {
		return out, err
	}
	return out, nil
}

func TestApply(t *testing.T) {
	fake := &fakeansible.Ansible{}
	h := startWith(t, func(o *hostd.Options) { o.Ansible = fake })
	node := provision.Profile{Type: provision.TypeNode, Features: []provision.FeatureUse{{Feature: "docker/engine"},
		{Feature: "incus/server", Arguments: map[string]any{"virtual_machines": false}}}}
	b := bundle(t, node, 3)

	// A damaged bundle is refused before anything runs.
	bad := append([]byte{}, b.Data...)
	bad[len(bad)/2] ^= 0xff
	if _, err := h.applyBundle(t, bad, b.SHA256[:], 3, false); session.Code(err) != status.DataLoss {
		t.Fatalf("a damaged bundle: %v", err)
	}
	if n := len(fake.Runs()); n != 0 {
		t.Fatalf("%d runs of a damaged bundle", n)
	}

	// A check changes nothing and records nothing.
	res, err := h.applyBundle(t, b.Data, b.SHA256[:], 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.result["ok"] != true || !fake.Runs()[0].Check {
		t.Fatalf("check: %v", res.result)
	}
	st := h.fields(t, "HostStatus", h.must(t, "Host.status", nil))
	if _, ok := st["applied"]; ok || h.t.EnumName(st["type"]) != "managed" {
		t.Fatalf("after a check: %v", st)
	}

	res, err = h.applyBundle(t, b.Data, b.SHA256[:], 3, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.result["ok"] != true || res.result["revision"] != uint64(3) || len(res.tasks) != 5 || len(res.logs) == 0 {
		t.Fatalf("apply: %v, %d tasks, logs %q", res.result, len(res.tasks), res.logs)
	}
	if h.t.EnumName(res.tasks[2]["status"]) != "changed" || res.result["changed"] != uint64(2) {
		t.Fatalf("tasks: %v, result %v", res.tasks, res.result)
	}
	st = h.fields(t, "HostStatus", h.must(t, "Host.status", nil))
	a := h.fields(t, "Applied", st["applied"])
	if h.t.EnumName(st["type"]) != "node" || len(sval.List(st, "features")) != 2 || a["ok"] != true || a["revision"] != uint64(3) {
		t.Fatalf("status after the apply: %v", st)
	}
	sum := sha256.Sum256(b.Data)
	if string(a["sha256"].([]byte)) != string(sum[:]) {
		t.Fatal("the applied bundle's SHA-256")
	}

	// The node offers the provisioners of its features.
	for _, typ := range []string{"docker/container", "incus/vm", "incus/container"} {
		f := hostd.ProvisionerFacet(h.name, typ)
		h.e.Eventually("ada sees "+f, func() bool { return testenv.Sees(h.ada, f) })
		ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
		out, err := h.ada.Call(ctx, f, "Provisioner.describe", nil)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		pt := sval.New(h.ada.Session().PeerFacet(f))
		if d, _ := pt.Fields("ProvisionerDescription", out); d["type"] != typ {
			t.Fatalf("describe of %s: %v", f, d)
		}
	}

	// Applying a profile without them withdraws them; a failing feature
	// fails the apply and keeps what the last good one recorded.
	b2 := bundle(t, provision.Profile{Type: provision.TypeNode, Features: []provision.FeatureUse{{Feature: "demo/thing"}}}, 4)
	if res, err = h.applyBundle(t, b2.Data, b2.SHA256[:], 4, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply 4: %v %v", res, err)
	}
	f := hostd.ProvisionerFacet(h.name, "docker/container")
	h.e.Eventually("ada no longer sees "+f, func() bool { return !testenv.Sees(h.ada, f) })
	b3 := bundle(t, provision.Profile{Type: provision.TypeNode, Features: []provision.FeatureUse{{Feature: "demo/thing", Arguments: map[string]any{"fail": true}}}}, 5)
	res, err = h.applyBundle(t, b3.Data, b3.SHA256[:], 5, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.result["ok"] != false || res.result["failed"] != uint64(1) || res.result["failure"] == nil {
		t.Fatalf("a failing apply: %v", res.result)
	}
	if ff := h.fields(t, "Failure", res.result["failure"]); !strings.Contains(sval.String(ff, "message"), "demo/thing: the profile asked for a failure") {
		t.Fatalf("the failure says %q", sval.String(ff, "message"))
	}
	st = h.fields(t, "HostStatus", h.must(t, "Host.status", nil))
	if a := h.fields(t, "Applied", st["applied"]); a["ok"] != false || a["revision"] != uint64(5) || len(sval.List(st, "features")) != 1 {
		t.Fatalf("status after a failed apply: %v", st)
	}
	rec, err := hostd.ReadRecord(hostd.SingleLayout(h.dir))
	if err != nil || rec.Type != "node" || len(rec.Offers) != 1 || rec.Offers[0].Feature != "demo/thing" || rec.Last.Revision != 5 {
		t.Fatalf("the record: %+v %v", rec, err)
	}

	// A workstation's apply names the accounts the role made; a node's
	// profile does not apply over it.
	b6 := bundle(t, provision.Profile{Type: provision.TypeWorkstation, Settings: map[string]any{"agent": "bot", "operator": "ada"}}, 6)
	if res, err = h.applyBundle(t, b6.Data, b6.SHA256[:], 6, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply 6: %v %v", res, err)
	}
	if rec, _ = hostd.ReadRecord(hostd.SingleLayout(h.dir)); rec.Agent != "bot" || rec.Operator != "ada" || rec.Type != "workstation" || len(rec.Offers) != 0 {
		t.Fatalf("the record after a workstation: %+v", rec)
	}
	if res, err = h.applyBundle(t, b2.Data, b2.SHA256[:], 7, false); err != nil || res.result["ok"] != false {
		t.Fatalf("a node over a workstation: %v %v", res, err)
	}
}

func TestApplyOneAtATime(t *testing.T) {
	fake := &fakeansible.Ansible{Delay: 300 * time.Millisecond}
	h := startWith(t, func(o *hostd.Options) { o.Ansible = fake })
	b := bundle(t, provision.Profile{Type: provision.TypeNode, Features: []provision.FeatureUse{{Feature: "demo/thing"}}}, 1)
	first := make(chan error, 1)
	go func() {
		_, err := h.applyBundle(t, b.Data, b.SHA256[:], 1, false)
		first <- err
	}()
	h.e.Eventually("the first apply runs", func() bool { return len(fake.Runs()) == 1 })
	if _, err := h.applyBundle(t, b.Data, b.SHA256[:], 1, false); session.Code(err) != status.Aborted {
		t.Fatalf("a second apply at once: %v", err)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}
