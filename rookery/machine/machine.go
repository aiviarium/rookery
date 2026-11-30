// Package machine is the Go side of rookery.provisioner@1: the types of a
// provisioner's calls, the Provisioner interface the engines implement
// (Incus in machine/incus, Docker in machine/docker), the adapter that
// publishes one as a facet (Facet), and the client Rookery calls one
// with through the hub (Client). The engines' code never sees Sparrow
// values, and Rookery's never sees an engine.
package machine

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/platform/api"
)

// CreateMethod is the method of a provisioner facet that makes a
// machine, and the field of its input that holds the arguments.
const (
	CreateMethod   = "createMachine"
	ArgumentsField = "arguments"
)

// Machine states.
const (
	StatePending = "pending"
	StateRunning = "running"
	StateStopped = "stopped"
	StateFailed  = "failed"
	StateGone    = "gone"
	StateUnknown = "unknown"
)

// Provisioner states.
const (
	Ready       = "ready"
	Degraded    = "degraded"
	Unreachable = "unreachable"
)

// Labels Rookery puts on what it makes, so list finds it and destroy
// refuses what it did not make.
const (
	LabelMachine = "rookery-machine"
	LabelHost    = "rookery-host"
)

// Target is one machine a provisioner made.
type Target struct {
	ID string
}

// CreateRequest is a machine to make. Arguments are the fields of the
// provisioner's arguments struct, by name, with defaults filled in.
type CreateRequest struct {
	Token     [16]byte
	Name      string
	Labels    map[string]string
	Arguments api.Values
}

// Endpoint is where a machine is reached.
type Endpoint struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	Port     uint64 `json:"port"`
	Protocol string `json:"protocol"` // tcp or udp
	Hint     string `json:"hint,omitempty"`
}

// Provisioned is where a machine stands after some work.
type Provisioned struct {
	ID      string
	State   string
	Address string
	// Endpoints nil: unchanged; else the whole list.
	Endpoints []Endpoint
}

// Detail is a labelled value for people.
type Detail struct{ Label, Value string }

// Status is what a machine is doing, as the engine says.
type Status struct {
	Provisioned
	Details []Detail
}

// Listed is a machine the engine holds.
type Listed struct {
	ID, Name, State string
	Labels          map[string]string
}

// Health is whether a provisioner can be used now.
type Health struct {
	State   string
	Message string
	Details []Detail
}

// About is what a provisioner is.
type About struct {
	Label, Description, Version string
}

// Problem is one thing wrong with an input.
type Problem struct {
	Path    []string
	Message string
	Code    string
}

// BootstrapRequest is first contact with a new machine through its
// engine.
type BootstrapRequest struct {
	Target Target
	// Binary is the rookery binary to push, or nil: the provisioner pushes
	// the binary it runs as (a nest's rookeryd is the same program).
	Binary io.Reader
	SHA256 []byte
	// Invite is a host invite for this machine. A secret.
	Invite string
	// Join are further arguments of rookery host join.
	Join []string
}

// Events receives the progress of some work.
type Events interface {
	Log(level, text string)
	Progress(done, total uint64, note string)
}

// Discard is Events that keeps nothing.
var Discard Events = discard{}

type discard struct{}

func (discard) Log(string, string)              {}
func (discard) Progress(uint64, uint64, string) {}

// Provisioner makes and looks after machines on the nest's engine.
type Provisioner interface {
	About() About
	// Arguments are the fields of createMachine's arguments struct, with
	// rookery.ui.* annotations (Arg builds one).
	Arguments() []schema.Field
	Check(ctx context.Context) Health
	Create(ctx context.Context, r CreateRequest, ev Events) (Provisioned, error)
	// Destroy destroys a machine; one that is gone already is a
	// success.
	Destroy(ctx context.Context, t Target, ev Events) (Provisioned, error)
	SetPower(ctx context.Context, t Target, running bool, ev Events) (Provisioned, error)
	Status(ctx context.Context, t Target) (Status, error)
	List(ctx context.Context, labels map[string]string) ([]Listed, error)
	// Logs writes a machine's last lines, then what follows while
	// follow, to line.
	Logs(ctx context.Context, t Target, tail int, follow bool, line func(string)) error
	// Exec runs a command; out gets its output, stream 1 or 2.
	Exec(ctx context.Context, t Target, cmd []string, stdin []byte, out func(stream int, b []byte)) (int, error)
	Bootstrap(ctx context.Context, r BootstrapRequest, ev Events) (Provisioned, error)
}

// Error is an error with a core code and a reason.
type Error struct {
	// Code is a core status code: 3 invalid, 5 not found, 6 exists, 9
	// precondition, 14 unavailable.
	Code     uint64
	Reason   string
	Message  string
	Fix      string
	Problems []Problem
}

func (e *Error) Error() string { return e.Message }

