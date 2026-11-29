// Package media builds Rookery's installer media (plan section 8, phase
// 8): an Ubuntu Server live ISO remastered so that a machine booted from
// it installs Ubuntu unattended and enrols itself with `rookery host
// join`. The image is a hybrid ISO, so the same file is the ISO (a
// virtual CD, or burnt) and the USB installer (written to a stick with
// Flash).
//
// What the build adds to the source ISO:
//
//	/nocloud/user-data, meta-data   the autoinstall, as a NoCloud seed
//	/boot/grub/grub.cfg             boots the installer with autoinstall
//	/rookery/rookery                this rookery binary, for the target
//	/rookery/media.json             the disk policy and the enrolment settings
//	/rookery/autoinstall.json       the autoinstall again, which the
//	                                installer's early command rewrites
//	/rookery/invite                 the host invite, when one is baked in
//
// The installer runs `rookery media installer prepare` before it
// partitions (it picks the one disk the policy allows, never the stick it
// booted from) and `rookery media installer stage` after it installs (the
// binary, the invite and the rookery-enrol unit go onto the new system).
// It installs from the media alone, with no network, and powers off. On
// its first boot the installed system runs `rookery media enrol`, which
// joins with the baked invite, or asks for one on the console.
//
// Nothing here writes to a disk: Build writes one image file, and Flash
// writes an image only to a device given explicitly, after a confirmation.
package media

import (
	"crypto/sha256"
	"debug/elf"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/mesh/authority"
)

// Paths on the media and on the installed system.
const (
	// MediaDir is the media's own folder, as the live installer sees it.
	MediaDir = "/cdrom/rookery"
	// SeedDir is the NoCloud seed's folder.
	SeedDir = "/cdrom/nocloud/"
	// RunBinary is where the early command copies the binary in the
	// live system (not /run, which is noexec there), so it runs whatever
	// the medium's mount options are.
	RunBinary = "/usr/local/sbin/rookery-media"
	// StateDir holds, on the installed system, what enrolment needs: the
	// invite (until it is used) and enrol.json.
	StateDir = "/var/lib/rookery/media"
	// EnrolUnit runs `rookery media enrol` on the first boot.
	EnrolUnit = "rookery-enrol.service"
	// OfflineMirror is the archive the installer is pointed at. Nothing
	// listens there, so the installer falls back to installing from the
	// media alone, with no downloads and no updates: the install takes the
	// same time with or without a network. Stage puts Ubuntu's archive
	// back in the installed system's sources.
	OfflineMirror = "http://127.0.0.1:9/ubuntu"
)

// Defaults.
const (
	DefaultHostname = "rookery-host"
	DefaultUser     = "ops"
	DefaultKeyboard = "us"
)

// Options configure Build.
type Options struct {
	// Source is an Ubuntu Server live ISO (amd64), such as
	// ubuntu-26.04.1-live-server-amd64.iso. It is only read.
	Source string
	// SourceSHA256, if set, is the SHA-256 Source must have.
	SourceSHA256 string
	// Out is the image to write. It must not exist unless Overwrite.
	Out       string
	Overwrite bool
	// Binary is the rookery binary the installed system runs: a static
	// linux/amd64 build. Default: this program.
	Binary string
	// Invite is a host invite from `rookery host invite`, baked into the
	// media. Without one, the installed system asks for it on its console.
	Invite string
	// Hostname is the installed system's hostname.
	Hostname string
	// User is the account the installer makes. It is also the account
	// Rookery's sessions act as (rookeryd's agent).
	User string
	// PasswordHash is User's password as a SHA-512 or yescrypt crypt hash
	// (mkpasswd -m sha-512). Without one the account has no password:
	// it logs in with SSHKeys, or not at all, and sudo needs no password.
	PasswordHash string
	// SSHKeys are public keys for User; with any, the OpenSSH server is
	// installed, keys only.
	SSHKeys []string
	// Disk chooses the disk the installer erases.
	Disk DiskPolicy
	// Keyboard is the console's keyboard layout.
	Keyboard string
	// Console, such as ttyS0, adds a serial console to the installer and
	// to the installed system (servers and virtual machines).
	Console string
	// WiFi, if its SSID is set, joins a wireless network as well as the
	// wired ones, in the installer and on the installed system. Its
	// password is on the media, as the invite is.
	WiFi WiFi
	// Log receives progress lines.
	Log io.Writer
}

