//go:build e2e

// Package e2e runs Rookery end to end on real machines, in two tests.
//
// TestInstallOverSSH is the whole of it: from this machine, one
// `rookery server install root@ADDRESS` over SSH installs a fresh Ubuntu
// 24.04 in an Incus container with the hub, Zitadel and Rookery on the
// mesh, keeps the offline CA here, and ends with this machine on the mesh
// (Nebula in this process) and signed in through Zitadel's real login
// pages, which Chrome reaches through the CLI's SOCKS5 proxy. The server
// runs Nebula with a real TUN device behind its firewall; from outside
// only SSH and Nebula's port answer. Then two more containers become
// managed hosts (hosts_test.go), one over SSH and one from its own shell,
// and are used over the hub with SSH stopped. Last, two more join as a
// nest and a workstation and are applied with a roll-out (apply_test.go),
// and the nest makes machines that join and are applied
// (machines_test.go). It runs nightly and on main (make e2e).
//
// TestMachines is the last part alone, for pull requests (make
// e2e-machines): the server is in this process (fixture_test.go), and only
// the nest and its machines are real.
//
// They need Incus (run them as a member of incus-admin) with /dev/net/tun,
// Docker, the machine images (make machine-images) and Go;
// TestInstallOverSSH also Chrome and ssh, and saves the server's images.
// Everything they make is named $ROOKERY_E2E_PREFIX-* (default rk-e2e-*).
// ROOKERY_E2E_KEEP=1 leaves the containers running.
//
// The containers have no internet here (firewalld refuses the bridge): each
// gets a static address, the images come in as a docker save file,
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
	// image is Ubuntu 24.04 from images:, copied once and kept.
	image     = "rkp1-ubuntu-2404"
	adminMail = "admin@rookery.test"
)

// The names of what the e2e makes, and its bridge's /24:
// ROOKERY_E2E_PREFIX (at most 12 characters) and ROOKERY_E2E_SUBNET
// change them, for two checkouts on one machine.
var (
	prefix    = envOr("ROOKERY_E2E_PREFIX", "rk-e2e")
	subnet    = envOr("ROOKERY_E2E_SUBNET", "10.77.32")
	container = prefix + "-server"
	bridge    = prefix + "br0"
	address   = subnet + ".10"
	// sslip is the edge's domain: sslip.io answers its names with address.
	sslip = strings.ReplaceAll(address, ".", "-") + ".sslip.io"
)

func envOr(name, def string) string {
	if s := os.Getenv(name); s != "" {
		return s
	}
	return def
}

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

// aptProxy is an HTTP forward proxy on the host, for apt in the container,
// and a CONNECT tunnel to port 443 for the apply boxes' HTTPS downloads.
func aptProxy(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{ResponseHeaderTimeout: 30 * time.Second}
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			tunnel(w, r)
			return
		}
		if r.URL.Host == "" {
			http.Error(w, "a proxy request names its host", http.StatusBadRequest)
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

// tunnel relays a CONNECT to port 443, for the HTTPS downloads of a
// workstation's features (mise, Node.js, PyPI).
func tunnel(w http.ResponseWriter, r *http.Request) {
	if _, port, err := net.SplitHostPort(r.Host); err != nil || port != "443" {
		http.Error(w, "CONNECT to port 443 only", http.StatusForbidden)
		return
	}
	up, err := net.DialTimeout("tcp", r.Host, 30*time.Second)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer up.Close()
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "no hijacking", http.StatusInternalServerError)
		return
	}
	down, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer down.Close()
	_, _ = down.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, buf); done <- struct{}{} }()
	go func() { _, _ = io.Copy(down, up); done <- struct{}{} }()
	<-done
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

// sparrowBinary builds the hub's sparrow program beside the rookery
// binary bin, from the Sparrow module the workspace builds Rookery with:
// the server cannot reach GitHub for it.
func sparrowBinary(t *testing.T, bin string) string {
	p := filepath.Join(filepath.Dir(bin), "sparrow")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-trimpath", "-o", p, "github.com/aiviarium/sparrow/go/cmd/sparrow")
	cmd.Dir = filepath.Join(root, "rookery")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOWORK="+filepath.Join(root, "go.work"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build sparrow: %v\n%s", err, out)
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
func fresh(t *testing.T) { freshFrom(t, image) }

