//go:build boot

// Package boottest is the media's QEMU boot test (phase 8): a machine
// boots Rookery's installer, installs Ubuntu unattended on a blank disk,
// powers off, boots from its disk with the installer taken out, and
// enrols itself; then it shows in `rookery host list` as online.
//
//	usb   the image as a USB stick, with the invite baked in
//	iso   the image as a CD, with no invite: it is typed at the console
//
// The server is in this process: a hub, `rookery serve` on the fake
// platform, and the mesh's control host (the lighthouse) in user space on
// 127.0.0.1. The guest is on QEMU's user network, where 10.0.2.2 is this
// machine, so the invite names the lighthouse at 10.0.2.2. The guest runs
// the real rookery binary: Nebula with a TUN device, rookeryd, systemd.
//
// It needs qemu-system-x86_64, qemu-img, xorriso, OVMF and an Ubuntu
// Server live ISO ($ROOKERY_BOOT_ISO, or downloaded once into
// $ROOKERY_BOOT_CACHE, default ~/.cache/rookery-boot). Without KVM it
// fails at once; ROOKERY_BOOT_TCG=1 emulates instead, which takes hours.
// ROOKERY_BOOT_KINDS picks usb, iso or both (default both, side by side);
// ROOKERY_BOOT_CPUS and ROOKERY_BOOT_MEMORY (MiB) size each guest (4 and
// 4096); ROOKERY_BOOT_WORK keeps the images, disks and consoles there.
//
//	make boot-test
package boottest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/cli"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/media"
	"github.com/aiviarium/rookery/rookery/media/qemu"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
)

// The deadlines. An install with KVM takes about two minutes and the first
// boot to enrolment well under one; the stall bound catches a hung guest
// long before a deadline.
const (
	installDeadline = 20 * time.Minute
	enrolDeadline   = 6 * time.Minute
	stall           = 3 * time.Minute
	// slirp's address for this machine, as the guest sees it.
	hostFromGuest = "10.0.2.2"
)

// server is the in-process Rookery the guests enrol with.
type server struct {
	e *testenv.Env
}

func startServer(t *testing.T) *server {
	e := testenv.NewFor(t, 50*time.Minute)
	m := meshtest.New(t)
	ln, err := m.Control.Listen(meshtest.HubPort)
	if err != nil {
		t.Fatal(err)
	}
	pc, err := m.Control.ListenUDP(meshtest.HubPort)
	if err != nil {
		t.Fatal(err)
	}
	pin := e.ServeOver(ln, pc, nebcfg.HubName)
	o := e.ServeOptions()
	o.Mesh = e.MeshOptions(m, authority.HubAccess{URL: "https://hub.mesh.internal:7443/sparrow/wt", Pin: pin})
	_, port, err := net.SplitHostPort(m.LighthouseListen)
	if err != nil {
		t.Fatal(err)
	}
	// The lighthouse listens on 127.0.0.1, which the guest reaches as
	// 10.0.2.2.
	o.Mesh.Config.Lighthouses = []nebcfg.Lighthouse{{Overlay: meshtest.ControlAddr.String(), Public: []string{net.JoinHostPort(hostFromGuest, port)}}}
	e.Serve(o, true)
	return &server{e: e}
}

// Connect is how the CLI reaches the hub here: as ada, an admin.
func (s *server) Connect(ctx context.Context) (*node.Node, error) {
	n := node.New(node.Options{Auth: &wire.Auth{Scheme: "bearer", Credentials: cbor.AppendText(nil, testenv.AdminToken)}, Logger: s.e.Log})
	conn, err := s.e.Dial(ctx)
	if err != nil {
		return nil, err
	}
	if err := n.Connect(ctx, conn, false); err != nil {
		return nil, err
	}
	return n, nil
}

// rookery runs the CLI against the server.
func (s *server) rookery(ctx context.Context, args ...string) (string, error) {
	var out, errb bytes.Buffer
	code := cli.Run(ctx, &cli.Env{Version: "boot", Stdout: &out, Stderr: &errb, Hub: s}, args)
	if code != 0 {
		return out.String(), fmt.Errorf("rookery %s exited %d: %s", strings.Join(args, " "), code, errb.String())
	}
	return out.String(), nil
}

