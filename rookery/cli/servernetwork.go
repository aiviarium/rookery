package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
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

// runServerRemoveMesh removes the mesh an earlier release set up, once
// every host has moved to the edge, or at once with --force.
func runServerRemoveMesh(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server remove-mesh")
	force := fs.Bool("force", false, "remove the mesh even though some hosts haven't moved to the edge")
	noFollow := fs.Bool("no-follow", false, "print the job and return")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	if err := parse(fs, args); err != nil {
		return err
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
	res, err := n.Call(ctx, serverFacet, "Server.removeMesh", t.MustStruct("RemoveMesh", map[string]any{"force": *force}))
	if err != nil {
		return callError("remove the mesh", err)
	}
	f, err := t.Fields("RemoveMeshResult", res)
	if err != nil {
		return err
	}
	var left []string
	for _, v := range sval.List(f, "notMoved") {
		if s, _ := v.(string); s != "" {
			left = append(left, s)
		}
	}
	if len(left) > 0 {
		fmt.Fprintf(e.Stderr, "these hosts hadn't moved and need root on each once: rookery host rehome --hub URL (%s)\n", strings.Join(left, ", "))
	}
	job, ok := f["job"]
	if !ok || job == nil {
		fmt.Fprintln(e.Stdout, "This server has no mesh.")
		return nil
	}
	return startedJob(ctx, e, n, t, job, *noFollow)
}

// serverNetwork is rookery.server's ServerNetwork as the CLI prints it.
type serverNetwork struct {
	Edge    string    `json:"edge,omitempty"`
	Hub     string    `json:"hub,omitempty"`
	Connect string    `json:"connect,omitempty"`
	Mesh    *meshMove `json:"mesh,omitempty"`
}

type meshMove struct {
	Moved   []string      `json:"moved"`
	Waiting []hostWaiting `json:"waiting"`
	Blocked string        `json:"blocked,omitempty"`
}

type hostWaiting struct {
	Host   string `json:"host"`
	Reason string `json:"reason"`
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
	mv, ok := f["mesh"]
	if !ok || mv == nil {
		return n
	}
	mf, err := t.Fields("MeshMove", mv)
	if err != nil {
		return n
	}
	m := &meshMove{Moved: []string{}, Waiting: []hostWaiting{}, Blocked: sval.String(mf, "blocked")}
	for _, h := range sval.List(mf, "moved") {
		if s, _ := h.(string); s != "" {
			m.Moved = append(m.Moved, s)
		}
	}
	for _, w := range sval.List(mf, "waiting") {
		if wf, err := t.Fields("HostWaiting", w); err == nil {
			m.Waiting = append(m.Waiting, hostWaiting{Host: sval.String(wf, "host"), Reason: sval.String(wf, "reason")})
		}
	}
	n.Mesh = m
	return n
}

// print prints the edge, the desktop app's link, and how the hosts are
// moving off the mesh.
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
	m := n.Mesh
	if m == nil {
		return
	}
	fmt.Fprintf(e.Stdout, "mesh:    kept until every host has moved to the edge: %d moved, %d to go\n", len(m.Moved), len(m.Waiting))
	if m.Blocked != "" {
		fmt.Fprintf(e.Stdout, "         %s\n", m.Blocked)
	}
	if len(m.Moved) > 0 {
		fmt.Fprintf(e.Stdout, "  moved: %s\n", strings.Join(m.Moved, ", "))
	}
	if len(m.Waiting) > 0 {
		var w []string
		for _, h := range m.Waiting {
			w = append(w, h.Host+" ("+h.Reason+")")
		}
		fmt.Fprintf(e.Stdout, "  to go: %s\n", strings.Join(w, ", "))
	}
}
