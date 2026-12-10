package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/relay"
	"github.com/aiviarium/rookery/rookery/release"
)

// secretLine reads one secret of `server install`: from a terminal without
// echo, else the next line of standard input. A secret is never an
// argument, so a pipe holds the secrets of the command line one per line,
// in the order of their flags: --relay's link, then --database's password.
func secretLine(e *Env, prompt, flag, what string) (string, error) {
	if f, ok := e.Stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(e.Stderr, prompt)
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(e.Stderr)
		return strings.TrimSpace(string(b)), err
	}
	if e.lines == nil {
		e.lines = bufio.NewReader(io.LimitReader(e.Stdin, 64<<10))
	}
	line, err := e.lines.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", usagef("%s reads %s from standard input, which has none", flag, what)
	}
	return strings.TrimSpace(line), nil
}

// readRelayLink reads the relay link for `server install --relay`. It holds
// a pairing token, so it is never an argument.
func readRelayLink(e *Env) (string, error) {
	v, err := secretLine(e, "Relay link (from rookery relay install or rookery relay token): ", "--relay", "the relay link")
	if err != nil {
		return "", err
	}
	if _, err := relay.ParseLink(v); err != nil {
		return "", usageError{err}
	}
	return v, nil
}

// readDatabasePassword reads the password of the database
// `server install --database` names.
func readDatabasePassword(e *Env) (string, error) {
	v, err := secretLine(e, "The database's password: ", "--database", "the database's password")
	if err != nil {
		return "", err
	}
	if v == "" {
		return "", usagef("--database needs the database's password, which is empty")
	}
	return v, nil
}

// runRelayInstall installs a relay, here or over SSH, and prints its
// relay link once.
func runRelayInstall(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "relay install")
	var c install.RelayConfig
	var ro install.RemoteOptions
	var sshOptions multiFlag
	fs.StringVar(&c.Address, "address", "", "the relay's public address, which clients reach (default: the address of the default route, or the SSH target's)")
	fs.IntVar(&c.LinkPort, "link-port", 0, fmt.Sprintf("the port, UDP and TCP, the server's link comes to (default %d)", relay.DefaultLinkPort))
	fs.IntVar(&c.HubPort, "hub-port", 0, "the hub's port, TCP and UDP, which the relay forwards besides 80 and 443 (default 7443)")
	fs.StringVar(&ro.SSHKey, "ssh-key", "", "over SSH: the private key (default: ssh's)")
	fs.Var(&sshOptions, "ssh-option", "over SSH: an ssh -o option, repeatable")
	fs.StringVar(&ro.Binary, "binary", "", "over SSH: the rookery binary for the relay's machine (default: this one)")
	var target string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		target, args = args[0], args[1:]
	}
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
	var link relay.Link
	var err error
	if target != "" {
		if !strings.Contains(target, "@") {
			target = "root@" + target
		}
		ro.Target, ro.SSHOptions, ro.Out = target, sshOptions, e.Stderr
		link, err = install.RelayInstallRemote(ctx, ro, c)
	} else {
		link, err = install.RelayInstall(ctx, nil, c, e.Version)
	}
	if err != nil {
		if install.IsUsage(err) {
			return usageError{err}
		}
		return err
	}
	fmt.Fprintf(e.Stderr, "The relay runs at %s. Its link pairs one server, once, within a day; it holds a secret:\n", link.Address)
	if !install.GloballyRoutable(link.Address) {
		fmt.Fprintf(e.Stderr, "%s is not a public address: only clients on its network reach the edge through it, and the server's own CA certifies the edge.\n", link.Address)
	}
	fmt.Fprintln(e.Stdout, link.String())
	fmt.Fprintln(e.Stderr, "Give it to the server's install on standard input: rookery server install --relay [root@SERVER]")
	return nil
}

// runRelayServe runs the relay (the rookery-relay unit runs this).
func runRelayServe(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "relay serve")
	dir := fs.String("dir", install.RelayDir, "the relay's folder: its key, state and config")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := install.ReadRelayConfig(filepath.Join(*dir, "config.json"))
	if err != nil {
		return fmt.Errorf("the relay's config: %w", err)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(e.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	r, err := relay.New(relay.Options{Dir: *dir, Address: c.Address, LinkPort: c.LinkPort, HubPort: c.HubPort,
		Version: e.Version, Program: filepath.Join(*dir, "rookery"), Log: log})
	if err != nil {
		return err
	}
	return r.Run(ctx)
}

// runRelayToken prints a new relay link with a fresh pairing token.
func runRelayToken(_ context.Context, e *Env, args []string) error {
	fs := flags(e, "relay token")
	dir := fs.String("dir", install.RelayDir, "the relay's folder")
	if err := parse(fs, args); err != nil {
		return err
	}
	link, err := install.RelayToken(*dir, e.Version)
	if err != nil {
		return err
	}
	fmt.Fprintln(e.Stderr, "A new relay link; it pairs one server, once, within a day, and the server it pairs replaces the one before:")
	fmt.Fprintln(e.Stdout, link.String())
	return nil
}

// runRelayLink keeps the server's link to its relay up (the
// rookery-relay-link unit runs this).
func runRelayLink(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "relay link")
	hubPort := fs.Int("hub-port", 7443, "the hub's port, TCP and UDP")
	dataDir := fs.String("data-dir", config.DataDir, "the server's data folder, where the link's status goes")
	pairing := fs.String("pairing", config.RelayFile, "the server's pairing with its relay")
	if err := parse(fs, args); err != nil {
		return err
	}
	p, err := install.ReadPaired(*pairing)
	if err != nil {
		return fmt.Errorf("%w; pair the server again: rookery server install --relay", err)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(e.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	rel := release.New(e.Version, "", "")
	self, _ := os.Executable()
	cl := relay.NewClient(relay.ClientOptions{Paired: p, Bind: install.RelayBind, HubPort: *hubPort, Version: e.Version,
		StatusFile: config.RelayStatusFile(*dataDir), Log: log,
		Build: func(goos, arch string) (string, string, bool) {
			if goos == runtime.GOOS && arch == runtime.GOARCH && self != "" {
				return self, e.Version, true
			}
			b, ok, err := rel.For(goos, arch)
			if err != nil || !ok {
				return "", "", false
			}
			return b.Path(), e.Version, true
		}})
	return cl.Run(ctx)
}
