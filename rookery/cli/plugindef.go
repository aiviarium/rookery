package cli

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
)

// A plugin's review: its manifest and what its definition contributes,
// as `rookery plugin check` prints them and install and accept show them
// before they go ahead.

// pluginReview is a plugin's review: rookery.plugins PluginReview by
// field names, as --json prints it, and its definition.
type pluginReview struct {
	v   map[string]any
	def *plugindef.Definition
}

func (r pluginReview) MarshalJSON() ([]byte, error) { return json.Marshal(r.v) }

// reviewOf is the review of a plugin evaluated here, with its files, as
// the server would show it.
func reviewOf(ev *plugindef.Evaluation, files map[string][]byte) (pluginReview, error) {
	m, d := ev.Manifest, ev.Definition
	t := sval.New(conform.Facet(interfaces.Plugins, pluginsFacet))
	def, err := d.Value()
	if err != nil {
		return pluginReview{}, err
	}
	req := map[string]any{}
	if m.Requires.Rookery != "" {
		req["rookery"] = m.Requires.Rookery
	}
	for k, v := range m.Requires.Plugins {
		req[k] = v
	}
	in := map[string]any{"plugin": m.ID, "label": m.Name, "version": m.Version, "permissions": anys(m.Permissions), "requires": req,
		"definition": def, "digest": plugindef.Digest(m.Raw, d.Encoded, files)}
	if len(m.Requires.Capabilities) > 0 {
		in["capabilities"] = anys(m.Requires.Capabilities)
	}
	if signer, err := plugindef.Signer(files, in["digest"].([]byte)); err == nil {
		in["signer"] = signer
	} else if !errors.Is(err, plugindef.ErrUnsigned) {
		in["refused"] = err.Error()
	}
	for k, v := range map[string]string{"description": m.Description, "license": m.License} {
		if v != "" {
			in[k] = v
		}
	}
	if len(ev.Warnings) > 0 {
		in["warnings"] = anys(ev.Warnings)
	}
	var steps []string
	for _, s := range ev.Steps {
		steps = append(steps, s.Words())
	}
	if len(steps) > 0 {
		in["migrations"] = anys(steps)
	}
	v, err := t.Struct("PluginReview", in)
	if err != nil {
		return pluginReview{}, err
	}
	return reviewIn(t, v)
}

// reviewIn reads a PluginReview.
func reviewIn(t *sval.Types, v any) (pluginReview, error) {
	f, err := t.Fields("PluginReview", v)
	if err != nil {
		return pluginReview{}, err
	}
	d, err := plugindef.DefinitionOf(f["definition"])
	if err != nil {
		return pluginReview{}, err
	}
	r := pluginReview{v: plainOf(t, "PluginReview", v), def: d}
	b, _ := f["digest"].([]byte)
	r.v["digest"] = hex.EncodeToString(b)
	return r, nil
}

// typeText says what a config field takes, for people.
func typeText(t schema.TypeRef) string {
	switch t.Kind {
	case schema.RefOptional:
		return typeText(*t.Elem)
	case schema.RefList:
		return "list of " + typeText(*t.Elem)
	case schema.RefNamed:
		switch t.ID {
		case schema.TypeBool:
			return "boolean"
		case schema.TypeString:
			return "text"
		case schema.TypeInt, schema.TypeUint, schema.TypeFloat32, schema.TypeFloat64:
			return "number"
		}
	}
	return "value"
}

