package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/aiviarium/rookery/rookery/install"
)

func runServerInstall(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server install")
	plan := fs.Bool("plan", false, "print what would be done, and change nothing")
	yes := fs.Bool("yes", false, "take the defaults and ask nothing")
	var a install.Answers
	fs.StringVar(&a.Address, "address", "", "this server's public address, where machines reach its lighthouse (default: the address of the default route)")
	fs.StringVar(&a.AdminEmail, "admin-email", "", "the email address of the first admin, made in Zitadel")
	fs.IntVar(&a.HubPort, "hub-port", 0, "the hub's port, TCP and UDP (default 7443)")
	fs.IntVar(&a.IdentityPort, "identity-port", 0, "Zitadel's HTTPS port (default 443)")
	fs.BoolVar(&a.Private, "private", false, "no client edge: the hub and the sign-in pages are on the mesh only, as hub.mesh.internal and id.mesh.internal")
	fs.StringVar(&a.EdgeAddress, "edge-address", "", "the address the client edge (the hub and the sign-in pages) listens on, such as a Tailscale address (default: --address); Let's Encrypt certifies a public one, Rookery's CA any other")
	fs.StringVar(&a.Domain, "domain", "", "name the hub hub.DOMAIN and the identity provider id.DOMAIN (default: names on sslip.io for the edge's address)")
	fs.StringVar(&a.HubName, "hub-name", "", "the hub's name on the edge (default hub.DOMAIN)")
	fs.StringVar(&a.Relay, "relay", "", "the mesh address of a relay host that forwards 80, 443 and the hub's port from its public address to this server over the mesh; the edge is then this server's overlay address")
	fs.StringVar(&a.IdentityName, "identity-name", "", "the identity provider's name on the edge, which may be behind a proxy such as Cloudflare's (default id.DOMAIN)")
	fs.IntVar(&a.PostgresPort, "postgres-port", 0, "Postgres's port on 127.0.0.1 (default 5433)")
	fs.StringVar(&a.OIDCIssuer, "oidc-issuer", "", "use this OpenID provider instead of installing Zitadel")
	fs.StringVar(&a.OIDCClient, "oidc-client", "", "with --oidc-issuer: the client ID of Rookery's CLI app there")
	fs.StringVar(&a.OIDCAudience, "oidc-audience", "", "with --oidc-issuer: the audience the hub expects (default: the client ID)")
	fs.StringVar(&a.Images, "images", "", "load the container images from this file (docker save) instead of pulling them")
	fs.StringVar(&a.Bun, "bun", "", "install Bun from this file (its release's bun-linux-ARCH.zip, or a bun binary) instead of downloading it")
	fs.StringVar(&a.Overlay, "overlay", "", "the mesh's overlay network (default "+install.DefaultOverlay+")")
	fs.BoolVar(&a.Single, "single", false, "keep both mesh CAs on this server (a lab: whoever holds the server holds every identity on the mesh)")
	fs.StringVar(&a.OfflineCAOut, "offline-ca-out", "", "make the offline CA as PATH.crt and PATH.key; move PATH.key off this server afterwards")
	fs.StringVar(&a.OfflineCA, "offline-ca", "", "the offline CA's certificate (its key stays elsewhere)")
	fs.StringVar(&a.ControlCert, "control-cert", "", "with --offline-ca: this host's certificate, signed by the offline CA (rookery mesh keygen makes its key)")
	fs.BoolVar(&a.NoFirewallConfirm, "no-firewall-confirm", false, "leave the firewall to `rookery server firewall confirm` from a new SSH connection; it reverts otherwise")
	fs.BoolVar(&a.NoInvite, "no-invite", false, "do not make an invite for the first machine")
	fs.BoolVar(&a.Nest, "nest", false, "make this server a nest of its own, which makes machines with Incus and Docker here; a server that is one stays one")
	fs.StringVar(&a.NestName, "nest-name", "", "with --nest: the server's host name in Rookery (default: its host name)")
	var nestFeatures multiFlag
	fs.Var(&nestFeatures, "nest-feature", "with --nest: a plugin feature of the nest's profile, repeatable (default "+strings.Join(install.DefaultNestFeatures, " and ")+")")
	var ro install.RemoteOptions
	var sshOpts multiFlag
	fs.StringVar(&ro.SSHKey, "ssh-key", "", "over SSH: the private key (default: ssh's)")
	fs.Var(&sshOpts, "ssh-option", "over SSH: an ssh -o option, repeatable")
	fs.StringVar(&ro.Binary, "binary", "", "over SSH: the rookery binary for the server (default: this one)")
	var j joinFlags
	fs.BoolVar(&j.noLogin, "no-login", false, "over SSH: join the mesh here, and sign in later")
	fs.BoolVar(&j.noBrowser, "no-browser", false, "over SSH: print the sign-in URL and do not open a browser")
	fs.BoolVar(&j.device, "device", false, "over SSH: sign in with a code on another device")
	// The target may come first or last.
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
	a.NestFeatures = nestFeatures
	if fs.NArg() == 1 && target == "" {
		target = fs.Arg(0)
	} else if fs.NArg() > 0 {
		return usagef("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if target != "" {
		if *plan {
			return usagef("--plan is for an install from the server's shell")
		}
		if !strings.Contains(target, "@") {
			target = "root@" + target
		}
		ro.Target, ro.SSHOptions, ro.Answers = target, sshOpts, a
		return serverInstallRemote(ctx, e, ro, j)
	}
	interactive := false
	if f, ok := e.Stdin.(*os.File); ok {
		if fi, err := f.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			interactive = true
		}
	}
	return install.Run(ctx, install.Options{Answers: a, Plan: *plan, Yes: *yes, In: e.Stdin, Out: e.Stdout, Interactive: interactive,
		NewSecretKey: e.Wiring.NewSecretKey, Version: e.Version})
}

func runServerStatus(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server status")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	if !onServer() {
		// From another machine: what the server says of itself.
		return printRemoteStatus(ctx, e, *asJSON)
	}
	s := install.Status(ctx, nil)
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
