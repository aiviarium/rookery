//go:build linux

package hostd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
)

// A feature the host's last good apply applied is a facet of the host's
// node, host.<id>.f2.<plugin>.<feature>, implementing rookery.feature@1.
// Its definition is the interface's plus the feature's actions (in service
// Actions) and the types and sigils those actions reach, moved into fixed
// ID ranges from 1000. It holds nothing of the host, so every host that
// applied the same version of a feature publishes the same definition,
// which Sparrow holds once.
//
// An action runs the feature's script, installed by the role at
// provision.ScriptPath, as the account its rookery.account annotation
// names (agent by default, or root; ROOKERY_AGENT and ROOKERY_AGENT_HOME
// name the agent account and its home, whichever account runs), with the action's name as the first
// argument and the input's fields after it, in their order: text as it
// is, a bool as true or false, a number in decimal, a list as its items
// one a line, an absent optional field as "". A line action streams the
// script's output, stdout and stderr, as lines; a terminal action
// (output a byte stream) runs it on a terminal and streams the bytes. A
// result action (rookery.ui.result) answers one JSON document of its
// output type from stdout, up to 1 MiB, and logs stderr. A script that
// exits with anything but 0 fails the call with failed_precondition,
// after its output.

// featureIDBase is the first type, sigil, service and method ID assigned
// to a feature's own declarations in host.<id>.f2.<plugin>.<feature>,
// keeping IDs below it reserved for rookery.feature@1 and core types.
const featureIDBase uint64 = 1000

// FeatureFacet is a feature's facet name on a node.
func FeatureFacet(node, feature string) string {
	return node + ".f2." + strings.ReplaceAll(feature, "/", ".")
}