// freshFrom makes the container from an image of its own.
func freshFrom(t *testing.T, img string) {
	if _, err := run(t, 30*time.Second, nil, "incus", "network", "show", bridge); err != nil {
		incus(t, "network", "create", bridge, "ipv4.address="+subnet+".1/24", "ipv4.nat=false", "ipv6.address=none")
	}
	if _, err := run(t, 30*time.Second, nil, "incus", "image", "show", image); err != nil {
		incus(t, "image", "copy", "images:ubuntu/24.04", "local:", "--alias", image)
	}
	_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", container)
	incus(t, "init", img, container, "-n", bridge, "-c", "security.nesting=true",
		"-c", "security.syscalls.intercept.mknod=true", "-c", "security.syscalls.intercept.setxattr=true")
	netplan := fmt.Sprintf("network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: false\n      dhcp6: false\n      addresses: [%s/24]\n      routes: [{to: default, via: %s.1}]\n", address, subnet)
	f := filepath.Join(t.TempDir(), "netplan.yaml")
	if err := os.WriteFile(f, []byte(netplan), 0o600); err != nil {
		t.Fatal(err)
	}
	incus(t, "file", "push", "--mode", "0600", f, container+"/etc/netplan/10-lxc.yaml")
	incus(t, "config", "device", "add", container, "tun", "unix-char", "source=/dev/net/tun", "path=/dev/net/tun")
	if !keep() {
		t.Cleanup(func() {
			_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", container)
			_, _ = run(t, time.Minute, nil, "incus", "network", "delete", bridge)
		})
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
	if _, err := inside(t, 10*time.Second, `echo 'Acquire::http::Proxy "http://127.0.0.1:3142";' > /etc/apt/apt.conf.d/01rk-proxy`); err != nil {
		t.Fatal(err)
	}
}

// sshInto lets root in with a new key, and returns the key and a known
// hosts file of the test's own.
func sshInto(t *testing.T) (key, knownHosts string) {
	d := t.TempDir()
	key, knownHosts = filepath.Join(d, "id_ed25519"), filepath.Join(d, "known_hosts")
	must(t, 30*time.Second, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "rookery-e2e", "-f", key)
	if o, err := inside(t, 3*time.Minute, "command -v sshd >/dev/null || (apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q openssh-server) >/root/ssh-install.log 2>&1 || { tail -20 /root/ssh-install.log; exit 1; }"); err != nil {
		t.Fatalf("openssh-server: %v\n%s", err, o)
	}
	incus(t, "file", "push", "--create-dirs", "--mode", "0600", key+".pub", container+"/root/.ssh/authorized_keys")
	if o, err := inside(t, 30*time.Second, "chmod 700 /root/.ssh && (systemctl enable --now ssh >/dev/null 2>&1 || systemctl enable --now ssh.socket)"); err != nil {
		t.Fatalf("sshd: %v\n%s", err, o)
	}
	return key, knownHosts
}

// journal returns the last lines of the server's units' journals, for a
// step that failed on the server.
func journal(t *testing.T, name string) string {
	t.Helper()
	o, err := run(t, 30*time.Second, nil, "incus", "exec", name, "--", "sh", "-c",
		"for u in rookery-serve rookery-hub; do echo \"--- journalctl -u $u\"; journalctl -n 60 --no-pager -o short-monotonic -u $u; done")
	if err != nil {
		return fmt.Sprintf("(no journal: %v)", err)
	}
	return o
}

// bunBinary is the Bun the server gets: $ROOKERY_BUN or bun on the PATH,
// which has to be Bun 1.4.3. The container cannot download it.
func bunBinary(t *testing.T) string {
	p := os.Getenv("ROOKERY_BUN")
	if p == "" {
		var err error
		if p, err = exec.LookPath("bun"); err != nil {
			t.Fatal("the e2e test needs Bun 1.4.3 here, to install on the server: set ROOKERY_BUN or put bun on the PATH")
		}
	}
	return p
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

func TestInstallOverSSH(t *testing.T) {
	start := time.Now()
	var bin, imgs string
	timed(t, "build and images", func() { bin, imgs = build(t), imagesFile(t) })
	timed(t, "fresh Ubuntu 24.04 container", func() { fresh(t) })
	var key, knownHosts string
	timed(t, "openssh-server and a key", func() { key, knownHosts = sshInto(t) })
	ready := prepareHosts(t, key)
	ready4 := prepareApplyHosts(t)
	images5 := exportMachineImages(t)

	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	si := installSignedIn(t, ctx, bin, imgs, key, knownHosts, "--private", "--edge-address", address)
	installed := si.at.Sub(start)
	stderr, admin, pw := si.stderr, si.admin, si.pw
	var leaf string
	var err error
	// The offline CA is here, and its key is nowhere on the server.
	offline, err := os.ReadFile(filepath.Join(home, "rookery", "servers", address, "offline-ca.key"))
	if err != nil {
		t.Fatalf("the offline CA is not on this machine: %v", err)
	}
	body := strings.Split(strings.TrimSpace(string(offline)), "\n")[1]
	if o, err := run(t, 30*time.Second, []byte(body+"\n"), "incus", "exec", container, "--", "sh", "-c", "grep -rlF -f /dev/stdin /etc /var/lib/rookery /root || true"); err != nil || strings.TrimSpace(o) != "" {
		t.Fatalf("the offline CA's key is on the server: %v %q", err, o)
	}

	// Bun came with the install; the server-side plugin runtime is off by default.
	if o, err := inside(t, 10*time.Second, "/usr/lib/rookery/bun --version"); err != nil || strings.TrimSpace(o) != "1.4.3" {
		t.Fatalf("Bun and the plugins on the server: %v\n%s", err, o)
	}

	timed(t, "rookery host list over the mesh", func() {
		var out, errb bytes.Buffer
		if c := cli.Run(ctx, &cli.Env{Version: "e2e", Stdout: &out, Stderr: &errb}, []string{"host", "list", "--json"}); c != 0 {
			t.Fatalf("host list exited %d: %s", c, errb.String())
		}
		var hosts []struct{ Name string }
		if err := json.Unmarshal(out.Bytes(), &hosts); err != nil {
			t.Fatalf("host list: %v %s", err, out.String())
		}
	})
	timed(t, "rookery mesh status", func() {
		var out, errb bytes.Buffer
		if c := cli.Run(ctx, &cli.Env{Version: "e2e", Stdout: &out, Stderr: &errb}, []string{"mesh", "status"}); c != 0 {
			t.Fatalf("mesh status exited %d: %s", c, errb.String())
		}
		t.Log("\n" + out.String())
	})

	// From outside, the hub, the sign-in pages and Postgres do not
	// answer; SSH does.
	timed(t, "the host firewall", func() {
		for _, port := range []string{"7443", "443", "5433", "8080"} {
			c, err := net.DialTimeout("tcp", net.JoinHostPort(address, port), 2*time.Second)
			if err == nil {
				c.Close()
				t.Errorf("port %s answers from outside the mesh", port)
			}
		}
		c, err := net.DialTimeout("tcp", net.JoinHostPort(address, "22"), 5*time.Second)
		if err != nil {
			t.Errorf("SSH does not answer: %v", err)
		} else {
			c.Close()
		}
		if o, err := inside(t, 10*time.Second, "systemctl is-enabled rookery-firewall.service; systemctl is-active rookery-firewall-revert.timer || true"); err != nil || !strings.HasPrefix(o, "enabled") || strings.Contains(o, "\nactive") {
			t.Errorf("the firewall is not kept: %v %q", err, o)
		}
		if o, err := inside(t, 10*time.Second, "systemctl is-active rookery-mesh; ip -br addr show nebula1"); err != nil || !strings.Contains(o, "10.42.0.1") {
			t.Errorf("Nebula's TUN device: %v %q", err, o)
		}
	})

	// The install again, from the server's shell, with --private=false
	// (the saved answers keep --private otherwise): it switches the
	// server to its client edge on its own address. The
	// e2e's address is private, so the edge's names (on sslip.io, which
	// the test's own DNS resolves) get Rookery's CA's certificates, and
	// Zitadel takes its new external domain.
	installAgain := func() string {
		o, err := inside(t, 3*time.Minute, "/root/.rookery-install/rookery server install --yes --private=false --address "+address+" --admin-email "+adminMail+
			" --offline-ca /root/.rookery-install/offline-ca.crt --control-cert /root/.rookery-install/control.crt --no-firewall-confirm --no-invite --images /root/.rookery-install/images.tar --sparrow /root/.rookery-install/sparrow 2>&1")
		if err != nil {
			t.Fatalf("%v\n%s", err, o)
		}
		return o
	}
	edgeHub, edgeIssuer := "https://hub."+sslip+":7443", "https://id."+sslip
	timed(t, "the install again, onto the edge", func() {
		o := installAgain()
		if c, err := inside(t, 30*time.Second, "rookery server firewall confirm"); err != nil {
			t.Fatalf("firewall confirm: %v\n%s", err, c)
		}
		for _, want := range []string{edgeHub, "identity   " + edgeIssuer, "made again with the new settings", "desktop    sparrow://connect?"} {
			if !strings.Contains(o, want) {
				t.Errorf("the switch to the edge lacks %q:\n%s", want, o)
			}
		}
	})
	timed(t, "the install again, changing nothing", func() {
		o := installAgain()
		for _, line := range strings.Split(o, "\n") {
			if regexp.MustCompile(`^\[\s*\d+/\d+\]`).MatchString(line) && regexp.MustCompile(`\b(created|made|installed|loaded|pulled|written|started|applied|change\(s\))\b`).MatchString(line) {
				t.Errorf("the third run changed something: %s", line)
			}
		}
		if t.Failed() {
			t.Log("\n" + o)
		}
	})
	if o, err := inside(t, time.Minute, "rookery server status && rookery server doctor"); err != nil || !strings.Contains(o, "desktop link") {
		t.Fatalf("server status: %v\n%s", err, o)
	}
	// From outside now: the edge's hub and sign-in pages, not Postgres or
	// Zitadel itself.
	timed(t, "the host firewall with the edge", func() {
		for _, port := range []string{"7443", "443"} {
			c, err := net.DialTimeout("tcp", net.JoinHostPort(address, port), 5*time.Second)
			if err != nil {
				t.Errorf("port %s does not answer on the edge: %v", port, err)
				continue
			}
			c.Close()
		}
		for _, port := range []string{"5433", "8080", "80"} {
			c, err := net.DialTimeout("tcp", net.JoinHostPort(address, port), 2*time.Second)
			if err == nil {
				c.Close()
				t.Errorf("port %s answers from outside", port)
			}
		}
	})
	leaf, err = inside(t, 10*time.Second, "cat /var/lib/rookery/secrets/identity.pem")
	if err != nil {
		t.Fatal(err)
	}
	caPEM, err := inside(t, 10*time.Second, "cat /etc/rookery/ca.pem")
	if err != nil {
		t.Fatal(err)
	}
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, []byte(caPEM), 0o644); err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`pin\s+([0-9a-f]{64})`).FindStringSubmatch(stderr.String())
	if pin == nil {
		t.Fatalf("the install printed no pin:\n%s", stderr.String())
	}

	// Sign in at the edge, with no Nebula: the CLI reaches the hub and
	// Zitadel directly, and so does the browser.
	timed(t, "rookery login --hub EDGE --device, without the mesh", func() {
		stderr := &lineWriter{re: regexp.MustCompile(`https://\S+/device\?user_code=\S+`), found: make(chan string, 1)}
		var stdout bytes.Buffer
		code := make(chan int, 1)
		go func() {
			code <- cli.Run(ctx, &cli.Env{Version: "e2e", Stdout: &stdout, Stderr: stderr}, []string{"login", "--hub", edgeHub, "--pin", pin[1], "--ca", caFile, "--device"})
		}()
		var url string
		select {
		case url = <-stderr.found:
		case c := <-code:
			t.Fatalf("login --device exited %d before sign-in: %s", c, stderr.String())
		case <-ctx.Done():
			t.Fatalf("login --device printed no URL: %s", stderr.String())
		}
		if !strings.HasPrefix(url, edgeIssuer+"/") || strings.Contains(stderr.String(), "socks5://") {
			t.Fatalf("the sign-in is not on the edge: %s\n%s", url, stderr.String())
		}
		browserProxy = ""
		finished := make(chan struct{})
		go func() {
			for !strings.Contains(stdout.String(), "Signed in") && len(code) == 0 && ctx.Err() == nil {
				time.Sleep(100 * time.Millisecond)
			}
			close(finished)
		}()
		userCode := regexp.MustCompile(`user_code=(\S+)`).FindStringSubmatch(url)[1]
		if err := deviceSignIn(ctx, url, userCode, spki(t, leaf), admin[1], pw, finished); err != nil {
			t.Fatal(err)
		}
		if c := <-code; c != 0 {
			t.Fatalf("login --device exited %d: %s", c, stderr.String())
		}
		if !strings.Contains(stdout.String(), "Signed in to "+edgeHub) {
			t.Fatalf("login: %s", stdout.String())
		}
	})
	timed(t, "rookery host list on the edge", func() {
		var out, errb bytes.Buffer
		if c := cli.Run(ctx, &cli.Env{Version: "e2e", Stdout: &out, Stderr: &errb}, []string{"host", "list", "--json"}); c != 0 {
			t.Fatalf("host list exited %d: %s", c, errb.String())
		}
	})
	hostsAt := time.Now()
	enrolHosts(t, ready, bin, key)
	hostsTook := time.Since(hostsAt)
	applyAt := time.Now()
	applyHosts(t, ready4, bin)
	appliesTook := time.Since(applyAt)
	machinesAt := time.Now()
	provisionMachines(t, images5, true)
	t.Logf("to the sign-in page: %.1f s; the hosts: %.1f s; the applies: %.1f s; the machines: %.1f s; end to end: %.1f s", installed.Seconds(),
		hostsTook.Seconds(), appliesTook.Seconds(), time.Since(machinesAt).Seconds(), time.Since(start).Seconds())
}

