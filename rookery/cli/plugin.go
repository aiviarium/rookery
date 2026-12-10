package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginsfacet"
)

// Plugin sources, and the plugins installed from them:
// rookery.plugins.

const pluginsFacet = "rookery.plugins"

// pluginsPageMax is the most a source's plugins page answers.
const pluginsPageMax = 200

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
			if v := str(s["version"]); v != "" {
				c = v + " " + c
			}
			if l := str(s["latest"]); l != "" {
				if v := str(s["latestVersion"]); v != "" {
					c += " (newer: " + v + " " + short(l) + ")"
				} else {
					c += " (newer: " + short(l) + ")"
				}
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
	releases := fs.Bool("releases", false, "follow the newest published release instead of a ref (git): GitHub's releases of the repository, or --release-url")
	releaseURL := fs.String("release-url", "", "with --releases, a mirror of the release files: URL/latest/latest (or URL/latest) holds the newest tag, URL/TAG/FILE the files")
	var trust multiFlag
	fs.Var(&trust, "trust", "install only plugins signed by this public key, ed25519:<base64>, mldsa65-ed25519:<base64> or mldsa65-ed25519:sha256:<hex> (repeatable)")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := leading(fs, args, 2, "plugin source add folder|git|release LOCATION [--ref REF | --releases [--release-url URL]] [--trust KEY]...")
	if err != nil {
		return err
	}
	kind := pos[0]
	if kind != "folder" && kind != "git" && kind != "release" {
		return usagef("a source is a folder, git or release (a release address whose releases hold %s), not %s", "rookery-plugin.tar.gz", kind)
	}
	return pluginsCall(ctx, e, "add the source", "Sources.add", func(t *sval.Types) (any, error) {
		f := map[string]any{"kind": t.Enum("SourceKind." + kind), "location": pos[1]}
		if *ref != "" {
			f["ref"] = *ref
		}
		if *releases {
			f["releases"] = true
		}
		if *releaseURL != "" {
			f["releaseUrl"] = *releaseURL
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

func runPluginSourceUpload(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin source upload")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := leading(fs, args, 2, "plugin source upload NAME|SOURCE PATH")
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usagef("usage: rookery plugin source upload NAME|SOURCE PATH")
	}
	if abs, err := filepath.Abs(pos[1]); err == nil {
		if err := plugindef.RefuseTypeScript(os.DirFS(abs), filepath.Base(abs)); err != nil {
			return err
		}
	}
	data, err := sourceArchive(pos[1])
	if err != nil {
		return err
	}
	if len(data) > pluginsfacet.MaxUploadArchive {
		return fmt.Errorf("%s is %d bytes, more than the %d a source may be", pos[1], len(data), pluginsfacet.MaxUploadArchive)
	}
	id, idErr := sourceArg(pos[0])
	sum := sha256.Sum256(data)
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, pluginsFacet, false)
	if err != nil {
		return err
	}
	in := map[string]any{"data": value.Token(1), "sha256": hex.EncodeToString(sum[:]), "size": uint64(len(data))}
	if idErr == nil {
		in["source"] = id
	} else {
		in["name"] = pos[0]
	}
	v, err := t.Struct("SourceUpload", in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	cc, err := n.Open(ctx, pluginsFacet, "Sources.upload", v, nil)
	if err != nil {
		return callError("upload the source", err)
	}
	w := cc.Writer(ctx, 1)
	werr := w.WriteAll(data)
	if werr == nil {
		werr = w.Close()
	}
	res, err := cc.Response(ctx)
	if err == nil && werr != nil {
		return callError("upload the source", werr)
	}
	if err != nil {
		return callError("upload the source", err)
	}
	a, err := t.Fields("SourceAdded", res)
	if err != nil {
		return err
	}
	src, _ := a["source"].(value.UUID)
	fmt.Fprintf(e.Stdout, "source %s\n", hex.EncodeToString(src[:]))
	return startedJob(ctx, e, n, t, a["job"], *noFollow)
}

// sourceArchive is what an upload sends: a folder's files as a tar.gz,
// sorted and with no times, or a .tar.gz file as it is.
func sourceArchive(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return os.ReadFile(path)
	}
	files, err := plugindef.ReadFiles(os.DirFS(path), ".")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, name := range names {
		b := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(b); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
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
	pos, err := leading(fs, args, 2, "plugin source accept SOURCE COMMIT|VERSION [--yes]")
	if err != nil {
		return err
	}
	id, err := sourceArg(pos[0])
	if err != nil {
		return err
	}
	// A source that follows releases is accepted by the release's version
	// too: the commit is the one its check found for that version.
	if err := pluginsCall(ctx, e, "list the plugin sources", "Sources.list", nil, func(_ *node.Node, t *sval.Types, res any) error {
		for _, s := range plainList(t, "PluginSource", res) {
			if s["id"] == hex.EncodeToString(id[:]) && str(s["latest"]) != "" && strings.TrimPrefix(pos[1], "v") == str(s["latestVersion"]) {
				pos[1] = str(s["latest"])
			}
		}
		return nil
	}); err != nil {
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

func runPluginSourceSet(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin source set")
	ref := fs.String("ref", "", "follow this branch or tag")
	releases := fs.Bool("releases", false, "follow the newest published release: GitHub's releases of the repository, or --release-url")
	releaseURL := fs.String("release-url", "", "with --releases, a mirror of the release files: URL/latest holds the newest tag, URL/TAG/FILE the files")
	yes := fs.Bool("yes", false, "accept the commit it finds without asking, after printing the reviews")
	pos, err := leading(fs, args, 1, "plugin source set SOURCE --releases [--release-url URL] | --ref REF [--yes]")
	if err != nil {
		return err
	}
	id, err := sourceArg(pos[0])
	if err != nil {
		return err
	}
	if err := pluginsCall(ctx, e, "change the source", "Sources.set", func(t *sval.Types) (any, error) {
		f := map[string]any{"source": id}
		if *ref != "" {
			f["ref"] = *ref
		}
		if *releases {
			f["releases"] = true
		}
		if *releaseURL != "" {
			f["releaseUrl"] = *releaseURL
		}
		return t.MustStruct("SetSource", f), nil
	}, func(n *node.Node, t *sval.Types, res any) error { return startedJob(ctx, e, n, t, res, false) }); err != nil {
		return err
	}
	// The read found the commit to move to, unless the plugins are on it.
	var latest string
	if err := pluginsCall(ctx, e, "list the plugin sources", "Sources.list", nil, func(_ *node.Node, t *sval.Types, res any) error {
		for _, s := range plainList(t, "PluginSource", res) {
			if s["id"] == hex.EncodeToString(id[:]) {
				latest = str(s["latest"])
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if latest == "" {
		fmt.Fprintln(e.Stdout, "its plugins are on the commit it follows now")
		return nil
	}
	accept := []string{pos[0], latest}
	if *yes {
		accept = append(accept, "--yes")
	}
	return runPluginSourceAccept(ctx, e, accept)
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

// installGroups splits install's arguments: SOURCE/PLUGIN pairs, one
// group per source in their first order, or a source followed by plugins.
func installGroups(pos []string) ([][]string, error) {
	if !strings.Contains(pos[0], "/") {
		return [][]string{pos}, nil
	}
	order := []string{}
	bySource := map[string][]string{}
	for _, a := range pos {
		source, plugin, ok := strings.Cut(a, "/")
		if !ok || source == "" || plugin == "" {
			return nil, usagef("%q is not SOURCE/PLUGIN", a)
		}
		if _, seen := bySource[source]; !seen {
			order = append(order, source)
		}
		bySource[source] = append(bySource[source], plugin)
	}
	out := make([][]string, 0, len(order))
	for _, source := range order {
		out = append(out, append([]string{source}, bySource[source]...))
	}
	return out, nil
}

func runPluginInstall(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin install")
	yes := fs.Bool("yes", false, "install without asking, after printing the review")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	pos, err := leading(fs, args, 2, "plugin install SOURCE/PLUGIN... | SOURCE PLUGIN... [--yes]")
	if err != nil {
		return err
	}
	groups, err := installGroups(pos)
	if err != nil {
		return err
	}
	type plan struct {
		id       value.UUID
		accepted []any
	}
	var plans []plan
	var all []pluginReview
	for _, g := range groups {
		id, err := sourceArg(g[0])
		if err != nil {
			return err
		}
		rs, accepted, err := review(ctx, e, id, "", g[1:])
		if err != nil {
			return err
		}
		all = append(all, rs...)
		plans = append(plans, plan{id: id, accepted: accepted})
	}
	if err := confirmReviews(e, all, "install", *yes); err != nil {
		return err
	}
	for _, p := range plans {
		if err := pluginsCall(ctx, e, "install", "Plugins.install", func(t *sval.Types) (any, error) {
			return t.MustStruct("InstallPlugins", map[string]any{"source": p.id, "plugins": p.accepted}), nil
		}, func(n *node.Node, t *sval.Types, res any) error {
			return startedJob(ctx, e, n, t, res, *noFollow)
		}); err != nil {
			return err
		}
	}
	return nil
}

func runPluginSearch(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin search")
	installed := fs.Bool("installed", false, "only the plugins installed from the source")
	available := fs.Bool("available", false, "only the plugins not installed from the source")
	limit := fs.Int("limit", 0, "stop after this many plugins")
	pos, err := leading(fs, args, 1, "plugin search SOURCE [TEXT] [--installed|--available] [--limit N]")
	if err != nil {
		return err
	}
	if *installed && *available {
		return usagef("--installed and --available name opposite filters")
	}
	if *limit < 0 {
		return usagef("--limit is a count of plugins")
	}
	id, err := sourceArg(pos[0])
	if err != nil {
		return err
	}
	text := strings.TrimSpace(strings.Join(pos[1:], " "))
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tVERSION\tLABEL\tINSTALLED")
	cursor := ""
	shown := 0
	for {
		size := pluginsPageMax
		if *limit > 0 {
			if left := *limit - shown; left < size {
				size = left
			}
		}
		if size <= 0 {
			break
		}
		next := ""
		got := 0
		err := pluginsCall(ctx, e, "search the plugins", "Sources.plugins", func(t *sval.Types) (any, error) {
			in := map[string]any{"source": id, "limit": uint64(size)}
			if text != "" {
				in["search"] = text
			}
			if *installed {
				in["installed"] = true
			}
			if *available {
				in["installed"] = false
			}
			if cursor != "" {
				in["cursor"] = cursor
			}
			return t.MustStruct("SourcePluginsQuery", in), nil
		}, func(_ *node.Node, t *sval.Types, res any) error {
			page := plainOf(t, "SourcePluginsPage", res)
			for _, x := range anyList(page["items"]) {
				p, _ := x.(map[string]any)
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p["name"], p["version"], p["label"], p["installed"])
				got++
			}
			next = str(page["next"])
			return nil
		})
		if err != nil {
			return err
		}
		shown += got
		if next == "" || (*limit > 0 && shown >= *limit) {
			break
		}
		cursor = next
	}
	return tw.Flush()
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
