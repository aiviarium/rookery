package cli

import (
	"context"
	"fmt"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// runServerMove tells every connected host the new hub address, with this
// server's current one as its fallback, and names the hosts it could not
// reach.
func runServerMove(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server move")
	to := fs.String("to", "", "the new hub's base URL, such as https://hub.example.com:7443")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *to == "" {
		return usagef("rookery server move --to URL [--local]")
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, serverFacet, *local)
	if err != nil {
		return err
	}
	in, err := t.Fields("Move", map[string]any{"to": *to})
	if err != nil {
		return err
	}
	res, err := n.Call(ctx, serverFacet, "Server.move", in)
	if err != nil {
		return callError("move the server's hosts", err)
	}
	f, err := t.Fields("MoveResult", res)
	if err != nil {
		return err
	}
	for _, v := range sval.List(f, "hosts") {
		h, err := t.Fields("HostMoved", v)
		if err != nil {
			return err
		}
		if h["ok"] == true {
			fmt.Fprintf(e.Stdout, "told %s\n", sval.String(h, "host"))
		} else {
			fmt.Fprintf(e.Stderr, "failed %s: %s\n", sval.String(h, "host"), sval.String(h, "error"))
		}
	}
	unreached := sval.List(f, "notConnected")
	for _, v := range unreached {
		name, _ := v.(string)
		fmt.Fprintf(e.Stderr, "%s is not connected and keeps the old address; run `rookery host rehome --hub %s` on it\n", name, *to)
	}
	return nil
}
