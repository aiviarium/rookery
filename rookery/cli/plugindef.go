package cli

import (
	"bufio"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
)

// A plugin's review: its manifest and what its definition contributes,
// as `rookery plugin check` prints them and install and accept show them
// before they go ahead.

// reviewJSON is a plugin's review as --json prints it.
type reviewJSON struct {
	Plugin      string            `json:"plugin"`
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Description string            `json:"description,omitempty"`
	License     string            `json:"license,omitempty"`
	Permissions []string          `json:"permissions"`
	Requires    map[string]string `json:"requires"`
	Digest      string            `json:"digest,omitempty"`
	Installed   string            `json:"installed,omitempty"`
	Refused     string            `json:"refused,omitempty"`
	Features    []featureJSON     `json:"features"`
	Collections []string          `json:"collections"`
	Webhooks    []string          `json:"webhooks"`
	Migrates    bool              `json:"migrates"`
}

type featureJSON struct {
	ID        string               `json:"id"`
	Label     string               `json:"label"`
	HostTypes []string             `json:"hostTypes"`
	Requires  []string             `json:"requires,omitempty"`
	Packages  []string             `json:"packages,omitempty"`
	Config    []provision.Argument `json:"config"`
	Actions   []string             `json:"actions"`
	Offers    []string             `json:"offers,omitempty"`
}

func reviewOf(m *plugindef.Manifest, d *plugindef.Definition) (reviewJSON, error) {
	r := reviewJSON{Plugin: m.ID, Name: m.Name, Version: m.Version, Description: m.Description, License: m.License,
		Permissions: append([]string{}, m.Permissions...), Requires: map[string]string{}, Features: []featureJSON{},
		Collections: []string{}, Webhooks: []string{}, Migrates: d.Migrates}
	if m.Requires.Rookery != "" {
		r.Requires["rookery"] = m.Requires.Rookery
	}
	for k, v := range m.Requires.Plugins {
		r.Requires[k] = v
	}
	for _, f := range d.Features {
		args, err := provision.Arguments(f.Facet)
		if err != nil {
			return r, fmt.Errorf("feature %s: %w", f.ID, err)
		}
		fj := featureJSON{ID: m.ID + "/" + f.ID, Label: f.Label, HostTypes: f.HostTypes, Requires: f.Requires, Packages: f.Packages,
			Config: args, Actions: []string{}}
		if fj.Config == nil {
			fj.Config = []provision.Argument{}
		}
		for _, a := range f.Actions() {
			fj.Actions = append(fj.Actions, a.Name)
		}
		for _, o := range f.Offers {
			fj.Offers = append(fj.Offers, m.ID+"/"+o.Type)
		}
		r.Features = append(r.Features, fj)
	}
	for _, c := range d.Collections {
		r.Collections = append(r.Collections, c.Name+" ("+c.Scope+")")
	}
	for _, w := range d.Webhooks {
		r.Webhooks = append(r.Webhooks, w.Name+" → "+w.Job)
	}
	return r, nil
}

// reviewIn reads a PluginReview.
func reviewIn(t *sval.Types, v any) (reviewJSON, error) {
	f, err := t.Fields("PluginReview", v)
	if err != nil {
		return reviewJSON{}, err
	}
	d, err := plugindef.DefinitionOf(f["definition"])
	if err != nil {
		return reviewJSON{}, err
	}
	m := &plugindef.Manifest{ID: sval.String(f, "plugin"), Name: sval.String(f, "label"), Version: sval.String(f, "version"),
		Description: sval.String(f, "description"), License: sval.String(f, "license"), Permissions: strs(sval.List(f, "permissions"))}
	r, err := reviewOf(m, d)
	if err != nil {
		return r, err
	}
	if req, ok := f["requires"].(map[any]any); ok {
		for k, v := range req {
			r.Requires[fmt.Sprint(k)] = fmt.Sprint(v)
		}
	} else if req, ok := f["requires"].(map[string]any); ok {
		for k, v := range req {
			r.Requires[k] = fmt.Sprint(v)
		}
	}
	b, _ := f["digest"].([]byte)
	r.Digest, r.Installed, r.Refused = hex.EncodeToString(b), sval.String(f, "installed"), sval.String(f, "refused")
	return r, nil
}

