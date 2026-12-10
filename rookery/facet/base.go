package facet

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/codes"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Handler is a method's body on a Base: the caller is checked first, and
// errors are turned into core status codes.
type Handler func(ctx context.Context, call *session.ServerCall, who Caller) (any, error)

// Base is what the facets of rookery.jobs, .access, .audit and .secrets
// share: who calls, what level they hold, the audit record, and values.
type Base struct {
	D    Deps
	T    *sval.Types
	Def  *interfaces.Def
	Name string
}

// NewBase makes the base of a facet that implements def as name.
func NewBase(d Deps, def *interfaces.Def, name string) Base {
	return Base{D: d, T: sval.New(conform.Facet(def, name)), Def: def, Name: name}
}

// Bind makes the facet from handlers by method name (Service.method).
func (b Base) Bind(hs map[string]Handler) (*node.Facet, error) {
	m := make(map[string]session.Handler, len(hs))
	for n, h := range hs {
		m[n] = session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
			who, err := b.D.Who(ctx, call)
			if err != nil {
				return nil, Wire(err)
			}
			if who.ForPlugin() {
				if err := PluginMay(who.Actor, b.Name, n); err != nil {
					return nil, err
				}
			}
			out, err := h(ctx, call, who)
			return out, Wire(err)
		})
	}
	return conform.Bind(b.Def, b.Name, m)
}

// Level is the caller's level on a resource.
func (b Base) Level(ctx context.Context, c Caller, resource string) (rk.Level, error) {
	if c.Admin {
		return rk.LevelManage, nil
	}
	a := c.Actor
	if c.Plugin != "" && c.Principal == "" {
		// A plugin serving no one holds what its grants give plugin:<id>.
		a = rk.Actor{Principal: "plugin:" + c.Plugin}
	}
	return b.D.AccessLevel(ctx, a, resource)
}

// Need refuses a caller without a level on a resource.
func (b Base) Need(ctx context.Context, c Caller, resource string, l rk.Level) error {
	have, err := b.Level(ctx, c, resource)
	if err != nil {
		return err
	}
	if have < l {
		return b.Denied(resource, l)
	}
	return nil
}

// Denied is the error of a caller short of a level on a resource.
func (b Base) Denied(resource string, l rk.Level) error {
	return b.T.Error(status.PermissionDenied, fmt.Sprintf("this needs %s on %s", l, resource), "denied", "Denied",
		map[string]any{"resource": resource, "need": b.LevelOut(l)})
}

// NeedAdmin refuses everyone but administrators.
func NeedAdmin(c Caller) error {
	if c.Admin {
		return nil
	}
	return session.Errorf(status.PermissionDenied, "only administrators may do this")
}

// Audit records a call of Rookery's own at manage level.
func (b Base) Audit(ctx context.Context, c Caller, action, subject string, details rk.Values, err error) {
	e := rk.AuditEntry{Actor: c.By(), Action: action, Subject: subject, Details: details, Outcome: FailureOf(err)}
	if e.Details == nil {
		e.Details = rk.Values{}
	}
	if _, rerr := b.D.State.Audit().Record(ctx, e); rerr != nil && b.D.Log != nil {
		b.D.Log.Warn("cannot record an audit entry", "action", action, "err", rerr)
	}
}

// Input reads the call's input as a struct of a type.
func (b Base) Input(call *session.ServerCall, typ string) (map[string]any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	return b.T.Fields(typ, in)
}

// Struct makes a value of a type of the facet; the fields are the
// facet's own, so a mistake is the program's.
func (b Base) Struct(typ string, fields map[string]any) value.Struct {
	return b.T.MustStruct(typ, fields)
}

// ValueOut is a value as the core type Value.
func (b Base) ValueOut(v rk.Value) value.Union { return sval.ValueOut(b.T, v) }

// ValuesOut is values as the core type ValueMap.
func (b Base) ValuesOut(vs rk.Values) map[string]any { return sval.ValuesOut(b.T, vs) }

// ValuesIn reads the core type ValueMap.
func (b Base) ValuesIn(v any) (rk.Values, error) { return sval.ValuesIn(b.T, v) }

// FailureOut is a failure as the core type Failure; nil for none.
func (b Base) FailureOut(f *rk.Failure) any {
	if f == nil {
		return nil
	}
	return FailureValue(b.T, f)
}

