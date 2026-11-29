//go:build e2e

// Package e2e proves phase 1 end to end: on a fresh Ubuntu 24.04 in an
// Incus container, one `rookery server install` brings up the hub,
// Zitadel and Rookery, and `rookery host list` works over the hub after an
// OIDC sign-in through Zitadel's real login pages.
//
// It needs Incus (run it as a member of incus-admin), Docker with the
// images saved (it saves them), Chrome, and Go. Everything it makes is
// named rkp1-*. ROOKERY_E2E_KEEP=1 leaves the container running.
//
// The container has no internet here (firewalld refuses the bridge, spike
// 3): it gets a static address, the images come in as a docker save file,
// and apt reaches the archive through a proxy on the host, carried by an
// Incus proxy device. The installer itself knows nothing of this.
package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/cli"
)

const (
	container = "rkp1-e2e"
	bridge    = "rkp1br0"
	image     = "rkp1-ubuntu-2404"
	subnet    = "10.77.31"
	address   = subnet + ".10"
	adminMail = "admin@rookery.test"
)

var images = []string{"postgres:17-alpine", "ghcr.io/zitadel/zitadel:v4.20.1", "ghcr.io/zitadel/zitadel-login:v4.20.1", "caddy:2.11.8-alpine"}

// run runs a command with a deadline and returns its standard output.
func run(t *testing.T, timeout time.Duration, stdin []byte, name string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return string(out), fmt.Errorf("%s %s did not finish within %v", name, strings.Join(args, " "), timeout)
	}
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, stderr.String())
	}
	return string(out), nil
}