func printReview(w io.Writer, r reviewJSON) {
	head := r.Plugin + " " + r.Version
	if r.Installed != "" {
		head += " (installed: " + r.Installed + ")"
	}
	fmt.Fprintf(w, "%s: %s\n", head, r.Name)
	if r.Description != "" {
		fmt.Fprintf(w, "  %s\n", r.Description)
	}
	if r.License != "" {
		fmt.Fprintf(w, "  license: %s\n", r.License)
	}
	perms := "none"
	if len(r.Permissions) > 0 {
		var ps []string
		for _, p := range r.Permissions {
			ps = append(ps, p+" ("+plugindef.Permissions[p]+")")
		}
		perms = strings.Join(ps, ", ")
	}
	fmt.Fprintf(w, "  permissions: %s\n", perms)
	if len(r.Requires) > 0 {
		keys := make([]string, 0, len(r.Requires))
		for k := range r.Requires {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var rs []string
		for _, k := range keys {
			rs = append(rs, k+" "+r.Requires[k])
		}
		fmt.Fprintf(w, "  requires: %s\n", strings.Join(rs, ", "))
	}
	for _, f := range r.Features {
		fmt.Fprintf(w, "  feature %s: %s, for %s\n", f.ID, f.Label, strings.Join(f.HostTypes, " and "))
		if len(f.Requires) > 0 {
			fmt.Fprintf(w, "    after: %s\n", strings.Join(f.Requires, ", "))
		}
		if len(f.Packages) > 0 {
			fmt.Fprintf(w, "    packages: %s\n", strings.Join(f.Packages, " "))
		}
		for _, a := range f.Config {
			d := ""
			if a.Default != nil {
				d = fmt.Sprintf(" = %v", a.Default)
			} else if a.Required {
				d = " (required)"
			}
			fmt.Fprintf(w, "    config %s: %s%s\n", a.Name, a.Kind, d)
		}
		if len(f.Actions) > 0 {
			fmt.Fprintf(w, "    actions: %s\n", strings.Join(f.Actions, ", "))
		}
		if len(f.Offers) > 0 {
			fmt.Fprintf(w, "    offers: %s\n", strings.Join(f.Offers, ", "))
		}
	}
	if len(r.Collections) > 0 {
		fmt.Fprintf(w, "  collections: %s\n", strings.Join(r.Collections, ", "))
	}
	if len(r.Webhooks) > 0 {
		fmt.Fprintf(w, "  webhooks: %s\n", strings.Join(r.Webhooks, ", "))
	}
	if r.Migrates {
		fmt.Fprintln(w, "  migrates the config of earlier versions")
	}
	if r.Digest != "" {
		fmt.Fprintf(w, "  digest: %s\n", r.Digest)
	}
	if r.Refused != "" {
		fmt.Fprintf(w, "  refused: %s\n", r.Refused)
	}
}

func runPluginCheck(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "plugin check")
	asJSON := fs.Bool("json", false, "print JSON")
	pos, err := leading(fs, args, 1, "plugin check DIR [--json]")
	if err != nil {
		return err
	}
	if e.Wiring.EvaluatePlugin == nil {
		return fmt.Errorf("this build of rookery cannot evaluate plugins")
	}
	m, d, err := e.Wiring.EvaluatePlugin(ctx, pos[0])
	if err != nil {
		return fmt.Errorf("%s: %w", pos[0], err)
	}
	r, err := reviewOf(m, d)
	if err != nil {
		return fmt.Errorf("%s: %w", pos[0], err)
	}
	r.Digest = hex.EncodeToString(plugindef.Digest(m.Raw, d.Encoded))
	if *asJSON {
		return printJSON(e.Stdout, r)
	}
	printReview(e.Stdout, r)
	return nil
}

// review asks the server for the reviews of plugins of a source at a
// commit ("" for its own), with each as AcceptedPlugin.
func review(ctx context.Context, e *Env, source value.UUID, commit string, ids []string) ([]reviewJSON, []any, error) {
	var out []reviewJSON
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
			accepted = append(accepted, t.MustStruct("AcceptedPlugin", map[string]any{"plugin": r.Plugin, "digest": f["digest"]}))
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
func confirmReviews(e *Env, rs []reviewJSON, what string, yes bool) error {
	refused := false
	for _, r := range rs {
		printReview(e.Stdout, r)
		refused = refused || r.Refused != ""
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
