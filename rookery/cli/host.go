package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/localsock"
)

// Connector opens a session through which Rookery's facets are reached.
type Connector interface {
	Connect(ctx context.Context) (*node.Node, error)
}

// CallTimeout bounds one call.
const CallTimeout = 15 * time.Second

// connect reaches Rookery: the local socket with local, else the hub.
func connect(ctx context.Context, e *Env, local bool) (*node.Node, error) {
	if local {
		path := config.SocketPath
		if c, err := loadClient(); err == nil && c.Socket != "" {
			path = c.Socket
		}
		return localsock.Dial(ctx, path)
	}
	if e.Hub != nil {
		return e.Hub.Connect(ctx)
	}
	c, err := loadClient()
	if err != nil {
		return nil, err
	}
	return hubSession(ctx, e, *c)
}

// facetTypes finds a facet in the session's schema, with a message that
// says why it may be missing.
func facetTypes(n *node.Node, name string, local bool) (*sval.Types, error) {
	s := n.Session()
	if s == nil {
		return nil, fmt.Errorf("the session ended")
	}
	f := s.PeerFacet(name)
	if f == nil {
		if local {
			return nil, fmt.Errorf("rookery serve publishes no %s on its local socket", name)
		}
		return nil, fmt.Errorf("the hub lists no facet %s for you: either rookery serve is not connected to the hub (`rookery server status` on the server), or your account has no role in the Rookery project (ask an admin for admin, ops or member)", name)
	}
	return sval.New(f), nil
}

// hostJSON is a host in --json output.
type hostJSON struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Facet      string            `json:"facet"`
	Type       string            `json:"type"`
	State      string            `json:"state"`
	Labels     map[string]string `json:"labels"`
	Address    string            `json:"address,omitempty"`
	CreatedAt  time.Time         `json:"createdAt"`
	LastSeenAt *time.Time        `json:"lastSeenAt,omitempty"`
	Level      string            `json:"level"`
}

func runHostList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "host list")
	asJSON := fs.Bool("json", false, "print JSON")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	text := fs.String("name", "", "only hosts whose name contains this")
	if err := parse(fs, args); err != nil {
		return err
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	hosts, err := listHosts(ctx, n, *text, *local)
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(e.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(hosts)
	}
	if len(hosts) == 0 {
		fmt.Fprintln(e.Stdout, "No hosts yet.")
		return nil
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tTYPE\tSTATE\tLAST SEEN\tLABELS")
	for _, h := range hosts {
		seen := "-"
		if h.LastSeenAt != nil {
			seen = h.LastSeenAt.Local().Format("2006-01-02 15:04")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", h.Name, h.Type, h.State, seen, labels(h.Labels))
	}
	return tw.Flush()
}

func labels(m map[string]string) string {
	if len(m) == 0 {
		return "-"
	}
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	var out []string
	for _, k := range ks {
		out = append(out, k+"="+m[k])
	}
	return strings.Join(out, ",")
}

// listHosts pages through rookery.hosts Hosts.list.
func listHosts(ctx context.Context, n *node.Node, text string, local bool) ([]hostJSON, error) {
	t, err := facetTypes(n, "rookery.hosts", local)
	if err != nil {
		return nil, err
	}
	out := []hostJSON{}
	var after []byte
	for {
		q := map[string]any{"types": []any{}, "states": []any{}, "labels": map[string]any{}}
		if text != "" {
			q["text"] = text
		}
		if after != nil {
			q["after"] = after
		}
		in, err := t.Struct("HostQuery", q)
		if err != nil {
			return nil, err
		}
		cctx, cancel := context.WithTimeout(ctx, CallTimeout)
		res, err := n.Call(cctx, "rookery.hosts", "Hosts.list", in)
		cancel()
		if err != nil {
			return nil, callError("list the hosts", err)
		}
		page, err := t.Fields("HostPage", res)
		if err != nil {
			return nil, err
		}
		for _, h := range sval.List(page, "hosts") {
			f, err := t.Fields("HostInfo", h)
			if err != nil {
				return nil, err
			}
			out = append(out, hostFrom(t, f))
		}
		next, _ := page["next"].([]byte)
		if len(next) == 0 {
			return out, nil
		}
		after = next
	}
}

func hostFrom(t *sval.Types, f map[string]any) hostJSON {
	h := hostJSON{Name: sval.String(f, "name"), Facet: sval.String(f, "facet"), Type: t.EnumName(f["type"]),
		State: t.EnumName(f["state"]), Labels: sval.StringMap(f["labels"]), Address: sval.String(f, "address"), Level: t.EnumName(f["level"])}
	if id, ok := f["id"].(value.UUID); ok {
		h.ID = hex.EncodeToString(id[:])
	}
	h.CreatedAt = timeOf(f["createdAt"])
	if v, ok := f["lastSeenAt"]; ok && v != nil {
		at := timeOf(v)
		h.LastSeenAt = &at
	}
	if h.State == "" {
		h.State = "offline" // readers treat unknown states as offline
	}
	return h
}

func timeOf(v any) time.Time {
	switch x := v.(type) {
	case cbor.Time:
		return x.Time()
	case time.Time:
		return x
	}
	return time.Time{}
}

// callError says what a failed call means for the person.
func callError(what string, err error) error {
	switch session.Code(err) {
	case status.PermissionDenied:
		return fmt.Errorf("cannot %s: permission denied (%v); ask an admin for a role in the Rookery project", what, err)
	case status.Unavailable, status.DeadlineExceeded:
		return fmt.Errorf("cannot %s: rookery serve did not answer (%v); check `rookery server status` on the server", what, err)
	case status.Unauthenticated:
		return fmt.Errorf("cannot %s: the sign-in ran out (%v); run `rookery login`", what, err)
	}
	return fmt.Errorf("cannot %s: %w", what, err)
}

func runHostRemove(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "host remove")
	destroy := fs.Bool("destroy-machine", false, "also destroy the machine a provisioner made for it")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := words(fs, args, 1, "host remove HOST [--destroy-machine]")
	if err != nil {
		return err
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
	id, _, err := hostByName(ctx, n, t, pos[0])
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, "rookery.hosts", "Hosts.remove", t.MustStruct("RemoveHost", map[string]any{"id": id, "destroyMachine": *destroy}))
	cancel()
	if err != nil {
		return callError("remove the host", err)
	}
	ref, err := t.Fields("JobRef", res)
	if err != nil {
		return err
	}
	jid, _ := ref["id"].(value.UUID)
	if *noFollow {
		fmt.Fprintf(e.Stdout, "job %s (%s)\n", hex.EncodeToString(jid[:]), sval.String(ref, "kind"))
		return nil
	}
	return followJob(ctx, e, n, jid)
}