// ComposeFeature is the definition of a feature's facet, without a name.
// It carries interfaces.Feature plus the feature's Actions and the types
// and sigils reachable from them, leaving Config in the plugin definition.
func ComposeFeature(plugin string, f plugindef.Feature, version string) (*schema.Facet, error) {
	out := conform.Facet(interfaces.Feature, "").Clone()
	out.Name = ""
	out.Version = version
	out.Annotations = schema.Annotations{"rookery.feature": cbor.AppendText(nil, plugin+"/"+f.ID)}
	// Titled as the feature is, which is the same on every host that applied it.
	title := f.Label
	if title == "" {
		title = plugin + "/" + f.ID
	}
	conform.Titled(out, title, "")
	if f.Description != "" {
		out.Annotations[viewsiface.AnnotationDoc] = cbor.AppendText(nil, f.Description)
	}
	if f.Facet == nil {
		return nil, fmt.Errorf("feature %s has no facet", f.ID)
	}
	for _, t := range out.Types {
		if t.ID >= featureIDBase {
			return nil, fmt.Errorf("interfaces.Feature uses reserved type ID %d", t.ID)
		}
	}
	for _, s := range out.Sigils {
		if s.ID >= featureIDBase {
			return nil, fmt.Errorf("interfaces.Feature uses reserved sigil ID %d", s.ID)
		}
	}
	for _, s := range out.Services {
		if s.ID >= featureIDBase {
			return nil, fmt.Errorf("interfaces.Feature uses reserved service ID %d", s.ID)
		}
		for _, m := range s.Methods {
			if m.ID >= featureIDBase {
				return nil, fmt.Errorf("interfaces.Feature uses reserved method ID %d", m.ID)
			}
		}
	}
	src := f.Facet.Clone()
	srcTypes := make(map[uint64]*schema.TypeDef, len(src.Types))
	for i := range src.Types {
		srcTypes[src.Types[i].ID] = &src.Types[i]
	}
	needType := map[uint64]bool{}
	needSigil := map[uint64]bool{}
	var markType func(id uint64)
	var markRef func(r schema.TypeRef)
	markType = func(id uint64) {
		if id <= schema.MaxBuiltinType || needType[id] {
			return
		}
		needType[id] = true
		td := srcTypes[id]
		if td == nil {
			return
		}
		switch td.Kind {
		case schema.KindStruct, schema.KindUnion:
			for i := range td.Fields {
				markRef(td.Fields[i].Type)
			}
		case schema.KindAlias:
			markRef(td.Target)
		case schema.KindEnum:
			for _, v := range td.Values {
				needSigil[v] = true
			}
		}
	}
	markRef = func(r schema.TypeRef) {
		if r.Kind == schema.RefNamed {
			markType(r.ID)
		}
		if r.Elem != nil {
			markRef(*r.Elem)
		}
		if r.Key != nil {
			markRef(*r.Key)
		}
	}
	for _, s := range src.Services {
		for _, m := range s.Methods {
			markRef(m.Input)
			markRef(m.Output)
			for _, e := range m.Errors {
				if e >= 32 {
					needSigil[e] = true
				}
			}
		}
	}
	// Feature-defined types and sigils (128 on) map into fixed ranges
	// starting at featureIDBase; core ones below 128 keep their IDs.
	tid := func(id uint64) uint64 {
		if id < 128 {
			return id
		}
		return featureIDBase + (id - 128)
	}
	sid := func(id uint64) uint64 {
		if id < 128 {
			return id
		}
		return featureIDBase + (id - 128)
	}
	svcid := func(id uint64) uint64 { return featureIDBase + id }
	mid := func(id uint64) uint64 { return featureIDBase + id }
	var ref func(r *schema.TypeRef)
	ref = func(r *schema.TypeRef) {
		if r.Kind == schema.RefNamed && r.ID > schema.MaxBuiltinType {
			r.ID = tid(r.ID)
		}
		if r.Elem != nil {
			ref(r.Elem)
		}
		if r.Key != nil {
			ref(r.Key)
		}
	}
	for _, t := range src.Types {
		if !needType[t.ID] {
			continue
		}
		if t.ID < 128 {
			if out.Type(t.ID) == nil {
				out.Types = append(out.Types, t)
			}
			continue
		}
		t.ID = tid(t.ID)
		for i := range t.Fields {
			ref(&t.Fields[i].Type)
		}
		ref(&t.Target)
		for i := range t.Values {
			t.Values[i] = sid(t.Values[i])
		}
		out.Types = append(out.Types, t)
	}
	for _, s := range src.Sigils {
		if !needSigil[s.ID] {
			continue
		}
		if s.ID < 128 {
			if out.Sigil(s.ID) == nil {
				out.Sigils = append(out.Sigils, s)
			}
			continue
		}
		s.ID = sid(s.ID)
		out.Sigils = append(out.Sigils, s)
	}
	for _, s := range src.Services {
		s.ID = svcid(s.ID)
		for i := range s.Methods {
			m := &s.Methods[i]
			m.ID = mid(m.ID)
			ref(&m.Input)
			ref(&m.Output)
			for j, e := range m.Errors {
				if e >= 128 {
					m.Errors[j] = sid(e)
				}
			}
		}
		out.Services = append(out.Services, s)
	}
	for _, r := range src.Retired {
		switch r.Space {
		case schema.SpaceType:
			if r.ID < 128 {
				return nil, fmt.Errorf("feature %s: retired type ID %d is below 128", f.ID, r.ID)
			}
			r.ID = tid(r.ID)
		case schema.SpaceSigil:
			if r.ID < 128 {
				return nil, fmt.Errorf("feature %s: retired sigil ID %d is below 128", f.ID, r.ID)
			}
			r.ID = sid(r.ID)
		case schema.SpaceService:
			r.ID = svcid(r.ID)
		case schema.SpaceMethod:
			r.ID = mid(r.ID)
		default:
			return nil, fmt.Errorf("feature %s: unknown retired space %d", f.ID, r.Space)
		}
		if r.ID < featureIDBase {
			return nil, fmt.Errorf("feature %s: retired ID %d in space %d is below %d", f.ID, r.ID, r.Space, featureIDBase)
		}
		out.Retired = append(out.Retired, r)
	}
	for k, v := range src.Annotations {
		out.Annotations[k] = v
	}
	c := out.Canonical()
	v := *c
	v.ID, v.Name = 16, "f"
	if err := v.Validate(); err != nil {
		return nil, fmt.Errorf("feature %s: its facet: %w", f.ID, err)
	}
	if err := conform.Implements(c, interfaces.Feature); err != nil {
		return nil, err
	}
	return c, nil
}

// applied is a feature as the record keeps it, decoded.
type applied struct {
	plugin, version string
	f               plugindef.Feature
	config          map[string]any // without secrets
	interfaces      [][]byte       // the plugin's documents, for the service's claims
}

func (a applied) id() string { return a.plugin + "/" + a.f.ID }

