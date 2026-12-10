//go:build e2e

// Package e2e runs Rookery end to end on real machines.
//
// TestInstallOverSSH is the whole of it: from this machine, one
// `rookery server install root@ADDRESS --private --edge-address ADDRESS`
// over SSH installs a fresh Ubuntu 24.04 in an Incus container with the
// hub and Rookery, whose own sign-in is the issuer, behind the edge, with
// no mesh, and ends with this machine signed in through the issuer's real
// pages on the edge's names, which this process reaches directly: the
// first administrator's invite, redeemed. From outside only SSH and
// the edge's ports answer. Then two more containers become managed hosts
// (hosts_test.go), one over SSH and one from its own shell, and are used
// over the hub with SSH stopped, and another team's hub mounts this one
// (federation_test.go). Last, two more join as a nest and a workstation
// and are applied with a roll-out (apply_test.go), and the nest makes
// machines that join and are applied (machines_test.go). Then backups
// and a restore, through the hub. make e2e runs it, nightly, with
// TestServerRelay, a server behind a relay (make e2e-relay), and
// TestSingleMachine, a single machine in a container that joins as its own
// host (make e2e-single).
//
// TestMachines is the last part alone, for pull requests (make
// e2e-machines): the server is in this process (fixture_test.go), and only
// the nest and its machines are real.
//
// TestServerNest (make e2e-nest) is a server that is a nest of its own.
// TestInVM (make e2e-vm) runs what make e2e does inside an Incus VM, with
// Incus and Docker of its own.
//
// They need Incus (run them as a member of incus-admin) with /dev/net/tun,
// Docker, the machine images (make machine-images) and Go;
// TestInstallOverSSH also ssh.
// Everything they make is named $ROOKERY_E2E_PREFIX-* (default rk-e2e-*).
// ROOKERY_E2E_KEEP=1 leaves the containers running.
//
// The containers have no internet here (firewalld refuses the bridge): each
// gets a static address, apt reaches the archive through a proxy on the
// host, carried by an Incus proxy device, and the edge's sslip.io names are
// answered from the containers' own hosts files or bridge. The installer
// itself knows nothing of this.
package e2e

import (
	"bufio"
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
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/cli"
)

const (
	// image is Ubuntu 24.04 from images:, copied once and kept.
	image     = "rkp1-ubuntu-2404"
	adminMail = "admin@rookery.test"
	// adminPassword is the first administrator's, made up for the test.
	adminPassword = "e2e correct horse battery"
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
	// edge is the edge's address: the server's own, or its relay's
	// (relay_test.go).
	edge = address
	// sslip is the edge's domain: sslip.io answers its names with edge.
	sslip = strings.ReplaceAll(edge, ".", "-") + ".sslip.io"
	// edgeHub and edgeIssuer are the hub and the sign-in pages on the edge
	// the install prints, as a person and a host reach them.
	edgeHub, edgeIssuer = "https://hub." + sslip + ":7443", "https://id." + sslip
)

func envOr(name, def string) string {
	if s := os.Getenv(name); s != "" {
		return s
	}
	return def
}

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
	return insideBox(t, container, timeout, script)
}

// insideBox runs a shell command in the container name.
func insideBox(t *testing.T, name string, timeout time.Duration, script string) (string, error) {
	t.Helper()
	return run(t, timeout, nil, "incus", "exec", name, "--", "sh", "-c", script)
}

// upstream is the proxy this machine's own way out goes through, if any:
// an Incus VM's is the test's on the machine outside it (vm_test.go).
var upstream = os.Getenv("ROOKERY_E2E_UPSTREAM")