// Settings is media.json: what the installer and enrolment read from the
// media.
type Settings struct {
	Version  int        `json:"version"`
	Disk     DiskPolicy `json:"disk"`
	Hostname string     `json:"hostname"`
	User     string     `json:"user"`
	// NoPassword says User has no password, so stage lets it use sudo
	// without one.
	NoPassword bool   `json:"noPassword,omitempty"`
	Console    string `json:"console,omitempty"`
	// Built is when the media was made, and with which Rookery.
	Built          time.Time `json:"built"`
	RookeryVersion string    `json:"rookeryVersion,omitempty"`
}

var (
	hostnameRE = regexp.MustCompile(`^[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	userRE     = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	sshKeyRE   = regexp.MustCompile(`^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp256|ecdsa-sha2-nistp384|sk-ssh-ed25519@openssh\.com) ([A-Za-z0-9+/=]+)( [^\n]*)?$`)
	consoleRE  = regexp.MustCompile(`^tty(S|AMA|USB)?[0-9]{1,2}$`)
	shaRE      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	ifaceRE    = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,15}$`)
)

// reserved are names Ubuntu already uses for accounts or groups.
var reserved = map[string]bool{}

func init() {
	for _, n := range strings.Fields(`root daemon bin sys adm tty disk lp mail news uucp man proxy kmem dialout fax voice
		cdrom floppy tape sudo audio dip www-data backup operator list irc src shadow utmp video sasl plugdev staff games
		users nogroup admin docker lxd systemd-network systemd-resolve messagebus syslog rookery`) {
		reserved[n] = true
	}
}

// check fills in defaults and refuses options that could not make a
// working installer, listing every problem at once.
func (o *Options) check() error {
	if o.Hostname == "" {
		o.Hostname = DefaultHostname
	}
	if o.User == "" {
		o.User = DefaultUser
	}
	if o.Keyboard == "" {
		o.Keyboard = DefaultKeyboard
	}
	if o.Log == nil {
		o.Log = io.Discard
	}
	var errs []error
	bad := func(f string, a ...any) { errs = append(errs, fmt.Errorf(f, a...)) }
	if o.Source == "" {
		bad("give the Ubuntu Server ISO to start from (--source); `rookery media fetch` downloads one")
	}
	if o.Out == "" {
		bad("give the image to write (--out)")
	}
	if o.SourceSHA256 != "" && !shaRE.MatchString(o.SourceSHA256) {
		bad("--sha256 must be 64 lowercase hex digits")
	}
	if !hostnameRE.MatchString(o.Hostname) {
		bad("hostname %q: use lowercase letters, digits and hyphens, starting with a letter", o.Hostname)
	}
	if !userRE.MatchString(o.User) {
		bad("account name %q: use lowercase letters, digits, _ and -", o.User)
	} else if reserved[o.User] {
		bad("account name %q is taken by Ubuntu or Rookery; choose another", o.User)
	}
	if o.PasswordHash != "" {
		h := strings.TrimSpace(o.PasswordHash)
		if (!strings.HasPrefix(h, "$6$") && !strings.HasPrefix(h, "$y$")) || len(h) < 40 || strings.ContainsAny(h, " \t\n:") {
			bad("the password must be a SHA-512 or yescrypt crypt hash, such as `mkpasswd -m sha-512` prints, not the password itself")
		}
		o.PasswordHash = h
	}
	for i, k := range o.SSHKeys {
		k = strings.TrimSpace(k)
		o.SSHKeys[i] = k
		m := sshKeyRE.FindStringSubmatch(k)
		if m == nil {
			bad("SSH key %d is not an OpenSSH public key line", i+1)
			continue
		}
		if b, err := base64.StdEncoding.DecodeString(m[2]); err != nil || len(b) < 32 {
			bad("SSH key %d is damaged", i+1)
		}
	}
	if o.Console != "" && !consoleRE.MatchString(o.Console) {
		bad("console %q: name a terminal such as ttyS0", o.Console)
	}
	if o.Invite != "" {
		o.Invite = strings.TrimSpace(o.Invite)
		if _, err := authority.ParseToken(o.Invite); err != nil {
			bad("the invite: %v", err)
		}
	}
	if o.WiFi.SSID != "" || o.WiFi.Password != "" {
		if o.WiFi.SSID == "" || len(o.WiFi.SSID) > 32 {
			bad("the Wi-Fi network needs a name of 1 to 32 bytes")
		}
		if n := len(o.WiFi.Password); n != 0 && (n < 8 || n > 63) {
			bad("a WPA Wi-Fi password has 8 to 63 characters")
		}
		if o.WiFi.Interface != "" && !ifaceRE.MatchString(o.WiFi.Interface) {
			bad("the Wi-Fi interface %q is not an interface name", o.WiFi.Interface)
		}
	}
	if err := o.Disk.Check(); err != nil {
		errs = append(errs, err)
	}
	if _, err := exec.LookPath("xorriso"); err != nil {
		bad("xorriso is needed to build the media: apt install xorriso (or zypper install xorriso)")
	}
	return errors.Join(errs...)
}