func must(t *testing.T, timeout time.Duration, name string, args ...string) string {
	t.Helper()
	out, err := run(t, timeout, nil, name, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func incus(t *testing.T, args ...string) string {
	t.Helper()
	return must(t, 2*time.Minute, "incus", args...)
}

// inside runs a shell command in the container.
func inside(t *testing.T, timeout time.Duration, script string) (string, error) {
	t.Helper()
	return run(t, timeout, nil, "incus", "exec", container, "--", "sh", "-c", script)
}

// aptProxy is an HTTP forward proxy on the host, for apt in the container.
func aptProxy(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{ResponseHeaderTimeout: 30 * time.Second}
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect || r.URL.Host == "" {
			http.Error(w, "plain HTTP only", http.StatusBadRequest)
			return
		}
		r.RequestURI = ""
		resp, err := tr.RoundTrip(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

func cacheDir(t *testing.T) string {
	d := os.Getenv("ROOKERY_E2E_CACHE")
	if d == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			t.Fatal(err)
		}
		d = filepath.Join(base, "rookery-e2e")
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

// imagesFile saves the images once into the cache.
func imagesFile(t *testing.T) string {
	p := filepath.Join(cacheDir(t), "images.tar")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	for _, im := range images {
		if _, err := run(t, 10*time.Second, nil, "docker", "image", "inspect", im); err != nil {
			must(t, 2*time.Minute, "docker", "pull", "-q", im)
		}
	}
	must(t, 2*time.Minute, "docker", append([]string{"save", "-o", p + ".tmp"}, images...)...)
	if err := os.Rename(p+".tmp", p); err != nil {
		t.Fatal(err)
	}
	return p
}

func build(t *testing.T) string {
	p := filepath.Join(t.TempDir(), "rookery")
	// The binary builds in the workspace, as a release would.
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-X main.version=e2e", "-o", p, "./rookery/cmd/rookery")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOWORK="+filepath.Join(root, "go.work"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return p
}

func timed(t *testing.T, what string, f func()) {
	t.Helper()
	start := time.Now()
	f()
	t.Logf("%-34s %6.1f s", what, time.Since(start).Seconds())
}

// fresh makes the container: the bridge, a fresh Ubuntu 24.04 with
// nesting for Docker, a static address and apt through the host's proxy.
func fresh(t *testing.T) {
	if _, err := run(t, 30*time.Second, nil, "incus", "network", "show", bridge); err != nil {
		incus(t, "network", "create", bridge, "ipv4.address="+subnet+".1/24", "ipv4.nat=false", "ipv6.address=none")
	}
	if _, err := run(t, 30*time.Second, nil, "incus", "image", "show", image); err != nil {
		incus(t, "image", "copy", "images:ubuntu/24.04", "local:", "--alias", image)
	}
	_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", container)
	incus(t, "init", image, container, "-n", bridge, "-c", "security.nesting=true",
		"-c", "security.syscalls.intercept.mknod=true", "-c", "security.syscalls.intercept.setxattr=true")
	netplan := fmt.Sprintf("network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: false\n      dhcp6: false\n      addresses: [%s/24]\n      routes: [{to: default, via: %s.1}]\n", address, subnet)
	f := filepath.Join(t.TempDir(), "netplan.yaml")
	if err := os.WriteFile(f, []byte(netplan), 0o600); err != nil {
		t.Fatal(err)
	}
	incus(t, "file", "push", "--mode", "0600", f, container+"/etc/netplan/10-lxc.yaml")
	if !keep() {
		t.Cleanup(func() { _, _ = run(t, time.Minute, nil, "incus", "delete", "--force", container) })
	}
	incus(t, "start", container)
	port := aptProxy(t)
	incus(t, "config", "device", "add", container, "aptproxy", "proxy", "bind=container",
		"listen=tcp:127.0.0.1:3142", fmt.Sprintf("connect=tcp:127.0.0.1:%d", port))
	deadline := time.Now().Add(2 * time.Minute)
	for {
		out, _ := inside(t, 10*time.Second, "systemctl is-system-running; ip -4 -br addr show eth0")
		if (strings.Contains(out, "running") || strings.Contains(out, "degraded")) && strings.Contains(out, address) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the container did not boot with %s within 2 min: %s", address, out)
		}
		time.Sleep(time.Second)
	}
	if _, err := inside(t, 10*time.Second, `echo 'Acquire::http::Proxy "http://127.0.0.1:3142";' > /etc/apt/apt.conf.d/01rkp1-proxy`); err != nil {
		t.Fatal(err)
	}
}

func keep() bool { return os.Getenv("ROOKERY_E2E_KEEP") == "1" }

// spki returns the base64 SHA-256 of a PEM certificate's public key, the
// pin Chrome takes.
func spki(t *testing.T, pemText string) string {
	blk, _ := pem.Decode([]byte(pemText))
	if blk == nil {
		t.Fatal("no PEM certificate")
	}
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// lineWriter collects output and reports the first line matching re.
type lineWriter struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	re    *regexp.Regexp
	found chan string
	once  sync.Once
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	if m := w.re.FindString(w.buf.String()); m != "" {
		w.once.Do(func() { w.found <- m })
	}
	return len(p), nil
}

func (w *lineWriter) String() string { w.mu.Lock(); defer w.mu.Unlock(); return w.buf.String() }

func TestInstall(t *testing.T) {
	start := time.Now()
	var bin, imgs string
	timed(t, "build and images", func() { bin, imgs = build(t), imagesFile(t) })
	timed(t, "fresh Ubuntu 24.04 container", func() { fresh(t) })
	timed(t, "push binary and images", func() {
		incus(t, "file", "push", "--mode", "0755", bin, container+"/usr/local/sbin/rookery-installer")
		incus(t, "file", "push", "--mode", "0600", imgs, container+"/root/images.tar")
	})
	install := "rookery-installer server install --yes --admin-email " + adminMail + " --address " + address + " --images /root/images.tar"
	var out string
	timed(t, "rookery server install", func() {
		// The output goes to a file too, to be read again if the exec
		// itself breaks.
		o, err := inside(t, 4*time.Minute, install+" >/root/install.log 2>&1; rc=$?; cat /root/install.log; exit $rc")
		out = o
		t.Log("\n" + o)
		if err != nil {
			again, _ := inside(t, 30*time.Second, "cat /root/install.log; echo; journalctl -n 60 --no-pager")
			t.Fatalf("%v\n%s", err, again)
		}
	})
	timed(t, "rookery server install, again", func() {
		o, err := inside(t, 2*time.Minute, install+" 2>&1")
		if err != nil {
			t.Fatalf("%v\n%s", err, o)
		}
		for _, line := range strings.Split(o, "\n") {
			if regexp.MustCompile(`^\[\s*\d+/\d+\]`).MatchString(line) && regexp.MustCompile(`\b(created|made|installed|loaded|pulled|written|started|change\(s\))\b`).MatchString(line) {
				t.Errorf("the second run changed something: %s", line)
			}
		}
		if !strings.Contains(o, "nothing changed") {
			t.Errorf("the second Zitadel setup changed something:\n%s", o)
		}
	})
	if o, err := inside(t, time.Minute, "rookery server status && rookery server doctor"); err != nil {
		t.Fatalf("server status: %v\n%s", err, o)
	}
	// OpenSSL takes the identity provider's certificate too (it checks
	// name constraints harder than Go), and the device sign-in is offered.
	if o, err := inside(t, 30*time.Second, "curl -sSf --cacert /etc/rookery/ca.pem https://"+address+":8443/.well-known/openid-configuration"); err != nil || !strings.Contains(o, `"device_authorization_endpoint"`) {
		t.Fatalf("discovery with curl: %v\n%s", err, o)
	}

	// A host in the database, to see it come back over the hub.
	if _, err := run(t, time.Minute, []byte(`INSERT INTO rookery.hosts (id, name, type, labels) VALUES (gen_random_uuid(), 'e2e-host', 'node', '{"site":"e2e"}') ON CONFLICT (name) DO NOTHING;`),
		"incus", "exec", container, "--", "docker", "exec", "-i", "rookery-postgres", "psql", "-q", "-U", "postgres", "-d", "rookery", "-v", "ON_ERROR_STOP=1"); err != nil {
		t.Fatal(err)
	}
	local, err := inside(t, time.Minute, "rookery host list --local")
	if err != nil || !strings.Contains(local, "e2e-host") {
		t.Fatalf("host list --local: %v\n%s", err, local)
	}

	// What a person on another machine has: the hub's address and pin
	// from the install's output, and a copy of the CA.
	pin := regexp.MustCompile(`(?m)^\s+pin\s+([0-9a-f]{64})$`).FindStringSubmatch(out)
	if pin == nil {
		t.Fatalf("no pin in the install's output")
	}
	ca, err := inside(t, 10*time.Second, "cat /etc/rookery/ca.pem")
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := inside(t, 10*time.Second, "cat /var/lib/rookery/secrets/identity.pem")
	if err != nil {
		t.Fatal(err)
	}
	stateJSON, err := inside(t, 10*time.Second, "cat /var/lib/rookery/secrets/zitadel-state.json")
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		AdminLoginName string `json:"adminLoginName"`
	}
	if err := json.Unmarshal([]byte(stateJSON), &state); err != nil {
		t.Fatal(err)
	}
	// The admin's password stays in memory; it is never logged.
	pw, err := inside(t, 10*time.Second, "cat /var/lib/rookery/secrets/zitadel-admin-password")
	if err != nil {
		t.Fatal(err)
	}
	pw = strings.TrimSpace(pw)
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	caFile := filepath.Join(home, "ca.pem")
	if err := os.WriteFile(caFile, []byte(ca), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	hub := "https://" + address + ":7443"
	timed(t, "rookery login (browser, PKCE)", func() {
		stderr := &lineWriter{re: regexp.MustCompile(`https://\S+/oauth/v2/authorize\S+`), found: make(chan string, 1)}
		var stdout bytes.Buffer
		code := make(chan int, 1)
		go func() {
			code <- cli.Run(ctx, &cli.Env{Version: "e2e", Stdout: &stdout, Stderr: stderr},
				[]string{"login", "--hub", hub, "--pin", pin[1], "--ca", caFile, "--no-browser"})
		}()
		var url string
		select {
		case url = <-stderr.found:
		case c := <-code:
			t.Fatalf("login exited %d before sign-in: %s", c, stderr.String())
		case <-ctx.Done():
			t.Fatalf("login printed no sign-in URL: %s", stderr.String())
		}
		redirected := make(chan struct{})
		go func() {
			// The CLI's loopback listener got the code once its process
			// says it is signed in or fails.
			for !strings.Contains(stderr.String()+stdout.String(), "Signed in") && ctx.Err() == nil {
				if len(code) > 0 {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			close(redirected)
		}()
		if err := signIn(ctx, url, spki(t, leaf), state.AdminLoginName, pw, redirected); err != nil {
			t.Fatal(err)
		}
		select {
		case c := <-code:
			if c != 0 {
				t.Fatalf("login exited %d: %s", c, stderr.String())
			}
		case <-ctx.Done():
			t.Fatal("login did not finish")
		}
		t.Log(strings.TrimSpace(stdout.String()))
	})
	timed(t, "rookery host list over the hub", func() {
		var stdout, stderr bytes.Buffer
		if c := cli.Run(ctx, &cli.Env{Version: "e2e", Stdout: &stdout, Stderr: &stderr}, []string{"host", "list", "--json"}); c != 0 {
			t.Fatalf("host list exited %d: %s", c, stderr.String())
		}
		var hosts []struct{ Name, State string }
		if err := json.Unmarshal(stdout.Bytes(), &hosts); err != nil || len(hosts) != 1 || hosts[0].Name != "e2e-host" {
			t.Fatalf("host list: %v %s", err, stdout.String())
		}
		stdout.Reset()
		if c := cli.Run(ctx, &cli.Env{Version: "e2e", Stdout: &stdout, Stderr: &stderr}, []string{"host", "list"}); c != 0 {
			t.Fatalf("host list exited %d: %s", c, stderr.String())
		}
		t.Log("\n" + stdout.String())
	})
	timed(t, "rookery login --device", func() {
		stderr := &lineWriter{re: regexp.MustCompile(`https://\S+/device\?user_code=\S+`), found: make(chan string, 1)}
		var stdout bytes.Buffer
		code := make(chan int, 1)
		go func() {
			code <- cli.Run(ctx, &cli.Env{Version: "e2e", Stdout: &stdout, Stderr: stderr}, []string{"login", "--device"})
		}()
		var url string
		select {
		case url = <-stderr.found:
		case c := <-code:
			t.Fatalf("login --device exited %d before sign-in: %s", c, stderr.String())
		case <-ctx.Done():
			t.Fatalf("login --device printed no URL: %s", stderr.String())
		}
		finished := make(chan struct{})
		go func() {
			for !strings.Contains(stdout.String(), "Signed in") && len(code) == 0 && ctx.Err() == nil {
				time.Sleep(100 * time.Millisecond)
			}
			close(finished)
		}()
		userCode := regexp.MustCompile(`user_code=(\S+)`).FindStringSubmatch(url)[1]
		if err := deviceSignIn(ctx, url, userCode, spki(t, leaf), state.AdminLoginName, pw, finished); err != nil {
			t.Fatal(err)
		}
		if c := <-code; c != 0 {
			t.Fatalf("login --device exited %d: %s", c, stderr.String())
		}
	})
	t.Logf("end to end: %.1f s", time.Since(start).Seconds())
}