// aptProxy is an HTTP forward proxy on the host, for apt in the container,
// and a CONNECT tunnel to port 443 for the apply boxes' HTTPS downloads.
func aptProxy(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{ResponseHeaderTimeout: 30 * time.Second}
	if upstream != "" {
		u, err := url.Parse(upstream)
		if err != nil {
			t.Fatal(err)
		}
		tr.Proxy = http.ProxyURL(u)
	}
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
	up, err := dialOut(r.Host)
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

// dialOut connects to target, through the upstream proxy if there is one.
func dialOut(target string) (net.Conn, error) {
	if upstream == "" {
		return net.DialTimeout("tcp", target, 30*time.Second)
	}
	u, err := url.Parse(upstream)
	if err != nil {
		return nil, err
	}
	c, err := net.DialTimeout("tcp", u.Host, 30*time.Second)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	// The upstream sends nothing after its answer until the client speaks.
	resp, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodConnect})
	if err != nil || resp.StatusCode != http.StatusOK {
		c.Close()
		return nil, fmt.Errorf("CONNECT %s through %s: %v %v", target, upstream, err, resp)
	}
	return c, nil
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

// build is the rookery binary of this checkout, or the one
// $ROOKERY_E2E_BINARY names, with sparrow beside it, where the e2e runs
// without the source (vm_test.go).
func build(t *testing.T) string {
	if p := os.Getenv("ROOKERY_E2E_BINARY"); p != "" {
		return p
	}
	p := filepath.Join(t.TempDir(), "rookery")
	// The binary builds in the test's workspace (GOWORK), as a release would.
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-X main.version=e2e", "-o", p, "./rookery/cmd/rookery")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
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
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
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
func freshFrom(t *testing.T, img string) { freshBox(t, container, address, img) }

// freshBox makes the container name from img at addr on the bridge.
func freshBox(t *testing.T, name, addr, img string) {
	if _, err := run(t, 30*time.Second, nil, "incus", "network", "show", bridge); err != nil {
		incus(t, "network", "create", bridge, "ipv4.address="+subnet+".1/24", "ipv4.nat=false", "ipv6.address=none")
	}
	if _, err := run(t, 30*time.Second, nil, "incus", "image", "show", image); err != nil {
		incus(t, "image", "copy", "images:ubuntu/24.04", "local:", "--alias", image)
	}
	_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", name)
	incus(t, "init", img, name, "-n", bridge, "-c", "security.nesting=true",
		"-c", "security.syscalls.intercept.mknod=true", "-c", "security.syscalls.intercept.setxattr=true")
	netplan := fmt.Sprintf("network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: false\n      dhcp6: false\n      addresses: [%s/24]\n      routes: [{to: default, via: %s.1}]\n", addr, subnet)
	f := filepath.Join(t.TempDir(), "netplan.yaml")
	if err := os.WriteFile(f, []byte(netplan), 0o600); err != nil {
		t.Fatal(err)
	}
	incus(t, "file", "push", "--mode", "0600", f, name+"/etc/netplan/10-lxc.yaml")
	incus(t, "config", "device", "add", name, "tun", "unix-char", "source=/dev/net/tun", "path=/dev/net/tun")
	if !keep() {
		t.Cleanup(func() {
			_, _ = run(t, time.Minute, nil, "incus", "delete", "--force", name)
			_, _ = run(t, time.Minute, nil, "incus", "network", "delete", bridge)
		})
	}
	incus(t, "start", name)
	port := aptProxy(t)
	incus(t, "config", "device", "add", name, "aptproxy", "proxy", "bind=container",
		"listen=tcp:127.0.0.1:3142", fmt.Sprintf("connect=tcp:127.0.0.1:%d", port))
	deadline := time.Now().Add(2 * time.Minute)
	for {
		out, _ := insideBox(t, name, 10*time.Second, "systemctl is-system-running; ip -4 -br addr show eth0")
		if (strings.Contains(out, "running") || strings.Contains(out, "degraded")) && strings.Contains(out, addr) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not boot with %s within 2 min: %s", name, addr, out)
		}
		time.Sleep(time.Second)
	}
	if _, err := insideBox(t, name, 10*time.Second, `echo 'Acquire::http::Proxy "http://127.0.0.1:3142";' > /etc/apt/apt.conf.d/01rk-proxy`); err != nil {
		t.Fatal(err)
	}
}

