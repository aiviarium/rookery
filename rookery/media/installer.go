package media

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// What runs inside Ubuntu's installer: Prepare before it partitions,
// Stage after it installs.

// commandTimeout bounds each program the installer steps run.
const commandTimeout = time.Minute

// LoadSettings reads media.json from the media's folder.
func LoadSettings(dir string) (*Settings, error) {
	b, err := os.ReadFile(filepath.Join(dir, "media.json"))
	if err != nil {
		return nil, fmt.Errorf("the media has no rookery/media.json: %w", err)
	}
	var s Settings
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("rookery/media.json: %w", err)
	}
	if err := s.Disk.Check(); err != nil {
		return nil, err
	}
	return &s, nil
}

// Inventory lists the machine's disks with lsblk, and their ID_SERIAL
// with udevadm.
func Inventory(ctx context.Context) ([]Disk, error) {
	run := func(name string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, commandTimeout)
		defer cancel()
		out, err := exec.CommandContext(ctx, name, args...).Output()
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
		}
		return out, nil
	}
	_, _ = run("udevadm", "settle", "--timeout=30")
	b, err := run("lsblk", LsblkArgs...)
	if err != nil {
		return nil, err
	}
	disks, err := ParseLsblk(b, nil)
	if err != nil {
		return nil, err
	}
	for i, d := range disks {
		if r, err := filepath.EvalSymlinks(d.Path); err == nil {
			disks[i].Real = r
		}
		if d.Type != "disk" {
			continue
		}
		out, err := run("udevadm", "info", "--query=property", "--name", d.Path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(strings.NewReader(string(out)))
		for sc.Scan() {
			if v, ok := strings.CutPrefix(sc.Text(), "ID_SERIAL="); ok && v != "" {
				disks[i].Serial = v
			}
		}
	}
	return disks, nil
}

