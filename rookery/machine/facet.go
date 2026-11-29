package machine

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/provision"
)

// Authorize decides whether a call may use the facet; nil lets every
// caller the hub lets through.
type Authorize func(ctx context.Context, call *session.ServerCall) error

// Facet publishes a provisioner as a facet implementing
// rookery.provisioner@1.
func Facet(name string, p Provisioner, auth Authorize) (*node.Facet, error) {
	f := &facet{p: p, t: sval.New(conform.Facet(interfaces.Provisioner, name)), auth: auth}
	hs := map[string]session.Handler{
		"Provisioner.describe":  f.h(f.describe),
		"Provisioner.check":     f.h(f.check),
		"Provisioner.plan":      f.h(f.plan),
		"Provisioner.create":    f.h(f.create),
		"Provisioner.destroy":   f.h(f.destroy),
		"Provisioner.setPower":  f.h(f.setPower),
		"Provisioner.status":    f.h(f.status),
		"Provisioner.endpoints": f.h(f.endpoints),
		"Provisioner.list":      f.h(f.list),
		"Provisioner.logs":      f.h(f.logs),
		"Provisioner.exec":      f.h(f.exec),
		"Provisioner.bootstrap": f.h(f.bootstrap),
	}
	return conform.Bind(interfaces.Provisioner, name, hs)
}

type facet struct {
	p    Provisioner
	t    *sval.Types
	auth Authorize
}

func (f *facet) h(fn func(ctx context.Context, call *session.ServerCall, in any) (any, error)) session.Handler {
	return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
		if f.auth != nil {
			if err := f.auth(ctx, call); err != nil {
				return nil, err
			}
		}
		in, err := call.Input()
		if err != nil {
			return nil, err
		}
		out, err := fn(ctx, call, in)
		return out, f.wire(err)
	})
}

