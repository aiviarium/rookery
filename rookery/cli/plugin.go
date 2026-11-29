package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api/plugindef"
)

// Plugin sources, the plugins installed from them, and their webhooks:
// rookery.plugins.

const pluginsFacet = "rookery.plugins"

// builtinSourceID is the built-in source's id (pluginsfacet.BuiltinSource).
const builtinSourceID = "01930000000070008000000000000001"

// leading takes the arguments before the first flag, at least min of
// them, and parses the rest as flags.
func leading(fs *flag.FlagSet, args []string, min int, usage string) ([]string, error) {
	i := 0
	for i < len(args) && !strings.HasPrefix(args[i], "-") {
		i++
	}
	if i < min {
		return nil, usagef("usage: rookery %s", usage)
	}
	if err := parse(fs, args[i:]); err != nil {
		return nil, err
	}
	return args[:i], nil
}

func pluginsCall(ctx context.Context, e *Env, what, method string, in func(t *sval.Types) (any, error),
	then func(n *node.Node, t *sval.Types, res any) error) error {
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, pluginsFacet, false)
	if err != nil {
		return err
	}
	var v any
	if in != nil {
		if v, err = in(t); err != nil {
			return err
		}
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, pluginsFacet, method, v)
	cancel()
	if err != nil {
		return callError(what, err)
	}
	return then(n, t, res)
}

func sourceArg(s string) (value.UUID, error) {
	if s == "builtin" {
		s = builtinSourceID
	}
	var u value.UUID
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil || len(b) != 16 {
		return u, usagef("%q is not a source's id; `rookery plugin source list` lists them", s)
	}
	copy(u[:], b)
	return u, nil
}

// plainOf is v, a value of the type typ of t's facet, by field names:
// what --json prints of it. Enums are their value names, UUIDs hex,
// times RFC 3339.
func plainOf(t *sval.Types, typ string, v any) map[string]any {
	m, _ := sval.ToPlain(t.Facet(), schema.Named(sval.TypeOf(t.Facet(), typ).ID), v).(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	return m
}

// plainList is a list of values of the type typ, each by field names.
func plainList(t *sval.Types, typ string, v any) []map[string]any {
	l, _ := v.([]any)
	out := make([]map[string]any, 0, len(l))
	for _, x := range l {
		out = append(out, plainOf(t, typ, x))
	}
	return out
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func runPluginSourceList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin source list")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	return pluginsCall(ctx, e, "list the plugin sources", "Sources.list", nil, func(_ *node.Node, t *sval.Types, res any) error {
		out := plainList(t, "PluginSource", res)
		if *asJSON {
			return printJSON(e.Stdout, out)
		}
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tKIND\tLOCATION\tCOMMIT\tPLUGINS")
		for _, s := range out {
			c := short(str(s["commit"]))
			if l := str(s["latest"]); l != "" {
				c += " (newer: " + short(l) + ")"
			}
			if p := problemOf(s); p != "" {
				c += " (" + p + ")"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", s["id"], s["kind"], s["location"], c, strings.Join(strs(anyList(s["plugins"])), ", "))
		}
		return tw.Flush()
	})
}

func short(commit string) string {
	c := strings.TrimPrefix(commit, "sha256:")
	if len(c) > 12 {
		return c[:12]
	}
	return c
}

func runPluginSourceAdd(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin source add")
	ref := fs.String("ref", "", "the branch or tag to follow (git)")
	var trust multiFlag
	fs.Var(&trust, "trust", "install only plugins signed by this public key, ed25519:<base64> (repeatable)")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := leading(fs, args, 2, "plugin source add folder|git LOCATION [--ref REF] [--trust KEY]...")
	if err != nil {
		return err
	}
	kind := pos[0]
	if kind != "folder" && kind != "git" {
		return usagef("a source is a folder or git, not %s", kind)
	}
	return pluginsCall(ctx, e, "add the source", "Sources.add", func(t *sval.Types) (any, error) {
		f := map[string]any{"kind": t.Enum("SourceKind." + kind), "location": pos[1]}
		if *ref != "" {
			f["ref"] = *ref
		}
		if len(trust) > 0 {
			f["keys"] = anys(trust)
		}
		return t.MustStruct("AddSource", f), nil
	}, func(n *node.Node, t *sval.Types, res any) error {
		a, err := t.Fields("SourceAdded", res)
		if err != nil {
			return err
		}
		id, _ := a["source"].(value.UUID)
		fmt.Fprintf(e.Stdout, "source %s\n", hex.EncodeToString(id[:]))
		return startedJob(ctx, e, n, t, a["job"], *noFollow)
	})
}