// AccountSeen is the last successful result of a feature's account
// action, kept in memory since rookeryd started.
type AccountSeen struct {
	State   string
	Summary string
	At      time.Time
}

// setAccountSeen keeps an account action's status result.
func (d *Daemon) setAccountSeen(feature string, t *sval.Types, v any) {
	f, err := t.Fields("StatusResult", v)
	if err != nil {
		return
	}
	seen := AccountSeen{State: t.EnumName(f["state"]), Summary: sval.String(f, "summary"), At: d.o.Now().UTC().Truncate(time.Millisecond)}
	d.accountMu.Lock()
	d.accountSeen[feature] = seen
	d.accountMu.Unlock()
}

// accountOf answers the last account action's result, when it has run
// since rookeryd started.
func (d *Daemon) accountOf(feature string) (AccountSeen, bool) {
	d.accountMu.Lock()
	defer d.accountMu.Unlock()
	seen, ok := d.accountSeen[feature]
	return seen, ok
}

// appliedFeatures are the features of the record's last good apply.
func (d *Daemon) appliedFeatures() []applied {
	r := d.record()
	var out []applied
	for _, fr := range r.Applied {
		f, err := plugindef.DecodeFeature(fr.Definition)
		if err != nil {
			d.log.Warn("the record holds a feature that does not decode", "plugin", fr.Plugin, "err", err)
			continue
		}
		cfg, err := provision.DecodeConfig(f, fr.Config)
		if err != nil {
			d.log.Warn("the record holds a config that does not decode", "feature", fr.Plugin+"/"+f.ID, "err", err)
			continue
		}
		out = append(out, applied{plugin: fr.Plugin, version: fr.Version, f: f, config: cfg, interfaces: fr.Interfaces})
	}
	return out
}

// publishFeatures makes the node's feature and provisioner facets match
// the last good apply. A nest offers a provisioner type a feature
// declares when rookeryd has its engine and the engine answers its
// check.
func (d *Daemon) publishFeatures(ctx context.Context) {
	d.mu.Lock()
	hub := d.hub
	d.mu.Unlock()
	if hub == nil {
		return
	}
	d.apl.pub.Lock()
	defer d.apl.pub.Unlock()
	d.syncHostFacet(ctx, hub)
	want := map[string]*node.Facet{}
	cur := hub.Schema()
	r := d.record()
	list := d.appliedFeatures()
	defer d.syncServices(list)
	for _, a := range list {
		name := FeatureFacet(d.Node(), a.id())
		f, err := d.featureFacet(name, a)
		if err != nil {
			d.log.Warn("a feature's facet cannot be built", "feature", a.id(), "err", err)
			continue
		}
		want[name] = f
		if r.Type != provision.TypeNest {
			continue
		}
		for _, o := range a.f.Offers {
			typ := a.plugin + "/" + o.Type
			name := ProvisionerFacet(d.Node(), typ)
			p := d.provisioner(typ, a.config)
			if p == nil {
				d.log.Info("a feature offers a provisioner rookeryd has no engine for", "type", typ)
				continue
			}
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			h := p.Check(cctx)
			cancel()
			// Only an engine that can make the type is offered: an Incus
			// without QEMU offers no VMs (incus/vm can name another
			// Incus with ROOKERY_INCUS_VM_SOCKET).
			if h.State != machine.Ready {
				d.log.Warn("a provisioner is not offered: its engine is not ready", "type", typ, "state", h.State, "message", h.Message)
				continue
			}
			pf, err := machine.Facet(name, p, machine.NodeOnly(func() *node.Node {
				d.mu.Lock()
				defer d.mu.Unlock()
				return d.hub
			}))
			if err != nil {
				d.log.Warn("a provisioner cannot be published", "facet", name, "err", err)
				continue
			}
			conform.Titled(&pf.Def, d.hostName()+": "+typ+" provisioner", "")
			want[name] = pf
		}
	}
	for _, name := range d.apl.published {
		if _, keep := want[name]; !keep {
			_ = hub.Remove(ctx, name)
			d.log.Info("a facet is withdrawn", "facet", name)
		}
	}
	had := map[string]bool{}
	for _, n := range d.apl.published {
		had[n] = true
	}
	names := make([]string, 0, len(want))
	for name, f := range want {
		// A provisioner facet stays while its definition does, such as the
		// defaults it reads from the offering feature's config on this host,
		// and is replaced when that changes. A feature's facet is replaced,
		// as its definition may be another version's.
		if had[name] && strings.Contains(name, ".prov.") {
			if id, ok := hub.FacetID(name); ok && cur != nil {
				if prev := cur.Facet(id); prev != nil && sameDefinition(prev, &f.Def) {
					names = append(names, name)
					continue
				}
			}
			_ = hub.Remove(ctx, name)
		}
		// A live major version bump must remove the existing facet first so
		// the node allocates a new local facet ID instead of mutating major
		// in place (sparrow delta forbids major changes on one facet ID).
		if cur != nil {
			if id, ok := hub.FacetID(name); ok {
				if prev := cur.Facet(id); prev != nil && schema.Major(prev.Version) != schema.Major(f.Def.Version) {
					_ = hub.Remove(ctx, name)
				}
			}
		}
		if _, err := hub.Add(ctx, f); err != nil {
			d.log.Warn("a facet cannot be published", "facet", name, "err", err)
			continue
		}
		names = append(names, name)
		if reason, quarantined := hub.Quarantined()[name]; quarantined {
			d.log.Warn("a facet was quarantined by the hub", "facet", name, "reason", reason)
			continue
		}
		if !had[name] {
			d.log.Info("a facet is published", "facet", name)
		}
	}
	sort.Strings(names)
	d.apl.published = names
}

