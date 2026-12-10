package machine

import (
	"context"
	"errors"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/names"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Authorize decides whether a call may use the facet; nil lets every
// caller the hub lets through.
type Authorize func(ctx context.Context, call *session.ServerCall) error

// IDs of what Definition adds to rookery.provisioner@1.
const (
	argumentsType = 1024
	createType    = 1025
	createID      = 100
)

// Definition is the facet definition of a provisioner: rookery.provisioner@1
// with createMachine, whose input is CreateMachine {token, name, labels,
// arguments} and whose arguments are the struct Arguments of fields.
func Definition(name string, fields []schema.Field) *schema.Facet {
	def := conform.Facet(interfaces.Provisioner, name)
	fs := make([]schema.Field, len(fields))
	for i, f := range fields {
		f.Tag = uint64(i)
		if f.Annotations == nil {
			f.Annotations = schema.Annotations{}
		}
		fs[i] = f
	}
	event := sval.TypeOf(def, "ProvisionEvent")
	labels := sval.TypeOf(def, "Labels")
	def.Types = append(def.Types,
		schema.TypeDef{ID: argumentsType, Kind: schema.KindStruct, Name: "Arguments", Fields: fs, Annotations: schema.Annotations{}},
		schema.TypeDef{ID: createType, Kind: schema.KindStruct, Name: "CreateMachine", Annotations: schema.Annotations{}, Fields: []schema.Field{
			{Tag: 0, Name: "token", Type: schema.Named(schema.TypeUUID), Annotations: schema.Annotations{}},
			{Tag: 1, Name: "name", Type: schema.Named(schema.TypeString), Annotations: schema.Annotations{}},
			{Tag: 2, Name: "labels", Type: schema.Named(labels.ID), Annotations: schema.Annotations{}},
			{Tag: 3, Name: ArgumentsField, Type: schema.Named(argumentsType), Annotations: schema.Annotations{}},
		}})
	for i := range def.Services {
		if def.Services[i].Name == "Provisioner" {
			def.Services[i].Methods = append(def.Services[i].Methods, schema.Method{ID: createID, Name: CreateMethod,
				Input: schema.Named(createType), Output: schema.Stream(schema.Named(event.ID)), Flags: schema.MethodOutputEnd, Errors: []uint64{uint64(status.InvalidArgument),
					uint64(status.FailedPrecondition), uint64(status.ResourceExhausted), uint64(status.Aborted)}, Annotations: schema.Annotations{}})
		}
	}
	return def.Canonical()
}

// ArgumentsOf is the arguments struct of a provisioner facet's
// createMachine, or nil when the facet makes no machines.
func ArgumentsOf(f *schema.Facet) *schema.TypeDef {
	for _, s := range f.Services {
		for _, m := range s.Methods {
			if m.Name != CreateMethod || m.Input.Kind != schema.RefNamed {
				continue
			}
			in := typeOf(f, m.Input.ID)
			if in == nil || in.Kind != schema.KindStruct {
				return nil
			}
			for _, fd := range in.Fields {
				if fd.Name == ArgumentsField && fd.Type.Kind == schema.RefNamed {
					if t := typeOf(f, fd.Type.ID); t != nil && t.Kind == schema.KindStruct {
						return t
					}
				}
			}
		}
	}
	return nil
}

func typeOf(f *schema.Facet, id uint64) *schema.TypeDef {
	for i := range f.Types {
		if f.Types[i].ID == id {
			return &f.Types[i]
		}
	}
	return nil
}

// Defaults fills the fields of args that are absent with their
// rookery.ui.default, and answers them by name.
func Defaults(fields []schema.Field, args rk.Values) rk.Values {
	out := rk.Values{}
	for k, v := range args {
		out[k] = v
	}
	for _, fd := range fields {
		if _, ok := out[fd.Name]; ok {
			continue
		}
		if raw, ok := fd.Annotations["rookery.ui.default"]; ok {
			if v, err := cbor.Decode(raw, cbor.Options{}); err == nil {
				out[fd.Name] = v
			}
		}
	}
	return out
}

// Facet publishes a provisioner as a facet implementing
// rookery.provisioner@1, with createMachine.
func Facet(name string, p Provisioner, auth Authorize) (*node.Facet, error) {
	def := Definition(name, p.Arguments())
	f := &facet{p: p, def: def, t: sval.New(def), auth: auth}
	hs := map[string]session.Handler{
		"Provisioner.describe":        f.h(f.describe),
		"Provisioner.check":           f.h(f.check),
		"Provisioner." + CreateMethod: f.h(f.create),
		"Provisioner.destroy":         f.h(f.destroy),
		"Provisioner.setPower":        f.h(f.setPower),
		"Provisioner.status":          f.h(f.status),
		"Provisioner.list":            f.h(f.list),
		"Provisioner.logs":            f.h(f.logs),
		"Provisioner.exec":            f.h(f.exec),
		"Provisioner.bootstrap":       f.h(f.bootstrap),
	}
	return conform.BindDef(interfaces.Provisioner, def, hs)
}

type facet struct {
	p    Provisioner
	def  *schema.Facet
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
			return f.t.Error(status.NotFound, me.Message, "missing", "Missing", map[string]any{"kind": "machine", "id": me.Message})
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
	if errors.Is(err, context.Canceled) {
		return &session.Error{Code: status.Cancelled, Message: "cancelled"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &session.Error{Code: status.DeadlineExceeded, Message: err.Error()}
	}
	return &session.Error{Code: status.Internal, Message: err.Error()}
}

func (f *facet) describe(ctx context.Context, call *session.ServerCall, _ any) (any, error) {
	return AboutOut(f.t, f.p.About()), nil
}

// AboutOut is an About value.
func AboutOut(t *sval.Types, a About) value.Struct {
	m := map[string]any{"label": a.Label}
	if a.Description != "" {
		m["description"] = a.Description
	}
	if a.Version != "" {
		m["version"] = a.Version
	}
	return t.MustStruct("About", m)
}

func (f *facet) target(v any) (Target, error) {
	m, err := f.t.Fields("Target", v)
	if err != nil {
		return Target{}, err
	}
	id := sval.String(m, "id")
	if id == "" {
		return Target{}, f.t.Invalid([]string{"id"}, "a target names the engine's id")
	}
	return Target{ID: id}, nil
}

func (f *facet) check(ctx context.Context, call *session.ServerCall, _ any) (any, error) {
	return HealthOut(f.t, f.p.Check(ctx)), nil
}

// HealthOut is a Health value.
func HealthOut(t *sval.Types, h Health) value.Struct {
	m := map[string]any{"state": t.Enum("ProvisionerState." + h.State), "details": detailsOut(t, h.Details)}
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
	return Health{State: t.EnumName(m["state"]), Message: sval.String(m, "message"), Details: detailsIn(t, sval.List(m, "details"))}, nil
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
	m := map[string]any{"id": p.ID, "state": t.Enum("MachineState." + orUnknown(p.State))}
	if p.Address != "" {
		m["address"] = p.Address
	}
	if p.Endpoints != nil {
		m["endpoints"] = EndpointsOut(t, p.Endpoints)
	}
	return t.MustStruct("Provisioned", m)
}

func orUnknown(s string) string {
	switch s {
	case StatePending, StateRunning, StateStopped, StateFailed, StateGone:
		return s
	}
	return StateUnknown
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
	m, err := f.t.Fields("CreateMachine", in)
	if err != nil {
		return nil, err
	}
	st := sval.TypeOf(f.def, "Arguments")
	plain, _ := sval.ToPlain(f.def, schema.Named(st.ID), m[ArgumentsField]).(map[string]any)
	r := CreateRequest{Name: sval.String(m, "name"), Labels: sval.StringMap(m["labels"]), Arguments: Defaults(st.Fields, plain)}
	if tok, ok := m["token"].(value.UUID); ok {
		r.Token = tok
	}
	if r.Name == "" {
		return nil, f.t.Invalid([]string{"name"}, "a machine needs a name")
	}
	p, err := f.p.Create(ctx, r, &events{t: f.t, call: call})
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
	m := map[string]any{"id": s.ID, "state": f.t.Enum("MachineState." + orUnknown(s.State)), "details": detailsOut(f.t, s.Details)}
	if s.Address != "" {
		m["address"] = s.Address
	}
	if s.Endpoints != nil {
		m["endpoints"] = EndpointsOut(f.t, s.Endpoints)
	}
	return f.t.Struct("MachineStatus", m)
}

func (f *facet) list(ctx context.Context, call *session.ServerCall, in any) (any, error) {
	m, err := f.t.Fields("ListRequest", in)
	if err != nil {
		return nil, err
	}
	ls, err := f.p.List(ctx, sval.StringMap(m["labels"]))
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, l := range ls {
		labels := map[string]any{}
		for k, v := range l.Labels {
			labels[k] = v
		}
		out = append(out, f.t.MustStruct("Listed", map[string]any{"id": l.ID, "name": l.Name,
			"state": f.t.Enum("MachineState." + orUnknown(l.State)), "labels": labels}))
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
// use a facet, whatever level the hub gave the caller on the nest's
// facets: making machines goes through Rookery's records and grants.
// describe and check are for anyone the hub lets through.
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
		if m := call.Method(); m != nil && (m.Name == "describe" || m.Name == "check") {
			return nil
		}
		for _, g := range hn.Groups(call) {
			if issuer, ok := names.IssuerOf(g); ok && (g == names.IssuerGroup(issuer, "admin") || g == names.IssuerGroup(issuer, "ops")) {
				return nil
			}
		}
		return &session.Error{Code: status.PermissionDenied, Message: "a nest's provisioner is used through rookery.machines"}
	}
}