// Invalid is an invalid argument.
func Invalid(path []string, format string, args ...any) *Error {
	msg := fmt.Sprintf(format, args...)
	return &Error{Code: 3, Message: msg, Problems: []Problem{{Path: path, Message: msg}}}
}

// NotFound is a machine the engine does not have.
func NotFound(id string) *Error {
	return &Error{Code: 5, Reason: "machine", Message: "the engine has no " + id}
}

// Precondition is a state that is missing.
func Precondition(reason, fix, format string, args ...any) *Error {
	return &Error{Code: 9, Reason: reason, Fix: fix, Message: fmt.Sprintf(format, args...)}
}

// Unavailable is an engine that does not answer.
func Unavailable(format string, args ...any) *Error {
	return &Error{Code: 14, Reason: "provisioner.unreachable", Message: fmt.Sprintf(format, args...)}
}

// TextOf is an argument's value as text.
func TextOf(v api.Values, name string) string {
	switch x := v[name].(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

// BoolOf is an argument's value as a boolean.
func BoolOf(v api.Values, name string) bool { b, _ := v[name].(bool); return b }

// Arg is an optional field of a provisioner's arguments struct, with
// rookery.ui.label and rookery.ui.help, and rookery.ui.default unless def
// is nil. Its Tag is set by the facet.
func Arg(name string, t schema.TypeRef, label, help string, def any) schema.Field {
	a := schema.Annotations{"rookery.ui.label": cbor.AppendText(nil, label)}
	if help != "" {
		a["rookery.ui.help"] = cbor.AppendText(nil, help)
	}
	if def != nil {
		b, err := cbor.AppendValue(nil, def)
		if err != nil {
			panic(err)
		}
		a["rookery.ui.default"] = b
	}
	return schema.Field{Name: name, Type: schema.Optional(t), Flags: schema.FieldOptional, Annotations: a}
}

// Text and Boolean are the types of arguments. A number or a size is Text
// too, with a rookery.ui.kind for the form: changing a field's type would
// make a nest's facet an incompatible successor, which the hub refuses.
var (
	Text    = schema.Named(schema.TypeString)
	Boolean = schema.Named(schema.TypeBool)
)

// UI sets the argument's rookery.ui.<key> annotation, which forms read as
// ui.<key>: kind, min, max, step, placeholder or choices (a list of values).
func UI(f schema.Field, key string, v any) schema.Field {
	b, err := cbor.AppendValue(nil, v)
	if err != nil {
		panic(err)
	}
	a := make(schema.Annotations, len(f.Annotations)+1)
	for k, x := range f.Annotations {
		a[k] = x
	}
	a["rookery.ui."+key] = b
	f.Annotations = a
	return f
}

// NumberArg is a number, as text, that forms type as a number.
func NumberArg(name, label, help string, def any) schema.Field {
	return UI(Arg(name, Text, label, help, def), "kind", "number")
}

// SizeArg is a size, as text such as 4GiB or a number of bytes, that forms
// type in MiB, GiB or TiB.
func SizeArg(name, label, help string, def any) schema.Field {
	return UI(Arg(name, Text, label, help, def), "kind", "bytes")
}

// ChoiceArg is a Text argument picked from choices when there are any; the
// empty choice is shown as none, which takes the default.
func ChoiceArg(name, label, help, none string, choices []string) schema.Field {
	f := UI(Arg(name, Text, label, help, nil), "placeholder", none)
	if len(choices) == 0 {
		return f
	}
	cs := make([]any, len(choices))
	for i, c := range choices {
		cs[i] = c
	}
	return UI(f, "choices", cs)
}

// SizeText is a size argument as text for an engine: a whole number of
// TiB, GiB or MiB as 4GiB, other bytes as they are, text unchanged.
func SizeText(v api.Values, name string) string {
	s := TextOf(v, name)
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || n == 0 {
		return s
	}
	for _, u := range []struct {
		suffix string
		m      uint64
	}{{"TiB", 1 << 40}, {"GiB", 1 << 30}, {"MiB", 1 << 20}} {
		if n%u.m == 0 {
			return strconv.FormatUint(n/u.m, 10) + u.suffix
		}
	}
	return s
}

// ParseSize reads a size such as 4GiB, 512MiB, 2g or a number of bytes.
func ParseSize(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	t := strings.ToLower(strings.TrimSpace(s))
	mult := int64(1)
	for _, u := range []struct {
		suffix string
		m      int64
	}{{"kib", 1 << 10}, {"mib", 1 << 20}, {"gib", 1 << 30}, {"tib", 1 << 40}, {"kb", 1e3}, {"mb", 1e6}, {"gb", 1e9}, {"tb", 1e12}, {"k", 1 << 10}, {"m", 1 << 20}, {"g", 1 << 30}, {"t", 1 << 40}, {"b", 1}} {
		if strings.HasSuffix(t, u.suffix) {
			t, mult = strings.TrimSuffix(t, u.suffix), u.m
			break
		}
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%q is no size, such as 4GiB", s)
	}
	return int64(n * float64(mult)), nil
}
