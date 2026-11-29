package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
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

	"github.com/aiviarium/rookery/interfaces/conform/sval"
)

// Applying, roll-outs and profiles.

// listFlag is a repeatable string flag.
type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(s string) error { *l = append(*l, s); return nil }

// hostByName finds a host's id and record.
func hostByName(ctx context.Context, n *node.Node, t *sval.Types, name string) (value.UUID, map[string]any, error) {
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := n.Call(cctx, "rookery.hosts", "Hosts.getByName", name)
	if err != nil {
		if session.Code(err) == status.NotFound {
			return value.UUID{}, nil, fmt.Errorf("there is no host %s; `rookery host list` lists them", name)
		}
		return value.UUID{}, nil, callError("find the host", err)
	}
	f, err := t.Fields("HostInfo", res)
	if err != nil {
		return value.UUID{}, nil, err
	}
	id, _ := f["id"].(value.UUID)
	return id, f, nil
}

func runApply(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "apply")
	check := fs.Bool("check", false, "only report what would change")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	var tags listFlag
	fs.Var(&tags, "tag", "only the tasks with this tag (repeatable)")
	name, err := hostArg(fs, args, "apply")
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
	id, _, err := hostByName(ctx, n, t, name)
	if err != nil {
		return err
	}
	ts := []any{}
	for _, x := range tags {
		ts = append(ts, x)
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, "rookery.hosts", "Actions.apply", t.MustStruct("ApplyRequest", map[string]any{"host": id, "check": *check, "tags": ts}))
	cancel()
	if err != nil {
		return callError("apply "+name, err)
	}
	return startedJob(ctx, e, n, t, res, *noFollow)
}

func runRollout(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "rollout")
	var hostNames, types listFlag
	fs.Var(&hostNames, "host", "only this host (repeatable); none: every host that is applied")
	fs.Var(&types, "type", "only hosts of this type, node or workstation (repeatable)")
	batch := fs.Uint("batch", 1, "how many hosts at a time, up to 4")
	stop := fs.Bool("stop-on-failure", false, "stop at the first batch with a host that fails")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	if err := parse(fs, args); err != nil {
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
	ids := []any{}
	for _, h := range hostNames {
		id, _, err := hostByName(ctx, n, t, h)
		if err != nil {
			return err
		}
		ids = append(ids, id)
	}
	tl := []any{}
	for _, x := range types {
		if x != "node" && x != "workstation" && x != "managed" {
			return usagef("--type is node or workstation, not %s", x)
		}
		tl = append(tl, t.Enum("HostType."+x))
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, "rookery.hosts", "Actions.rollout", t.MustStruct("RolloutRequest", map[string]any{"hosts": ids, "types": tl,
		"batch": uint64(*batch), "stopOnFailure": *stop}))
	cancel()
	if err != nil {
		return callError("roll out", err)
	}
	return startedJob(ctx, e, n, t, res, *noFollow)
}

func startedJob(ctx context.Context, e *Env, n *node.Node, t *sval.Types, res any, noFollow bool) error {
	ref, err := t.Fields("JobRef", res)
	if err != nil {
		return err
	}
	id, _ := ref["id"].(value.UUID)
	if noFollow {
		fmt.Fprintf(e.Stdout, "job %s (%s)\n", hex.EncodeToString(id[:]), sval.String(ref, "kind"))
		return nil
	}
	fmt.Fprintf(e.Stderr, "job %s (%s)\n", hex.EncodeToString(id[:]), sval.String(ref, "kind"))
	return followJob(ctx, e, n, id)
}

// FollowTimeout bounds following a job from the command line.
const FollowTimeout = 2 * time.Hour

