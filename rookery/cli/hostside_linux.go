package cli

// The commands that run on a host itself: rookeryd, joining, box's socket
// and the media's first boot. rookeryd is Linux only.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/media"
	"github.com/aiviarium/rookery/rookery/mesh/hostsfile"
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
			return errors.New("rookery host join needs root: it runs Nebula with a TUN device and rookeryd as services; run it with sudo")
		}
		o.HostsFile = hostsfile.Path
	}
	o.Layout = l
	id, err := hostd.Join(ctx, token, o)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.Stderr, "Joined the mesh as %s; the hub is %s.\n", id.Node(), id.Hub)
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
	d, err := hostd.New(hostd.Options{Layout: l, Version: e.Version, Log: log})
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
