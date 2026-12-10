package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
)

// installFlags are the flags of `server install`, which write into their
// own copy of the answers.
type installFlags struct {
	plan, yes   bool
	docker      bool
	insideD     bool
	dockerStage string
	localHost   bool
	dir         string
	a           install.Answers
	nest        replacingFlag
	ro          install.RemoteOptions
	sshOptions  multiFlag
	j           loginFlags
	relay       bool
	// database says --database was given on this command line, whose
	// password standard input then holds.
	database bool
}

// bind defines the flags; each takes the value in f as its default.
func (f *installFlags) bind(fs *flag.FlagSet) {
	a := &f.a
	fs.BoolVar(&f.plan, "plan", false, "print what would be done, and change nothing")
	fs.BoolVar(&f.yes, "yes", false, "take the defaults and ask nothing")
	fs.BoolVar(&f.docker, "docker", false, "run the server as a Docker Compose project of published images, on any machine with Docker (Linux, or macOS and Windows with Docker Desktop)")
	fs.StringVar(&f.dir, "dir", "", "with --docker: the project folder (default ~/.rookery/docker)")
	fs.BoolVar(&f.localHost, "local-host", false, "with --docker: add a host container beside the server, which joins it by itself")
	fs.BoolVar(&f.insideD, "inside-docker", false, "run the setup inside the server's own container (used by --docker)")
	fs.StringVar(&f.dockerStage, "docker-stage", "", "with --inside-docker: the stage: files, config or finish")
	fs.StringVar(&a.Address, "address", a.Address, "this server's public address, where machines reach its lighthouse (default: the address of the default route)")
	fs.StringVar(&a.AdminEmail, "admin-email", a.AdminEmail, "the email address of the first admin, who gets an invite to the sign-in rookery serve serves")
	fs.IntVar(&a.HubPort, "hub-port", a.HubPort, "the hub's port, TCP and UDP (default 7443)")
	fs.IntVar(&a.IdentityPort, "identity-port", a.IdentityPort, "the sign-in's HTTPS port (default 443)")
	fs.BoolVar(&a.Private, "private", a.Private, "put the edge on a private address (--edge-address), such as a LAN, WireGuard or Tailscale one, and nothing on a public address")
	fs.StringVar(&a.EdgeAddress, "edge-address", a.EdgeAddress, "the address the client edge (the hub and the sign-in) listens on, such as a Tailscale address (default: --address); Let's Encrypt certifies a public one, Rookery's CA any other")
	fs.StringVar(&a.Domain, "domain", a.Domain, "name the hub hub.DOMAIN and the identity provider id.DOMAIN (default: names on sslip.io for the edge's address)")
	fs.StringVar(&a.HubName, "hub-name", a.HubName, "the hub's name on the edge (default hub.DOMAIN)")
	fs.BoolVar(&f.relay, "relay", false, "pair with a relay (rookery relay install), whose link is read from standard input or asked for without echo: the relay's public address becomes the edge, and nothing is open here but SSH")
	fs.StringVar(&a.Database, "database", a.Database, "keep everything in your own Postgres, at this URL without its password, which is read from standard input or asked for without echo (default: Ubuntu's Postgres on a host, a Postgres service in a Docker project)")
	fs.StringVar(&a.IdentityName, "identity-name", a.IdentityName, "the sign-in's name on the edge, which may be behind a proxy such as Cloudflare's (default id.DOMAIN)")
	fs.BoolVar(&a.NoPasswords, "no-passwords", a.NoPasswords, "turn passwords off at the built-in issuer, so that only passkeys sign in (--no-passwords=false turns them on again)")
	fs.StringVar(&a.Sparrow, "sparrow", "", "install the hub's sparrow program from this file (the Sparrow release's sparrow-linux-ARCH) instead of downloading it")
	fs.BoolVar(&a.NoFirewallConfirm, "no-firewall-confirm", false, "leave the firewall to `rookery server firewall confirm` from a new SSH connection; it reverts otherwise")
	fs.BoolVar(&a.Nest, "nest", a.Nest, "make this server a nest of its own, which makes machines with Incus and Docker here; a server that is one stays one")
	fs.StringVar(&a.NestName, "nest-name", a.NestName, "with --nest: the server's host name in Rookery (default: its host name)")
	f.nest.list = append([]string(nil), a.NestFeatures...)
	fs.Var(&f.nest, "nest-feature", "with --nest: a plugin feature of the nest's profile, repeatable (default "+strings.Join(install.DefaultNestFeatures, " and ")+")")
	fs.StringVar(&f.ro.SSHKey, "ssh-key", "", "over SSH: the private key (default: ssh's)")
	fs.Var(&f.sshOptions, "ssh-option", "over SSH: an ssh -o option, repeatable")
	fs.StringVar(&f.ro.Binary, "binary", "", "over SSH: the rookery binary for the server (default: this one)")
	fs.BoolVar(&f.j.noLogin, "no-login", false, "over SSH: sign in here later")
	fs.BoolVar(&f.j.noBrowser, "no-browser", false, "over SSH: print the sign-in URL and do not open a browser")
	fs.BoolVar(&f.j.device, "device", false, "over SSH: sign in with a code on another device")
}