func (s *server) invite(t *testing.T, name string) string {
	out, err := s.rookery(s.e.Ctx, "host", "invite", name, "--expires", "2h", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var inv struct{ Token string }
	if err := json.Unmarshal([]byte(out), &inv); err != nil || inv.Token == "" {
		t.Fatalf("host invite: %v %q", err, out)
	}
	return inv.Token
}

type host struct {
	Name, State, Facet string
}

func (s *server) hosts(ctx context.Context) ([]host, error) {
	out, err := s.rookery(ctx, "host", "list", "--json")
	if err != nil {
		return nil, err
	}
	var hs []host
	return hs, json.Unmarshal([]byte(out), &hs)
}

// online waits until the host shows online in `rookery host list`.
func (s *server) online(ctx context.Context, m *qemu.Machine, name string, deadline time.Duration) error {
	end := time.Now().Add(deadline)
	for {
		hs, err := s.hosts(ctx)
		if err != nil {
			return err
		}
		for _, h := range hs {
			if h.Name == name && h.State == "online" {
				return nil
			}
		}
		if !m.Running() {
			return fmt.Errorf("%s stopped before it came online; its console's end:\n%s", name, m.Tail(40))
		}
		if time.Now().After(end) {
			return fmt.Errorf("%s is not online in `rookery host list` within %v (hosts: %+v); its console's end:\n%s", name, deadline, hs, m.Tail(60))
		}
		time.Sleep(2 * time.Second)
	}
}

func cacheDir(t *testing.T) string {
	d := os.Getenv("ROOKERY_BOOT_CACHE")
	if d == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			t.Fatal(err)
		}
		d = filepath.Join(base, "rookery-boot")
	}
	return d
}

// sourceISO is $ROOKERY_BOOT_ISO, or Ubuntu's, downloaded once.
func sourceISO(t *testing.T) string {
	if p := os.Getenv("ROOKERY_BOOT_ISO"); p != "" {
		if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
			t.Fatalf("ROOKERY_BOOT_ISO=%s is not a file", p)
		}
		return p
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	release := os.Getenv("ROOKERY_BOOT_RELEASE")
	if release == "" {
		release = media.DefaultRelease
	}
	p, _, err := media.Fetch(ctx, release, cacheDir(t), testWriter{t})
	if err != nil {
		t.Fatalf("the Ubuntu ISO: %v (or set ROOKERY_BOOT_ISO to one here)", err)
	}
	return p
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// binary builds the rookery binary the guests install.
func binary(t *testing.T) string {
	if p := os.Getenv("ROOKERY_BOOT_BINARY"); p != "" {
		return p
	}
	p := filepath.Join(t.TempDir(), "rookery")
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-ldflags", "-X main.version=boot", "-o", p, "./rookery/cmd/rookery")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build rookery: %v\n%s", err, out)
	}
	return p
}

func timed(t *testing.T, what string, f func()) {
	t.Helper()
	start := time.Now()
	f()
	t.Logf("%-40s %6.1f s", what, time.Since(start).Seconds())
}

func TestBoot(t *testing.T) {
	if err := qemu.Check(); err != nil {
		t.Fatalf("the boot test cannot run here:\n%v", err)
	}
	kvm := qemu.KVM()
	if !kvm && os.Getenv("ROOKERY_BOOT_TCG") != "1" {
		t.Fatal("no KVM here (/dev/kvm is missing or not this user's): the guest would take hours. " +
			"Turn on virtualisation, load kvm_intel or kvm_amd and join the kvm group, or set ROOKERY_BOOT_TCG=1 to emulate")
	}
	kinds := strings.Split(os.Getenv("ROOKERY_BOOT_KINDS"), ",")
	if os.Getenv("ROOKERY_BOOT_KINDS") == "" {
		kinds = []string{"usb", "iso"}
	}
	fw, _ := qemu.FindFirmware()
	start := time.Now()
	var iso, bin string
	var s *server
	timed(t, "the ISO, the binary and the server", func() {
		iso, bin, s = sourceISO(t), binary(t), startServer(t)
	})
	scale := time.Duration(1)
	if !kvm {
		scale = 30
	}
	t.Cleanup(func() { t.Logf("%-40s %6.1f s", "the boot test, end to end", time.Since(start).Seconds()) })
	for _, kind := range kinds {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			boot(t, s, kind, iso, bin, fw, kvm, scale)
		})
	}
}