func printReview(w io.Writer, r pluginReview) {
	v := r.v
	id := str(v["plugin"])
	head := id + " " + str(v["version"])
	if x := str(v["installed"]); x != "" {
		head += " (installed: " + x + ")"
	}
	fmt.Fprintf(w, "%s: %s\n", head, v["label"])
	if x := str(v["description"]); x != "" {
		fmt.Fprintf(w, "  %s\n", x)
	}
	if x := str(v["license"]); x != "" {
		fmt.Fprintf(w, "  license: %s\n", x)
	}
	perms := "none"
	if ps := strs(anyList(v["permissions"])); len(ps) > 0 {
		for i, p := range ps {
			ps[i] = p + " (" + plugindef.Permissions[p] + ")"
		}
		perms = strings.Join(ps, ", ")
	}
	fmt.Fprintf(w, "  permissions: %s\n", perms)
	if req, _ := v["requires"].(map[string]any); len(req) > 0 {
		keys := make([]string, 0, len(req))
		for k := range req {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var rs []string
		for _, k := range keys {
			rs = append(rs, k+" "+str(req[k]))
		}
		fmt.Fprintf(w, "  requires: %s\n", strings.Join(rs, ", "))
	}
	if caps := strs(anyList(v["capabilities"])); len(caps) > 0 {
		fmt.Fprintf(w, "  capabilities: %s\n", strings.Join(caps, ", "))
	}
	for _, f := range r.def.Features {
		fmt.Fprintf(w, "  feature %s/%s: %s, for %s\n", id, f.ID, f.Label, strings.Join(f.HostTypes, " and "))
		if len(f.Requires) > 0 {
			fmt.Fprintf(w, "    after: %s\n", strings.Join(f.Requires, ", "))
		}
		if len(f.Packages) > 0 {
			fmt.Fprintf(w, "    packages: %s\n", strings.Join(f.Packages, " "))
		}
		if cfg := plugindef.ConfigType(f.Facet); cfg != nil {
			for _, fd := range cfg.Fields {
				if fd.Removed() {
					continue
				}
				d := ""
				if x, ok := plugindef.Annotation(fd.Annotations, "rookery.ui.default"); ok {
					d = fmt.Sprintf(" = %v", x)
				} else if !fd.Optional() && fd.Type.Kind != schema.RefOptional {
					d = " (required)"
				}
				fmt.Fprintf(w, "    config %s: %s%s\n", fd.Name, typeText(fd.Type), d)
			}
		}
		var actions []string
		for _, a := range f.Actions() {
			actions = append(actions, a.Name)
		}
		if len(actions) > 0 {
			fmt.Fprintf(w, "    actions: %s\n", strings.Join(actions, ", "))
		}
		var offers []string
		for _, o := range f.Offers {
			offers = append(offers, id+"/"+o.Type)
		}
		if len(offers) > 0 {
			fmt.Fprintf(w, "    offers: %s\n", strings.Join(offers, ", "))
		}
	}
	if r.def.Migrates {
		fmt.Fprintln(w, "  migrates the config of earlier versions")
	}
	for _, x := range strs(anyList(v["migrations"])) {
		fmt.Fprintf(w, "  migration: %s\n", x)
	}
	for _, x := range strs(anyList(v["warnings"])) {
		fmt.Fprintf(w, "  warning: %s\n", x)
	}
	if x := str(v["digest"]); x != "" {
		fmt.Fprintf(w, "  digest: %s\n", x)
	}
	if x := str(v["signer"]); x != "" {
		fmt.Fprintf(w, "  signed by: %s\n", x)
	} else {
		fmt.Fprintln(w, "  not signed")
	}
	if x := str(v["refused"]); x != "" {
		fmt.Fprintf(w, "  refused: %s\n", x)
	}
}

func runPluginCheck(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin check")
	asJSON := fs.Bool("json", false, "print JSON")
	pos, err := leading(fs, args, 1, "plugin check DIR [--json]")
	if err != nil {
		return err
	}
	r, _, err := checkPlugin(ctx, e, pos[0])
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, r)
	}
	printReview(e.Stdout, r)
	return nil
}

// checkPlugin evaluates the plugin in dir here and reviews it, with its
// files.
func checkPlugin(ctx context.Context, e *Env, dir string) (pluginReview, map[string][]byte, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return pluginReview{}, nil, err
	}
	if err := plugindef.RefuseTypeScript(os.DirFS(abs), filepath.Base(abs)); err != nil {
		return pluginReview{}, nil, err
	}
	evaluate := e.Wiring.EvaluatePlugin
	if evaluate == nil {
		evaluate = plugindef.ReadDir
	}
	// The files are read before the definition is evaluated, as the
	// server reads them from its snapshot.
	files, err := plugindef.ReadFiles(os.DirFS(dir), ".")
	if err != nil {
		return pluginReview{}, nil, err
	}
	ev, err := evaluate(ctx, abs)
	if err != nil {
		return pluginReview{}, nil, fmt.Errorf("%s: %w", dir, err)
	}
	if why := ev.Definition.PlatformPartsProblem(); why != "" {
		return pluginReview{}, nil, fmt.Errorf("%s: %s", dir, why)
	}
	r, err := reviewOf(ev, files)
	if err != nil {
		return pluginReview{}, nil, fmt.Errorf("%s: %w", dir, err)
	}
	return r, files, nil
}