// parseInstall parses the flags and finds the target, which may come
// first or last. A target is another machine, whose own server.json
// supplies the answers it was installed with; without one, the flags are
// over those this server's server.json holds.
func parseInstall(e *Env, args []string, saved *config.Install) (*installFlags, string, error) {
	var target string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		target, args = args[0], args[1:]
	}
	if target == "" && saved != nil {
		// A target after the flags is found first, as it decides whether
		// the saved answers apply.
		probe := flag.NewFlagSet("probe", flag.ContinueOnError)
		probe.SetOutput(io.Discard)
		(&installFlags{}).bind(probe)
		if probe.Parse(args) == nil && probe.NArg() == 1 {
			target = probe.Arg(0)
		}
	}
	f := &installFlags{}
	if target == "" && saved != nil {
		f.a = install.FromSaved(saved)
	}
	fs := flags(e, "server install")
	f.bind(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, "", err
		}
		return nil, "", usageError{err}
	}
	switch {
	case fs.NArg() == 1 && (target == "" || target == fs.Arg(0)):
		target = fs.Arg(0)
	case fs.NArg() > 0:
		return nil, "", usagef("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	f.a.NestFeatures = f.nest.list
	fs.Visit(func(fl *flag.Flag) { f.database = f.database || fl.Name == "database" })
	return f, target, nil
}

func runServerInstall(ctx context.Context, e *Env, args []string) error {
	var saved *config.Install
	if c, err := config.ReadServer(config.ServerFile); err == nil {
		saved = c.Install
	}
	f, target, err := parseInstall(e, args, saved)
	if err != nil {
		return err
	}
	if f.insideD {
		switch f.dockerStage {
		case install.DockerStageFiles, install.DockerStageConfig, install.DockerStageFinish:
		default:
			return usagef("--inside-docker needs --docker-stage %s, %s or %s", install.DockerStageFiles, install.DockerStageConfig, install.DockerStageFinish)
		}
		if f.database && f.dockerStage == install.DockerStageFiles {
			pw, err := readDatabasePassword(e)
			if err != nil {
				return err
			}
			f.a.DatabasePassword = pw
		}
		return install.Run(ctx, install.Options{Answers: f.a, Plan: f.plan, Yes: f.yes, In: e.Stdin, Out: e.Stdout,
			NewSecretKey: e.Wiring.NewSecretKey, Version: e.Version, InsideDocker: true, DockerStage: f.dockerStage})
	}
	if f.dockerStage != "" {
		return usagef("--docker-stage is for --inside-docker, which the Docker project's setup runs")
	}
	if f.docker {
		if target != "" {
			return usagef("--docker installs the server on this machine; it does not take one over SSH")
		}
		if err := refuseOutsideDocker(f); err != nil {
			return err
		}
		if f.plan {
			return usagef("--plan is for an install from the server's shell; --docker starts the project, so there is no plan to print")
		}
		if f.database {
			pw, err := readDatabasePassword(e)
			if err != nil {
				return err
			}
			f.a.DatabasePassword = pw
		}
		return install.InstallDocker(ctx, install.DockerOptions{Dir: f.dir, LocalHost: f.localHost, Answers: f.a,
			Version: e.Version, Commit: e.Commit, NewSecretKey: e.Wiring.NewSecretKey, System: install.Exec{}, Out: e.Stdout})
	}
	if f.relay {
		link, err := readRelayLink(e)
		if err != nil {
			return err
		}
		f.a.RelayLink = link
	}
	if f.database {
		pw, err := readDatabasePassword(e)
		if err != nil {
			return err
		}
		f.a.DatabasePassword = pw
	}
	if target != "" {
		if f.plan {
			return usagef("--plan is for an install from the server's shell")
		}
		if !strings.Contains(target, "@") {
			target = "root@" + target
		}
		f.ro.Target, f.ro.SSHOptions, f.ro.Answers = target, f.sshOptions, f.a
		return serverInstallRemote(ctx, e, f.ro, f.j)
	}
	interactive := false
	if in, ok := e.Stdin.(*os.File); ok {
		if fi, err := in.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			interactive = true
		}
	}
	if saved != nil {
		fmt.Fprintf(e.Stderr, "Using the answers of the install in %s; flags change them.\n", config.ServerFile)
	}
	return install.Run(ctx, install.Options{Answers: f.a, Plan: f.plan, Yes: f.yes, In: e.Stdin, Out: e.Stdout, Interactive: interactive,
		NewSecretKey: e.Wiring.NewSecretKey, Version: e.Version})
}

