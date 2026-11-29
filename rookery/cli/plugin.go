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

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

type sourceJSON struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Location string   `json:"location"`
	Ref      string   `json:"ref,omitempty"`
	Commit   string   `json:"commit"`
	Latest   string   `json:"latest,omitempty"`
	Plugins  []string `json:"plugins"`
	Problem  string   `json:"problem,omitempty"`
}

func runPluginSourceList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin source list")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	return pluginsCall(ctx, e, "list the plugin sources", "Sources.list", nil, func(_ *node.Node, t *sval.Types, res any) error {
		out := []sourceJSON{}
		l, _ := res.([]any)
		for _, x := range l {
			f, _ := t.Fields("PluginSource", x)
			id, _ := f["id"].(value.UUID)
			s := sourceJSON{ID: hex.EncodeToString(id[:]), Kind: t.EnumName(f["kind"]), Location: sval.String(f, "location"),
				Ref: sval.String(f, "ref"), Commit: sval.String(f, "commit"), Latest: sval.String(f, "latest"), Plugins: []string{}}
			for _, p := range sval.List(f, "plugins") {
				s.Plugins = append(s.Plugins, fmt.Sprint(p))
			}
			if pf, err := t.Fields("Failure", f["problem"]); err == nil {
				s.Problem = sval.String(pf, "message")
			}
			out = append(out, s)
		}
		if *asJSON {
			return printJSON(e.Stdout, out)
		}
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tKIND\tLOCATION\tCOMMIT\tPLUGINS")
		for _, s := range out {
			c := short(s.Commit)
			if s.Latest != "" {
				c += " (newer: " + short(s.Latest) + ")"
			}
			if s.Problem != "" {
				c += " (" + s.Problem + ")"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", s.ID, s.Kind, s.Location, c, strings.Join(s.Plugins, ", "))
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
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := leading(fs, args, 2, "plugin source add folder|git LOCATION [--ref REF]")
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
			if p := pluginOut(t, x); p.Source == hex.EncodeToString(id[:]) {
				from = append(from, p.ID)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	var rs []reviewJSON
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

type pluginJSON struct {
	ID          string   `json:"id"`
	Version     string   `json:"version"`
	Source      string   `json:"source"`
	Commit      string   `json:"commit"`
	State       string   `json:"state"`
	Problem     string   `json:"problem,omitempty"`
	Permissions []string `json:"permissions"`
	Features    []string `json:"features"`
	Facets      []string `json:"facets"`
}

func strs(l []any) []string {
	out := []string{}
	for _, x := range l {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

func pluginOut(t *sval.Types, v any) pluginJSON {
	f, _ := t.Fields("PluginInfo", v)
	src, _ := f["source"].(value.UUID)
	p := pluginJSON{ID: sval.String(f, "id"), Version: sval.String(f, "version"), Source: hex.EncodeToString(src[:]),
		Commit: sval.String(f, "commit"), State: t.EnumName(f["state"]), Permissions: strs(sval.List(f, "permissions")),
		Features: []string{}, Facets: strs(sval.List(f, "facets"))}
	if d, err := plugindef.DefinitionOf(f["definition"]); err == nil {
		for _, x := range d.Features {
			p.Features = append(p.Features, p.ID+"/"+x.ID)
		}
	}
	if pf, err := t.Fields("Failure", f["problem"]); err == nil {
		p.Problem = sval.String(pf, "message")
	}
	return p
}

func runPluginList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin list")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	return pluginsCall(ctx, e, "list the plugins", "Plugins.list", nil, func(_ *node.Node, t *sval.Types, res any) error {
		out := []pluginJSON{}
		l, _ := res.([]any)
		for _, x := range l {
			out = append(out, pluginOut(t, x))
		}
		if *asJSON {
			return printJSON(e.Stdout, out)
		}
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "PLUGIN\tVERSION\tSTATE\tCOMMIT\tFEATURES")
		for _, p := range out {
			st := p.State
			if p.Problem != "" {
				st += ": " + p.Problem
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", p.ID, p.Version, st, short(p.Commit), strings.Join(p.Features, ", "))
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
			p := pluginOut(t, res)
			fmt.Fprintf(e.Stdout, "%s: %s\n", p.ID, p.State)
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
