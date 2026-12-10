package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// Updating hosts' rookeryd to the server's build, through the hub: the
// server's rookery.hosts runs it as a job, and each host fetches the
// program from rookery.release (see rookery/hosts/rookeryd.go).

const releaseFacet = "rookery.release"

func runHostUpdate(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "host update")
	all := fs.Bool("all", false, "every online host you manage that is behind")
	force := fs.Bool("force", false, "replace rookeryd even where it runs the server's build")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	names, err := leading(fs, args, 0, "host update HOST... | --all")
	if err != nil {
		return err
	}
	if *all == (len(names) > 0) {
		return usagef("give the hosts, or --all: rookery host update HOST... | --all")
	}
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, "rookery.hosts", false)
	if err != nil {
		return err
	}
	ids := []any{}
	for _, name := range names {
		id, _, err := hostByName(ctx, n, t, name)
		if err != nil {
			return err
		}
		ids = append(ids, id)
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, "rookery.hosts", "Actions.updateRookeryd", t.MustStruct("RookerydUpdateRequest", map[string]any{"hosts": ids, "force": *force}))
	cancel()
	if err != nil {
		return callError("update rookeryd", err)
	}
	return startedJob(ctx, e, n, t, res, *noFollow)
}

func runHostAutoUpdate(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "host auto-update")
	pos, err := leading(fs, args, 0, "host auto-update [on|off]")
	if err != nil {
		return err
	}
	if len(pos) > 1 || len(pos) == 1 && pos[0] != "on" && pos[0] != "off" {
		return usagef("rookery host auto-update [on|off]")
	}
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, releaseFacet, false)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	var res any
	if len(pos) == 1 {
		res, err = n.Call(cctx, releaseFacet, "Release.setAutoUpdate", pos[0] == "on")
	} else {
		res, err = n.Call(cctx, releaseFacet, "Release.current", nil)
	}
	if err != nil {
		return callError("the server's release", err)
	}
	r, err := t.Fields("Release", res)
	if err != nil {
		return err
	}
	var systems []string
	for _, b := range sval.List(r, "builds") {
		bf, _ := t.Fields("Build", b)
		systems = append(systems, sval.String(bf, "os")+"/"+sval.String(bf, "arch"))
	}
	state := "off"
	if on, _ := r["autoUpdate"].(bool); on {
		state = "on"
	}
	fmt.Fprintf(e.Stdout, "Updating hosts as they link is %s. The server offers rookery %s for %s.\n", state, sval.String(r, "version"), strings.Join(systems, ", "))
	return nil
}
