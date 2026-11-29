package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/aiviarium/rookery/rookery/install"
)

func runServerInstall(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server install")
	plan := fs.Bool("plan", false, "print what would be done, and change nothing")
	yes := fs.Bool("yes", false, "take the defaults and ask nothing")
	answers := fs.String("answers", "", "a JSON file of answers (`--plan` prints one)")
	var a install.Answers
	fs.StringVar(&a.Address, "address", "", "this server's address, which clients use (default: the address of the default route)")
	fs.StringVar(&a.AdminEmail, "admin-email", "", "the email address of the first admin, made in Zitadel")
	fs.IntVar(&a.HubPort, "hub-port", 0, "the hub's port, TCP and UDP (default 7443)")
	fs.IntVar(&a.IdentityPort, "identity-port", 0, "Zitadel's HTTPS port (default 8443)")
	fs.IntVar(&a.PostgresPort, "postgres-port", 0, "Postgres's port on 127.0.0.1 (default 5433)")
	fs.StringVar(&a.OIDCIssuer, "oidc-issuer", "", "use this OpenID provider instead of installing Zitadel")
	fs.StringVar(&a.OIDCClient, "oidc-client", "", "with --oidc-issuer: the client ID of Rookery's CLI app there")
	fs.StringVar(&a.OIDCAudience, "oidc-audience", "", "with --oidc-issuer: the audience the hub expects (default: the client ID)")
	fs.StringVar(&a.Images, "images", "", "load the container images from this file (docker save) instead of pulling them")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *answers != "" {
		f, err := install.ReadAnswers(*answers)
		if err != nil {
			return err
		}
		a.Merge(f)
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
