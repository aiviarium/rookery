package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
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
	local := localFlag(fs)
	check := fs.Bool("check", false, "only report what would change")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	var tags listFlag
	fs.Var(&tags, "tag", "only the tasks with this tag (repeatable)")
	name, err := hostArg(fs, args, "apply")
	if err != nil {
		return err
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, "rookery.hosts", *local || e.local)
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
	local := localFlag(fs)
	var hostNames, types listFlag
	fs.Var(&hostNames, "host", "only this host (repeatable); none: every host that is applied")
	fs.Var(&types, "type", "only hosts of this type, nest or workstation (repeatable)")
	batch := fs.Uint("batch", 1, "how many hosts at a time, up to 4")
	stop := fs.Bool("stop-on-failure", false, "stop at the first batch with a host that fails")
	noFollow := fs.Bool("no-follow", false, "print the job and return without following it")
	if err := parse(fs, args); err != nil {
		return err
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, "rookery.hosts", *local || e.local)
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
		if x != "nest" && x != "workstation" && x != "managed" {
			return usagef("--type is managed, nest or workstation, not %s", x)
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
	_, err := followJobResult(ctx, e, n, id)
	return err
}

// followJobResult is followJob, answering what the job gave when it
// succeeded, as plain values.
func followJobResult(ctx context.Context, e *Env, n *node.Node, id value.UUID) (any, error) {
	var after uint64
	return followJobAfter(ctx, e, n, id, &after)
}

// errCut is the error of following a job whose stream ended before the job
// did: the server stopped, as one does to restart. The job may go on.
type errCut struct{ error }

func (e errCut) Unwrap() error { return e.error }

// followJobAfter follows the job's log after the item *after, which it
// moves past every item it prints, so that following again prints only what
// is new. A stream that ends before the job does is an errCut.
func followJobAfter(ctx context.Context, e *Env, n *node.Node, id value.UUID, after *uint64) (any, error) {
	jt, err := facetTypes(n, "rookery.jobs", false)
	if err != nil {
		// A server that is coming back does not publish it yet.
		return nil, errCut{err}
	}
	ctx, cancel := context.WithTimeout(ctx, FollowTimeout)
	defer cancel()
	watch := map[string]any{"id": id, "log": true}
	if *after > 0 {
		watch["after"] = *after
	}
	cc, err := n.Open(ctx, "rookery.jobs", "Jobs.watch", jt.MustStruct("WatchJob", watch), nil)
	if err != nil {
		return nil, errCut{callError("follow the job", err)}
	}
	var last map[string]any
	for {
		v, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errCut{callError("follow the job", err)}
		}
		kind, x := jt.Variant("JobEvent", v)
		switch kind {
		case "log":
			li, _ := jt.Fields("LogItem", x)
			if seq, ok := li["seq"].(uint64); ok {
				*after = max(*after, seq)
			}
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
		return nil, errCut{fmt.Errorf("the job's stream ended without its state")}
	}
	switch st := jt.EnumName(last["state"]); st {
	case "succeeded":
		fmt.Fprintln(e.Stderr, "succeeded")
		if r, ok := last["result"]; ok && r != nil {
			return sval.ValueIn(jt, r)
		}
		return nil, nil
	case "failed", "cancelled":
		msg := st
		if fv, ok := last["failure"]; ok && fv != nil {
			if f, err := jt.Fields("Failure", fv); err == nil {
				msg = st + ": " + sval.String(f, "message")
			}
		}
		return nil, errors.New(msg)
	default:
		return nil, errCut{fmt.Errorf("the job is %s", st)}
	}
}

func runJobWatch(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "job watch")
	local := localFlag(fs)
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
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	var id value.UUID
	copy(id[:], b)
	return followJob(ctx, e, n, id)
}

// ---- profiles

// getProfile is a host's profile by field names, as --json prints it.
func getProfile(ctx context.Context, n *node.Node, pt *sval.Types, name string, id value.UUID) (map[string]any, error) {
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := n.Call(cctx, "rookery.profiles", "Profiles.get", id)
	if err != nil {
		return nil, callError("read the profile of "+name, err)
	}
	return plainOf(pt, "Profile", res), nil
}