// signedIn is what installSignedIn leaves: the install's output, and the
// first admin's login and password, which stay in memory.
type signedIn struct {
	stdout *bytes.Buffer
	stderr *lineWriter
	admin  []string
	pw     string
	// at is when the sign-in page came up.
	at time.Time
}

// installSignedIn is what the person types, `rookery server install
// root@ADDRESS` with extra flags; everything after the install on the
// server, the join and the browser sign-in through the mesh, happens in
// it.
func installSignedIn(t *testing.T, ctx context.Context, bin, imgs, key, knownHosts string, extra ...string) *signedIn {
	t.Helper()
	stderr := &lineWriter{re: regexp.MustCompile(`https://\S+/oauth/v2/authorize\S+`), found: make(chan string, 1)}
	var stdout bytes.Buffer
	code := make(chan int, 1)
	var at time.Time
	go func() {
		code <- cli.Run(ctx, &cli.Env{Version: "e2e", Stdout: &stdout, Stderr: stderr}, append([]string{"server", "install", "root@" + address,
			"--ssh-key", key, "--ssh-option", "UserKnownHostsFile=" + knownHosts, "--binary", bin, "--images", imgs,
			"--admin-email", adminMail, "--no-browser", "--bun", bunBinary(t), "--sparrow", sparrowBinary(t, bin)}, extra...))
	}()
	var url string
	timed(t, "rookery server install root@ADDRESS", func() {
		select {
		case url = <-stderr.found:
		case c := <-code:
			t.Fatalf("server install exited %d before the sign-in:\n%s\n%s", c, stderr.String(), journal(t, container))
		case <-ctx.Done():
			t.Fatalf("server install printed no sign-in URL:\n%s\n%s", stderr.String(), journal(t, container))
		}
		at = time.Now()
	})
	t.Log("\n" + stderr.String())
	if !strings.Contains(url, "https://id.mesh.internal/") {
		t.Fatalf("the sign-in is not on the mesh: %s", url)
	}
	proxy := regexp.MustCompile(`socks5://127\.0\.0\.1:\d+`).FindString(stderr.String())
	if proxy == "" {
		t.Fatal("the CLI printed no proxy onto the mesh")
	}
	browserProxy = proxy

	// The test reads the admin's password and the identity provider's
	// certificate from the container; they stay in memory, never logged.
	leaf, err := inside(t, 10*time.Second, "cat /var/lib/rookery/secrets/identity.pem")
	if err != nil {
		t.Fatal(err)
	}
	// The install names the admin's login.
	admin := regexp.MustCompile(`admin\s+(\S+); the password is in`).FindStringSubmatch(stderr.String())
	if admin == nil {
		t.Fatalf("the install named no admin:\n%s", stderr.String())
	}
	pw, err := inside(t, 10*time.Second, "cat /var/lib/rookery/secrets/zitadel-admin-password")
	if err != nil {
		t.Fatal(err)
	}
	pw = strings.TrimSpace(pw)

	timed(t, "sign-in through the mesh (browser)", func() {
		redirected := make(chan struct{})
		go func() {
			for !strings.Contains(stdout.String(), "Signed in") && len(code) == 0 && ctx.Err() == nil {
				time.Sleep(100 * time.Millisecond)
			}
			close(redirected)
		}()
		if err := signIn(ctx, url, spki(t, leaf), admin[1], pw, redirected); err != nil {
			t.Fatalf("%v\n%s", err, stderr.String())
		}
		select {
		case c := <-code:
			if c != 0 {
				t.Fatalf("server install exited %d:\n%s", c, stderr.String())
			}
		case <-ctx.Done():
			t.Fatal("server install did not finish")
		}
	})
	t.Log(strings.TrimSpace(stdout.String()))
	if !strings.Contains(stdout.String(), "Joined the mesh as 10.42.") || !strings.Contains(stdout.String(), "Signed in to https://hub.mesh.internal:7443") {
		t.Fatalf("not on the mesh and signed in:\n%s", stdout.String())
	}
	return &signedIn{stdout: &stdout, stderr: stderr, admin: admin, pw: pw, at: at}
}