// followJob prints a job's log as it comes and fails when the job does.
func followJob(ctx context.Context, e *Env, n *node.Node, id value.UUID) error {
	jt, err := facetTypes(n, "rookery.jobs", false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, FollowTimeout)
	defer cancel()
	cc, err := n.Open(ctx, "rookery.jobs", "Jobs.watch", jt.MustStruct("WatchJob", map[string]any{"id": id, "log": true}), nil)
	if err != nil {
		return callError("follow the job", err)
	}
	var last map[string]any
	for {
		v, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return callError("follow the job", err)
		}
		kind, x := jt.Variant("JobEvent", v)
		switch kind {
		case "log":
			li, _ := jt.Fields("LogItem", x)
			level := jt.EnumName(li["level"])
			prefix := ""
			if level == "warn" || level == "error" {
				prefix = level + ": "
			}
			fmt.Fprintf(e.Stdout, "%s %s%s\n", timeOf(li["at"]).Local().Format("15:04:05"), prefix, sval.String(li, "text"))
		case "state":
			last, _ = jt.Fields("Job", x)
		}
	}
	if last == nil {
		return fmt.Errorf("the job's stream ended without its state")
	}
	switch st := jt.EnumName(last["state"]); st {
	case "succeeded":
		fmt.Fprintln(e.Stderr, "succeeded")
		return nil
	case "failed", "cancelled":
		msg := st
		if fv, ok := last["failure"]; ok && fv != nil {
			if f, err := jt.Fields("Failure", fv); err == nil {
				msg = st + ": " + sval.String(f, "message")
			}
		}
		return errors.New(msg)
	default:
		return fmt.Errorf("the job is %s", st)
	}
}

func runJobWatch(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "job watch")
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return usagef("give the job: rookery job watch ID")
	}
	if err := parse(fs, args[1:]); err != nil {
		return err
	}
	b, err := hex.DecodeString(strings.ReplaceAll(args[0], "-", ""))
	if err != nil || len(b) != 16 {
		return usagef("a job's id is 32 hex digits")
	}
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	var id value.UUID
	copy(id[:], b)
	return followJob(ctx, e, n, id)
}

// ---- profiles

type profileJSON struct {
	Host      string           `json:"host"`
	Revision  uint64           `json:"revision"`
	Type      string           `json:"type"`
	Features  []featureUseJSON `json:"features"`
	Settings  map[string]any   `json:"settings"`
	UpdatedAt time.Time        `json:"updatedAt"`
	UpdatedBy string           `json:"updatedBy"`
}