// wire turns a provisioner's error into a core code with its detail.
func (f *facet) wire(err error) error {
	if err == nil {
		return nil
	}
	var se *session.Error
	if errors.As(err, &se) {
		return err
	}
	var me *Error
	if errors.As(err, &me) {
		switch me.Code {
		case 3:
			if len(me.Problems) > 0 {
				return f.t.Invalid(me.Problems[0].Path, me.Message)
			}
			return f.t.Invalid(nil, me.Message)
		case 5:
			return f.t.Error(status.NotFound, me.Message, "missing", "Missing", map[string]any{"kind": "resource", "id": me.Message})
		case 9, 14, 15:
			fields := map[string]any{"reason": me.Reason, "message": me.Message}
			if fields["reason"] == "" {
				fields["reason"] = "provisioner.failed"
			}
			if me.Fix != "" {
				fields["fix"] = me.Fix
			}
			return f.t.Error(status.Code(me.Code), me.Message, "precondition", "Precondition", fields)
		}
		return &session.Error{Code: status.Code(me.Code), Message: me.Message}
	}
	if errors.Is(err, ErrUnsupported) {
		return &session.Error{Code: status.Unimplemented, Message: err.Error()}
	}
	if errors.Is(err, context.Canceled) {
		return &session.Error{Code: status.Cancelled, Message: "cancelled"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &session.Error{Code: status.DeadlineExceeded, Message: err.Error()}
	}
	return &session.Error{Code: status.Internal, Message: err.Error()}
}

func (f *facet) describe(ctx context.Context, call *session.ServerCall, _ any) (any, error) {
	return DescriptionOut(f.t, f.p.Describe())
}

// ArgumentOut is an Argument of a facet that defines it.
func ArgumentOut(t *sval.Types, a provision.Argument) value.Struct {
	kind := a.Kind
	if kind == "" {
		kind = "text"
	}
	m := map[string]any{"name": a.Name, "label": a.Label, "kind": t.Enum("ArgumentKind." + kind), "required": a.Required}
	if m["label"] == "" {
		m["label"] = a.Name
	}
	if a.Description != "" {
		m["description"] = a.Description
	}
	if a.Default != nil {
		m["default"] = sval.ValueOut(t, a.Default)
	}
	if len(a.Choices) > 0 {
		cs := make([]any, len(a.Choices))
		for i, c := range a.Choices {
			cs[i] = sval.ValueOut(t, c)
		}
		m["choices"] = cs
	}
	return t.MustStruct("Argument", m)
}

func argsOut(t *sval.Types, as []provision.Argument) []any {
	out := make([]any, 0, len(as))
	for _, a := range as {
		out = append(out, ArgumentOut(t, a))
	}
	return out
}

// DescriptionOut is a Description as the ProvisionerDescription of a
// facet that defines it (rookery.provisioner or rookery.provisioners).
func DescriptionOut(t *sval.Types, d Description) (value.Struct, error) {
	kinds := []any{}
	for _, k := range d.Kinds {
		caps := []any{}
		for _, c := range k.Capabilities {
			caps = append(caps, t.Enum("Capability."+c))
		}
		km := map[string]any{"kind": k.Kind, "label": k.Label, "arguments": argsOut(t, k.Arguments), "capabilities": caps, "actions": []any{}}
		if k.Description != "" {
			km["description"] = k.Description
		}
		if k.Spec != nil {
			sm := map[string]any{"format": k.Spec.Format, "label": k.Spec.Label}
			if k.Spec.Example != "" {
				sm["example"] = k.Spec.Example
			}
			km["spec"] = t.MustStruct("SpecInfo", sm)
		}
		kinds = append(kinds, t.MustStruct("KindInfo", km))
	}
	secrets := []any{}
	for _, s := range d.Secrets {
		sm := map[string]any{"name": s.Name, "label": s.Label, "required": s.Required}
		if s.Description != "" {
			sm["description"] = s.Description
		}
		secrets = append(secrets, t.MustStruct("SecretDecl", sm))
	}
	m := map[string]any{"type": d.Type, "label": d.Label, "settings": argsOut(t, d.Settings), "secrets": secrets, "kinds": kinds,
		"actions": []any{}, "collections": []any{}}
	if d.Description != "" {
		m["description"] = d.Description
	}
	if d.Version != "" {
		m["version"] = d.Version
	}
	return t.Struct("ProvisionerDescription", m)
}

// DescriptionIn reads a ProvisionerDescription.
func DescriptionIn(t *sval.Types, v any) (Description, error) {
	m, err := t.Fields("ProvisionerDescription", v)
	if err != nil {
		return Description{}, err
	}
	d := Description{Type: sval.String(m, "type"), Label: sval.String(m, "label"), Description: sval.String(m, "description"), Version: sval.String(m, "version")}
	if d.Settings, err = argsIn(t, sval.List(m, "settings")); err != nil {
		return d, err
	}
	for _, s := range sval.List(m, "secrets") {
		sm, err := t.Fields("SecretDecl", s)
		if err != nil {
			return d, err
		}
		req, _ := sm["required"].(bool)
		d.Secrets = append(d.Secrets, SecretDecl{Name: sval.String(sm, "name"), Label: sval.String(sm, "label"), Description: sval.String(sm, "description"), Required: req})
	}
	for _, kv := range sval.List(m, "kinds") {
		km, err := t.Fields("KindInfo", kv)
		if err != nil {
			return d, err
		}
		k := Kind{Kind: sval.String(km, "kind"), Label: sval.String(km, "label"), Description: sval.String(km, "description")}
		if k.Arguments, err = argsIn(t, sval.List(km, "arguments")); err != nil {
			return d, err
		}
		for _, c := range sval.List(km, "capabilities") {
			if n := t.EnumName(c); n != "" {
				k.Capabilities = append(k.Capabilities, n)
			}
		}
		if sv, ok := km["spec"]; ok && sv != nil {
			if sm, err := t.Fields("SpecInfo", sv); err == nil {
				k.Spec = &Spec{Format: sval.String(sm, "format"), Label: sval.String(sm, "label"), Example: sval.String(sm, "example")}
			}
		}
		d.Kinds = append(d.Kinds, k)
	}
	return d, nil
}

func argsIn(t *sval.Types, l []any) ([]provision.Argument, error) {
	var out []provision.Argument
	for _, av := range l {
		am, err := t.Fields("Argument", av)
		if err != nil {
			return nil, err
		}
		req, _ := am["required"].(bool)
		a := provision.Argument{Name: sval.String(am, "name"), Label: sval.String(am, "label"), Description: sval.String(am, "description"),
			Kind: t.EnumName(am["kind"]), Required: req}
		if dv, ok := am["default"]; ok && dv != nil {
			if a.Default, err = sval.ValueIn(t, dv); err != nil {
				return nil, err
			}
		}
		for _, c := range sval.List(am, "choices") {
			cv, err := sval.ValueIn(t, c)
			if err != nil {
				return nil, err
			}
			a.Choices = append(a.Choices, cv)
		}
		out = append(out, a)
	}
	return out, nil
}

func (f *facet) config(v any) (Config, error) {
	m, err := f.t.Fields("Config", v)
	if err != nil {
		return Config{}, err
	}
	return ConfigIn(f.t, m)
}

// ConfigIn reads a Config's fields.
func ConfigIn(t *sval.Types, m map[string]any) (Config, error) {
	s, err := sval.ValuesIn(t, m["settings"])
	if err != nil {
		return Config{}, err
	}
	c := Config{Settings: s, Secrets: map[string][]byte{}}
	for k, v := range bytesMap(m["secrets"]) {
		c.Secrets[k] = v
	}
	return c, nil
}

// ConfigOut is a Config as the Config of rookery.provisioner.
func ConfigOut(t *sval.Types, c Config) value.Struct {
	sec := map[string]any{}
	for k, v := range c.Secrets {
		sec[k] = v
	}
	settings := sval.ValuesOut(t, c.Settings)
	if settings == nil {
		settings = map[string]any{}
	}
	return t.MustStruct("Config", map[string]any{"settings": settings, "secrets": sec})
}

func bytesMap(v any) map[string][]byte {
	out := map[string][]byte{}
	switch m := v.(type) {
	case map[string]any:
		for k, x := range m {
			if b, ok := x.([]byte); ok {
				out[k] = b
			}
		}
	default:
		for k, x := range sval.AnyMap(v) {
			if b, ok := x.([]byte); ok {
				out[k] = b
			}
		}
	}
	return out
}

func (f *facet) target(v any) (Target, error) {
	m, err := f.t.Fields("Target", v)
	if err != nil {
		return Target{}, err
	}
	cm, err := f.t.Fields("Config", m["config"])
	if err != nil {
		return Target{}, err
	}
	c, err := ConfigIn(f.t, cm)
	if err != nil {
		return Target{}, err
	}
	return Target{Config: c, Kind: sval.String(m, "kind"), ID: sval.String(m, "id")}, nil
}

func (f *facet) check(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	c, err := f.config(in)
	if err != nil {
		return nil, err
	}
	return HealthOut(f.t, f.p.Check(ctx, c)), nil
}

// HealthOut is a Health value.
func HealthOut(t *sval.Types, h Health) value.Struct {
	choices := map[string]any{}
	for k, vs := range h.Choices {
		l := make([]any, len(vs))
		for i, x := range vs {
			l[i] = sval.ValueOut(t, x)
		}
		choices[k] = l
	}
	m := map[string]any{"state": t.Enum("ProvisionerState." + h.State), "details": detailsOut(t, h.Details), "choices": choices}
	if h.Message != "" {
		m["message"] = h.Message
	}
	return t.MustStruct("Health", m)
}

// HealthIn reads a Health value.
func HealthIn(t *sval.Types, v any) (Health, error) {
	m, err := t.Fields("Health", v)
	if err != nil {
		return Health{}, err
	}
	h := Health{State: t.EnumName(m["state"]), Message: sval.String(m, "message"), Details: detailsIn(t, sval.List(m, "details")), Choices: map[string][]any{}}
	for k, l := range sval.AnyMap(m["choices"]) {
		xs, _ := l.([]any)
		for _, x := range xs {
			if y, err := sval.ValueIn(t, x); err == nil {
				h.Choices[k] = append(h.Choices[k], y)
			}
		}
	}
	return h, nil
}

func detailsOut(t *sval.Types, ds []Detail) []any {
	out := []any{}
	for _, d := range ds {
		out = append(out, t.MustStruct("Detail", map[string]any{"label": d.Label, "value": d.Value}))
	}
	return out
}

func detailsIn(t *sval.Types, l []any) []Detail {
	var out []Detail
	for _, v := range l {
		if m, err := t.Fields("Detail", v); err == nil {
			out = append(out, Detail{Label: sval.String(m, "label"), Value: sval.String(m, "value")})
		}
	}
	return out
}

func (f *facet) plan(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	m, err := f.t.Fields("PlanRequest", in)
	if err != nil {
		return nil, err
	}
	c, err := f.config(m["config"])
	if err != nil {
		return nil, err
	}
	args, err := sval.ValuesIn(f.t, m["arguments"])
	if err != nil {
		return nil, f.t.Invalid([]string{"arguments"}, err.Error())
	}
	pl, err := f.p.Plan(ctx, PlanRequest{Config: c, Kind: sval.String(m, "kind"), Name: sval.String(m, "name"), Arguments: args,
		Spec: sval.String(m, "spec"), ID: sval.String(m, "id")})
	if err != nil {
		return nil, err
	}
	return PlanOut(f.t, pl), nil
}

// PlanOut is a Plan value.
func PlanOut(t *sval.Types, p Plan) value.Struct {
	probs, steps := []any{}, []any{}
	for _, pr := range p.Problems {
		pm := map[string]any{"path": strsAny(pr.Path), "message": pr.Message}
		if pr.Code != "" {
			pm["code"] = pr.Code
		}
		probs = append(probs, t.MustStruct("Problem", pm))
	}
	for _, s := range p.Steps {
		sm := map[string]any{"action": t.Enum("PlanAction." + s.Action), "what": s.What}
		if s.Detail != "" {
			sm["detail"] = s.Detail
		}
		steps = append(steps, t.MustStruct("PlanStep", sm))
	}
	return t.MustStruct("Plan", map[string]any{"ready": p.Ready, "problems": probs, "steps": steps})
}

// PlanIn reads a Plan value.
func PlanIn(t *sval.Types, v any) (Plan, error) {
	m, err := t.Fields("Plan", v)
	if err != nil {
		return Plan{}, err
	}
	ready, _ := m["ready"].(bool)
	p := Plan{Ready: ready}
	for _, pv := range sval.List(m, "problems") {
		pm, err := t.Fields("Problem", pv)
		if err != nil {
			continue
		}
		var path []string
		for _, x := range sval.List(pm, "path") {
			s, _ := x.(string)
			path = append(path, s)
		}
		p.Problems = append(p.Problems, Problem{Path: path, Message: sval.String(pm, "message"), Code: sval.String(pm, "code")})
	}
	for _, sv := range sval.List(m, "steps") {
		sm, err := t.Fields("PlanStep", sv)
		if err != nil {
			continue
		}
		p.Steps = append(p.Steps, PlanStep{Action: t.EnumName(sm["action"]), What: sval.String(sm, "what"), Detail: sval.String(sm, "detail")})
	}
	return p, nil
}

func strsAny(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

// events sends a provisioner's events on a call.
type events struct {
	t    *sval.Types
	call *session.ServerCall
	seq  uint64
	err  error
}

func (e *events) Log(level, text string) {
	if e.err != nil {
		return
	}
	e.seq++
	item := e.t.MustStruct("LogItem", map[string]any{"seq": e.seq, "at": time.Now().UTC(), "level": e.t.Enum("LogLevel." + level), "text": text})
	e.err = e.call.Send(context.Background(), e.t.MustUnion("ProvisionEvent", "log", item))
}

func (e *events) Progress(done, total uint64, note string) {
	if e.err != nil {
		return
	}
	m := map[string]any{"done": done}
	if total > 0 {
		m["total"] = total
	}
	if note != "" {
		m["note"] = note
	}
	e.err = e.call.Send(context.Background(), e.t.MustUnion("ProvisionEvent", "progress", e.t.MustStruct("Progress", m)))
}

func (f *facet) done(ctx context.Context, call *session.ServerCall, p Provisioned) error {
	return call.Send(ctx, f.t.MustUnion("ProvisionEvent", "done", ProvisionedOut(f.t, p)))
}

// ProvisionedOut is a Provisioned value.
func ProvisionedOut(t *sval.Types, p Provisioned) value.Struct {
	m := map[string]any{"id": p.ID, "state": t.Enum("ResourceState." + orUnknown(p.State))}
	if p.Address != "" {
		m["address"] = p.Address
	}
	if p.Endpoints != nil {
		m["endpoints"] = EndpointsOut(t, p.Endpoints)
	}
	return t.MustStruct("Provisioned", m)
}

func orUnknown(s string) string {
	if s == "" {
		return StateUnknown
	}
	return s
}

// EndpointsOut is a list of Endpoint values.
func EndpointsOut(t *sval.Types, es []Endpoint) []any {
	out := []any{}
	for _, e := range es {
		proto := e.Protocol
		if proto == "" {
			proto = "tcp"
		}
		m := map[string]any{"name": e.Name, "address": e.Address, "port": e.Port, "protocol": t.Enum("Protocol." + proto)}
		if e.Hint != "" {
			m["hint"] = e.Hint
		}
		out = append(out, t.MustStruct("Endpoint", m))
	}
	return out
}

// EndpointsIn reads a list of Endpoint values.
func EndpointsIn(t *sval.Types, l []any) []Endpoint {
	out := []Endpoint{}
	for _, v := range l {
		m, err := t.Fields("Endpoint", v)
		if err != nil {
			continue
		}
		out = append(out, Endpoint{Name: sval.String(m, "name"), Address: sval.String(m, "address"), Port: sval.Uint(m, "port"),
			Protocol: t.EnumName(m["protocol"]), Hint: sval.String(m, "hint")})
	}
	return out
}

func (f *facet) create(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	m, err := f.t.Fields("CreateRequest", in)
	if err != nil {
		return nil, err
	}
	c, err := f.config(m["config"])
	if err != nil {
		return nil, err
	}
	args, err := sval.ValuesIn(f.t, m["arguments"])
	if err != nil {
		return nil, f.t.Invalid([]string{"arguments"}, err.Error())
	}
	r := CreateRequest{Config: c, Kind: sval.String(m, "kind"), Name: sval.String(m, "name"), Labels: sval.StringMap(m["labels"]),
		Arguments: args, Spec: sval.String(m, "spec"), Environment: bytesMap(m["environment"])}
	if tok, ok := m["token"].(value.UUID); ok {
		r.Token = tok
	}
	if sv, ok := m["seed"]; ok && sv != nil {
		if sm, err := f.t.Fields("Seed", sv); err == nil {
			r.Seed = &Seed{UserData: sval.String(sm, "userData"), MetaData: sval.String(sm, "metaData")}
		}
	}
	ev := &events{t: f.t, call: call}
	p, err := f.p.Create(ctx, r, ev)
	if err != nil {
		return nil, err
	}
	return nil, f.done(ctx, call, p)
}

func (f *facet) destroy(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	t, err := f.target(in)
	if err != nil {
		return nil, err
	}
	p, err := f.p.Destroy(ctx, t, &events{t: f.t, call: call})
	if err != nil {
		return nil, err
	}
	return nil, f.done(ctx, call, p)
}

func (f *facet) setPower(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	m, err := f.t.Fields("PowerRequest", in)
	if err != nil {
		return nil, err
	}
	t, err := f.target(m["target"])
	if err != nil {
		return nil, err
	}
	p, err := f.p.SetPower(ctx, t, f.t.EnumName(m["state"]) == "running", &events{t: f.t, call: call})
	if err != nil {
		return nil, err
	}
	return nil, f.done(ctx, call, p)
}

func (f *facet) status(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	t, err := f.target(in)
	if err != nil {
		return nil, err
	}
	s, err := f.p.Status(ctx, t)
	if err != nil {
		return nil, err
	}
	m := map[string]any{"id": s.ID, "state": f.t.Enum("ResourceState." + orUnknown(s.State)), "details": detailsOut(f.t, s.Details)}
	if s.Address != "" {
		m["address"] = s.Address
	}
	if s.Endpoints != nil {
		m["endpoints"] = EndpointsOut(f.t, s.Endpoints)
	}
	return f.t.Struct("ResourceStatus", m)
}

func (f *facet) endpoints(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	t, err := f.target(in)
	if err != nil {
		return nil, err
	}
	s, err := f.p.Status(ctx, t)
	if err != nil {
		return nil, err
	}
	if s.State == StateGone {
		return nil, NotFound(t.ID)
	}
	return EndpointsOut(f.t, s.Endpoints), nil
}

func (f *facet) list(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	m, err := f.t.Fields("ListRequest", in)
	if err != nil {
		return nil, err
	}
	c, err := f.config(m["config"])
	if err != nil {
		return nil, err
	}
	ls, err := f.p.List(ctx, c, sval.StringMap(m["labels"]))
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, l := range ls {
		labels := map[string]any{}
		for k, v := range l.Labels {
			labels[k] = v
		}
		out = append(out, f.t.MustStruct("Listed", map[string]any{"id": l.ID, "kind": l.Kind, "name": l.Name,
			"state": f.t.Enum("ResourceState." + orUnknown(l.State)), "labels": labels}))
	}
	return out, nil
}

func (f *facet) logs(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	m, err := f.t.Fields("LogsRequest", in)
	if err != nil {
		return nil, err
	}
	t, err := f.target(m["target"])
	if err != nil {
		return nil, err
	}
	follow, _ := m["follow"].(bool)
	var seq uint64
	var serr error
	err = f.p.Logs(ctx, t, int(sval.Uint(m, "tail")), follow, func(line string) {
		if serr != nil {
			return
		}
		seq++
		serr = call.Send(ctx, f.t.MustStruct("LogItem", map[string]any{"seq": seq, "at": time.Now().UTC(), "level": f.t.Enum("LogLevel.info"), "text": line}))
	})
	if err != nil {
		return nil, err
	}
	if serr != nil && ctx.Err() == nil {
		return nil, serr
	}
	return nil, nil
}

func (f *facet) exec(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	m, err := f.t.Fields("ExecRequest", in)
	if err != nil {
		return nil, err
	}
	t, err := f.target(m["target"])
	if err != nil {
		return nil, err
	}
	var cmd []string
	for _, c := range sval.List(m, "command") {
		s, _ := c.(string)
		cmd = append(cmd, s)
	}
	if len(cmd) == 0 {
		return nil, f.t.Invalid([]string{"command"}, "a command names its program")
	}
	var stdin []byte
	if b, ok := m["stdin"].([]byte); ok {
		stdin = b
	}
	var serr error
	code, err := f.p.Exec(ctx, t, cmd, stdin, func(stream int, b []byte) {
		if serr != nil {
			return
		}
		serr = call.Send(ctx, f.t.MustUnion("ExecEvent", map[int]string{1: "stdout", 2: "stderr"}[stream], b))
	})
	if err != nil {
		return nil, err
	}
	return nil, call.Send(ctx, f.t.MustUnion("ExecEvent", "exit", int64(code)))
}

func (f *facet) bootstrap(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	m, err := f.t.Fields("BootstrapRequest", in)
	if err != nil {
		return nil, err
	}
	t, err := f.target(m["target"])
	if err != nil {
		return nil, err
	}
	r := BootstrapRequest{Target: t, Invite: sval.String(m, "invite")}
	r.SHA256, _ = m["sha256"].([]byte)
	if tok, ok := m["binary"].(value.Token); ok {
		r.Binary = call.Reader(uint64(tok))
	}
	for _, a := range sval.List(m, "join") {
		s, _ := a.(string)
		r.Join = append(r.Join, s)
	}
	if r.Invite == "" {
		return nil, f.t.Invalid([]string{"invite"}, "bootstrap needs a host invite")
	}
	p, err := f.p.Bootstrap(ctx, r, &events{t: f.t, call: call})
	if err != nil {
		return nil, err
	}
	return nil, f.done(ctx, call, p)
}

// NodeOnly lets only node:rookery and the hub's administrators and ops
// use a facet, whatever level the hub gave the caller on the node's
// facets: making machines goes through Rookery's records and grants.
func NodeOnly(n func() *node.Node) Authorize {
	return func(ctx context.Context, call *session.ServerCall) error {
		hn := n()
		if hn == nil {
			return &session.Error{Code: status.Unavailable, Message: "not connected"}
		}
		p, _ := hn.Principal(call)
		if p == "node:rookery" {
			return nil
		}
		if m := call.Method(); m != nil && m.Name == "describe" { // for anyone the hub lets through
			return nil
		}
		for _, g := range hn.Groups(call) {
			if g == "group:admin" || g == "group:ops" {
				return nil
			}
		}
		return &session.Error{Code: status.PermissionDenied, Message: "a node's provisioner is used through rookery.resources"}
	}
}

// ValuesOf are api.Values from text pairs, for callers that read
// key=value arguments.
func ValuesOf(pairs map[string]string) api.Values {
	out := api.Values{}
	for k, v := range pairs {
		switch strings.ToLower(v) {
		case "true", "yes", "on":
			out[k] = true
		case "false", "no", "off":
			out[k] = false
		default:
			out[k] = v
		}
	}
	return out
}

var _ = io.EOF