// Prepare picks the target disk by the media's policy and writes the
// autoinstall with it to autoinstall, which Subiquity reads again after
// its early commands. It fails, so the installer stops before touching
// any disk, unless exactly one disk qualifies.
func Prepare(mediaDir, autoinstall string, disks []Disk, log io.Writer) (Disk, error) {
	s, err := LoadSettings(mediaDir)
	if err != nil {
		return Disk{}, err
	}
	for _, d := range disks {
		if d.Type == "disk" {
			w := d.why()
			if w == "" {
				w = "eligible"
			}
			fmt.Fprintf(log, "rookery: disk %s %s %s serial=%q tran=%q: %s\n", d.Path, size(d.Size), d.Model, d.Serial, d.Transport, w)
		}
	}
	d, err := s.Disk.Choose(disks)
	if err != nil {
		return Disk{}, err
	}
	b, err := os.ReadFile(filepath.Join(mediaDir, "autoinstall.json"))
	if err != nil {
		return Disk{}, fmt.Errorf("the media has no rookery/autoinstall.json: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		return Disk{}, fmt.Errorf("rookery/autoinstall.json: %w", err)
	}
	ai, _ := doc["autoinstall"].(map[string]any)
	st, _ := ai["storage"].(map[string]any)
	layout, _ := st["layout"].(map[string]any)
	if layout == nil {
		return Disk{}, errors.New("rookery/autoinstall.json has no storage layout")
	}
	layout["match"] = map[string]any{"path": d.Path}
	if _, ok := ai["network"]; ok {
		if w := ResolveWiFi(ai, Wireless("/sys/class/net")); w != "" {
			fmt.Fprintf(log, "rookery: Wi-Fi on %s\n", w)
		} else {
			fmt.Fprintln(log, "rookery: no wireless interface here; wired networking only")
		}
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return Disk{}, err
	}
	if err := writeFile(autoinstall, append(out, '\n'), 0o600); err != nil {
		return Disk{}, err
	}
	fmt.Fprintf(log, "rookery: installing on %s (%s, %s, serial %s) by the policy %s\n", d.Path, d.Model, size(d.Size), d.Serial, s.Disk)
	return d, nil
}

// Wireless lists the wireless interfaces in a /sys/class/net.
func Wireless(sysfs string) []string {
	ents, err := os.ReadDir(sysfs)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		for _, w := range []string{"wireless", "phy80211"} {
			if _, err := os.Stat(filepath.Join(sysfs, e.Name(), w)); err == nil {
				out = append(out, e.Name())
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// Enrolment is enrol.json on the installed system.
type Enrolment struct {
	// Agent is the account Rookery's sessions act as.
	Agent string `json:"agent"`
	// Name is the host's name for its certificate.
	Name string `json:"name"`
	// Media is when the media was built, with which Rookery.
	Built          time.Time `json:"built"`
	RookeryVersion string    `json:"rookeryVersion,omitempty"`
}

// Stage puts what enrolment needs onto the installed system at target:
// the binary, the invite if the media has one, enrol.json, and the
// rookery-enrol unit, enabled. It also gives the system Ubuntu's archive
// back (the install ran offline), and a serial console if the media
// asked for one.
func Stage(mediaDir, target string, log io.Writer) error {
	s, err := LoadSettings(mediaDir)
	if err != nil {
		return err
	}
	in := func(p string) string { return filepath.Join(target, p) }
	if err := os.MkdirAll(in("/usr/local/bin"), 0o755); err != nil {
		return err
	}
	if err := copyFile(filepath.Join(mediaDir, "rookery"), in("/usr/local/bin/rookery"), 0o755); err != nil {
		return fmt.Errorf("copy the rookery binary: %w", err)
	}
	if err := os.MkdirAll(in(StateDir), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(in(StateDir), 0o700); err != nil {
		return err
	}
	if b, err := os.ReadFile(filepath.Join(mediaDir, "invite")); err == nil {
		if err := writeFile(in(StateDir+"/invite"), b, 0o600); err != nil {
			return err
		}
		fmt.Fprintln(log, "rookery: the invite is staged; the first boot joins with it")
	} else {
		fmt.Fprintln(log, "rookery: no invite on the media; the first boot asks for one on the console")
	}
	en := Enrolment{Agent: s.User, Name: s.Hostname, Built: s.Built, RookeryVersion: s.RookeryVersion}
	b, err := json.MarshalIndent(en, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFile(in(StateDir+"/enrol.json"), append(b, '\n'), 0o600); err != nil {
		return err
	}
	unitDir := in("/etc/systemd/system")
	if err := os.MkdirAll(filepath.Join(unitDir, "multi-user.target.wants"), 0o755); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(unitDir, EnrolUnit), []byte(EnrolUnitText(s.Console)), 0o644); err != nil {
		return err
	}
	link := filepath.Join(unitDir, "multi-user.target.wants", EnrolUnit)
	_ = os.Remove(link)
	if err := os.Symlink("/etc/systemd/system/"+EnrolUnit, link); err != nil {
		return err
	}
	if s.NoPassword {
		if err := os.MkdirAll(in("/etc/sudoers.d"), 0o750); err != nil {
			return err
		}
		if err := writeFile(in("/etc/sudoers.d/90-rookery-media"), []byte(s.User+" ALL=(ALL) NOPASSWD:ALL\n"), 0o440); err != nil {
			return err
		}
	}
	if err := restoreArchive(target); err != nil {
		return err
	}
	if s.Console != "" {
		if err := os.MkdirAll(in("/etc/default/grub.d"), 0o755); err != nil {
			return err
		}
		c := fmt.Sprintf("# Rookery's media: the console on the screen and on %s.\nGRUB_CMDLINE_LINUX_DEFAULT=\"$GRUB_CMDLINE_LINUX_DEFAULT console=tty0 console=%s,115200n8\"\nGRUB_TERMINAL=\"console serial\"\nGRUB_SERIAL_COMMAND=\"serial --speed=115200\"\n", s.Console, s.Console)
		if err := writeFile(in("/etc/default/grub.d/90-rookery-console.cfg"), []byte(c), 0o644); err != nil {
			return err
		}
	}
	fmt.Fprintln(log, "rookery: staged rookery-enrol for the first boot")
	return nil
}

// restoreArchive points apt's sources back from OfflineMirror to Ubuntu's
// archive, and the security pocket to its own host. It reads both the
// deb822 files (a stanza at a time) and one-line sources.
func restoreArchive(target string) error {
	files, _ := filepath.Glob(filepath.Join(target, "etc/apt/sources.list.d/*"))
	files = append(files, filepath.Join(target, "etc/apt/sources.list"))
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(b), OfflineMirror) {
			continue
		}
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		if err := writeFile(p, []byte(RestoreSources(string(b))), st.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

// The archives the installed system uses.
const (
	Archive  = "http://archive.ubuntu.com/ubuntu"
	Security = "http://security.ubuntu.com/ubuntu"
)

// RestoreSources replaces OfflineMirror in an apt sources file.
func RestoreSources(text string) string {
	var out []string
	for _, stanza := range strings.Split(text, "\n\n") {
		var lines []string
		for _, line := range strings.Split(stanza, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "deb") && strings.Contains(line, OfflineMirror) {
				host := Archive
				if strings.Contains(line, "-security") {
					host = Security
				}
				line = strings.ReplaceAll(line, OfflineMirror, host)
			}
			lines = append(lines, line)
		}
		stanza = strings.Join(lines, "\n")
		host := Archive
		if strings.Contains(stanza, "-security") {
			host = Security
		}
		out = append(out, strings.ReplaceAll(stanza, OfflineMirror, host))
	}
	return strings.Join(out, "\n\n")
}

// EnrolUnitText is the rookery-enrol unit. It runs before the console's
// login prompt, so its question is what the console shows until the
// machine is enrolled or the person skips it.
func EnrolUnitText(console string) string {
	before := "getty@tty1.service"
	if console != "" {
		before += " serial-getty@" + console + ".service"
	}
	return `[Unit]
Description=Enrol this machine with Rookery (installed from Rookery's media)
Wants=network-online.target
After=network-online.target systemd-user-sessions.service
Before=` + before + `
ConditionPathExists=!/etc/rookery/host.json

[Service]
Type=oneshot
ExecStart=/usr/local/bin/rookery media enrol
# The question goes to the console as it is; everything also goes to
# the journal, through standard error.
StandardInput=tty
StandardOutput=tty
StandardError=journal
TTYPath=/dev/console
TTYReset=yes
TimeoutStartSec=infinity

[Install]
WantedBy=multi-user.target
`
}

func writeFile(p string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