// FailureValue is a failure as the core type Failure, always with
// Rookery's error detail: a failure without a reason gets its code's name.
func FailureValue(t *sval.Types, f *rk.Failure) value.Struct {
	reason := f.Reason
	if reason == "" {
		reason = status.Code(f.Code).String()
	}
	d := sval.Detail{Reason: reason, Message: f.Message, Fix: f.Fix, Retryable: f.Retryable}
	m := map[string]any{"status": f.Code, "message": f.Message,
		"detail": t.MustUnion("ErrorDetail", "precondition", t.MustStruct("Precondition", d.Fields()))}
	return t.MustStruct("Failure", m)
}

// FailureIn reads the core type Failure.
func (b Base) FailureIn(v any) (rk.Failure, error) {
	m, err := b.T.Fields("Failure", v)
	if err != nil {
		return rk.Failure{}, err
	}
	f := rk.Failure{Code: sval.Uint(m, "status"), Message: sval.String(m, "message")}
	if name, d := b.T.Variant("ErrorDetail", m["detail"]); name == "precondition" {
		if p, err := b.T.Fields("Precondition", d); err == nil {
			f.Reason, f.Fix = sval.String(p, "reason"), sval.String(p, "fix")
			f.Retryable, _ = p["retryable"].(bool)
		}
	}
	return f, nil
}

// LevelOut is a level as the enum Level; nil for none.
func (b Base) LevelOut(l rk.Level) any {
	if l == rk.LevelNone {
		return nil
	}
	return b.T.Enum("Level." + l.String())
}

// LevelIn reads a level: view, use or manage.
func (b Base) LevelIn(v any) (rk.Level, error) {
	l, ok := rk.ParseLevel(b.T.EnumName(v))
	if !ok || l == rk.LevelNone {
		return 0, Invalid("a level is view, use or manage")
	}
	return l, nil
}

// FailureOf turns an error into a failure, keeping a failure's own reason;
// nil for no error.
func FailureOf(err error) *rk.Failure { return codes.Failure(err) }

// Code is the core status code of an error.
func Code(err error) status.Code {
	var se *session.Error
	var f *rk.FailureError
	switch {
	case err == nil:
		return status.OK
	case errors.As(err, &se):
		return se.Code
	case errors.As(err, &f):
		return status.Code(f.Failure.Code)
	case errors.Is(err, rk.ErrNotFound):
		return status.NotFound
	case errors.Is(err, rk.ErrExists):
		return status.AlreadyExists
	case errors.Is(err, rk.ErrInvalid):
		return status.InvalidArgument
	case errors.Is(err, rk.ErrConflict):
		return status.Aborted
	case errors.Is(err, rk.ErrPrecondition):
		return status.FailedPrecondition
	case errors.Is(err, rk.ErrDenied):
		return status.PermissionDenied
	case errors.Is(err, rk.ErrClosed):
		return status.Unavailable
	case errors.Is(err, context.DeadlineExceeded):
		return status.DeadlineExceeded
	case errors.Is(err, context.Canceled):
		return status.Cancelled
	}
	return status.Internal
}

// Wire turns an error into a call error with a core status code.
func Wire(err error) error {
	if err == nil {
		return nil
	}
	var se *session.Error
	if errors.As(err, &se) {
		return se
	}
	return &session.Error{Code: Code(err), Message: err.Error()}
}

// Invalid is an invalid_argument error.
func Invalid(format string, args ...any) error {
	return session.Errorf(status.InvalidArgument, format, args...)
}

// Opt is nil for a zero value, so an optional field is left out.
func Opt[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}

// OptTime is nil for no time.
func OptTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return *t
}

// TimeIn reads a time field, zero when absent.
func TimeIn(v any) time.Time {
	switch t := v.(type) {
	case cbor.Time:
		return t.Time().UTC()
	case time.Time:
		return t
	}
	return time.Time{}
}

// UUIDIn reads a UUID.
func UUIDIn(v any) ([16]byte, bool) {
	switch x := v.(type) {
	case value.UUID:
		return x, true
	case [16]byte:
		return x, true
	}
	return [16]byte{}, false
}

// Strings reads a list of strings, leaving out what is not one.
func Strings(l []any) []string {
	out := make([]string, 0, len(l))
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// ToAny is strings as a list of values.
func ToAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// CursorIn reads a page cursor.
func CursorIn(v any) string {
	switch c := v.(type) {
	case []byte:
		return string(c)
	case string:
		return c
	}
	return ""
}

// CursorOut is a page cursor; nil for the last page.
func CursorOut(s string) any {
	if s == "" {
		return nil
	}
	return []byte(s)
}
