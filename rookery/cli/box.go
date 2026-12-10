package cli

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// box is the host's own end of Rookery: programs and people on a host
// reach rookeryd over its local socket, never the hub. It runs as
// `rookery box …`, or as `box …` through a link named box.

func runBox(ctx context.Context, e *Env, args []string) error {
	if len(args) == 0 {
		return usagef("box status | exec -- COMMAND... | run --tier TIER --timeout DURATION -- COMMAND... | queue | open [--user] URL | desktop TOOL [ARGS...] | mcp")
	}
	if args[0] == "desktop" || args[0] == "mcp" {
		return runBoxDesktop(ctx, e, args[0], args[1:])
	}
	if args[0] == "open" {
		return runBoxOpen(ctx, e, args[1:])
	}
	verb, rest := args[0], args[1:]
	if verb == "run" {
		// It dials rookeryd itself: inside a place it needs no daemon.
		return runBoxRun(ctx, e, rest)
	}
	h, err := openBox(ctx)
	if err != nil {
		return err
	}
	defer h.n.Close()
	switch verb {
	case "status":
		return h.printStatus(ctx, e, false, nil)
	case "exec":
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			return usagef("box exec -- COMMAND...")
		}
		return h.exec(ctx, e, rest, "", "", 60*time.Second)
	case "queue":
		return h.printQueue(ctx, e)
	}
	return usagef("no box command %q", strings.Join(args, " "))
}

// queueEnv is the variable that says a command holds a place:
// ROOKERY_QUEUE=<tier>:<pid of the box that holds it>.
const queueEnv = "ROOKERY_QUEUE"

// queuedTier is the tier of the place the environment says a command
// already holds, which box run then runs inside of instead of queuing.
func queuedTier(env string) (string, bool) {
	tier, _, _ := strings.Cut(env, ":")
	return tier, tier != ""
}

// durationText is a duration without the zero units Go's String adds
// (30m, not 30m0s).
func durationText(d time.Duration) string {
	s := d.String()
	for _, z := range []string{"m0s", "h0m"} {
		if strings.HasSuffix(s, z) {
			s = s[:len(s)-2]
		}
	}
	return s
}

// printQueue lists what runs and what waits, in each tier.
func (h *hostConn) printQueue(ctx context.Context, e *Env) error {
	res, err := h.call(ctx, "Queue.list", nil)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TIER\tSTATE\tSINCE\tACCOUNT\tPID\tCOMMAND")
	for _, tv := range sval.List(h.fields("QueueState", res), "tiers") {
		t := h.fields("QueueTier", tv)
		name := sval.String(t, "name")
		for _, state := range []string{"running", "waiting"} {
			for _, ev := range sval.List(t, state) {
				en := h.fields("QueueEntry", ev)
				since := ""
				if at, ok := en["since"].(time.Time); ok {
					since = at.Local().Format("15:04:05")
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\n", name, state, since, sval.String(en, "account"), sval.Uint(en, "pid"), sval.String(en, "command"))
			}
		}
	}
	return tw.Flush()
}
