package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/media"
	"github.com/aiviarium/rookery/rookery/mesh/hostsfile"
)

// The installer media (phase 8): building the image, flashing it, and the
// commands the installer and the installed system run from it.

func runMediaBuild(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "media build")
	o := media.Options{Log: e.Stderr}
	fs.StringVar(&o.Source, "source", "", "the Ubuntu Server live ISO to start from (`rookery media fetch` downloads one)")
	fs.StringVar(&o.SourceSHA256, "sha256", "", "the SHA-256 the source must have")
	fs.StringVar(&o.Out, "out", "", "the image to write: an ISO that is also the USB image")
	fs.BoolVar(&o.Overwrite, "overwrite", false, "replace --out if it exists")
	fs.StringVar(&o.Binary, "binary", "", "the rookery binary for the installed system (default: this one)")
	inviteFile := fs.String("invite-file", "", "bake this host invite (from `rookery host invite NAME`) into the media; - reads standard input")
	fs.StringVar(&o.Hostname, "hostname", media.DefaultHostname, "the installed system's hostname")
	fs.StringVar(&o.User, "user", media.DefaultUser, "the account the installer makes, which Rookery's sessions act as")
	pwFile := fs.String("password-hash-file", "", "a file with the account's password as a crypt hash (mkpasswd -m sha-512); default: no password")
	var keys listFlag
	fs.Var(&keys, "ssh-key", "a file of OpenSSH public keys for the account (repeatable); installs the SSH server, keys only")
	disk := fs.String("disk", "auto", "the disk to erase: auto (the only one eligible), largest, smallest, serial:ID, model:GLOB or path:/dev/X")
	fs.StringVar(&o.Disk.Kind, "disk-kind", "", "only ssd or only hdd disks")
	fs.StringVar(&o.Keyboard, "keyboard", media.DefaultKeyboard, "the keyboard layout")
	fs.StringVar(&o.Console, "console", "", "also a serial console, such as ttyS0 (servers and virtual machines)")
	fs.StringVar(&o.WiFi.SSID, "wifi-ssid", "", "also join this Wi-Fi network, besides wired DHCP")
	wifiPw := fs.String("wifi-password-file", "", "a file with the Wi-Fi network's password; - reads standard input")
	fs.StringVar(&o.WiFi.Interface, "wifi-interface", "", "the wireless interface (default: the installer finds it)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *wifiPw != "" {
		if *wifiPw == "-" && *inviteFile == "-" {
			return usagef("only one of --invite-file and --wifi-password-file can read standard input")
		}
		b, err := readSecretFile(e, *wifiPw)
		if err != nil {
			return fmt.Errorf("the Wi-Fi password: %w", err)
		}
		o.WiFi.Password = strings.TrimRight(string(b), "\r\n")
	}
	kind := o.Disk.Kind
	p, err := media.ParseDisk(*disk)
	if err != nil {
		return usageError{err}
	}
	p.Kind = kind
	o.Disk = p
	if *inviteFile != "" {
		b, err := readSecretFile(e, *inviteFile)
		if err != nil {
			return fmt.Errorf("the invite: %w", err)
		}
		o.Invite = strings.TrimSpace(string(b))
	}
	if *pwFile != "" {
		b, err := readSecretFile(e, *pwFile)
		if err != nil {
			return fmt.Errorf("the password hash: %w", err)
		}
		o.PasswordHash = strings.TrimSpace(string(b))
	}
	for _, f := range keys {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(b), "\n") {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
				o.SSHKeys = append(o.SSHKeys, line)
			}
		}
	}
	if o.PasswordHash == "" && len(o.SSHKeys) == 0 {
		fmt.Fprintf(e.Stderr, "Note: %s gets no password and no SSH key; the machine is reached through Rookery once it is enrolled.\n", o.User)
	}
	r, err := media.Build(o, e.Version)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "Wrote %s (%d MiB, SHA-256 %s).\n", r.Image, r.Size>>20, r.ImageSHA256)
	fmt.Fprintf(e.Stdout, "It erases the disk the policy %s picks, installs Ubuntu without asking, and powers off.\n", o.Disk)
	if r.Invite {
		fmt.Fprintln(e.Stdout, "The invite is baked in: keep the image private. It works once, until it expires.")
	} else {
		fmt.Fprintln(e.Stdout, "No invite is baked in: on its first boot the machine asks for one on its console.")
	}
	fmt.Fprintf(e.Stdout, "Boot it as a virtual CD, or write it to a USB stick: rookery media flash %s --device /dev/sdX\n", r.Image)
	return nil
}

