package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// runServerEdge sets the server's edge address from a client, through the
// hub: the upgrade unit installs the server again with it.
func runServerEdge(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server edge")
	noFollow := fs.Bool("no-follow", false, "print the job and return")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	var rest []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return usageError{err}
		}
		if fs.NArg() == 0 {
			break
		}
		rest = append(rest, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(rest) != 1 {
		return usagef("rookery server edge ADDRESS [--no-follow] [--local]")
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
	res, err := n.Call(ctx, serverFacet, "Server.setEdgeAddress", rest[0])
	if err != nil {
		return callError("set the edge address", err)
	}
	return startedJob(ctx, e, n, t, res, *noFollow)
}

// serverNetwork is rookery.server's ServerNetwork as the CLI prints it.
type serverNetwork struct {
	Edge    string     `json:"edge,omitempty"`
	Hub     string     `json:"hub,omitempty"`
	Connect string     `json:"connect,omitempty"`
	Relay   *relayLink `json:"relay,omitempty"`
}

// relayLink is the server's link to the relay that carries its edge.
type relayLink struct {
	Address   string `json:"address"`
	Up        bool   `json:"up"`
	Since     string `json:"since,omitempty"`
	Transport string `json:"transport,omitempty"`
	Version   string `json:"version,omitempty"`
	Error     string `json:"error,omitempty"`
}

// readNetwork reads ServerInfo's network; nil without one.
func readNetwork(t *sval.Types, info map[string]any) *serverNetwork {
	v, ok := info["network"]
	if !ok || v == nil {
		return nil
	}
	f, err := t.Fields("ServerNetwork", v)
	if err != nil {
		return nil
	}
	n := &serverNetwork{Edge: sval.String(f, "edge"), Hub: sval.String(f, "hub"), Connect: sval.String(f, "connect")}
	if rv, ok := f["relay"]; ok && rv != nil {
		if rf, err := t.Fields("RelayStatus", rv); err == nil {
			up, _ := rf["up"].(bool)
			r := &relayLink{Address: sval.String(rf, "address"), Up: up, Transport: sval.String(rf, "transport"), Version: sval.String(rf, "version"), Error: sval.String(rf, "error")}
			if at, ok := rf["since"].(time.Time); ok {
				r.Since = at.UTC().Format(time.RFC3339)
			}
			n.Relay = r
		}
	}
	return n
}

// print prints the edge, the desktop app's link and the relay.
func (n *serverNetwork) print(e *Env) {
	if n == nil {
		return
	}
	if n.Hub != "" {
		fmt.Fprintf(e.Stdout, "edge:    %s, at %s\n", n.Hub, n.Edge)
	} else {
		fmt.Fprintln(e.Stdout, "edge:    none")
	}
	if n.Connect != "" {
		fmt.Fprintf(e.Stdout, "desktop: %s\n", n.Connect)
	}
	if r := n.Relay; r != nil {
		if r.Up {
			fmt.Fprintf(e.Stdout, "relay:   %s, linked over %s since %s (relay %s)\n", r.Address, r.Transport, r.Since, r.Version)
		} else {
			fmt.Fprintf(e.Stdout, "relay:   %s, the link is down: %s\n", r.Address, r.Error)
		}
	}
}
