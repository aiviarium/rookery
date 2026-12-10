package cli

import (
	"context"
	"fmt"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// runServerFirstAdmin makes the invite for the first administrator while no
// administrator is active, on the server's local socket: the way in for an
// operator who lost the link the install printed. The link goes to standard
// output and nowhere else.
func runServerFirstAdmin(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server first-admin")
	if err := parse(fs, args); err != nil {
		return err
	}
	n, err := connect(ctx, e, true)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, "rookery.accounts", true)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := n.Call(cctx, "rookery.accounts", "Accounts.firstAdmin", nil)
	if err != nil {
		return callError("make the first administrator's invite", err)
	}
	f, err := t.Fields("FirstAdminLink", res)
	if err != nil {
		return err
	}
	fmt.Fprintln(e.Stdout, sval.String(f, "link"))
	fmt.Fprintf(e.Stderr, "Open the link to make the first administrator; it works once, until %s. The one made before it no longer works.\n",
		timeOf(f["expiresAt"]).Local().Format("2006-01-02 15:04"))
	return nil
}
