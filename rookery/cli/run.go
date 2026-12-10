package cli

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facetcall"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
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
	detach := fs.Bool("detach", false, "print the job and return without following it")
	pos, err := words(fs, args, 2, "run HOST PLUGIN/FEATURE.ACTION [K=V...]")
	if err != nil {
		return err
	}
	feature, action, ok := strings.Cut(pos[1], ".")
	plugin, feat, ok2 := strings.Cut(feature, "/")
	if !ok || !ok2 || plugin == "" || feat == "" || action == "" {
		return usagef("%q is not PLUGIN/FEATURE.ACTION, such as nginx/server.reload", pos[1])
	}
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	hostFacet, hostID, online, err := hostFacetOf(ctx, n, pos[0])
	if err != nil {
		return err
	}
	if !online {
		// The action's facet is only at the hub while its host is online.
		// Let the server decide whether the action is a job it can queue.
		offline := fmt.Errorf("the host %s is offline: its rookeryd is not connected to the hub", pos[0])
		if err := startActionJob(ctx, e, n, hostID, plugin, feat, action, pos[2:], *detach); err != nil {
			if isNotAJob(err) {
				return offline
			}
			return err
		}
		return nil
	}
	f, err := facetcall.PeerFeatureFacet(n, hostFacet, plugin+"/"+feat, fmt.Sprintf("the host %s publishes no feature %s for you: it is not applied there, or you hold no grant on it", pos[0], feature))
	if err != nil {
		return err
	}
	m, svc, err := facetcall.MethodOf(f, action)
	if err != nil {
		return err
	}
	if isJob(m) {
		return startActionJob(ctx, e, n, hostID, plugin, feat, action, pos[2:], *detach)
	}
	in, err := inputOf(f, m, pos[2:])
	if err != nil {
		return err
	}
	return callAndPrint(ctx, e, n, f, f.Name, svc+"."+m.Name, m, in, *asJSON)
}

// startActionJob asks rookery serve for an action job and follows it.
func startActionJob(ctx context.Context, e *Env, n *node.Node, hostID value.UUID, plugin, feature, action string, words []string, detach bool) error {
	args, err := kvWords(words)
	if err != nil {
		return err
	}
	ht, err := facetTypes(n, "rookery.hosts", false)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, "rookery.hosts", "Hosts.runAction", ht.MustStruct("ActionRun", map[string]any{
		"host": hostID, "plugin": plugin, "feature": feature, "action": action, "args": args}))
	cancel()
	if err != nil {
		if isNotAJob(err) {
			return err
		}
		return callError("run "+action, err)
	}
	return startedJob(ctx, e, n, ht, res, detach)
}

// isNotAJob reports whether the server refused an action because it does
// not run as a job.
func isNotAJob(err error) bool {
	return session.Code(err) == status.InvalidArgument && strings.Contains(err.Error(), "does not run as a job")
}

// isJob reports whether an action runs as a server job.
func isJob(m *schema.Method) bool {
	v, ok := plugindef.Annotation(m.Annotations, "rookery.job")
	b, _ := v.(bool)
	return ok && b
}

// kvWords reads NAME=VALUE words as the arguments of an action job.
func kvWords(words []string) (map[string]any, error) {
	args := map[string]any{}
	for _, w := range words {
		k, v, ok := strings.Cut(w, "=")
		if !ok || k == "" {
			return nil, usagef("%q is not NAME=VALUE", w)
		}
		args[k] = v
	}
	return args, nil
}

// hostFacetOf finds a host's facet, id and whether it is online, by its
// name or id.
func hostFacetOf(ctx context.Context, n *node.Node, ref string) (string, value.UUID, bool, error) {
	t, err := facetTypes(n, "rookery.hosts", false)
	if err != nil {
		return "", value.UUID{}, false, err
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
			return "", value.UUID{}, false, fmt.Errorf("there is no host %s; `rookery host list` lists them", ref)
		}
		return "", value.UUID{}, false, callError("find the host", err)
	}
	h, err := t.Fields("HostInfo", res)
	if err != nil {
		return "", value.UUID{}, false, err
	}
	id, _ := h["id"].(value.UUID)
	return sval.String(h, "facet"), id, t.EnumName(h["state"]) == "online", nil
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

// inputOf reads a method's input from words, as a mistake on the command
// line when they do not fit.
func inputOf(f *schema.Facet, m *schema.Method, ws []string) (any, error) {
	v, err := facetcall.InputOf(f, m, ws)
	if err != nil {
		return nil, usageError{err}
	}
	return v, nil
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