// sameDefinition reports whether two facets are the same document.
func sameDefinition(a, b *schema.Facet) bool {
	ab, aerr := a.Encode()
	bb, berr := b.Encode()
	return aerr == nil && berr == nil && bytes.Equal(ab, bb)
}

// featureFacet builds a feature's facet: state, and each action.
func (d *Daemon) featureFacet(name string, a applied) (*node.Facet, error) {
	def, err := ComposeFeature(a.plugin, a.f, a.version)
	if err != nil {
		return nil, err
	}
	def.Name = name
	t := sval.New(def)
	b := node.NewFacet(name, def.Version)
	svc := b.Service("bind")
	for _, s := range def.Services {
		for _, m := range s.Methods {
			var h session.Handler
			if s.Name == "Feature" && m.Name == "state" {
				h = d.featureState(t, a)
			} else {
				h = d.featureAction(t, a, m)
			}
			svc.RawMethod(s.Name+"."+m.Name, schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit), h, node.MethodID(m.ID))
		}
	}
	nf, err := b.Build()
	if err != nil {
		return nil, err
	}
	nf.Def = *def
	return nf, nil
}

func (d *Daemon) featureState(t *sval.Types, a applied) session.Handler {
	return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
		r := d.record()
		at := time.Time{}
		var rev uint64
		if r.Good != nil {
			at, rev = r.Good.At, r.Good.Revision
		}
		missing := false
		if _, err := os.Stat(d.script(a.id())); err != nil {
			missing = true
		}
		actions := []any{}
		for _, m := range a.f.Actions() {
			if hidden, _ := plugindef.Annotation(m.Annotations, "rookery.ui.hidden"); hidden == true {
				continue
			}
			st := map[string]any{"name": m.Name, "available": !missing}
			if missing {
				st["reason"] = "the feature's script is missing: apply the host again"
			}
			actions = append(actions, t.MustStruct("ActionState", st))
		}
		out := map[string]any{"plugin": a.plugin, "feature": a.f.ID, "version": a.version,
			"config": sval.ValuesOut(t, a.config), "units": anys(a.f.Units),
			"applied": t.MustStruct("FeatureApply", map[string]any{"revision": rev, "at": at}), "actions": actions}
		if seen, ok := d.accountOf(a.id()); ok {
			out["account"] = t.MustStruct("AccountSeen", map[string]any{"state": seen.State, "summary": seen.Summary, "at": seen.At})
		}
		return t.Struct("FeatureState", out)
	})
}

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// scripts is where the role installs the features' scripts.
func (d *Daemon) script(feature string) string {
	if d.o.Scripts != "" {
		return filepath.Join(d.o.Scripts, strings.ReplaceAll(feature, "/", "-"))
	}
	return provision.ScriptPath(feature)
}

