package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/internal/sval"
)

// box is the host's own end of Rookery: programs and people on a host
// reach rookeryd over its local socket, never the hub. It runs as
// `rookery box …`, or as `box …` through a link named box.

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

func runBox(ctx context.Context, e *Env, args []string) error {
	if len(args) == 0 {
		return usagef("box status | actions | run ACTION [NAME=VALUE...] | exec -- COMMAND... | publish TOPIC TEXT [--keep] | listen [TOPIC] | services")
	}
	h, err := openBox(ctx)
	if err != nil {
		return err
	}
	defer h.n.Close()
	verb, rest := args[0], args[1:]
	switch verb {
	case "status":
		return h.printStatus(ctx, e, false)
	case "actions":
		return h.listActions(ctx, e)
	case "run":
		if len(rest) == 0 {
			return usagef("box run ACTION [NAME=VALUE...]")
		}
		return h.runAction(ctx, e, rest[0], rest[1:], false)
	case "exec":
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			return usagef("box exec -- COMMAND...")
		}
		return h.exec(ctx, e, rest, "", "", 60*time.Second)
	case "services":
		res, err := h.call(ctx, "Services.list", nil)
		if err != nil {
			return err
		}
		l, _ := res.([]any)
		for _, x := range l {
			s := h.fields("HostService", x)
			state := "down"
			if s["up"] == true {
				state = "up"
			}
			fmt.Fprintf(e.Stdout, "%s\t%s\t%s\n", s["facet"], state, sval.String(s, "description"))
		}
		return nil
	case "publish":
		fs := flags(e, "box publish")
		keep := fs.Bool("keep", false, "keep it until it is read")
		if len(rest) < 2 {
			return usagef("box publish TOPIC TEXT [--keep]")
		}
		if err := fs.Parse(rest[2:]); err != nil {
			return usageError{err}
		}
		_, err := h.call(ctx, "Channel.publish", h.t.MustStruct("ChannelPublish", map[string]any{"topic": rest[0],
			"payload": h.t.MustUnion("Value", "text", rest[1]), "keep": *keep}))
		return err
	case "listen":
		q := map[string]any{}
		if len(rest) > 0 {
			q["topic"] = rest[0]
		}
		cc, err := h.n.Open(ctx, h.facet, "Channel.listen", h.t.MustStruct("ChannelQuery", q), nil)
		if err != nil {
			return callError("listen", err)
		}
		for {
			x, err := cc.Recv(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return callError("listen", err)
			}
			m := h.fields("ChannelMessage", x)
			_, v := h.t.Variant("Value", m["payload"])
			fmt.Fprintf(e.Stdout, "%s\t%s\t%v\n", m["topic"], m["from"], v)
		}
	}
	return usagef("no box command %q", strings.Join(args, " "))
}