// refuseOutsideDocker refuses the flags of a Linux-host install, which a
// Docker project does not have, with what to use instead.
func refuseOutsideDocker(f *installFlags) error {
	var bad []string
	if f.a.Nest || f.a.NestName != "" || len(f.a.NestFeatures) > 0 {
		bad = append(bad, "--nest, --nest-name, --nest-feature")
	}
	if f.a.NoFirewallConfirm {
		bad = append(bad, "--no-firewall-confirm")
	}
	if f.a.Sparrow != "" {
		bad = append(bad, "--sparrow")
	}
	if f.a.Private {
		bad = append(bad, "--private")
	}
	if f.relay {
		bad = append(bad, "--relay")
	}
	if f.a.IdentityPort != 0 {
		bad = append(bad, "--identity-port")
	}
	if f.a.HubPort == install.DockerEdgePort {
		bad = append(bad, "--hub-port "+strconv.Itoa(install.DockerEdgePort))
	}
	if ip := net.ParseIP(f.a.EdgeAddress); ip != nil && ip.IsUnspecified() && f.a.Domain == "" && (f.a.HubName == "" || f.a.IdentityName == "") {
		bad = append(bad, "an edge address of "+f.a.EdgeAddress+" without --domain, --hub-name and --identity-name")
	}
	if f.ro.SSHKey != "" || len(f.sshOptions) > 0 || f.ro.Binary != "" || f.j.noLogin || f.j.noBrowser || f.j.device {
		bad = append(bad, "the SSH options")
	}
	if len(bad) > 0 {
		return usagef("%s change a Linux host; a Docker project installs with Docker alone (use --local-host to add a host container)", strings.Join(bad, ", "))
	}
	return nil
}

