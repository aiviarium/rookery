//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
)

// TestApplyContract checks the fake Ansible that the one-process tests
// apply with against ansible-playbook and the role, in a container from
// the apply image: for the same bundles, the same exit codes and totals,
// the same role tasks with the same outcome where the fake names them,
// and the same record of the apply (make apply-contract).
func TestApplyContract(t *testing.T) {
	ensureApplyImage(t)
	ensureBridge(t)
	const box = "rk4-contract"
	_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", box)
	if !keep() {
		t.Cleanup(func() { _, _ = run(t, time.Minute, nil, "incus", "delete", "--force", box) })
	}
	port := aptProxy(t)
	timed(t, "the contract's container", func() { startBox(t, box, subnet+".41", port, true) })

	plugins, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if plugins["demo"], err = fakeansible.Demo(); err != nil {
		t.Fatal(err)
	}
	ws := map[string]any{"agent": "agent", "operator": "ops", "agentPrivileges": "limited"}
	cases := []struct {
		name string
		p    provision.Profile
		// after runs in the box once real Ansible applied it, and must
		// print want.
		after, want string
	}{
		// Features of two plugins, as one feature's facts must not leak
		// into the next.
		{"node", provision.Profile{Type: "node", Features: []provision.FeatureUse{{Feature: "docker/engine"}, {Feature: "demo/other"}, {Feature: "demo/thing"}}}, "", ""},
		// Incus in a container: no virtual machines, and set up by the
		// apply itself.
		{"node with Incus", provision.Profile{Type: "node", Features: []provision.FeatureUse{{Feature: "incus/server", Arguments: map[string]any{"virtual_machines": false}}}}, "", ""},
		{"failing node", provision.Profile{Type: "node", Features: []provision.FeatureUse{{Feature: "demo/thing", Arguments: map[string]any{"fail": true}}}}, "", ""},
		{"workstation", provision.Profile{Type: "workstation", Features: []provision.FeatureUse{{Feature: "demo/thing"}}, Settings: ws}, "", ""},
		{"check of the node", provision.Profile{Type: "node", Features: []provision.FeatureUse{{Feature: "demo/thing"}}}, "", ""},
		// The workstation role's parts from before the rewrite. The
		// desktop runs as the agent's user services, in the container too.
		{"workstation with the desktop", provision.Profile{Type: "workstation", Settings: ws,
			Features: []provision.FeatureUse{{Feature: "workstation/desktop"}}},
			"sleep 3; systemctl --user -M agent@ is-active rookery-desktop.service rookery-novnc.service; DISPLAY=:1 XAUTHORITY=/home/agent/.config/rookery.Xauthority runuser -u agent -- xdpyinfo | grep -m1 dimensions",
			"1600x900"},
		// Node.js through mise only, and a few programs, to keep it short.
		{"workstation with toolchains and applications", provision.Profile{Type: "workstation", Settings: ws,
			Features: []provision.FeatureUse{
				{Feature: "workstation/toolchains", Arguments: map[string]any{"web": false, "native": false, "jvm": false, "dotnet": false, "scripting": false, "scientific": false, "chrome": false, "node_versions": []any{"22"}}},
				{Feature: "workstation/applications", Arguments: map[string]any{"programs": []any{"tree", "no-such-program-rk5a"}, "firefox": false, "playwright": false}}}},
			"runuser -u agent -- sh -c 'cd && ~/.local/share/mise/shims/node --version'; /opt/rookery-tools/venv/bin/python -c 'import docx, pypdf; print(\"tools\")'; command -v tree",
			"tools"},
		// physical changes nothing in a container; Cockpit runs there.
		{"physical machine and Cockpit, in a container", provision.Profile{Type: "workstation", Settings: ws,
			Features: []provision.FeatureUse{{Feature: "host/physical", Arguments: map[string]any{"laptop": "yes"}}, {Feature: "host/cockpit"}}},
			// The files only physical writes; packages may come from the cases before.
			"test -e /etc/systemd/logind.conf.d/70-rookery.conf || test -e /etc/lightdm/lightdm.conf.d/70-rookery.conf || test -e /usr/local/sbin/rookery-lid || test -e /etc/systemd/system/rookery-lid.service || echo untouched; systemctl is-active cockpit.socket; curl -kfsS -o /dev/null -w 'cockpit %{http_code}' https://127.0.0.1:9090/",
			"untouched\nactive\ncockpit 200"},
	}
	for i, c := range cases {
		check := strings.HasPrefix(c.name, "check")
		b, err := provision.Build(c.p, uint64(i+1), plugins)
		if err != nil {
			t.Fatal(err)
		}
		if pk := featurePackages(t, plugins, c.p); len(pk) > 0 {
			timed(t, "install the packages first: "+c.name, func() { installPackages(t, box, pk) })
		}
		var real, fake runResult
		timed(t, "ansible-playbook: "+c.name, func() { real = realApply(t, box, b, check) })
		fake = fakeApply(t, b, check)
		t.Logf("%s: real exit %d %+v, fake exit %d %+v", c.name, real.exit, real.end, fake.exit, fake.end)
		if real.exit != fake.exit || real.end.OK != fake.end.OK || (real.end.Failed > 0) != (fake.end.Failed > 0) {
			t.Errorf("%s: real Ansible exited %d with %+v, the fake %d with %+v\n%s", c.name, real.exit, real.end, fake.exit, fake.end, real.log)
		}
		got := map[string]string{}
		for _, e := range real.tasks {
			got[e.Task] = e.Status
		}
		for _, e := range fake.tasks {
			if strings.HasPrefix(e.Task, "Run the feature's tasks") {
				continue
			}
			st, ok := got[e.Task]
			if !ok {
				t.Errorf("%s: real Ansible ran no task %q", c.name, e.Task)
				continue
			}
			// What a task changes depends on the machine; that it failed
			// or ran does not.
			if (st == "failed") != (e.Status == "failed") || (st == "skipped") != (e.Status == "skipped") {
				t.Errorf("%s: the task %q was %s, the fake says %s", c.name, e.Task, st, e.Status)
			}
		}
		if (real.applied == nil) != (fake.applied == nil) {
			t.Fatalf("%s: a record of the apply from real Ansible: %v, from the fake: %v", c.name, real.applied != nil, fake.applied != nil)
		}
		if real.applied != nil {
			// The fake offers every type a feature's manifest declares; the
			// role may offer fewer for its arguments (incus/server without
			// virtual machines offers no incus/vm), never others.
			if a, f := summary(real.applied), summary(fake.applied); a != f {
				t.Errorf("%s: real Ansible recorded %s, the fake %s", c.name, a, f)
			}
			if extra := moreOffers(real.applied, fake.applied); len(extra) > 0 {
				t.Errorf("%s: real Ansible offers %v, which the fake does not", c.name, extra)
			}
		}
		if c.after != "" && real.exit == 0 {
			o, _ := run(t, 30*time.Second, nil, "incus", "exec", box, "--", "sh", "-c", c.after)
			if !strings.Contains(o, c.want) {
				t.Errorf("%s: after the apply, %s printed %q, not %q", c.name, c.after, o, c.want)
			}
		}
		if t.Failed() {
			t.Log("\n" + real.log)
			return
		}
	}
}