func runPluginKeyNew(_ context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin key new")
	typ := fs.String("type", plugindef.Hybrid, "the key type: "+plugindef.Hybrid+" (post-quantum and classical) or "+plugindef.Ed25519)
	pos, err := leading(fs, args, 1, "plugin key new FILE [--type TYPE]")
	if err != nil {
		return err
	}
	priv, pub, err := plugindef.NewKey(*typ)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(pos[0], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(priv); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Fprintln(e.Stdout, pub)
	return nil
}

func runPluginSign(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin sign")
	keyFile := fs.String("key", "", "the signing key, made by rookery plugin key new")
	pos, err := leading(fs, args, 1, "plugin sign DIR --key FILE")
	if err != nil {
		return err
	}
	if *keyFile == "" {
		return usagef("usage: rookery plugin sign DIR --key FILE")
	}
	b, err := os.ReadFile(*keyFile)
	if err != nil {
		return err
	}
	key, err := plugindef.ParsePrivateKey(b)
	if err != nil {
		return fmt.Errorf("%s: %w", *keyFile, err)
	}
	r, _, err := checkPlugin(ctx, e, pos[0])
	if err != nil {
		return err
	}
	digest, err := hex.DecodeString(str(r.v["digest"]))
	if err != nil {
		return err
	}
	sig, err := plugindef.Sign(key, digest)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(pos[0], plugindef.SignatureFile), sig, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "%s %s: digest %s signed by %s\n", r.v["plugin"], r.v["version"], r.v["digest"], signerID(strings.Fields(string(sig))[0]))
	return nil
}

// review asks the server for the reviews of plugins of a source at a
// commit ("" for its own), with each as AcceptedPlugin.
func review(ctx context.Context, e *Env, source value.UUID, commit string, ids []string) ([]pluginReview, []any, error) {
	var out []pluginReview
	var accepted []any
	err := pluginsCall(ctx, e, "review", "Plugins.review", func(t *sval.Types) (any, error) {
		in := map[string]any{"source": source, "plugins": anys(ids)}
		if commit != "" {
			in["commit"] = commit
		}
		return t.MustStruct("ReviewPlugins", in), nil
	}, func(_ *node.Node, t *sval.Types, res any) error {
		l, _ := res.([]any)
		for _, x := range l {
			r, err := reviewIn(t, x)
			if err != nil {
				return err
			}
			out = append(out, r)
			f, _ := t.Fields("PluginReview", x)
			accepted = append(accepted, t.MustStruct("AcceptedPlugin", map[string]any{"plugin": f["plugin"], "digest": f["digest"]}))
		}
		return nil
	})
	return out, accepted, err
}

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// confirmReviews prints reviews and asks whether to go ahead, unless yes.
func confirmReviews(e *Env, rs []pluginReview, what string, yes bool) error {
	refused := false
	for _, r := range rs {
		printReview(e.Stdout, r)
		refused = refused || str(r.v["refused"]) != ""
	}
	if refused {
		return fmt.Errorf("refused: %s cannot go ahead, as the review says", what)
	}
	if yes {
		return nil
	}
	if e.Stdin == nil {
		return usagef("%s needs --yes when there is no terminal to ask on", what)
	}
	fmt.Fprintf(e.Stdout, "%s? [y/N] ", strings.ToUpper(what[:1])+what[1:])
	line, _ := bufio.NewReader(e.Stdin).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		return fmt.Errorf("not confirmed; nothing was changed")
	}
	return nil
}

func runPluginReview(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin review")
	commit := fs.String("commit", "", "review at this commit, which check found, instead of the source's")
	asJSON := fs.Bool("json", false, "print JSON")
	pos, err := leading(fs, args, 2, "plugin review SOURCE PLUGIN... [--commit C] [--json]")
	if err != nil {
		return err
	}
	id, err := sourceArg(pos[0])
	if err != nil {
		return err
	}
	rs, _, err := review(ctx, e, id, *commit, pos[1:])
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, rs)
	}
	for _, r := range rs {
		printReview(e.Stdout, r)
	}
	return nil
}

// signerID is a public key as a review names it: a hybrid key's short form.
func signerID(key string) string {
	if id, err := plugindef.KeyID(key); err == nil {
		return id
	}
	return key
}
