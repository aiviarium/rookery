//go:build e2e

package e2e

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestSingleMachine is a single-machine install in a container (make
// e2e-single; rookery.topology.shape.single_machine), never on this
// machine: a person there runs `sparrow hub` and `rookery serve` with no
// configuration, and the CLI reaches the hub by Sparrow's descriptor with
// no sign-in. The machine joins as its one host with the invite `rookery
// host invite` prints, as root, and runs a command over the hub.
func TestSingleMachine(t *testing.T) {
	start := time.Now()
	box := prefix + "-single"
	var bin string
	timed(t, "build", func() { bin = build(t) })
	timed(t, "the machine", func() { freshBox(t, box, subnet+".50", image) })
	incus(t, "file", "push", "--mode", "0755", bin, box+"/usr/local/bin/rookery")
	incus(t, "file", "push", "--mode", "0755", sparrowBinary(t, bin), box+"/usr/local/bin/sparrow")
	in := func(timeout time.Duration, script string) string {
		t.Helper()
		o, err := insideBox(t, box, timeout, script)
		if err != nil {
			t.Fatalf("%v\n%s", err, o)
		}
		return o
	}
	// The person's own account runs the hub and the server, as services
	// of theirs would.
	as := func(script string) string { return "runuser -l ada -c '" + script + "'" }
	in(30*time.Second, "useradd -m -s /bin/bash ada && useradd -m -s /bin/bash agent")
	// rookery serve starts again until the hub has written its descriptor.
	for _, u := range []string{"rk-hub /usr/local/bin/sparrow hub", "rk-serve /usr/local/bin/rookery serve"} {
		in(30*time.Second, "systemd-run --uid=ada --setenv=HOME=/home/ada -p Restart=on-failure -p RestartSec=1 --unit="+u)
	}
	timed(t, "rookery serve on the local hub", func() {
		deadline := time.Now().Add(time.Minute)
		for {
			o, err := insideBox(t, box, 15*time.Second, as("rookery host list"))
			if err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("rookery host list does not answer within a minute: %v\n%s\n%s", err, o, in(10*time.Second, "journalctl -n 40 --no-pager -u rk-hub -u rk-serve"))
			}
			time.Sleep(time.Second)
		}
	})
	// The invite is a secret: it stays in memory, never logged.
	var invite string
	timed(t, "rookery host invite and host join", func() {
		o := in(30*time.Second, as("rookery host invite "+box))
		m := regexp.MustCompile(`sudo rookery host join (rkhost1\.\S+)`).FindStringSubmatch(o)
		if m == nil || !strings.Contains(o, "This machine joins") || strings.Contains(o, "any Linux machine") {
			t.Fatalf("the invite for the machine itself:\n%s", regexp.MustCompile(`rkhost1\.\S+`).ReplaceAllString(o, "INVITE"))
		}
		invite = m[1]
		if o, err := run(t, 2*time.Minute, []byte(invite+"\n"), "incus", "exec", box, "--", "rookery", "host", "join", "-"); err != nil {
			t.Fatalf("host join: %v\n%s", err, o)
		}
		deadline := time.Now().Add(time.Minute)
		for {
			o, err := insideBox(t, box, 15*time.Second, as("rookery exec "+box+" -- id -un"))
			if err == nil && strings.TrimSpace(o) == "agent" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the machine does not answer as its own host within a minute: %v\n%s", err, o)
			}
			time.Sleep(time.Second)
		}
	})
	if o := in(30*time.Second, as("rookery host invite other 2>&1 || true")); !strings.Contains(o, "more hosts need a server install") {
		t.Fatalf("a second host on a single machine:\n%s", o)
	}
	t.Logf("end to end: %.1f s", time.Since(start).Seconds())
}