// featurePackages are the packages the profile's features' manifests
// list.
func featurePackages(t *testing.T, plugins map[string]*provision.Plugin, p provision.Profile) []string {
	t.Helper()
	var out []string
	for _, u := range p.Features {
		id, name, _ := strings.Cut(u.Feature, "/")
		pl := plugins[id]
		if pl == nil {
			continue
		}
		var m struct {
			Contributes struct {
				HostFeatures []struct {
					ID       string   `json:"id"`
					Packages []string `json:"packages"`
				} `json:"hostFeatures"`
			} `json:"contributes"`
		}
		if err := json.Unmarshal(pl.Manifest, &m); err != nil {
			t.Fatalf("%s's manifest: %v", id, err)
		}
		for _, f := range m.Contributes.HostFeatures {
			if f.ID == name {
				out = append(out, f.Packages...)
			}
		}
	}
	return out
}

// installPackages installs a feature's packages ahead of its apply, so a
// large one (the desktop's are hundreds of megabytes, and slow to unpack
// in a container) fits the apply's 2 min. The contract is about the
// role's tasks, which then find them installed. apt keeps what it
// fetched and dpkg finishes what it began, so each bounded try goes on
// from the last.
func installPackages(t *testing.T, box string, pk []string) {
	t.Helper()
	script := "export DEBIAN_FRONTEND=noninteractive; timeout 60 dpkg --configure -a; apt-get update -qq >/dev/null 2>&1; timeout 60 apt-get -f install -y -qq -o DPkg::Lock::Timeout=30 >/dev/null 2>&1; timeout 110 apt-get install -y -qq -o DPkg::Lock::Timeout=60 " + strings.Join(pk, " ")
	for try := 1; ; try++ {
		o, err := run(t, 2*time.Minute, nil, "incus", "exec", box, "--", "sh", "-c", script)
		if err == nil {
			return
		}
		if try == 6 {
			t.Fatalf("installing %v: %v\n%s", pk, err, o)
		}
		t.Logf("installing the packages, try %d: %v", try, err)
	}
}

type runResult struct {
	exit    int
	end     provision.Event
	tasks   []provision.Event
	applied *provision.Applied
	log     string
}

