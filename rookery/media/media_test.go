package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const ubuntuGrub = `set timeout=30

loadfont unicode

menuentry "Try or Install Ubuntu Server" {
    set gfxpayload=keep
    linux  /casper/vmlinuz  ---
    initrd /casper/initrd
}
menuentry 'UEFI Firmware Settings' {
    fwsetup
}
`

func TestPatchGrub(t *testing.T) {
	out, err := PatchGrub(ubuntuGrub, "ttyS0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "set default=0\nset timeout=5\n") || strings.Contains(out, "timeout=30") {
		t.Fatalf("menu timing:\n%s", out)
	}
	want := `/casper/vmlinuz  autoinstall "ds=nocloud;s=/cdrom/nocloud/" console=tty0 console=ttyS0,115200n8 ---`
	if !strings.Contains(out, want) {
		t.Fatalf("kernel line:\n%s", out)
	}
	again, err := PatchGrub(out, "ttyS0")
	if err != nil || strings.Count(again, "autoinstall") != 1 {
		t.Fatalf("patching twice: %v\n%s", err, again)
	}
	if _, err := PatchGrub("menuentry x {\n linux /boot/vmlinuz\n}\n", ""); err == nil {
		t.Fatal("a menu without the installer was patched")
	}
}

func TestAutoinstall(t *testing.T) {
	o := Options{Hostname: "lap-1", User: "ops", Keyboard: "de", Console: "ttyS0", SSHKeys: []string{"ssh-ed25519 AAAA"}}
	ai := Autoinstall(o)
	b, err := UserData(ai)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b, []byte("#cloud-config\n{")) {
		t.Fatalf("user-data: %.40s", b)
	}
	var doc struct {
		Autoinstall struct {
			Identity struct{ Hostname, Username, Password string }
			SSH      struct {
				Install bool `json:"install-server"`
				AllowPw bool `json:"allow-pw"`
			}
			Storage struct {
				Layout struct {
					Name  string
					Match map[string]string
				}
			}
			Apt struct {
				Fallback string
				Primary  []struct{ URI string }
			}
			Early    [][]string `json:"early-commands"`
			Late     []string   `json:"late-commands"`
			Shutdown string
		}
	}
	if err := json.Unmarshal(b[len("#cloud-config\n"):], &doc); err != nil {
		t.Fatal(err)
	}
	a := doc.Autoinstall
	if a.Identity.Hostname != "lap-1" || a.Identity.Username != "ops" || a.Identity.Password != "*" {
		t.Errorf("identity: %+v", a.Identity)
	}
	if !a.SSH.Install || a.SSH.AllowPw {
		t.Errorf("ssh: %+v", a.SSH)
	}
	if a.Storage.Layout.Name != "direct" || a.Storage.Layout.Match["path"] != NotChosen {
		t.Errorf("storage: %+v", a.Storage)
	}
	if a.Apt.Fallback != "offline-install" || a.Apt.Primary[0].URI != OfflineMirror {
		t.Errorf("apt: %+v", a.Apt)
	}
	if len(a.Early) != 1 || !strings.Contains(a.Early[0][2], "media installer prepare") {
		t.Errorf("early: %v", a.Early)
	}
	if len(a.Late) != 2 || !strings.Contains(a.Late[0], "media installer stage") || !strings.Contains(a.Late[1], "update-grub") {
		t.Errorf("late: %v", a.Late)
	}
	if a.Shutdown != "poweroff" {
		t.Errorf("shutdown: %s", a.Shutdown)
	}
}

func TestOptionsCheck(t *testing.T) {
	o := Options{Source: "x.iso", Out: "y.iso", Hostname: "Bad_Name", User: "root", PasswordHash: "hunter2",
		SSHKeys: []string{"not a key"}, Console: "com1", Invite: "rk1-nope", Disk: DiskPolicy{Mode: "serial"}}
	err := o.check()
	if err == nil {
		t.Fatal("bad options passed")
	}
	for _, want := range []string{"hostname", "account name", "crypt hash", "SSH key 1", "console", "invite", "ID_SERIAL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("no complaint about %s: %v", want, err)
		}
	}
	// The password itself never shows in the error.
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("the password is in the error: %v", err)
	}
}

func TestParseDisk(t *testing.T) {
	for in, want := range map[string]string{"": "auto", "auto": "auto", "largest": "largest", "serial:S1": "serial:S1",
		"model:Samsung*": "model:Samsung*", "path:/dev/nvme0n1": "path:/dev/nvme0n1"} {
		p, err := ParseDisk(in)
		if err != nil || p.String() != want {
			t.Errorf("%q: %v %v", in, p, err)
		}
	}
	for _, in := range []string{"serial:", "serial:S*", "path:nvme0n1", "model:", "biggest"} {
		if _, err := ParseDisk(in); err == nil {
			t.Errorf("%q passed", in)
		}
	}
}

