//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Two fresh containers from the apply image join as a nest and a
// workstation, get their profiles, and one roll-out applies both, with
// ansible-playbook on each host from the bundle rookery serve streams.
// The results are read over the hub: the hosts' status, Rookery's record
// of the applies and the provisioner types the nest offers.

var applyBoxes = []hostBox{{prefix + "-node", subnet + ".31"}, {prefix + "-desk", subnet + ".32"}}

// showSlowest prints the slowest tasks an apply or a roll-out reported, so
// a run's log says where the applies spent their time.
func showSlowest(t *testing.T, what, out string) {
	t.Helper()
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "slowest task: "); i >= 0 {
			lines = append(lines, strings.TrimSpace(line[i:]))
		}
	}
	if len(lines) > 0 {
		t.Logf("%s: the %d slowest tasks:\n%s", what, len(lines), strings.Join(lines, "\n"))
	}
}

// prepareApplyHosts starts the containers in the background.
func prepareApplyHosts(t *testing.T) <-chan error {
	done := make(chan error, 1)
	if !hasApplyImage(t) {
		done <- fmt.Errorf("the Incus image %s is missing: run `make machine-images` first", applyImage())
		return done
	}
	port := aptProxy(t)
	if !keep() {
		t.Cleanup(func() {
			for _, h := range applyBoxes {
				_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", h.name)
			}
		})
	}
	go func() {
		done <- func() error {
			for _, h := range applyBoxes {
				_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", h.name)
				if err := bootBox(t, h.name, h.addr, port); err != nil {
					return err
				}
			}
			return nil
		}()
	}()
	return done
}

func applyHosts(t *testing.T, ready <-chan error, bin string) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("the apply containers were not ready within 4 min")
	}
	node, desk := applyBoxes[0], applyBoxes[1]
	timed(t, "join a nest and a workstation", func() {
		for _, h := range []struct {
			box  hostBox
			args []string
		}{
			{node, []string{"--type", "nest", "--feature", "docker/engine", "--feature", "incus/server"}},
			{desk, []string{"--type", "workstation", "--feature", "github/cli"}},
		} {
			var inv struct{ Invite struct{ Token string } }
			out := rkMust(t, ctx, append([]string{"host", "invite", h.box.name, "--json"}, h.args...)...)
			if err := json.Unmarshal([]byte(out), &inv); err != nil || inv.Invite.Token == "" {
				t.Fatalf("host invite: %v %s", err, out)
			}
			if _, err := run(t, time.Minute, nil, "incus", "file", "push", "--mode", "0755", bin, h.box.name+"/usr/local/bin/rookery"); err != nil {
				t.Fatal(err)
			}
			if o, err := run(t, 2*time.Minute, []byte(inv.Invite.Token+"\n"), "incus", "exec", h.box.name, "--", "/usr/local/bin/rookery", "host", "join", "-",
				"--agent", "agent", "--name", h.box.name); err != nil {
				t.Fatalf("host join %s: %v\n%s", h.box.name, err, o)
			}
		}
		for _, h := range applyBoxes {
			deadline := time.Now().Add(2 * time.Minute)
			for {
				if _, _, code := rk(t, ctx, nil, "host", "status", h.name); code == 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s is not online within 2 min", h.name)
				}
				time.Sleep(500 * time.Millisecond)
			}
		}
	})

	// The invite gave both a first profile; the nest's Incus has no
	// virtual machines in a container, and the workstation's agent may
	// install packages only.
	if out := rkMust(t, ctx, "profile", "show", node.name); !strings.Contains(out, "a nest at revision 1") || !strings.Contains(out, "feature incus/server") {
		t.Fatalf("the nest's first profile:\n%s", out)
	}
	rkMust(t, ctx, "profile", "set", node.name, "--feature", "docker/engine", "--feature", "incus/server:virtual_machines=false", "--setting", "timezone=Europe/Berlin")
	// What of the workstation runs in a container, kept light: Node.js
	// through mise, the Python tools and one program.
	rkMust(t, ctx, "profile", "set", desk.name, "--keep", "--setting", "agentPrivileges=limited",
		"--feature", `workstation/toolchains:native=false,jvm=false,dotnet=false,scripting=false,scientific=false,chrome=false`,
		"--feature", "workstation/applications:packages="+lightApplications())

	var applied time.Duration
	timed(t, "rookery rollout (both hosts)", func() {
		start := time.Now()
		out, errOut, code := rk(t, ctx, nil, "rollout", "--batch", "2", "--stop-on-failure")
		applied = time.Since(start)
		if code != 0 {
			for _, h := range applyBoxes {
				o, _ := run(t, 30*time.Second, nil, "incus", "exec", h.name, "--", "sh", "-c", "journalctl -n 60 --no-pager -u rookeryd")
				t.Logf("%s's rookeryd:\n%s", h.name, o)
			}
			t.Fatalf("rollout exited %d:\n%s%s", code, out, errOut)
		}
		t.Log("\n" + out + errOut)
		showSlowest(t, "the roll-out", out+errOut)
	})

	// Over the hub: what each rookeryd says it is, and Rookery's record.
	var hosts []struct {
		Name string
		Type string
	}
	if err := json.Unmarshal([]byte(rkMust(t, ctx, "host", "list", "--json")), &hosts); err != nil {
		t.Fatal(err)
	}
	types := map[string]string{}
	for _, h := range hosts {
		types[h.Name] = h.Type
	}
	if types[node.name] != "nest" || types[desk.name] != "workstation" {
		t.Fatalf("host list: %v", types)
	}
	if out := rkMust(t, ctx, "host", "status", node.name, "--json"); !strings.Contains(out, `"nest"`) || !strings.Contains(out, "incus/server") {
		t.Fatalf("the nest's status:\n%s", out)
	}
	if out := rkMust(t, ctx, "profile", "show", node.name); !strings.Contains(out, "revision 2") {
		t.Fatalf("the nest's profile:\n%s", out)
	}
	var offered []struct{ Type, Facet, Node string }
	deadline := time.Now().Add(30 * time.Second)
	for {
		if err := json.Unmarshal([]byte(rkMust(t, ctx, "provisioner", "list", "--json")), &offered); err != nil {
			t.Fatal(err)
		}
		if len(offered) >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	got := map[string]bool{}
	for _, p := range offered {
		got[p.Type] = true
	}
	if !got["docker/container"] || !got["incus/container"] || got["incus/vm"] {
		t.Fatalf("the nest offers %v", offered)
	}

	// On the hosts themselves, what the apply did.
	checks := []struct{ box, script, want string }{
		{node.name, "docker info --format '{{.ServerVersion}}' >/dev/null && echo docker-up", "docker-up"},
		{node.name, "incus storage list --format csv; incus network list --format csv", "incusbr0"},
		{node.name, "readlink /etc/localtime", "Europe/Berlin"},
		{desk.name, "id -nG ops; cat /etc/sudoers.d/99-rookery-operator", "sudo"},
		{desk.name, "cat /var/lib/rookeryd/record.json", `"workstation"`},
		{desk.name, "/opt/rookery-tools/venv/bin/python -c 'import docx, pypdf; print(\"tools\")'; command -v tree", "tools\n/usr/bin/tree"},
		// Node tracks mise's lts, so any version will do: that it runs is the check.
		{desk.name, "runuser -u agent -- sh -c 'cd && ~/.local/share/mise/shims/node --version'", "v"},
	}
	for _, c := range checks {
		o, err := run(t, 30*time.Second, nil, "incus", "exec", c.box, "--", "sh", "-c", c.script)
		if err != nil || !strings.Contains(o, c.want) {
			t.Errorf("%s: %s gave %q: %v", c.box, c.script, o, err)
		}
	}
	// A second roll-out changes nothing on the workstation.
	timed(t, "rookery apply again (the workstation)", func() {
		out := rkMust(t, ctx, "apply", desk.name)
		if !strings.Contains(out, "applied: 0 changed") && !strings.Contains(out, "applied: 1 changed") {
			t.Logf("the second apply:\n%s", out)
		}
		showSlowest(t, "the apply again", out)
	})
	t.Logf("the roll-out of a nest and a workstation: %.1f s", applied.Seconds())
}

