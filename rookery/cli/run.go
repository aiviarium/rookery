package cli

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
)

// rookery run HOST PLUGIN/FEATURE.ACTION [K=V...]: call method ACTION of
// the facet host.<id>.f2.<plugin>.<feature> a host publishes for an
// applied feature.

// RunTimeout bounds an action that is not a stream.
var RunTimeout = 10 * time.Minute

func runRun(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "run")
	asJSON := fs.Bool("json", false, "print the output as JSON")
	pos, err := words(fs, args, 2, "run HOST PLUGIN/FEATURE.ACTION [K=V...]")
	if err != nil {
		return err
	}
	feature, action, ok := strings.Cut(pos[1], ".")
	plugin, feat, ok2 := strings.Cut(feature, "/")
	if !ok || !ok2 || plugin == "" || feat == "" || action == "" {
		return usagef("%q is not PLUGIN/FEATURE.ACTION, such as caddy/server.reload", pos[1])
	}
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	hostFacet, err := hostFacetOf(ctx, n, pos[0])
	if err != nil {
		return err
	}
	name := hostFacet + ".f2." + plugin + "." + feat
	f, err := peerFacet(n, name, fmt.Sprintf("the host %s publishes no feature %s for you: it is not applied there, or you hold no grant on it", pos[0], feature))
	if err != nil {
		return err
	}
	m, svc, err := methodOf(f, action)
	if err != nil {
		return err
	}
	in, err := inputOf(f, m, pos[2:])
	if err != nil {
		return err
	}
	return callAndPrint(ctx, e, n, f, name, svc+"."+m.Name, m, in, *asJSON)
}

// hostFacetOf finds a host's facet by its name or id.
func hostFacetOf(ctx context.Context, n *node.Node, ref string) (string, error) {
	t, err := facetTypes(n, "rookery.hosts", false)
	if err != nil {
		return "", err
	}
	method, arg := "Hosts.getByName", any(ref)
	if b, err := hex.DecodeString(strings.ReplaceAll(ref, "-", "")); err == nil && len(b) == 16 {
		var id value.UUID
		copy(id[:], b)
		method, arg = "Hosts.get", id
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := n.Call(cctx, "rookery.hosts", method, arg)
	if err != nil {
		if session.Code(err) == status.NotFound {
			return "", fmt.Errorf("there is no host %s; `rookery host list` lists them", ref)
		}
		return "", callError("find the host", err)
	}
	h, err := t.Fields("HostInfo", res)
	if err != nil {
		return "", err
	}
	if st := t.EnumName(h["state"]); st != "online" {
		return "", fmt.Errorf("the host %s is %s: its rookeryd is not connected to the hub", ref, st)
	}
	return sval.String(h, "facet"), nil
}

// peerFacet waits briefly for the hub to list a facet.
func peerFacet(n *node.Node, name, missing string) (*schema.Facet, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s := n.Session(); s != nil && s.PeerFacet(name) != nil {
			return s.PeerFacet(name), nil
		}
		if time.Now().After(deadline) {
			return nil, errors.New(missing)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// inputOf reads a method's input from words: K=V for a struct, nothing
// for Unit, one word for anything else.
func inputOf(f *schema.Facet, m *schema.Method, ws []string) (any, error) {
	t := m.Input
	if t.Kind == schema.RefNamed && t.ID == schema.TypeUnit {
		if len(ws) > 0 {
			return nil, usagef("%s takes no input", m.Name)
		}
		return nil, nil
	}
	if t.Kind == schema.RefNamed {
		if td := typeDef(f, t.ID); td != nil && td.Kind == schema.KindStruct {
			return parseKV(f, td, ws)
		}
	}
	if len(ws) != 1 {
		return nil, usagef("%s takes one value", m.Name)
	}
	v, err := sval.ParseText(f, t, ws[0])
	if err != nil {
		return nil, usagef("%s: %v", m.Name, err)
	}
	return v, nil
}

func typeDef(f *schema.Facet, id uint64) *schema.TypeDef {
	for i := range f.Types {
		if f.Types[i].ID == id {
			return &f.Types[i]
		}
	}
	return nil
}

// callAndPrint calls a method and prints what it answers: a stream item
// by item, a byte stream as it comes, anything else once.
func callAndPrint(ctx context.Context, e *Env, n *node.Node, f *schema.Facet, facet, method string, m *schema.Method, in any, asJSON bool) error {
	out := m.Output
	switch {
	case out.Kind == schema.RefByteStream:
		cc, err := n.Open(ctx, facet, method, in, nil)
		if err != nil {
			return callError("run "+m.Name, err)
		}
		if _, err := io.Copy(e.Stdout, cc.Reader(0)); err != nil {
			return callError("run "+m.Name, err)
		}
		if err := cc.Wait(ctx); err != nil {
			return callError("run "+m.Name, err)
		}
		return nil
	case out.IsStream():
		cc, err := n.Open(ctx, facet, method, in, nil)
		if err != nil {
			return callError("run "+m.Name, err)
		}
		for {
			v, err := cc.Recv(ctx)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return callError("run "+m.Name, err)
			}
			if err := printItem(e.Stdout, f, *out.Elem, v, asJSON); err != nil {
				return err
			}
		}
		if err := cc.Wait(ctx); err != nil {
			return callError("run "+m.Name, err)
		}
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, RunTimeout)
	defer cancel()
	v, err := n.Call(cctx, facet, method, in)
	if err != nil {
		return callError("run "+m.Name, err)
	}
	if out.Kind == schema.RefNamed && out.ID == schema.TypeUnit {
		return nil
	}
	return printItem(e.Stdout, f, out, v, asJSON)
}

// printItem prints text as text, a struct with a text field (a log line)
// by that field, and anything else as JSON by field name.
func printItem(w io.Writer, f *schema.Facet, t schema.TypeRef, v any, asJSON bool) error {
	p := sval.ToPlain(f, t, v)
	if !asJSON {
		switch x := p.(type) {
		case string:
			_, err := fmt.Fprintln(w, x)
			return err
		case map[string]any:
			if s, ok := x["text"].(string); ok {
				_, err := fmt.Fprintln(w, s)
				return err
			}
		}
	}
	return printJSON(w, p)
}