// actionArgs are an action's arguments: its name, then the input's
// fields in their order.
func actionArgs(def *schema.Facet, m schema.Method, in any) ([]string, error) {
	args := []string{m.Name}
	if m.Input.Kind != schema.RefNamed || m.Input.ID == schema.TypeUnit {
		return args, nil
	}
	td := def.Type(m.Input.ID)
	if td == nil || td.Kind != schema.KindStruct {
		return args, nil
	}
	s, _ := in.(value.Struct)
	fields := append([]schema.Field(nil), td.Fields...)
	sort.Slice(fields, func(i, j int) bool { return fields[i].Tag < fields[j].Tag })
	for _, f := range fields {
		if f.Removed() {
			continue
		}
		args = append(args, argText(s[f.Tag]))
	}
	return args, nil
}

func argText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = argText(e)
		}
		return strings.Join(parts, "\n")
	}
	return fmt.Sprint(v)
}

func (d *Daemon) featureAction(t *sval.Types, a applied, m schema.Method) session.Handler {
	def := t.Facet()
	account := "agent"
	if v, _ := plugindef.Annotation(m.Annotations, "rookery.account"); v == "root" {
		account = "root"
	}
	terminal := m.Output.Kind == schema.RefByteStream
	result := plugindef.AnnotationText(m.Annotations, "rookery.ui.result")
	return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
		in, err := call.Input()
		if err != nil {
			return nil, err
		}
		args, err := actionArgs(def, m, in)
		if err != nil {
			return nil, err
		}
		script := d.script(a.id())
		if _, err := os.Stat(script); err != nil {
			return nil, d.precondition("feature.no_script", a.id()+" has no script on this host", "apply the host's profile again")
		}
		acct, err := d.resolve(account)
		if err != nil {
			return nil, d.wire(err)
		}
		env := map[string]string{"ROOKERY_FEATURE": a.id(), "ROOKERY_AGENT": d.record().agent()}
		// A root action reaches the agent's files by this, as the agent's own actions do by HOME.
		if ag, err := d.resolve("agent"); err == nil {
			env["ROOKERY_AGENT"], env["ROOKERY_AGENT_HOME"] = ag.Name, ag.Home
		}
		if tmp, done, err := d.runTmp(acct); err != nil {
			// Only the account's own /tmp is left to the script: it is how the action runs on a host
			// whose state folder is not writable, and the next run tries again.
			d.log.Warn("an action's temporary folder cannot be made", "feature", a.id(), "err", err)
		} else if tmp != "" {
			defer done()
			env["TMPDIR"] = tmp
		}
		cmd, err := d.command(acct, account, append([]string{script}, args...), "", env)
		if err != nil {
			return nil, d.wire(err)
		}
		d.log.Info("a feature's action runs", "feature", a.id(), "action", m.Name)
		var code int
		var out *resultBuffer
		switch {
		case terminal:
			code, err = runTerminal(ctx, cmd, call.Writer(ctx, 0))
		case result != "":
			out = &resultBuffer{max: maxActionResult}
			errs := &lineWriter{line: func(s string) {
				d.log.Info("a feature's action writes", "feature", a.id(), "action", m.Name, "line", s)
			}}
			cmd.Stdout, cmd.Stderr = out, errs
			code, err = runAction(ctx, cmd)
			errs.Flush()
		default:
			lines := &lineWriter{line: func(s string) { _ = call.Send(ctx, s) }}
			code, err = runLines(ctx, cmd, lines)
			lines.Flush()
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, &session.Error{Code: status.Internal, Message: a.id() + " " + m.Name + ": " + err.Error()}
		}
		if code != 0 {
			return nil, d.precondition("feature.action_failed", fmt.Sprintf("%s %s exited with %d", a.id(), m.Name, code), "")
		}
		if result != "" {
			if out.overflow {
				return nil, d.precondition("feature.result_too_large", fmt.Sprintf("%s %s printed more than %d bytes", a.id(), m.Name, maxActionResult), "")
			}
			v, err := decodeResult(def, m.Output, out.Bytes())
			if err != nil {
				return nil, d.precondition("feature.bad_result", fmt.Sprintf("%s %s printed %q: %v", a.id(), m.Name, firstBytes(out.Bytes(), 200), err), "print one JSON document of the result's shape")
			}
			if plugindef.AnnotationText(m.Annotations, "rookery.role") == "account" {
				d.setAccountSeen(a.id(), t, v)
			}
			return v, nil
		}
		return nil, nil
	})
}

// RunTmp is where an action's temporary files go: a folder of rookery's own, so
// that a script never fills the agent's home or, over quota, fails for want of room.
const RunTmp = "/var/lib/rookery/tmp"