// summary is a record of an apply, without its offers; the units in order.
func summary(a *provision.Applied) string {
	units := append([]string(nil), a.Units...)
	sort.Strings(units)
	return fmt.Sprintf("revision %d, %s, %s, features %v, units %v", a.Revision, a.SHA256, a.Type, a.Features, units)
}

// moreOffers are the offers of real that fake does not make.
func moreOffers(real, fake *provision.Applied) []string {
	has := map[string]bool{}
	for _, o := range fake.Offers {
		for _, p := range o.Provisioners {
			has[o.Feature+"="+p] = true
		}
	}
	var extra []string
	for _, o := range real.Offers {
		for _, p := range o.Provisioners {
			if !has[o.Feature+"="+p] {
				extra = append(extra, o.Feature+"="+p)
			}
		}
	}
	return extra
}

func hostJSON(etc, sum string) []byte {
	b, _ := json.Marshal(map[string]any{"rookery_etc": etc, "rookery_applied_file": etc + "/applied.json", "rookery_bundle_sha256": sum,
		"rookery_start_services": true})
	return b
}

// realApply runs the bundle with ansible-playbook in the container, as
// rookeryd would.
func realApply(t *testing.T, box string, b *provision.Bundle, check bool) runResult {
	t.Helper()
	sum := fmt.Sprintf("%x", b.SHA256[:])
	dir := "/root/rk4-apply"
	script := fmt.Sprintf("rm -rf %[1]s && mkdir -p %[1]s && cd %[1]s && tar -xzf - && cat > host.json <<'EOF'\n%[2]s\nEOF\n", dir, hostJSON("/etc/rookery", sum))
	if o, err := run(t, time.Minute, b.Data, "incus", "exec", box, "--", "sh", "-c", script); err != nil {
		t.Fatalf("unpacking the bundle: %v %s", err, o)
	}
	args := strings.Join(provision.Args(provision.Invocation{Check: check}), " ")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var out bytes.Buffer
	cmd := execIn(ctx, box, dir, "rm -f events.jsonl; https_proxy=http://127.0.0.1:3142 ROOKERY_EVENTS_FILE=events.jsonl ANSIBLE_CONFIG=ansible.cfg ANSIBLE_NOCOLOR=1 ansible-playbook "+args)
	cmd.Stdout, cmd.Stderr = &out, &out
	exit := 0
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			t.Fatalf("ansible-playbook did not end within 2 min:\n%s", out.String())
		}
		exit = cmd.ProcessState.ExitCode()
	}
	r := runResult{exit: exit, log: out.String()}
	ev, _ := run(t, 30*time.Second, nil, "incus", "exec", box, "--", "cat", dir+"/events.jsonl")
	provision.ReadEvents(strings.NewReader(ev), func(e provision.Event) {
		if e.End {
			r.end = e
		} else {
			r.tasks = append(r.tasks, e)
		}
	})
	if a, err := run(t, 30*time.Second, nil, "incus", "exec", box, "--", "sh", "-c", "cat /etc/rookery/applied.json 2>/dev/null; rm -f /etc/rookery/applied.json"); err == nil && strings.TrimSpace(a) != "" && !check && exit == 0 {
		var ap provision.Applied
		if err := json.Unmarshal([]byte(a), &ap); err != nil {
			t.Fatalf("applied.json: %v\n%s", err, a)
		}
		r.applied = &ap
	}
	return r
}

// fakeApply runs the bundle with the fake, here.
func fakeApply(t *testing.T, b *provision.Bundle, check bool) runResult {
	t.Helper()
	dir := t.TempDir()
	err := provision.Unpack(bytes.NewReader(b.Data), b.SHA256[:], func(name string, mode int64, r io.Reader) error {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		return os.WriteFile(p, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	etc := filepath.Join(dir, "etc")
	if err := os.WriteFile(filepath.Join(dir, provision.HostVarsFile), hostJSON(etc, fmt.Sprintf("%x", b.SHA256[:])), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r := runResult{}
	r.exit, err = (&fakeansible.Ansible{}).Run(context.Background(), provision.Invocation{Dir: dir, Check: check}, &out, func(e provision.Event) {
		if e.End {
			r.end = e
		} else {
			r.tasks = append(r.tasks, e)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	r.log = out.String()
	if a, err := provision.ReadApplied(filepath.Join(etc, "applied.json")); err == nil && a != nil {
		r.applied = a
	}
	return r
}

// execIn runs a shell script in a container's directory.
func execIn(ctx context.Context, box, dir, script string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "incus", "exec", box, "--cwd", dir, "--", "sh", "-c", script)
	cmd.WaitDelay = 5 * time.Second
	return cmd
}
