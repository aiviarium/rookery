package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
)

// rookery run HOST PLUGIN/FEATURE.ACTION [K=V...]: call method ACTION of
// the facet a host publishes for an applied feature, found by the
// rookery.feature interface it implements and its annotation.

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
	f, err := peerFeatureFacet(n, hostFacet, plugin+"/"+feat, fmt.Sprintf("the host %s publishes no feature %s for you: it is not applied there, or you hold no grant on it", pos[0], feature))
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
	return callAndPrint(ctx, e, n, f, f.Name, svc+"."+m.Name, m, in, *asJSON)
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

// featureFacets are a host's feature facets, found by the interface they
// implement (rookery.applying.features.discover_by_interface).
func featureFacets(n *node.Node, hostFacet string) []*schema.Facet {
	s := n.Session()
	if s == nil {
		return nil
	}
	st := s.PeerSchema()
	if st == nil {
		return nil
	}
	hash := interfaces.Feature.Hash()
	sc := st.Schema()
	var out []*schema.Facet
	for i := range sc.Facets {
		f := &sc.Facets[i]
		if !bytes.Equal(f.Implements, hash) {
			continue
		}
		if f.Name != hostFacet && !strings.HasPrefix(f.Name, hostFacet+".") {
			continue
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// featureFacetOf finds a host's feature facet by the annotation that
// names its plugin/feature.
func featureFacetOf(n *node.Node, hostFacet, id string) *schema.Facet {
	for _, f := range featureFacets(n, hostFacet) {
		if plugindef.AnnotationText(f.Annotations, "rookery.feature") == id {
			return f
		}
	}
	return nil
}

// peerFeatureFacet waits briefly for the hub to list a feature's facet.
func peerFeatureFacet(n *node.Node, hostFacet, id, missing string) (*schema.Facet, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		if f := featureFacetOf(n, hostFacet, id); f != nil {
			return f, nil
		}
		if time.Now().After(deadline) {
			return nil, errors.New(missing)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// roleMethod is a feature's action with a role, and its service.
func roleMethod(f *schema.Facet, role string) (*schema.Method, string, bool) {
	for i := range f.Services {
		s := &f.Services[i]
		for j := range s.Methods {
			m := &s.Methods[j]
			if plugindef.AnnotationText(m.Annotations, "rookery.role") == role {
				return m, s.Name, true
			}
		}
	}
	return nil, "", false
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
	if kind := plugindef.AnnotationText(m.Annotations, "rookery.ui.result"); kind != "" && !asJSON {
		return printResult(e.Stdout, f, out, v, kind)
	}
	return printItem(e.Stdout, f, out, v, asJSON)
}

// printResult prints a typed result: a status as its state and summary
// with its details indented, a table as aligned columns, and a link as
// its label and url.
func printResult(w io.Writer, f *schema.Facet, out schema.TypeRef, v any, kind string) error {
	p := sval.ToPlain(f, out, v)
	switch kind {
	case "status":
		return printStatus(w, "", p)
	case "table":
		m, _ := p.(map[string]any)
		tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, strings.Join(texts(m["columns"]), "\t"))
		for _, row := range listOf(m["rows"]) {
			fmt.Fprintln(tw, strings.Join(texts(row), "\t"))
		}
		return tw.Flush()
	case "link":
		m, _ := p.(map[string]any)
		_, err := fmt.Fprintf(w, "%v: %v\n", m["label"], m["url"])
		return err
	}
	return printJSON(w, p)
}

// printStatus prints a status result, its details indented. A label
// starts the line, as host status gives the feature.
func printStatus(w io.Writer, label string, p any) error {
	m, _ := p.(map[string]any)
	state, summary := fmt.Sprint(m["state"]), fmt.Sprint(m["summary"])
	if label != "" {
		fmt.Fprintf(w, "%s\t%s %s\n", label, state, summary)
		for _, d := range listOf(m["details"]) {
			dm, _ := d.(map[string]any)
			fmt.Fprintf(w, "\t  %v: %v\n", dm["label"], dm["value"])
		}
		return nil
	}
	fmt.Fprintf(w, "%s %s\n", state, summary)
	for _, d := range listOf(m["details"]) {
		dm, _ := d.(map[string]any)
		fmt.Fprintf(w, "  %v: %v\n", dm["label"], dm["value"])
	}
	return nil
}

func listOf(v any) []any {
	l, _ := v.([]any)
	return l
}

func texts(v any) []string {
	var out []string
	for _, x := range listOf(v) {
		out = append(out, fmt.Sprint(x))
	}
	return out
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