// runTmp makes a folder for one run of an action, owned by the account it runs
// as, under RunTmp (root's, 0711), and answers what removes it. In single mode,
// and without Options.RunTmp, it makes none.
func (d *Daemon) runTmp(acct *Account) (string, func(), error) {
	base := d.o.RunTmp
	if base == "" {
		if d.layout.Single {
			return "", nil, nil
		}
		base = RunTmp
	}
	if err := os.MkdirAll(base, 0o711); err != nil {
		return "", nil, err
	}
	if err := os.Chmod(base, 0o711); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(base, "run-")
	if err != nil {
		return "", nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	if os.Getuid() == 0 {
		if acct.UID > math.MaxInt32 || acct.GID > math.MaxInt32 {
			_ = os.RemoveAll(dir)
			return "", nil, fmt.Errorf("%w: account %d:%d is out of range", errInvalid, acct.UID, acct.GID)
		}
		if err := os.Chown(dir, int(acct.UID), int(acct.GID)); err != nil {
			_ = os.RemoveAll(dir)
			return "", nil, err
		}
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

// runLines runs a program with its output to w, killing it when ctx ends.
func runLines(ctx context.Context, cmd *exec.Cmd, w io.Writer) (int, error) {
	cmd.Stdout, cmd.Stderr = w, w
	cmd.SysProcAttr.Setpgid = true
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	return wait(ctx, cmd)
}

// maxActionResult is the most a result action may print: one JSON
// document of a state, a table or a link.
const maxActionResult = 1 << 20

// resultBuffer keeps a result action's standard output up to max bytes
// and reads the rest to its end, so the script never blocks on a full pipe.
type resultBuffer struct {
	b        bytes.Buffer
	max      int
	overflow bool
}

func (w *resultBuffer) Write(p []byte) (int, error) {
	if room := w.max - w.b.Len(); len(p) > room {
		w.overflow = true
		if room > 0 {
			_, _ = w.b.Write(p[:room])
		}
		return len(p), nil
	}
	return w.b.Write(p)
}

func (w *resultBuffer) Bytes() []byte { return w.b.Bytes() }

// runAction runs a program whose standard output and error the caller set.
func runAction(ctx context.Context, cmd *exec.Cmd) (int, error) {
	cmd.SysProcAttr.Setpgid = true
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	return wait(ctx, cmd)
}

// decodeResult reads a result action's output as one JSON document of the
// method's type.
func decodeResult(f *schema.Facet, out schema.TypeRef, b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var plain any
	if err := dec.Decode(&plain); err != nil {
		return nil, err
	}
	var extra any
	switch err := dec.Decode(&extra); {
	case errors.Is(err, io.EOF):
	case err == nil:
		return nil, errors.New("more than one JSON document")
	default:
		return nil, err
	}
	return sval.FromPlain(f, out, jsonNumbers(plain))
}

// jsonNumbers turns a JSON decoder's numbers into the Go ones the value
// conversion takes.
func jsonNumbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		if f, err := x.Float64(); err == nil {
			return f
		}
		return string(x)
	case []any:
		for i := range x {
			x[i] = jsonNumbers(x[i])
		}
		return x
	case map[string]any:
		for k := range x {
			x[k] = jsonNumbers(x[k])
		}
		return x
	}
	return v
}

func firstBytes(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return string(b)
}

// runTerminal runs a program on a terminal and copies what it writes to
// w, which it closes.
func runTerminal(ctx context.Context, cmd *exec.Cmd, w io.WriteCloser) (int, error) {
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	attr := cmd.SysProcAttr
	ptmx, err := pty.StartWithAttrs(cmd, &pty.Winsize{Rows: defaultRows, Cols: defaultCols}, attr)
	if err != nil {
		return 0, err
	}
	copied := make(chan struct{})
	go func() {
		_, _ = io.Copy(w, ptmx)
		close(copied)
	}()
	code, err := wait(ctx, cmd)
	select {
	case <-copied:
	case <-time.After(2 * time.Second):
	}
	ptmx.Close()
	_ = w.Close()
	return code, err
}

// wait waits for a program, killing its process group when ctx ends.
func wait(ctx context.Context, cmd *exec.Cmd) (int, error) {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		case <-done:
		}
	}()
	err := cmd.Wait()
	close(done)
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ctx.Err() != nil {
			return -1, ctx.Err()
		}
		return ee.ExitCode(), nil
	}
	return 0, err
}