// readSecretFile reads a file, or standard input for -.
func readSecretFile(e *Env, p string) ([]byte, error) {
	if p == "-" {
		line, err := bufio.NewReader(e.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		return []byte(line), nil
	}
	return os.ReadFile(p)
}

func runMediaFlash(_ context.Context, e *Env, args []string) error {
	fs := flags(e, "media flash")
	dev := fs.String("device", "", "the USB stick to erase and write, such as /dev/sdb (or a file)")
	yes := fs.Bool("yes", false, "do not ask before erasing the device")
	var rest []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return usageError{err}
		}
		if fs.NArg() == 0 {
			break
		}
		rest = append(rest, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(rest) != 1 {
		return usagef("rookery media flash IMAGE --device DEVICE")
	}
	if *dev == "" {
		return usagef("name the device to erase with --device; nothing is written without it (lsblk -d -o NAME,TRAN,RM,SIZE,MODEL lists them)")
	}
	return media.Flash(media.FlashOptions{Image: rest[0], Device: *dev, Yes: *yes, In: e.Stdin, Out: e.Stdout})
}

func runMediaFetch(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "media fetch")
	dir := fs.String("dir", ".", "where to put the ISO")
	release := fs.String("release", media.DefaultRelease, "the Ubuntu release")
	if err := parse(fs, args); err != nil {
		return err
	}
	p, sum, err := media.Fetch(ctx, *release, *dir, e.Stderr)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "%s\nSHA-256 %s, as Ubuntu's SHA256SUMS lists it.\n", p, sum)
	return nil
}

func runMediaPrepare(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "media installer prepare")
	dir := fs.String("media", media.MediaDir, "the media's rookery folder")
	ai := fs.String("autoinstall", "/autoinstall.yaml", "the autoinstall file to rewrite")
	if err := parse(fs, args); err != nil {
		return err
	}
	disks, err := media.Inventory(ctx)
	if err != nil {
		return err
	}
	_, err = media.Prepare(*dir, *ai, disks, e.Stderr)
	return err
}

func runMediaStage(_ context.Context, e *Env, args []string) error {
	fs := flags(e, "media installer stage")
	dir := fs.String("media", media.MediaDir, "the media's rookery folder")
	target := fs.String("target", "/target", "the installed system")
	if err := parse(fs, args); err != nil {
		return err
	}
	return media.Stage(*dir, *target, e.Stderr)
}

func runMediaEnrol(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "media enrol")
	dir := fs.String("dir", media.StateDir, "the enrolment's folder")
	if err := parse(fs, args); err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return errors.New("rookery media enrol runs as root, from the rookery-enrol unit")
	}
	l := hostd.SystemLayout()
	// The unit gives standard output to the console and standard error
	// to the journal: both get everything.
	out := io.MultiWriter(e.Stdout, e.Stderr)
	return media.Enrol(ctx, media.EnrolOptions{Dir: *dir, In: e.Stdin, Out: out,
		Enrolled: func() bool { _, err := os.Stat(l.Identity); return err == nil },
		Join: func(ctx context.Context, invite string, en media.Enrolment) error {
			// A join that got as far as host.json only needs the units.
			if _, err := os.Stat(l.Identity); err != nil {
				id, err := hostd.Join(ctx, invite, hostd.JoinOptions{Layout: l, Agent: en.Agent, Hostname: en.Name, Out: out, HostsFile: hostsfile.Path})
				if err != nil {
					return err
				}
				fmt.Fprintf(out, "rookery: joined the mesh as %s; the hub is %s\n", id.Node(), id.Hub)
			}
			return install.StartHost(ctx, nil)
		}})
}