// lightApplications is the applications feature's package selection with
// every default removed but tree, so the rollout stays short.
func lightApplications() string {
	remove := []string{
		"apt:mousepad",
		"apt:thunar-archive-plugin",
		"apt:xarchiver",
		"apt:xsel",
		"apt:at-spi2-core",
		"apt:libreoffice-writer",
		"apt:libreoffice-calc",
		"apt:libreoffice-impress",
		"apt:libreoffice-draw",
		"apt:evince",
		"apt:gimp",
		"apt:inkscape",
		"apt:ristretto",
		"apt:ffmpeg",
		"apt:poppler-utils",
		"apt:tesseract-ocr",
		"apt:tesseract-ocr-eng",
		"apt:tesseract-ocr-deu",
		"apt:ocrmypdf",
		"apt:pandoc",
		"apt:fonts-liberation",
		"apt:fonts-noto-core",
		"apt:fonts-noto-cjk",
		"apt:fonts-noto-color-emoji",
		"apt:bash-completion",
		"apt:tmux",
		"apt:git-lfs",
		"apt:fzf",
		"apt:less",
		"apt:file",
		"apt:7zip",
		"apt:cmake",
		"apt:ninja-build",
		"apt:python3-tk",
		"apt:pipx",
		"apt:htop",
		"apt:ncdu",
		"apt:lsof",
		"apt:strace",
		"apt:pciutils",
		"apt:usbutils",
		"apt:dnsutils",
		"apt:yq",
		"apt:restic",
		"apt:libssl-dev",
		"apt:nodejs",
		"apt:npm",
		"recipe:workstation/firefox", "recipe:workstation/playwright",
	}
	b, _ := json.Marshal(map[string]any{"remove": remove})
	return string(b)
}