type featureUseJSON struct {
	Feature   string         `json:"feature"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

func getProfile(ctx context.Context, n *node.Node, pt *sval.Types, name string, id value.UUID) (profileJSON, error) {
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := n.Call(cctx, "rookery.profiles", "Profiles.get", id)
	if err != nil {
		return profileJSON{}, callError("read the profile of "+name, err)
	}
	p, err := pt.Fields("Profile", res)
	if err != nil {
		return profileJSON{}, err
	}
	out := profileJSON{Host: name, Revision: sval.Uint(p, "revision"), Type: pt.EnumName(p["type"]), Features: []featureUseJSON{},
		UpdatedAt: timeOf(p["updatedAt"]), UpdatedBy: sval.String(p, "updatedBy")}
	out.Settings, _ = sval.ValuesIn(pt, p["settings"])
	for _, u := range sval.List(p, "features") {
		fu, _ := pt.Fields("FeatureUse", u)
		args, _ := sval.ValuesIn(pt, fu["arguments"])
		if len(args) == 0 {
			args = nil
		}
		out.Features = append(out.Features, featureUseJSON{Feature: sval.String(fu, "feature"), Arguments: args})
	}
	return out, nil
}

func runProfileShow(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "profile show")
	asJSON := fs.Bool("json", false, "print JSON")
	name, err := hostArg(fs, args, "profile show")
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
	pt, err := facetTypes(n, "rookery.profiles", false)
	if err != nil {
		return err
	}
	id, _, err := hostByName(ctx, n, t, name)
	if err != nil {
		return err
	}
	p, err := getProfile(ctx, n, pt, name, id)
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(e.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(p)
	}
	fmt.Fprintf(e.Stdout, "%s: a %s at revision %d", name, p.Type, p.Revision)
	if p.Revision > 0 {
		fmt.Fprintf(e.Stdout, ", by %s at %s", p.UpdatedBy, p.UpdatedAt.Local().Format("2006-01-02 15:04"))
	}
	fmt.Fprintln(e.Stdout)
	for _, f := range p.Features {
		fmt.Fprintf(e.Stdout, "  feature %s%s\n", f.Feature, kv(f.Arguments))
	}
	if len(p.Settings) > 0 {
		fmt.Fprintf(e.Stdout, "  settings%s\n", kv(p.Settings))
	}
	return nil
}

func kv(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	var b strings.Builder
	for _, k := range ks {
		v, _ := json.Marshal(m[k])
		fmt.Fprintf(&b, " %s=%s", k, v)
	}
	return b.String()
}

// argumentStruct makes a struct type of a catalogue's Argument list, so
// a feature's and a setting's values are read by parseKV like any other.
func argumentStruct(pt *sval.Types, name string, args []any) (*schema.Facet, *schema.TypeDef) {
	td := schema.TypeDef{ID: 128, Name: name, Kind: schema.KindStruct}
	for i, a := range args {
		af, _ := pt.Fields("Argument", a)
		t := schema.Named(schema.TypeString)
		switch pt.EnumName(af["kind"]) {
		case "number":
			t = schema.Named(schema.TypeInt)
		case "boolean":
			t = schema.Named(schema.TypeBool)
		case "list":
			t = schema.List(schema.Named(schema.TypeString))
		}
		td.Fields = append(td.Fields, schema.Field{Tag: uint64(i + 1), Name: sval.String(af, "name"), Type: t, Flags: schema.FieldOptional})
	}
	f := &schema.Facet{Name: name, Types: []schema.TypeDef{td}}
	return f, &f.Types[0]
}

// parseFeature reads plugin/feature[:name=value,...] against the
// feature's arguments in the catalogue. A comma that is not followed by
// name= belongs to the value before it (a list).
func parseFeature(pt *sval.Types, features map[string][]any, s string) (featureUseJSON, error) {
	id, rest, _ := strings.Cut(s, ":")
	u := featureUseJSON{Feature: id, Arguments: map[string]any{}}
	if !strings.Contains(id, "/") {
		return u, usagef("a feature is plugin/feature, such as docker/engine, not %s", id)
	}
	args, ok := features[id]
	if !ok {
		return u, usagef("there is no feature %s; `rookery profile features` lists them", id)
	}
	if rest == "" {
		return u, nil
	}
	var ws []string
	for _, p := range strings.Split(rest, ",") {
		if k, _, ok := strings.Cut(p, "="); (!ok || strings.ContainsAny(k, "[\"")) && len(ws) > 0 {
			ws[len(ws)-1] += "," + p
			continue
		}
		ws = append(ws, p)
	}
	f, st := argumentStruct(pt, id, args)
	m, err := parseKVPlain(f, st, ws)
	if err != nil {
		return u, err
	}
	u.Arguments = m
	return u, nil
}

// catalogueArguments reads the catalogue's settings and each feature's
// arguments.
func catalogueArguments(ctx context.Context, n *node.Node, pt *sval.Types) ([]any, map[string][]any, error) {
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, "rookery.profiles", "Profiles.catalogue", nil)
	cancel()
	if err != nil {
		return nil, nil, callError("read the catalogue", err)
	}
	c, err := pt.Fields("Catalogue", res)
	if err != nil {
		return nil, nil, err
	}
	features := map[string][]any{}
	for _, x := range sval.List(c, "features") {
		f, _ := pt.Fields("FeatureInfo", x)
		features[sval.String(f, "feature")] = sval.List(f, "arguments")
	}
	return sval.List(c, "settings"), features, nil
}

func runProfileSet(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "profile set")
	typ := fs.String("type", "", "managed, node or workstation (default: as it is)")
	keep := fs.Bool("keep", false, "keep the features and settings the profile has, and add these")
	var features, settings listFlag
	fs.Var(&features, "feature", "a plugin feature, plugin/feature[:name=value,...] (repeatable, in the order they apply)")
	fs.Var(&settings, "setting", "a setting of the role, name=value (repeatable)")
	asJSON := fs.Bool("json", false, "print the profile stored as JSON")
	name, err := hostArg(fs, args, "profile set")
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
	pt, err := facetTypes(n, "rookery.profiles", false)
	if err != nil {
		return err
	}
	id, _, err := hostByName(ctx, n, t, name)
	if err != nil {
		return err
	}
	cur, err := getProfile(ctx, n, pt, name, id)
	if err != nil {
		return err
	}
	next := profileJSON{Type: cur.Type, Features: []featureUseJSON{}, Settings: map[string]any{}}
	if *typ != "" {
		next.Type = *typ
	}
	if *keep {
		next.Features = append(next.Features, cur.Features...)
		for k, v := range cur.Settings {
			next.Settings[k] = v
		}
	}
	settingArgs, featureArgs, err := catalogueArguments(ctx, n, pt)
	if err != nil {
		return err
	}
	for _, f := range features {
		u, err := parseFeature(pt, featureArgs, f)
		if err != nil {
			return err
		}
		next.Features = append(next.Features, u)
	}
	if len(settings) > 0 {
		f, st := argumentStruct(pt, "settings", settingArgs)
		m, err := parseKVPlain(f, st, settings)
		if err != nil {
			return err
		}
		for k, v := range m {
			next.Settings[k] = v
		}
	}
	switch next.Type {
	case "managed", "node", "workstation":
	default:
		return usagef("--type is managed, node or workstation, not %s", next.Type)
	}
	fl := []any{}
	for _, u := range next.Features {
		fl = append(fl, pt.MustStruct("FeatureUse", map[string]any{"feature": u.Feature, "arguments": sval.ValuesOut(pt, u.Arguments)}))
	}
	draft := pt.MustStruct("ProfileDraft", map[string]any{"type": pt.Enum("HostType." + next.Type), "features": fl,
		"settings": sval.ValuesOut(pt, next.Settings)})
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	_, err = n.Call(cctx, "rookery.profiles", "Profiles.put", pt.MustStruct("PutProfile", map[string]any{"host": id, "base": cur.Revision, "profile": draft}))
	cancel()
	if err != nil {
		if session.Code(err) == status.Aborted {
			return fmt.Errorf("%s's profile changed meanwhile; run the command again", name)
		}
		return callError("store the profile of "+name, err)
	}
	stored, err := getProfile(ctx, n, pt, name, id)
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(e.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(stored)
	}
	fmt.Fprintf(e.Stdout, "%s's profile is at revision %d; `rookery apply %s` applies it\n", name, stored.Revision, name)
	return nil
}

func runProfileFeatures(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "profile features")
	if err := parse(fs, args); err != nil {
		return err
	}
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	pt, err := facetTypes(n, "rookery.profiles", false)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, "rookery.profiles", "Profiles.catalogue", nil)
	cancel()
	if err != nil {
		return callError("read the catalogue", err)
	}
	c, err := pt.Fields("Catalogue", res)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "FEATURE\tFOR\tARGUMENTS\tOFFERS")
	for _, x := range sval.List(c, "features") {
		f, _ := pt.Fields("FeatureInfo", x)
		var types, argNames, offers []string
		for _, ty := range sval.List(f, "types") {
			types = append(types, pt.EnumName(ty))
		}
		for _, a := range sval.List(f, "arguments") {
			af, _ := pt.Fields("Argument", a)
			argNames = append(argNames, sval.String(af, "name"))
		}
		for _, o := range sval.List(f, "offers") {
			offers = append(offers, fmt.Sprint(o))
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", sval.String(f, "feature"), strings.Join(types, ","), orDash(strings.Join(argNames, ",")), orDash(strings.Join(offers, ",")))
	}
	return tw.Flush()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
