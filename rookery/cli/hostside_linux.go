package cli

// The commands that run on a host itself: rookeryd, joining and box's
// socket. rookeryd is Linux only.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/term/holder"
)

// BoxSocket is rookeryd's socket; ROOKERY_SOCKET overrides it.
func BoxSocket() string {
	if s := os.Getenv("ROOKERY_SOCKET"); s != "" {
		return s
	}
	return hostd.SocketPath
}

func openBox(ctx context.Context) (*hostConn, error) {
	n, err := hostd.DialLocal(ctx, BoxSocket())
	if err != nil {
		return nil, err
	}
	f := hostd.LocalFacet(n)
	if f == "" {
		n.Close()
		return nil, fmt.Errorf("rookeryd on %s publishes no host facet", BoxSocket())
	}
	return &hostConn{n: n, facet: f, t: sval.New(n.Session().PeerFacet(f))}, nil
}

func runHostJoin(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "host join")
	agent := fs.String("agent", "", "the account sessions and files act as (default agent)")
	name := fs.String("name", "", "the host's name (default its hostname)")
	single := fs.String("single", "", "enrol into DIR as this user, without system services (development)")
	// The invite may come before or after the flags.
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
		return usagef("rookery host join INVITE (or - to read it from standard input)")
	}
	token := rest[0]
	if token == "-" {
		line, err := bufio.NewReader(e.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		token = strings.TrimSpace(line)
	}
	l := hostd.SystemLayout()
	o := hostd.JoinOptions{Agent: *agent, Hostname: *name, Out: e.Stderr}
	if *single != "" {
		l = hostd.SingleLayout(*single)
	} else {
		if os.Geteuid() != 0 {
			return errors.New("rookery host join needs root: it keeps the host's key where only root reads it and runs rookeryd as a service; run it with sudo")
		}
		o.ServerFile = config.ServerFile
	}
	o.Layout = l
	id, err := hostd.Join(ctx, token, o)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.Stderr, "Enrolled as %s; the hub is %s.\n", id.Node(), id.Hub)
	if *single != "" {
		fmt.Fprintf(e.Stdout, "Enrolled as %s. Run it with: rookery hostd --single %s\n", id.Node(), *single)
		return nil
	}
	if err := install.StartHost(ctx, nil); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "Enrolled as %s; rookeryd runs (systemctl status rookeryd).\n", id.Node())
	return nil
}

// runHostRehome points an enrolled host at another hub, without an
// invite: root on the host, which rewrites host.json and restarts
// rookeryd so that its next dial uses the new address.
func runHostRehome(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "host rehome")
	hub := fs.String("hub", "", "the hub's base URL, such as https://hub.example.com:7443")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *hub == "" {
		return usagef("rookery host rehome --hub URL")
	}
	if os.Geteuid() != 0 {
		return errors.New("rookery host rehome needs root: it rewrites host.json and restarts rookeryd; run it with sudo")
	}
	id, err := hostd.Rehome(hostd.SystemLayout(), *hub)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "This host reaches the hub at %s now; the one before stays as its fallback.\n", id.Hub)
	return install.StartHost(ctx, nil)
}

// runHostStart installs rookeryd's unit and starts it from the enrolment
// the host has: in a container made again, whose enrolment a volume kept
// (rookery.setup.docker.docker_local_kept).
func runHostStart(ctx context.Context, e *Env, args []string) error {
	if err := parse(flags(e, "host start"), args); err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return errors.New("rookery host start needs root: it installs rookeryd's unit and starts it; run it with sudo")
	}
	id, err := hostd.LoadIdentity(hostd.SystemLayout().Identity)
	if err != nil {
		return fmt.Errorf("this host has not joined: join it with rookery host join: %w", err)
	}
	if err := install.StartHost(ctx, nil); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "rookeryd runs as %s (systemctl status rookeryd).\n", id.Node())
	return nil
}

func runHostd(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "hostd")
	single := fs.String("single", "", "run from DIR as this user, every account mapped to it (development)")
	if err := parse(fs, args); err != nil {
		return err
	}
	l := hostd.SystemLayout()
	if *single != "" {
		l = hostd.SingleLayout(*single)
	}
	log := logger(e.Stderr, "info")
	d, err := hostd.New(hostd.Options{Layout: l, Version: e.Version, Commit: e.Commit, Log: log})
	if err != nil {
		return err
	}
	log.Info("rookeryd starts", "node", d.Node(), "version", e.Version)
	return d.Run(ctx)
}

func runTerminalsHolder(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "terminals-holder")
	dir := fs.String("dir", "", "the holder's folder, for its socket and the files put beside terminals")
	build := fs.String("build", "", "the SHA-256 of the program, in hex, as rookeryd knows it")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *dir == "" {
		return usagef("rookery terminals-holder --dir DIR [--build SHA256]")
	}
	return holder.Run(ctx, holder.Options{Dir: *dir, Version: e.Version, Build: *build, Log: logger(e.Stderr, "info")})
}