func runPluginSourceCheck(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin source check")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := leading(fs, args, 0, "plugin source check [SOURCE]")
	if err != nil {
		return err
	}
	return pluginsCall(ctx, e, "check the sources", "Sources.check", func(t *sval.Types) (any, error) {
		f := map[string]any{}
		if len(pos) > 0 {
			id, err := sourceArg(pos[0])
			if err != nil {
				return nil, err
			}
			f["source"] = id
		}
		return t.MustStruct("CheckUpdates", f), nil
	}, func(n *node.Node, t *sval.Types, res any) error { return startedJob(ctx, e, n, t, res, *noFollow) })
}

func runPluginSourceAccept(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin source accept")
	yes := fs.Bool("yes", false, "accept without asking, after printing the reviews")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := leading(fs, args, 2, "plugin source accept SOURCE COMMIT [--yes]")
	if err != nil {
		return err
	}
	id, err := sourceArg(pos[0])
	if err != nil {
		return err
	}
	// The plugins installed from the source that the commit holds, each
	// reviewed there.
	var from []string
	if err := pluginsCall(ctx, e, "list the plugins", "Plugins.list", nil, func(_ *node.Node, t *sval.Types, res any) error {
		l, _ := res.([]any)
		for _, x := range l {
			if p := plainOf(t, "PluginInfo", x); p["source"] == hex.EncodeToString(id[:]) {
				from = append(from, str(p["id"]))
			}
		}
		return nil
	}); err != nil {
		return err
	}
	var rs []pluginReview
	var accepted []any
	for _, p := range from {
		r, a, err := review(ctx, e, id, pos[1], []string{p})
		if err != nil {
			if strings.Contains(err.Error(), "not found") {
				fmt.Fprintf(e.Stderr, "%s is not in the source at %s; it stays as it is\n", p, short(pos[1]))
				continue
			}
			return err
		}
		rs, accepted = append(rs, r...), append(accepted, a...)
	}
	if err := confirmReviews(e, rs, "accept the commit", *yes); err != nil {
		return err
	}
	return pluginsCall(ctx, e, "accept the commit", "Sources.accept", func(t *sval.Types) (any, error) {
		return t.MustStruct("AcceptUpdate", map[string]any{"source": id, "commit": pos[1], "plugins": accepted}), nil
	}, func(n *node.Node, t *sval.Types, res any) error { return startedJob(ctx, e, n, t, res, *noFollow) })
}

func runPluginSourceTrust(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin source trust")
	pos, err := leading(fs, args, 1, "plugin source trust SOURCE [KEY...]")
	if err != nil {
		return err
	}
	id, err := sourceArg(pos[0])
	if err != nil {
		return err
	}
	for _, k := range pos[1:] {
		if _, err := plugindef.ParseKey(k); err != nil {
			return usagef("%v", err)
		}
	}
	return pluginsCall(ctx, e, "set the keys", "Sources.trust", func(t *sval.Types) (any, error) {
		return t.MustStruct("TrustKeys", map[string]any{"source": id, "keys": anys(pos[1:])}), nil
	}, func(_ *node.Node, t *sval.Types, res any) error {
		keys := strs(anyList(plainOf(t, "PluginSource", res)["keys"]))
		if len(keys) == 0 {
			fmt.Fprintln(e.Stdout, "the source trusts no keys: any plugin someone reviewed installs from it")
			return nil
		}
		fmt.Fprintln(e.Stdout, "the source installs only plugins signed by:")
		for _, k := range keys {
			fmt.Fprintf(e.Stdout, "  %s\n", k)
		}
		return nil
	})
}

func runPluginSourceRemove(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin source remove")
	pos, err := leading(fs, args, 1, "plugin source remove SOURCE")
	if err != nil {
		return err
	}
	id, err := sourceArg(pos[0])
	if err != nil {
		return err
	}
	return pluginsCall(ctx, e, "remove the source", "Sources.remove", func(*sval.Types) (any, error) { return id, nil },
		func(*node.Node, *sval.Types, any) error {
			fmt.Fprintln(e.Stdout, "removed")
			return nil
		})
}