func runServerStatus(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server status")
	asJSON := fs.Bool("json", false, "print JSON")
	docker := fs.String("docker", "", "the Docker project folder whose services and server status to show")
	if err := parse(fs, args); err != nil {
		return err
	}
	var s *install.ServerStatus
	if *docker != "" {
		var err error
		if s, err = install.DockerStatus(ctx, nil, *docker); err != nil {
			return err
		}
	} else if !onServer() {
		// From another machine: what the server says of itself.
		return printRemoteStatus(ctx, e, *asJSON)
	} else {
		s = install.Status(ctx, nil)
	}
	if *asJSON {
		enc := json.NewEncoder(e.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(s); err != nil {
			return err
		}
	} else {
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		for _, c := range s.Components {
			mark := "ok"
			if !c.OK {
				mark = "!!"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", mark, c.Name, c.State, c.Detail)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		if *docker == "" {
			// The edge and the relay, from rookery serve, when it answers
			// on its local socket.
			if i, err := serverCall(ctx, e, true, "the server's status", "Server.status", nil); err == nil {
				i.Network.print(e)
			}
		}
	}
	if !s.Healthy() {
		return fmt.Errorf("something is unhealthy; `rookery server doctor` says how to fix it")
	}
	return nil
}

func runServerDoctor(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server doctor")
	if err := parse(fs, args); err != nil {
		return err
	}
	if p := install.Doctor(ctx, nil); len(p) > 0 {
		return install.ProblemsError(p)
	}
	fmt.Fprintln(e.Stdout, "No problems found.")
	return nil
}

// multiFlag is a repeatable string flag.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// replacingFlag is a repeatable string flag whose first use replaces the
// value it started with, such as the saved answers' list.
type replacingFlag struct {
	list []string
	used bool
}

func (r *replacingFlag) String() string { return strings.Join(r.list, ",") }
func (r *replacingFlag) Set(v string) error {
	if !r.used {
		r.list, r.used = nil, true
	}
	r.list = append(r.list, v)
	return nil
}

// runServerUninstall removes a server installed with systemd, here or over
// SSH, or a Docker install (rookery.setup.docker.docker_uninstall).
func runServerUninstall(ctx context.Context, e *Env, args []string) error {
	var target string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		target, args = args[0], args[1:]
	}
	fs := flags(e, "server uninstall")
	docker := fs.String("docker", "", "the Docker project folder to remove; without it, the server installed with systemd on this machine or at [USER@]HOST")
	purge := fs.Bool("purge", false, "remove the data too, after a confirmation: a Docker install's volumes and folder, or /etc/rookery, /var/lib/rookery, the account and the firewall")
	yes := fs.Bool("yes", false, "with --purge: confirm removing the data")
	var ro install.RemoteOptions
	var sshOptions multiFlag
	fs.StringVar(&ro.SSHKey, "ssh-key", "", "over SSH: the private key (default: ssh's)")
	fs.Var(&sshOptions, "ssh-option", "over SSH: an ssh -o option, repeatable")
	fs.StringVar(&ro.Binary, "binary", "", "over SSH: the rookery binary that uninstalls on the server (default: this one)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return usageError{err}
	}
	switch {
	case fs.NArg() == 1 && target == "":
		target = fs.Arg(0)
	case fs.NArg() > 0:
		return usagef("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if target == "" && (ro.SSHKey != "" || len(sshOptions) > 0 || ro.Binary != "") {
		return usagef("--ssh-key, --ssh-option and --binary are for a server over SSH: give it as [USER@]HOST")
	}
	if *docker != "" {
		if target != "" {
			return usagef("--docker removes a Docker install on this machine; it does not take one over SSH")
		}
		return install.UninstallDocker(ctx, install.DockerUninstallOptions{Dir: *docker, Purge: *purge, Yes: *yes, In: e.Stdin, Out: e.Stdout})
	}
	if target != "" {
		if !strings.Contains(target, "@") {
			target = "root@" + target
		}
		ro.Target, ro.SSHOptions, ro.Out = target, sshOptions, e.Stderr
		err := install.UninstallRemote(ctx, ro, install.RemoteUninstall{Purge: *purge, Yes: *yes, In: e.Stdin})
		if install.IsUsage(err) {
			return usageError{err}
		}
		return err
	}
	if os.Geteuid() != 0 {
		return errors.New("server uninstall: run it as root on the server, such as with sudo, give the server as [USER@]HOST to remove it over SSH, or pass --docker DIR for a Docker install")
	}
	return install.Uninstall(ctx, install.UninstallOptions{Purge: *purge, Yes: *yes, In: e.Stdin, Out: e.Stdout})
}