// checkBinary refuses a binary the installed system could not run.
func checkBinary(path string) error {
	f, err := elf.Open(path)
	if err != nil {
		return fmt.Errorf("the rookery binary %s is not a Linux program: %v", path, err)
	}
	defer f.Close()
	if f.Machine != elf.EM_X86_64 {
		return fmt.Errorf("the rookery binary %s is for %v; the media installs amd64 machines: build it with GOOS=linux GOARCH=amd64", path, f.Machine)
	}
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			return fmt.Errorf("the rookery binary %s is linked dynamically; build it with CGO_ENABLED=0", path)
		}
	}
	return nil
}

// Result is what Build made.
type Result struct {
	Image        string
	SourceSHA256 string
	ImageSHA256  string
	Size         int64
	Invite       bool
}

// Build writes the installer image.
func Build(o Options, version string) (*Result, error) {
	if err := o.check(); err != nil {
		return nil, err
	}
	if o.Binary == "" {
		self, err := os.Executable()
		if err != nil {
			return nil, err
		}
		o.Binary = self
	}
	if err := checkBinary(o.Binary); err != nil {
		return nil, err
	}
	if st, err := os.Stat(o.Source); err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("the source ISO %s is not a file", o.Source)
	}
	out, err := filepath.Abs(o.Out)
	if err != nil {
		return nil, err
	}
	if src, _ := filepath.Abs(o.Source); src == out {
		return nil, errors.New("the image would overwrite the source ISO; give another --out")
	}
	if _, err := os.Stat(out); err == nil && !o.Overwrite {
		return nil, fmt.Errorf("%s exists; remove it or pass --overwrite", out)
	}

	fmt.Fprintf(o.Log, "Checking %s\n", filepath.Base(o.Source))
	sum, err := fileSHA256(o.Source)
	if err != nil {
		return nil, err
	}
	if o.SourceSHA256 != "" && sum != o.SourceSHA256 {
		return nil, fmt.Errorf("%s has the SHA-256 %s, not %s", o.Source, sum, o.SourceSHA256)
	}

	stage, err := os.MkdirTemp(filepath.Dir(out), ".rookery-media-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	grub := filepath.Join(stage, "grub")
	if err := os.MkdirAll(grub, 0o700); err != nil {
		return nil, err
	}
	// The source's boot menus, to patch.
	if _, err := xorriso(o.Log, "-osirrox", "on", "-indev", o.Source, "-extract", "/boot/grub", grub); err != nil {
		return nil, fmt.Errorf("read the ISO's boot menu (is it an Ubuntu Server live ISO?): %w", err)
	}
	var maps []string
	for _, name := range []string{"grub.cfg", "loopback.cfg"} {
		p := filepath.Join(grub, name)
		b, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) && name != "grub.cfg" {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("the ISO has no /boot/grub/%s; is it an Ubuntu Server live ISO?", name)
		}
		patched, err := PatchGrub(string(b), o.Console)
		if err != nil {
			return nil, err
		}
		_ = os.Chmod(p, 0o600)
		if err := os.WriteFile(p, []byte(patched), 0o600); err != nil {
			return nil, err
		}
		maps = append(maps, "-map", p, "/boot/grub/"+name)
	}

	ai := Autoinstall(o)
	seed := filepath.Join(stage, "nocloud")
	dir := filepath.Join(stage, "rookery")
	for _, d := range []string{seed, dir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	userData, err := UserData(ai)
	if err != nil {
		return nil, err
	}
	aiJSON, err := json.MarshalIndent(map[string]any{"autoinstall": ai}, "", "  ")
	if err != nil {
		return nil, err
	}
	settings := Settings{Version: 1, Disk: o.Disk, Hostname: o.Hostname, User: o.User, NoPassword: o.PasswordHash == "",
		Console: o.Console, Built: time.Now().UTC().Truncate(time.Second), RookeryVersion: version}
	setJSON, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{
		filepath.Join(seed, "user-data"):        userData,
		filepath.Join(seed, "meta-data"):        []byte(fmt.Sprintf("instance-id: rookery-media-%s\nlocal-hostname: %s\n", sum[:12], o.Hostname)),
		filepath.Join(dir, "autoinstall.json"):  append(aiJSON, '\n'),
		filepath.Join(dir, "media.json"):        append(setJSON, '\n'),
		filepath.Join(dir, "README.txt"):        []byte(readme),
		filepath.Join(stage, "rookery.version"): []byte(version + "\n"),
	}
	if o.Invite != "" {
		files[filepath.Join(dir, "invite")] = []byte(o.Invite + "\n")
	}
	for p, b := range files {
		if err := os.WriteFile(p, b, 0o600); err != nil {
			return nil, err
		}
	}
	if err := copyFile(o.Binary, filepath.Join(dir, "rookery"), 0o755); err != nil {
		return nil, err
	}

	// xorriso would treat an existing image as media to add to.
	_ = os.Remove(out)
	part := out + ".part"
	_ = os.Remove(part)
	fmt.Fprintf(o.Log, "Writing %s\n", out)
	args := []string{"-indev", o.Source, "-outdev", part, "-boot_image", "any", "replay",
		"-map", seed, "/nocloud", "-map", dir, "/rookery"}
	args = append(args, maps...)
	if _, err := xorriso(o.Log, args...); err != nil {
		_ = os.Remove(part)
		return nil, fmt.Errorf("write the image: %w", err)
	}
	if err := os.Chmod(part, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(part, out); err != nil {
		return nil, err
	}
	st, err := os.Stat(out)
	if err != nil {
		return nil, err
	}
	isum, err := fileSHA256(out)
	if err != nil {
		return nil, err
	}
	return &Result{Image: out, SourceSHA256: sum, ImageSHA256: isum, Size: st.Size(), Invite: o.Invite != ""}, nil
}

const readme = `Rookery's installer media.

Booted, it erases one disk without asking and installs Ubuntu on it, then
powers off. Take the medium out and power the machine on: on its first boot
it enrols itself with Rookery, with the invite baked into the media, or one
it asks for on the console.

rookery/media.json says which disk it may erase.
`

// xorriso runs xorriso, with its chatter in the error when it fails.
func xorriso(log io.Writer, args ...string) (string, error) {
	cmd := exec.Command("xorriso", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		tail := string(out)
		if len(tail) > 2000 {
			tail = tail[len(tail)-2000:]
		}
		return string(out), fmt.Errorf("xorriso: %v\n%s", err, tail)
	}
	return string(out), nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(from, to string, mode os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(to, mode)
}