func runProfileShow(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "profile show")
	local := localFlag(fs)
	asJSON := fs.Bool("json", false, "print JSON")
	revision := fs.Uint64("revision", 0, "the profile as it was at this revision, instead of the current one")
	name, err := hostArg(fs, args, "profile show")
	if err != nil {
		return err
	}
	atRevision := false
	fs.Visit(func(f *flag.Flag) {
		atRevision = atRevision || f.Name == "revision"
	})
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, "rookery.hosts", *local || e.local)
	if err != nil {
		return err
	}
	pt, err := facetTypes(n, "rookery.profiles", *local || e.local)
	if err != nil {
		return err
	}
	id, _, err := hostByName(ctx, n, t, name)
	if err != nil {
		return err
	}
	var p map[string]any
	if atRevision {
		cctx, cancel := context.WithTimeout(ctx, CallTimeout)
		res, err := n.Call(cctx, "rookery.profiles", "Profiles.getRevision", pt.MustStruct("ProfileAt", map[string]any{"host": id, "revision": *revision}))
		cancel()
		if err != nil {
			return callError(fmt.Sprintf("read revision %d of the profile of %s", *revision, name), err)
		}
		p = plainOf(pt, "Profile", res)
	} else if p, err = getProfile(ctx, n, pt, name, id); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, p)
	}
	rev, _ := p["revision"].(uint64)
	fmt.Fprintf(e.Stdout, "%s: a %s at revision %d", name, p["type"], rev)
	if rev > 0 {
		at, _ := p["updatedAt"].(time.Time)
		fmt.Fprintf(e.Stdout, ", by %s at %s", p["updatedBy"], at.Local().Format("2006-01-02 15:04"))
	}
	fmt.Fprintln(e.Stdout)
	for _, x := range anyList(p["features"]) {
		f, _ := x.(map[string]any)
		cfg, _ := f["config"].(map[string]any)
		fmt.Fprintf(e.Stdout, "  feature %s%s%s\n", f["feature"], kv(cfg), setSecrets(f["secrets"]))
	}
	if st, _ := p["settings"].(map[string]any); len(st) > 0 {
		fmt.Fprintf(e.Stdout, "  settings%s\n", kv(st))
	}
	return nil
}

// runProfileHistory lists the revisions of a host's profile, newest first.
func runProfileHistory(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "profile history")
	local := localFlag(fs)
	limit := fs.Uint("limit", 0, "at most this many revisions (100 by default)")
	asJSON := fs.Bool("json", false, "print JSON")
	name, err := hostArg(fs, args, "profile history")
	if err != nil {
		return err
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, "rookery.hosts", *local || e.local)
	if err != nil {
		return err
	}
	pt, err := facetTypes(n, "rookery.profiles", *local || e.local)
	if err != nil {
		return err
	}
	id, _, err := hostByName(ctx, n, t, name)
	if err != nil {
		return err
	}
	q := map[string]any{"host": id}
	if *limit > 0 {
		q["limit"] = uint64(*limit)
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, "rookery.profiles", "Profiles.history", pt.MustStruct("HistoryRequest", q))
	cancel()
	if err != nil {
		return callError("read the revisions of "+name+"'s profile", err)
	}
	revs := plainList(pt, "ProfileRevision", res)
	if *asJSON {
		return printJSON(e.Stdout, revs)
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "REVISION\tAT\tBY")
	for _, r := range revs {
		fmt.Fprintf(tw, "%v\t%s\t%v\n", r["revision"], timeOf(r["at"]).Local().Format(time.RFC3339), r["by"])
	}
	return tw.Flush()
}

// runProfileRestore stores a new revision made from an earlier one.
func runProfileRestore(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "profile restore")
	local := localFlag(fs)
	pos, err := words(fs, args, 2, "profile restore HOST REVISION")
	if err != nil {
		return err
	}
	if len(pos) > 2 {
		return usagef("usage: rookery profile restore HOST REVISION")
	}
	name := pos[0]
	rev, err := strconv.ParseUint(pos[1], 10, 64)
	if err != nil {
		return usagef("a revision is a number, not %s", pos[1])
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, "rookery.hosts", *local || e.local)
	if err != nil {
		return err
	}
	pt, err := facetTypes(n, "rookery.profiles", *local || e.local)
	if err != nil {
		return err
	}
	id, _, err := hostByName(ctx, n, t, name)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, "rookery.profiles", "Profiles.restore", pt.MustStruct("ProfileAt", map[string]any{"host": id, "revision": rev}))
	cancel()
	if err != nil {
		if session.Code(err) == status.NotFound {
			return fmt.Errorf("%s's profile has no revision %d; `rookery profile history %s` lists them", name, rev, name)
		}
		return callError("restore the profile of "+name, err)
	}
	p := plainOf(pt, "Profile", res)
	fmt.Fprintf(e.Stdout, "restored revision %d as revision %v; apply it with: rookery apply %s\n", rev, p["revision"], name)
	return nil
}