// lsblk as the installer sees a laptop booted from a stick: an NVMe
// disk, the stick on USB with the live system mounted, an SD card reader.
const laptopLsblk = `{"blockdevices": [
  {"path":"/dev/nvme0n1","type":"disk","rm":false,"ro":false,"tran":"nvme","size":512110190592,"rota":false,"model":"Samsung SSD 980","serial":"S1","mountpoints":[null]},
  {"path":"/dev/sda","type":"disk","rm":true,"ro":false,"tran":"usb","size":31914983424,"rota":true,"model":"Flash","serial":"U1","mountpoints":[null],
   "children":[{"path":"/dev/sda1","type":"part","mountpoints":["/cdrom"]}]},
  {"path":"/dev/mmcblk0","type":"disk","rm":"1","ro":"0","tran":null,"size":"0","rota":"0","model":null,"serial":null,"mountpoints":[null]},
  {"path":"/dev/sr0","type":"rom","rm":true,"ro":false,"tran":"sata","size":1073741312,"rota":true,"model":"DVD","serial":null,"mountpoints":[null]},
  {"path":"/dev/loop0","type":"loop","rm":false,"ro":true,"tran":null,"size":1,"rota":false,"model":null,"serial":null,"mountpoints":["/rofs"]}
]}`

func TestChooseDisk(t *testing.T) {
	disks, err := ParseLsblk([]byte(laptopLsblk), map[string]string{"/dev/nvme0n1": "Samsung_SSD_980_S1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(disks) != 5 || disks[1].Transport != "usb" || !disks[1].Mounted || !disks[2].Removable || disks[0].Serial != "Samsung_SSD_980_S1" {
		t.Fatalf("parsed: %+v", disks)
	}
	for _, p := range []DiskPolicy{{Mode: "auto"}, {Mode: "largest"}, {Mode: "serial", Serial: "Samsung_SSD_980_S1"},
		{Mode: "model", Model: "Samsung*"}, {Mode: "path", Path: "/dev/nvme*"}, {Mode: "auto", Kind: "ssd"}} {
		d, err := p.Choose(disks)
		if err != nil || d.Path != "/dev/nvme0n1" {
			t.Errorf("%s: %v %v", p, d.Path, err)
		}
	}
	// The stick is never the target, even when named.
	for _, p := range []DiskPolicy{{Mode: "path", Path: "/dev/sda"}, {Mode: "serial", Serial: "U1"}, {Mode: "auto", Kind: "hdd"}} {
		if d, err := p.Choose(disks); err == nil {
			t.Errorf("%s chose %s", p, d.Path)
		} else if !strings.Contains(err.Error(), "Nothing was erased") || !strings.Contains(err.Error(), "/dev/sda removable") {
			t.Errorf("%s: %v", p, err)
		}
	}
	// Two internal disks: auto refuses, largest picks.
	two := append([]Disk{{Path: "/dev/vdb", Type: "disk", Size: 1 << 40, Model: "big"}}, disks...)
	if _, err := (DiskPolicy{Mode: "auto"}).Choose(two); err == nil || !strings.Contains(err.Error(), "matches 2 disks") {
		t.Errorf("auto with two disks: %v", err)
	}
	if d, err := (DiskPolicy{Mode: "largest"}).Choose(two); err != nil || d.Path != "/dev/vdb" {
		t.Errorf("largest: %v %v", d.Path, err)
	}
	if d, err := (DiskPolicy{Mode: "smallest"}).Choose(two); err != nil || d.Path != "/dev/nvme0n1" {
		t.Errorf("smallest: %v %v", d.Path, err)
	}
}

// writeMedia makes a media folder as Build lays it out.
func writeMedia(t *testing.T, invite bool, s Settings) string {
	t.Helper()
	dir := t.TempDir()
	o := Options{Hostname: s.Hostname, User: s.User, Keyboard: "us", Console: s.Console}
	ai, _ := json.Marshal(map[string]any{"autoinstall": Autoinstall(o)})
	set, _ := json.Marshal(s)
	files := map[string]string{"autoinstall.json": string(ai), "media.json": string(set), "rookery": "#!/bin/sh\n"}
	if invite {
		files["invite"] = "rk1-invite\n"
	}
	for n, b := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestPrepare(t *testing.T) {
	dir := writeMedia(t, false, Settings{Version: 1, Disk: DiskPolicy{Mode: "auto"}, Hostname: "h", User: "ops"})
	disks, _ := ParseLsblk([]byte(laptopLsblk), nil)
	out := filepath.Join(t.TempDir(), "autoinstall.yaml")
	var log bytes.Buffer
	d, err := Prepare(dir, out, disks, &log)
	if err != nil || d.Path != "/dev/nvme0n1" {
		t.Fatalf("%v %v\n%s", d.Path, err, log.String())
	}
	b, _ := os.ReadFile(out)
	var doc struct {
		Autoinstall struct {
			Storage struct {
				Layout struct{ Match map[string]string }
			}
		}
	}
	if err := json.Unmarshal(b, &doc); err != nil || doc.Autoinstall.Storage.Layout.Match["path"] != "/dev/nvme0n1" {
		t.Fatalf("rewritten: %v %s", err, b)
	}
	if st, _ := os.Stat(out); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	// No eligible disk: the file is not written.
	out2 := filepath.Join(t.TempDir(), "autoinstall.yaml")
	if _, err := Prepare(dir, out2, disks[1:], &log); err == nil {
		t.Fatal("prepared without a disk")
	}
	if _, err := os.Stat(out2); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the autoinstall was written without a disk")
	}
}

func TestStage(t *testing.T) {
	dir := writeMedia(t, true, Settings{Version: 1, Disk: DiskPolicy{Mode: "auto"}, Hostname: "lap-1", User: "ops", NoPassword: true, Console: "ttyS0"})
	target := t.TempDir()
	src := filepath.Join(target, "etc/apt/sources.list.d")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	sources := "Types: deb\nURIs: " + OfflineMirror + "\nSuites: resolute resolute-updates\nComponents: main\n\n" +
		"Types: deb\nURIs: " + OfflineMirror + "\nSuites: resolute-security\nComponents: main\n"
	if err := os.WriteFile(filepath.Join(src, "ubuntu.sources"), []byte(sources), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "etc/apt/sources.list"), []byte("deb "+OfflineMirror+" noble main\ndeb "+OfflineMirror+" noble-security main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if err := Stage(dir, target, &log); err != nil {
		t.Fatal(err)
	}
	check := func(p string, mode os.FileMode, has string) {
		t.Helper()
		st, err := os.Stat(filepath.Join(target, p))
		if err != nil {
			t.Errorf("%s: %v", p, err)
			return
		}
		if st.Mode().Perm() != mode {
			t.Errorf("%s: mode %v, want %v", p, st.Mode().Perm(), mode)
		}
		b, _ := os.ReadFile(filepath.Join(target, p))
		if !strings.Contains(string(b), has) {
			t.Errorf("%s lacks %q:\n%s", p, has, b)
		}
	}
	check("/usr/local/bin/rookery", 0o755, "#!/bin/sh")
	check(StateDir, 0o700, "")
	check(StateDir+"/invite", 0o600, "rk1-invite")
	check(StateDir+"/enrol.json", 0o600, `"agent": "ops"`)
	check("/etc/systemd/system/"+EnrolUnit, 0o644, "ExecStart=/usr/local/bin/rookery media enrol")
	check("/etc/systemd/system/"+EnrolUnit, 0o644, "serial-getty@ttyS0.service")
	check("/etc/sudoers.d/90-rookery-media", 0o440, "ops ALL=(ALL) NOPASSWD:ALL")
	check("/etc/default/grub.d/90-rookery-console.cfg", 0o644, "console=ttyS0,115200n8")
	check("/etc/apt/sources.list.d/ubuntu.sources", 0o644, "URIs: "+Archive+"\nSuites: resolute resolute-updates")
	check("/etc/apt/sources.list.d/ubuntu.sources", 0o644, "URIs: "+Security+"\nSuites: resolute-security")
	check("/etc/apt/sources.list", 0o644, "deb "+Security+" noble-security main")
	if l, err := os.Readlink(filepath.Join(target, "etc/systemd/system/multi-user.target.wants", EnrolUnit)); err != nil || l != "/etc/systemd/system/"+EnrolUnit {
		t.Errorf("not enabled: %v %v", l, err)
	}
	b, _ := os.ReadFile(filepath.Join(target, "etc/apt/sources.list.d/ubuntu.sources"))
	if strings.Contains(string(b), OfflineMirror) {
		t.Errorf("the offline mirror is left:\n%s", b)
	}
}

func TestEnrol(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "invite"), []byte("rk1-baked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "enrol.json"), []byte(`{"agent":"ops","name":"lap-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var tried []string
	enrolled := false
	join := func(ok map[string]int) func(context.Context, string, Enrolment) error {
		return func(_ context.Context, inv string, en Enrolment) error {
			tried = append(tried, inv)
			if en.Agent != "ops" || en.Name != "lap-1" {
				t.Errorf("enrolment: %+v", en)
			}
			if ok[inv] > 0 {
				ok[inv]--
				return errors.New("network unreachable")
			}
			if ok[inv] == 0 {
				enrolled = true
				return nil
			}
			return errors.New("the invite was used")
		}
	}
	// The baked invite works on its third try.
	var out bytes.Buffer
	o := EnrolOptions{Dir: dir, Out: &out, Pause: time.Millisecond, Join: join(map[string]int{"rk1-baked": 2}),
		Enrolled: func() bool { return enrolled }}
	if err := Enrol(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if len(tried) != 3 {
		t.Fatalf("tries: %v", tried)
	}
	if _, err := os.Stat(filepath.Join(dir, "invite")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the used invite is left")
	}
	// Once enrolled, nothing more happens.
	tried = nil
	if err := Enrol(context.Background(), o); err != nil || len(tried) != 0 {
		t.Fatalf("enrolled again: %v %v", err, tried)
	}

	// A used invite on the media: the console is asked, a bad answer
	// asks again, a good one enrols.
	enrolled, tried = false, nil
	if err := os.WriteFile(filepath.Join(dir, "invite"), []byte("rk1-used\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	o.Join = join(map[string]int{"rk1-used": -1, "rk1-wrong": -1, "rk1-typed": 0})
	o.In = strings.NewReader("rk1-wrong\nrk1-typed\n")
	o.Tries = 2
	if err := Enrol(context.Background(), o); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if strings.Join(tried, " ") != "rk1-used rk1-used rk1-wrong rk1-wrong rk1-wrong rk1-typed" {
		t.Fatalf("tries: %v", tried)
	}
	if strings.Count(out.String(), "Invite: ") != 2 || !strings.Contains(out.String(), "enrolled") {
		t.Fatalf("console:\n%s", out.String())
	}

	// No invite: an empty line skips, end of input fails.
	enrolled = false
	o.In = strings.NewReader("\n")
	if err := Enrol(context.Background(), o); err != nil || !strings.Contains(out.String(), "skipped") {
		t.Fatalf("skip: %v", err)
	}
	o.In = strings.NewReader("")
	if err := Enrol(context.Background(), o); !errors.Is(err, ErrNoInvite) {
		t.Fatalf("closed console: %v", err)
	}
}

func TestWiFi(t *testing.T) {
	ai := Autoinstall(Options{Hostname: "h", User: "ops", WiFi: WiFi{SSID: "home", Password: "correct horse"}})
	b, _ := json.Marshal(ai["network"])
	if !strings.Contains(string(b), `"wifis":{"`+WiFiAuto+`":{"access-points":{"home":{"password":"correct horse"}}`) ||
		!strings.Contains(string(b), `"match":{"name":"en*"}`) {
		t.Fatalf("network: %s", b)
	}
	if w := ResolveWiFi(ai, []string{"wlp2s0"}); w != "wlp2s0" {
		t.Fatalf("resolved %q", w)
	}
	b, _ = json.Marshal(ai["network"])
	if !strings.Contains(string(b), `"wlp2s0":{`) || strings.Contains(string(b), WiFiAuto) {
		t.Fatalf("resolved network: %s", b)
	}
	// No wireless interface: wired only.
	ai = Autoinstall(Options{Hostname: "h", User: "ops", WiFi: WiFi{SSID: "home"}})
	if w := ResolveWiFi(ai, nil); w != "" {
		t.Fatalf("resolved %q", w)
	}
	if _, ok := ai["network"].(map[string]any)["wifis"]; ok {
		t.Fatal("Wi-Fi left without an interface")
	}
	// No Wi-Fi asked for: no network section, the installer's default.
	if _, ok := Autoinstall(Options{Hostname: "h", User: "ops"})["network"]; ok {
		t.Fatal("a network section without Wi-Fi")
	}
	sys := t.TempDir()
	for _, d := range []string{"lo", "enp0s3", "wlp2s0/wireless", "wlan1/phy80211"} {
		if err := os.MkdirAll(filepath.Join(sys, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if w := Wireless(sys); strings.Join(w, " ") != "wlan1 wlp2s0" {
		t.Fatalf("wireless: %v", w)
	}
	o := Options{Source: "x", Out: "y", WiFi: WiFi{SSID: "home", Password: "short"}}
	if err := o.check(); err == nil || !strings.Contains(err.Error(), "8 to 63") {
		t.Fatalf("short password: %v", err)
	}
}
