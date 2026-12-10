package cli

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// runServerMigrateIdentity moves the people of the identity stack that an
// earlier release installed into the built-in issuer, through the hub or on
// the server's local socket, and prints each person's invite: the links
// are the operator's to pass on, and go nowhere else. With --remove-stack
// it removes the stopped stack a move kept.
func runServerMigrateIdentity(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server migrate-identity")
	remove := fs.Bool("remove-stack", false, "remove the stopped stack's containers and volumes, which an earlier run kept")
	yes := fs.Bool("yes", false, "with --remove-stack, do not ask first")
	local := localFlag(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if *remove && !*yes {
		if err := confirmRemoval(e); err != nil {
			return err
		}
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
	in, err := t.Struct("MigrateIdentity", map[string]any{"removeStack": *remove})
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 2*CallTimeout)
	res, err := n.Call(cctx, serverFacet, "Server.migrateIdentity", in)
	cancel()
	if err != nil {
		return callError("migrate the identity stack", err)
	}
	ref, err := t.Fields("JobRef", res)
	if err != nil {
		return err
	}
	jobID, _ := ref["id"].(value.UUID)
	fmt.Fprintf(e.Stderr, "job %s (%s)\n", hex.EncodeToString(jobID[:]), sval.String(ref, "kind"))
	// The job ends once the server is back on the built-in issuer, or is
	// back as it was after a rollback; the restart cuts the stream, and the
	// job's result holds the invites.
	var after uint64
	result, err := followJobAfter(ctx, e, n, jobID, &after)
	var cut errCut
	if errors.As(err, &cut) {
		n.Close()
		fmt.Fprintln(e.Stderr, "waiting for the server to come back")
		result, err = followJobAgain(ctx, e, *local, jobID, &after, err)
	}
	if err != nil {
		return err
	}
	if *remove {
		fmt.Fprintln(e.Stderr, "done: the identity stack is removed")
		return nil
	}
	printInvites(e.Stdout, result)
	fmt.Fprintln(e.Stderr, "The server restarts on the built-in issuer now. Sign-ins at the earlier provider end with it: run `rookery login` once it is back,")
	fmt.Fprintln(e.Stderr, "then `rookery server status` says how the move came out (a move that did not hold puts the stack back as it was).")
	fmt.Fprintln(e.Stderr, "The stopped stack is kept until you remove it with `rookery server migrate-identity --remove-stack`.")
	return nil
}

// followJobAgain follows a job again through a new connection once the
// server answers, as long as its stream is cut: a server that restarts
// finishes the job it left running. cause is why the first stream ended.
func followJobAgain(ctx context.Context, e *Env, local bool, id value.UUID, after *uint64, cause error) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, upgradeWait)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("the server did not finish the job in time (%v); `rookery server status` and `rookery job watch %s` say how it came out", cause, hex.EncodeToString(id[:]))
		case <-time.After(upgradePoll):
		}
		n, err := connect(ctx, e, local)
		if err != nil {
			continue
		}
		result, err := followJobAfter(ctx, e, n, id, after)
		n.Close()
		var cut errCut
		if !errors.As(err, &cut) {
			return result, err
		}
	}
}

// confirmRemoval asks whether to remove what cannot come back; anything but
// a yes on standard input, an empty input included, says no.
func confirmRemoval(e *Env) error {
	fmt.Fprint(e.Stdout, "Remove the stopped identity stack's containers and volumes? The earlier release's database goes with them. [y/N] ")
	line, _ := bufio.NewReader(e.Stdin).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		return fmt.Errorf("not confirmed; nothing was changed")
	}
	return nil
}

// printInvites writes each imported person's invite to w. They are links
// that sign in whoever opens them first: they go to this terminal and
// nowhere else.
func printInvites(w io.Writer, result any) {
	m, _ := result.(map[string]any)
	list, _ := m["invites"].([]any)
	if len(list) == 0 {
		fmt.Fprintln(w, "No invites: everyone was imported before, and an administrator makes a new link with `rookery user reset`.")
		return
	}
	fmt.Fprintf(w, "\nInvites, one for each person, each good for one use until its date. Pass each on privately:\n")
	for _, x := range list {
		i, _ := x.(map[string]any)
		fmt.Fprintf(w, "\n  %s <%s>, %s\n  valid until %s\n  %s\n", str(i["name"]), str(i["login"]), str(i["role"]), str(i["expires"]), str(i["link"]))
	}
	if f := str(m["file"]); f != "" {
		fmt.Fprintf(w, "\nThe same invites are in %s on the server, readable by root and the rookery account.\n", f)
	}
	fmt.Fprintln(w)
}