func strs(l []any) []string {
	out := []string{}
	for _, x := range l {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

// str is a plain value as text; "" for none.
func str(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func anyList(v any) []any { l, _ := v.([]any); return l }

// problemOf is the message of a plain value's problem, a Failure or a
// Precondition.
func problemOf(m map[string]any) string {
	p, _ := m["problem"].(map[string]any)
	return str(p["message"])
}

// pluginFeatures are an installed plugin's features, as plugin/feature.
func pluginFeatures(t *sval.Types, v any) []string {
	f, _ := t.Fields("PluginInfo", v)
	out := []string{}
	if d, err := plugindef.DefinitionOf(f["definition"]); err == nil {
		for _, x := range d.Features {
			out = append(out, sval.String(f, "id")+"/"+x.ID)
		}
	}
	return out
}

func runPluginList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin list")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	return pluginsCall(ctx, e, "list the plugins", "Plugins.list", nil, func(_ *node.Node, t *sval.Types, res any) error {
		if *asJSON {
			return printJSON(e.Stdout, plainList(t, "PluginInfo", res))
		}
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "PLUGIN\tVERSION\tSTATE\tCOMMIT\tFEATURES")
		for _, x := range anyList(res) {
			p := plainOf(t, "PluginInfo", x)
			st := str(p["state"])
			if pr := problemOf(p); pr != "" {
				st += ": " + pr
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", p["id"], p["version"], st, short(str(p["commit"])), strings.Join(pluginFeatures(t, x), ", "))
		}
		return tw.Flush()
	})
}

func runPluginInstall(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin install")
	yes := fs.Bool("yes", false, "install without asking, after printing the review")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := leading(fs, args, 2, "plugin install SOURCE PLUGIN... [--yes]")
	if err != nil {
		return err
	}
	id, err := sourceArg(pos[0])
	if err != nil {
		return err
	}
	rs, accepted, err := review(ctx, e, id, "", pos[1:])
	if err != nil {
		return err
	}
	if err := confirmReviews(e, rs, "install", *yes); err != nil {
		return err
	}
	return pluginsCall(ctx, e, "install", "Plugins.install", func(t *sval.Types) (any, error) {
		return t.MustStruct("InstallPlugins", map[string]any{"source": id, "plugins": accepted}), nil
	}, func(n *node.Node, t *sval.Types, res any) error { return startedJob(ctx, e, n, t, res, *noFollow) })
}

func runPluginUninstall(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin uninstall")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := leading(fs, args, 1, "plugin uninstall PLUGIN")
	if err != nil {
		return err
	}
	return pluginsCall(ctx, e, "uninstall "+pos[0], "Plugins.uninstall", func(*sval.Types) (any, error) { return pos[0], nil },
		func(n *node.Node, t *sval.Types, res any) error { return startedJob(ctx, e, n, t, res, *noFollow) })
}

func pluginEnable(on bool) func(ctx context.Context, e *Env, args []string) error {
	name := map[bool]string{true: "enable", false: "disable"}[on]
	return func(ctx context.Context, e *Env, args []string) error {
		fs := flags(e, "plugin "+name)
		pos, err := leading(fs, args, 1, "plugin "+name+" PLUGIN")
		if err != nil {
			return err
		}
		return pluginsCall(ctx, e, name+" "+pos[0], "Plugins.setEnabled", func(t *sval.Types) (any, error) {
			return t.MustStruct("SetEnabled", map[string]any{"plugin": pos[0], "enabled": on}), nil
		}, func(_ *node.Node, t *sval.Types, res any) error {
			p := plainOf(t, "PluginInfo", res)
			fmt.Fprintf(e.Stdout, "%s: %s\n", p["id"], p["state"])
			return nil
		})
	}
}

func runWebhookList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "webhook list")
	if err := parse(fs, args); err != nil {
		return err
	}
	return pluginsCall(ctx, e, "list the webhooks", "Webhooks.list", nil, func(_ *node.Node, t *sval.Types, res any) error {
		l, _ := res.([]any)
		if len(l) == 0 {
			fmt.Fprintln(e.Stdout, "No webhooks: plugins declare them.")
			return nil
		}
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "PLUGIN\tNAME\tPATH\tREADY\tSECRET\tDELIVERIES")
		for _, x := range l {
			f, _ := t.Fields("Webhook", x)
			fmt.Fprintf(tw, "%s\t%s\t%s\t%v\t%v\t%d\n", sval.String(f, "plugin"), sval.String(f, "name"), sval.String(f, "path"),
				f["ready"], f["hasSecret"], len(sval.List(f, "deliveries")))
		}
		return tw.Flush()
	})
}

func runWebhookSecret(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "webhook secret")
	pos, err := leading(fs, args, 2, "webhook secret PLUGIN NAME < SECRET")
	if err != nil {
		return err
	}
	b, err := io.ReadAll(io.LimitReader(e.Stdin, 8192))
	if err != nil {
		return err
	}
	secret := []byte(strings.TrimRight(string(b), "\r\n"))
	if len(secret) == 0 {
		return usagef("give the secret on standard input")
	}
	return pluginsCall(ctx, e, "set the secret", "Webhooks.setSecret", func(t *sval.Types) (any, error) {
		return t.MustStruct("WebhookSecret", map[string]any{"plugin": pos[0], "name": pos[1], "secret": secret}), nil
	}, func(*node.Node, *sval.Types, any) error {
		fmt.Fprintln(e.Stdout, "set")
		return nil
	})
}