func boot(t *testing.T, s *server, kind, iso, bin string, fw qemu.Firmware, kvm bool, scale time.Duration) {
	name := "boot-" + kind
	dir := t.TempDir()
	if w := os.Getenv("ROOKERY_BOOT_WORK"); w != "" {
		dir = filepath.Join(w, name)
		_ = os.RemoveAll(dir)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ctx := s.e.Ctx
	started := time.Now()
	invite := s.invite(t, name)
	o := media.Options{Source: iso, Out: filepath.Join(dir, name+".iso"), Binary: bin, Hostname: name, Console: "ttyS0",
		Disk: media.DiskPolicy{Mode: "auto"}, Log: testWriter{t}}
	if kind == "usb" {
		o.Invite = invite
	}
	var img *media.Result
	timed(t, kind+": build the media", func() {
		var err error
		if img, err = media.Build(o, "boot"); err != nil {
			t.Fatal(err)
		}
	})
	m := &qemu.Machine{Name: name, Dir: filepath.Join(dir, "vm"), Disk: filepath.Join(dir, "disk.qcow2"), DiskSerial: "rk8-" + kind,
		Memory: envInt("ROOKERY_BOOT_MEMORY", 4096), CPUs: envInt("ROOKERY_BOOT_CPUS", 4), KVM: kvm, Firmware: fw}
	if err := qemu.NewDisk(m.Disk, "20G"); err != nil {
		t.Fatal(err)
	}
	if kind == "usb" {
		m.USB = img.Image
	} else {
		m.CDROM = img.Image
	}
	t.Cleanup(func() {
		m.Kill()
		if t.Failed() {
			t.Logf("%s's console is in %s", name, filepath.Join(m.Dir, "console.log"))
		}
	})
	timed(t, kind+": unattended install, until power-off", func() {
		if err := m.Start(); err != nil {
			t.Fatal(err)
		}
		if err := m.Wait(ctx, installDeadline*scale, stall*scale); err != nil {
			t.Fatal(err)
		}
	})
	install := m.Log()
	if !strings.Contains(install, "rookery: installing on /dev/vda") || !strings.Contains(install, `serial="rk8-`+kind+`"`) {
		t.Fatalf("the installer did not pick the blank disk:\n%s", m.Tail(80))
	}
	if kind == "usb" {
		// The stick was offered to the installer and refused.
		if !strings.Contains(install, `tran="usb": removable`) {
			t.Errorf("the installer did not see the stick as removable USB:\n%s", m.Tail(80))
		}
		if sum, err := media.SHA256(img.Image); err != nil || sum != img.ImageSHA256 {
			t.Errorf("the installer wrote to the stick it booted from: %v", err)
		}
	}
	_ = os.Rename(filepath.Join(m.Dir, "console.log"), filepath.Join(m.Dir, "install.log"))

	// Take the installer out, as the person does, and power on.
	m.USB, m.CDROM = "", ""
	timed(t, kind+": first boot until online", func() {
		if err := m.Start(); err != nil {
			t.Fatal(err)
		}
		if kind == "iso" {
			if err := m.WaitFor(ctx, "Invite: ", enrolDeadline*scale, stall*scale); err != nil {
				t.Fatal(err)
			}
			if err := m.Type(invite + "\n"); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.online(ctx, m, name, enrolDeadline*scale); err != nil {
			t.Fatal(err)
		}
	})
	hs, err := s.hosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("rookery host list: %+v", hs)
	if !strings.Contains(m.Log(), "rookery: enrolled") {
		t.Errorf("the console did not say it enrolled:\n%s", m.Tail(40))
	}
	// Through the hub, with no SSH: rookeryd runs, the invite is gone,
	// and the agent is the account the installer made.
	out, err := s.rookery(ctx, "exec", name, "--as", "root", "--", "sh", "-c",
		"systemctl is-active rookeryd rookery-mesh; test ! -e "+media.StateDir+"/invite && echo no-invite; id -un ops; systemctl is-enabled ssh 2>/dev/null || echo no-ssh")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"active\nactive", "no-invite", "ops", "no-ssh"} {
		if !strings.Contains(out, want) {
			t.Errorf("on the host, %q is missing:\n%s", want, out)
		}
	}
	t.Logf("%s: from the invite to online in %.1f s (%s)", name, time.Since(started).Seconds(), accel(kvm))
}

func envInt(name string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
		return n
	}
	return def
}

func accel(kvm bool) string {
	if kvm {
		return "KVM"
	}
	return "TCG"
}