// setSecrets shows which secret fields have a value, never the value.
func setSecrets(v any) string {
	var b strings.Builder
	for _, x := range anyList(v) {
		fmt.Fprintf(&b, " %v=(set)", x)
	}
	return b.String()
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

// catalogue is what a profile can hold: each feature's facet document,
// whose struct Config its config is, and the role's, whose struct
// Settings the settings are.
type catalogue struct {
	features map[string]*schema.Facet
	// secrets are the names each feature declares.
	secrets map[string]map[string]bool
	role    *schema.Facet
	plain   []map[string]any
}

func readCatalogue(ctx context.Context, n *node.Node, pt *sval.Types) (*catalogue, error) {
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	res, err := n.Call(cctx, "rookery.profiles", "Profiles.catalogue", nil)
	cancel()
	if err != nil {
		return nil, callError("read the catalogue", err)
	}
	c, err := pt.Fields("Catalogue", res)
	if err != nil {
		return nil, err
	}
	out := &catalogue{features: map[string]*schema.Facet{}, secrets: map[string]map[string]bool{}}
	b, _ := c["role"].([]byte)
	if out.role, err = schema.DecodeFacet(b); err != nil {
		return nil, fmt.Errorf("the catalogue's role settings: %w", err)
	}
	for _, x := range sval.List(c, "features") {
		f, _ := pt.Fields("FeatureInfo", x)
		b, _ := f["facet"].([]byte)
		ff, err := schema.DecodeFacet(b)
		if err != nil {
			return nil, fmt.Errorf("the catalogue's %s: %w", sval.String(f, "feature"), err)
		}
		id := sval.String(f, "feature")
		out.features[id] = ff
		out.secrets[id] = map[string]bool{}
		for _, s := range sval.List(f, "secrets") {
			sm, err := pt.Fields("FeatureSecretInfo", s)
			if err != nil {
				return nil, err
			}
			out.secrets[id][sval.String(sm, "name")] = true
		}
		out.plain = append(out.plain, plainOf(pt, "FeatureInfo", x))
	}
	return out, nil
}

// structOf is the struct name of a facet document, or nil.
func structOf(f *schema.Facet, name string) *schema.TypeDef {
	td := sval.TypeOf(f, name)
	if td == nil || td.Kind != schema.KindStruct {
		return nil
	}
	return td
}

// parseFeature reads plugin/feature[:name=value,...] as a FeatureUse by
// field names, its config read against the feature's Config. A comma
// that is not followed by name= belongs to the value before it (a list).
func parseFeature(c *catalogue, s string) (map[string]any, error) {
	id, rest, _ := strings.Cut(s, ":")
	if !strings.Contains(id, "/") {
		return nil, usagef("a feature is plugin/feature, such as docker/engine, not %s", id)
	}
	f, ok := c.features[id]
	if !ok {
		return nil, usagef("there is no feature %s; `rookery profile features` lists them", id)
	}
	cfg := map[string]any{}
	if rest != "" {
		var ws []string
		for _, p := range strings.Split(rest, ",") {
			if k, _, ok := strings.Cut(p, "="); (!ok || strings.ContainsAny(k, "[\"")) && len(ws) > 0 {
				ws[len(ws)-1] += "," + p
				continue
			}
			ws = append(ws, p)
		}
		st := structOf(f, "Config")
		if st == nil {
			return nil, fmt.Errorf("%s's facet has no struct Config", id)
		}
		secret := c.secrets[id]
		for _, w := range ws {
			if k, _, _ := strings.Cut(w, "="); secret[k] {
				return nil, usagef("%s is a secret, which is never on the command line; use --secret %s:%s and give it on standard input or at the prompt", k, id, k)
			}
		}
		m, err := parseFields(f, st, ws)
		if err != nil {
			return nil, err
		}
		cfg = m
	}
	return map[string]any{"feature": id, "config": cfg}, nil
}

func runProfileSet(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "profile set")
	local := localFlag(fs)
	typ := fs.String("type", "", "managed, nest or workstation (default: as it is)")
	keep := fs.Bool("keep", false, "keep the features and settings the profile has, and add these")
	var features, settings listFlag
	fs.Var(&features, "feature", "a plugin feature, plugin/feature[:name=value,...] (repeatable, in the order they apply)")
	fs.Var(&settings, "setting", "a setting of the role, name=value (repeatable)")
	var secrets, clears listFlag
	fs.Var(&secrets, "secret", "set a declared secret, plugin/feature:name; its value is read from standard input (a line each) or asked for (repeatable)")
	fs.Var(&clears, "clear-secret", "forget a declared secret, plugin/feature:name (repeatable)")
	asJSON := fs.Bool("json", false, "print the profile stored as JSON")
	name, err := hostArg(fs, args, "profile set")
	if err != nil {
		return err
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, "rookery.hosts", *local || e.local)
	if err != nil {
		return err
	}
	pt, err := facetTypes(n, "rookery.profiles", *local || e.local)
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
	nextType := str(cur["type"])
	if *typ != "" {
		nextType = *typ
	}
	var nextFeatures []map[string]any
	nextSettings := map[string]any{}
	if *keep {
		for _, x := range anyList(cur["features"]) {
			if f, ok := x.(map[string]any); ok {
				nextFeatures = append(nextFeatures, f)
			}
		}
		if st, ok := cur["settings"].(map[string]any); ok {
			for k, v := range st {
				nextSettings[k] = v
			}
		}
	}
	c, err := readCatalogue(ctx, n, pt)
	if err != nil {
		return err
	}
	for _, f := range features {
		u, err := parseFeature(c, f)
		if err != nil {
			return err
		}
		nextFeatures = append(nextFeatures, u)
	}
	if len(settings) > 0 {
		st := structOf(c.role, "Settings")
		if st == nil {
			return fmt.Errorf("the catalogue's role has no struct Settings")
		}
		m, err := parseFields(c.role, st, settings)
		if err != nil {
			return err
		}
		for k, v := range m {
			nextSettings[k] = v
		}
	}
	switch nextType {
	case "managed", "nest", "workstation":
	default:
		return usagef("--type is managed, nest or workstation, not %s", nextType)
	}
	// A secret not named here is kept as the profile has it; the profile
	// read never carried a value to send back.
	var setRefs, clearRefs []secretRef
	for _, s := range secrets {
		r, err := parseSecretRef(s)
		if err != nil {
			return err
		}
		setRefs = append(setRefs, r)
	}
	for _, s := range clears {
		r, err := parseSecretRef(s)
		if err != nil {
			return err
		}
		clearRefs = append(clearRefs, r)
	}
	for _, r := range append(append([]secretRef(nil), setRefs...), clearRefs...) {
		if err := checkSecretRef(c, r); err != nil {
			return err
		}
		listed := false
		for _, u := range nextFeatures {
			listed = listed || u["feature"] == r.feature
		}
		if !listed {
			return usagef("%s is not among the features of the profile; add it with --feature (or --keep)", r.feature)
		}
	}
	values, err := readSecrets(e, setRefs)
	if err != nil {
		return err
	}
	fl := []any{}
	for _, u := range nextFeatures {
		cfg, _ := u["config"].(map[string]any)
		fl = append(fl, pt.MustStruct("FeatureUse", map[string]any{"feature": u["feature"], "config": sval.ValuesOut(pt, cfg)}))
	}
	draft := pt.MustStruct("ProfileDraft", map[string]any{"type": pt.Enum("HostType." + nextType), "features": fl,
		"settings": sval.ValuesOut(pt, nextSettings)})
	base, _ := cur["revision"].(uint64)
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	_, err = n.Call(cctx, "rookery.profiles", "Profiles.put", pt.MustStruct("PutProfile", map[string]any{"host": id, "base": base, "profile": draft}))
	cancel()
	if err != nil {
		if session.Code(err) == status.Aborted {
			return fmt.Errorf("%s's profile changed meanwhile; run the command again", name)
		}
		return callError("store the profile of "+name, err)
	}
	ref := func(r secretRef) any {
		return pt.MustStruct("SecretRef", map[string]any{"host": id, "feature": r.feature, "name": r.field})
	}
	for j, r := range setRefs {
		cctx, cancel := context.WithTimeout(ctx, CallTimeout)
		_, err = n.Call(cctx, "rookery.profiles", "Profiles.setSecret", pt.MustStruct("SetSecret", map[string]any{"ref": ref(r), "value": values[j]}))
		cancel()
		if err != nil {
			return callError("set the secret "+r.feature+":"+r.field, err)
		}
	}
	for _, r := range clearRefs {
		cctx, cancel := context.WithTimeout(ctx, CallTimeout)
		_, err = n.Call(cctx, "rookery.profiles", "Profiles.clearSecret", ref(r))
		cancel()
		if err != nil {
			return callError("clear the secret "+r.feature+":"+r.field, err)
		}
	}
	stored, err := getProfile(ctx, n, pt, name, id)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, stored)
	}
	fmt.Fprintf(e.Stdout, "%s's profile is at revision %v; `rookery apply %s` applies it\n", name, stored["revision"], name)
	return nil
}

func runProfileFeatures(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "profile features")
	local := localFlag(fs)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	pt, err := facetTypes(n, "rookery.profiles", *local || e.local)
	if err != nil {
		return err
	}
	c, err := readCatalogue(ctx, n, pt)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, c.plain)
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "FEATURE\tFOR\tCONFIG\tOFFERS")
	for _, f := range c.plain {
		id := str(f["feature"])
		var fields []string
		if st := structOf(c.features[id], "Config"); st != nil {
			for _, fd := range st.Fields {
				if !fd.Removed() {
					fields = append(fields, fd.Name)
				}
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", id, strings.Join(strs(anyList(f["types"])), ","), orDash(strings.Join(fields, ",")),
			orDash(strings.Join(strs(anyList(f["offers"])), ",")))
	}
	return tw.Flush()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
