package cli

import (
	"context"
	"strings"
	"time"
)

// box is the host's own end of Rookery: programs and people on a host
// reach rookeryd over its local socket, never the hub. It runs as
// `rookery box …`, or as `box …` through a link named box.

func runBox(ctx context.Context, e *Env, args []string) error {
	if len(args) == 0 {
		return usagef("box status | exec -- COMMAND... | desktop TOOL [ARGS...] | mcp")
	}
	if args[0] == "desktop" || args[0] == "mcp" {
		return runBoxDesktop(ctx, e, args[0], args[1:])
	}
	h, err := openBox(ctx)
	if err != nil {
		return err
	}
	defer h.n.Close()
	verb, rest := args[0], args[1:]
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
	}
	return usagef("no box command %q", strings.Join(args, " "))
}