// sshInto lets root in with a new key on the boxes, the server when none
// is named, and returns the key and a known hosts file of the test's own.
func sshInto(t *testing.T, boxes ...string) (key, knownHosts string) {
	d := t.TempDir()
	key, knownHosts = filepath.Join(d, "id_ed25519"), filepath.Join(d, "known_hosts")
	must(t, 30*time.Second, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "rookery-e2e", "-f", key)
	if len(boxes) == 0 {
		boxes = []string{container}
	}
	for _, b := range boxes {
		if o, err := insideBox(t, b, 3*time.Minute, "command -v sshd >/dev/null || (apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q openssh-server) >/root/ssh-install.log 2>&1 || { tail -20 /root/ssh-install.log; exit 1; }"); err != nil {
			t.Fatalf("openssh-server on %s: %v\n%s", b, err, o)
		}
		incus(t, "file", "push", "--create-dirs", "--mode", "0600", key+".pub", b+"/root/.ssh/authorized_keys")
		if o, err := insideBox(t, b, 30*time.Second, "chmod 700 /root/.ssh && (systemctl enable --now ssh >/dev/null 2>&1 || systemctl enable --now ssh.socket)"); err != nil {
			t.Fatalf("sshd on %s: %v\n%s", b, err, o)
		}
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

func keep() bool { return os.Getenv("ROOKERY_E2E_KEEP") == "1" }

// spki returns the base64 SHA-256 of a PEM certificate's public key, the
// pin the person's browser takes.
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

// inviteRedacted is text without the token of an invite link.
func inviteRedacted(text string) string {
	return regexp.MustCompile(`(/invite#)\S+`).ReplaceAllString(text, "${1}REDACTED")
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
	var bin string
	timed(t, "build", func() { bin = build(t) })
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
	si := installSignedIn(t, ctx, bin, key, knownHosts, nil, "--private", "--edge-address", address)
	installed := si.at.Sub(start)
	stderr, admin, pw := si.stderr, si.admin, si.pw
	linkHub = edgeHub
	var leaf string
	var err error
	// A new install makes no mesh: this machine keeps no offline CA, only
	// the certificate of the CA that certifies the edge.
	srvDir := filepath.Join(home, "rookery", "servers", address)
	if _, err := os.Stat(filepath.Join(srvDir, "offline-ca.key")); err == nil {
		t.Fatalf("the install made an offline CA in %s, and no mesh is installed", srvDir)
	}
	if _, err := os.Stat(filepath.Join(srvDir, "ca.pem")); err != nil {
		t.Fatalf("the install kept no edge CA here: %v", err)
	}
	// What the install printed on the server names the edge.
	for _, want := range []string{edgeHub, "identity   " + edgeIssuer, "desktop    sparrow://connect?"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("the install's result lacks %q:\n%s", want, stderr.String())
		}
	}

	timed(t, "rookery host list on the edge", func() {
		var out, errb bytes.Buffer
		if c := cli.Run(ctx, &cli.Env{Version: "e2e", Stdout: &out, Stderr: &errb}, []string{"host", "list", "--json"}); c != 0 {
			t.Fatalf("host list exited %d: %s", c, errb.String())
		}
		var hosts []struct{ Name string }
		if err := json.Unmarshal(out.Bytes(), &hosts); err != nil {
			t.Fatalf("host list: %v %s", err, out.String())
		}
	})

	// From outside, only the edge's ports answer (rookery.network.edge.edge_ports):
	// SSH, the hub and the sign-in pages, not port 80, which a private edge
	// has no use for.
	timed(t, "the host firewall", func() {
		for _, port := range []string{"7443", "443"} {
			c, err := net.DialTimeout("tcp", net.JoinHostPort(address, port), 5*time.Second)
			if err != nil {
				t.Errorf("port %s does not answer on the edge: %v", port, err)
				continue
			}
			c.Close()
		}
		for _, port := range []string{"8080", "80"} {
			c, err := net.DialTimeout("tcp", net.JoinHostPort(address, port), 2*time.Second)
			if err == nil {
				c.Close()
				t.Errorf("port %s answers from outside", port)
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
	})

	// The install again, from the server's shell, with the same answers:
	// it changes nothing.
	timed(t, "the install again, changing nothing", func() {
		o, err := inside(t, 3*time.Minute, "/root/.rookery-install/rookery server install --yes --private --edge-address "+address+" --address "+address+" --admin-email "+adminMail+
			" --no-firewall-confirm --sparrow /root/.rookery-install/sparrow 2>&1")
		if err != nil {
			t.Fatalf("%v\n%s", err, o)
		}
		for _, line := range strings.Split(o, "\n") {
			if regexp.MustCompile(`^\[\s*\d+/\d+\]`).MatchString(line) && regexp.MustCompile(`\b(created|made|installed|loaded|pulled|written|started|applied|change\(s\))\b`).MatchString(line) {
				t.Errorf("the second run changed something: %s", line)
			}
		}
		if t.Failed() {
			t.Log("\n" + o)
		}
	})
	if o, err := inside(t, time.Minute, "rookery server status && rookery server doctor"); err != nil || !strings.Contains(o, "desktop link") {
		t.Fatalf("server status: %v\n%s", err, o)
	}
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

	// Sign in again at the edge: the CLI reaches the hub and the issuer
	// directly, and so does the browser.
	timed(t, "rookery login --hub EDGE --device", func() {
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
		if !strings.HasPrefix(url, edgeIssuer+"/") {
			t.Fatalf("the sign-in is not on the edge: %s\n%s", url, stderr.String())
		}
		userCode := regexp.MustCompile(`user_code=(\S+)`).FindStringSubmatch(url)[1]
		if err := newPerson(ctx, spki(t, leaf)).deviceSignIn(url, userCode, admin, pw); err != nil {
			t.Fatal(err)
		}
		if c := <-code; c != 0 {
			t.Fatalf("login --device exited %d: %s", c, stderr.String())
		}
		if !strings.Contains(stdout.String(), "Signed in to "+edgeHub) {
			t.Fatalf("login: %s", stdout.String())
		}
	})
	hostsAt := time.Now()
	enrolHosts(t, ready, bin, key)
	timed(t, "another hub mounts this one with a key", func() { linkHubs(t, ctx, bin, pin[1]) })
	hostsTook := time.Since(hostsAt)
	applyAt := time.Now()
	applyHosts(t, ready4, bin)
	appliesTook := time.Since(applyAt)
	machinesAt := time.Now()
	provisionMachines(t, images5, true, true)
	machinesTook := time.Since(machinesAt)
	restoreAt := time.Now()
	backupAndRestore(t)
	t.Logf("to the sign-in page: %.1f s; the hosts: %.1f s; the applies: %.1f s; the machines: %.1f s; the backup and restore: %.1f s; end to end: %.1f s", installed.Seconds(),
		hostsTook.Seconds(), appliesTook.Seconds(), machinesTook.Seconds(), time.Since(restoreAt).Seconds(), time.Since(start).Seconds())
}

// backupAndRestore takes a backup over the hub and keeps it in the server's
// backups folder, which root's backup there joins and the hub sends
// (rookery.backup): a restore from there through the hub refuses the hosts
// the server holds unless it is forced, with no shell on the server, and
// after a forced one the person stays signed in and the hosts link again.
func backupAndRestore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	timed(t, "backups over the hub and root's, restored through the hub", func() {
		f := filepath.Join(t.TempDir(), backup.Name(time.Now()))
		rkMust(t, ctx, "server", "backup", "--out", f)
		rkMust(t, ctx, "server", "backup", "upload", f)
		if out := rkMust(t, ctx, "server", "backup", "list", "--json"); !strings.Contains(out, filepath.Base(f)) {
			t.Fatalf("the server's backups lack %s:\n%s", filepath.Base(f), out)
		}
		// Root's backup in the backups folder is the server's to send. A
		// backup is named by the second it was taken in, and the one
		// uploaded has this second's name.
		time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
		o, err := inside(t, 2*time.Minute, "rookery server backup --local")
		m := regexp.MustCompile(`\((rookery-backup-\S+\.tar\.gz), \d+ bytes, SHA-256 ([0-9a-f]{64})\)`).FindStringSubmatch(o)
		if err != nil || m == nil {
			t.Fatalf("rookery server backup --local as root: %v\n%s", err, o)
		}
		down := filepath.Join(t.TempDir(), m[1])
		rkMust(t, ctx, "server", "backup", "download", m[1], "--out", down)
		if b, err := os.ReadFile(down); err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != m[2] {
			t.Fatalf("root's backup downloaded through the hub is not the one root wrote (%v)", err)
		}
		if out, errOut, code := rk(t, ctx, nil, "server", "restore-here", m[1], "--no-follow"); code == 0 || !strings.Contains(out+errOut, "holds hosts or users") {
			t.Fatalf("a restore through the hub over the server's hosts exited %d:\n%s%s", code, out, errOut)
		}
		rkMust(t, ctx, "server", "restore-here", m[1], "--force")
		for _, h := range hostBoxes {
			deadline := time.Now().Add(2 * time.Minute)
			for {
				out, errOut, code := rk(t, ctx, nil, "exec", h.name, "--", "true")
				if code == 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s does not answer within 2 min of the restore: %s%s", h.name, out, errOut)
				}
				time.Sleep(time.Second)
			}
		}
	})
}

// signedIn is what installSignedIn leaves: the install's output, and the
// first admin's login and the password they chose, which stay in memory.
type signedIn struct {
	stdout *bytes.Buffer
	stderr *lineWriter
	admin  string
	pw     string
	// at is when the sign-in page came up.
	at time.Time
}

// installSignedIn is what the person types, `rookery server install
// root@ADDRESS` with extra flags; everything after the install on the
// server, keeping the hub's address and the browser sign-in on the edge,
// happens in it.
func installSignedIn(t *testing.T, ctx context.Context, bin, key, knownHosts string, stdin io.Reader, extra ...string) *signedIn {
	t.Helper()
	stderr := &lineWriter{re: regexp.MustCompile(`https://\S+/authorize\?\S+`), found: make(chan string, 1)}
	var stdout bytes.Buffer
	code := make(chan int, 1)
	var at time.Time
	go func() {
		code <- cli.Run(ctx, &cli.Env{Version: "e2e", Stdin: stdin, Stdout: &stdout, Stderr: stderr}, append([]string{"server", "install", "root@" + address,
			"--ssh-key", key, "--ssh-option", "UserKnownHostsFile=" + knownHosts, "--binary", bin,
			"--admin-email", adminMail, "--no-browser", "--sparrow", sparrowBinary(t, bin)}, extra...))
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
	t.Log("\n" + inviteRedacted(stderr.String()))
	if !strings.HasPrefix(url, edgeIssuer+"/") {
		t.Fatalf("the sign-in is not on the edge: %s", url)
	}

	// The test reads the issuer's certificate from the container, and the
	// first administrator's invite from the install's output; the invite
	// stays in memory, never logged.
	leaf, err := inside(t, 10*time.Second, "cat /var/lib/rookery/secrets/identity.pem")
	if err != nil {
		t.Fatal(err)
	}
	invite := regexp.MustCompile(`admin\s+(\S+) signs in first: open (https://\S+/invite#\S+)`).FindStringSubmatch(stderr.String())
	if invite == nil {
		t.Fatalf("the install named no first administrator's invite:\n%s", inviteRedacted(stderr.String()))
	}
	admin, pw := invite[1], adminPassword

	timed(t, "sign-in on the edge (browser)", func() {
		me := newPerson(ctx, spki(t, leaf))
		if err := me.redeem(invite[2], "Admin", pw); err != nil {
			t.Fatalf("%v\n%s", err, inviteRedacted(stderr.String()))
		}
		if err := me.signIn(url); err != nil {
			t.Fatalf("%v\n%s", err, inviteRedacted(stderr.String()))
		}
		select {
		case c := <-code:
			if c != 0 {
				t.Fatalf("server install exited %d:\n%s", c, inviteRedacted(stderr.String()))
			}
		case <-ctx.Done():
			t.Fatal("server install did not finish")
		}
	})
	t.Log(strings.TrimSpace(stdout.String()))
	if !strings.Contains(stdout.String(), "Signed in to https://hub."+sslip) {
		t.Fatalf("not signed in at the edge:\n%s", stdout.String())
	}
	return &signedIn{stdout: &stdout, stderr: stderr, admin: admin, pw: pw, at: at}
}
