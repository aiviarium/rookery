// Package machine is the Go side of rookery.provisioner@1: the types of a
// provisioner's calls, the Provisioner interface the engines implement
// (Incus in machine/incus, Docker in machine/docker), the adapter that
// publishes one as a facet (Facet), and the client Rookery calls one
// with through the hub (Client). The engines' code never sees Sparrow
// values, and Rookery's never sees an engine.
package machine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/provision"
)

// Kinds and capabilities the engines use.
const (
	// KindMachine is a host's machine.
	KindMachine = "machine"

	CapPower     = "power"
	CapChange    = "change"
	CapExec      = "exec"
	CapLogs      = "logs"
	CapEndpoints = "endpoints"
	CapBootstrap = "bootstrap"
	CapSeed      = "seed"
)

// Resource states.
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
	Ready         = "ready"
	Degraded      = "degraded"
	Unreachable   = "unreachable"
	Misconfigured = "misconfigured"
)

// Labels Rookery puts on what it makes, so list finds it and destroy
// refuses what it did not make.
const (
	LabelResource = "rookery-resource"
	LabelHost     = "rookery-host"
)

// Config is the registered provisioner a call is for.
type Config struct {
	Settings api.Values
	Secrets  map[string][]byte
}

// Setting is a setting's value as text, or def.
func (c Config) Setting(name, def string) string {
	if s, ok := c.Settings[name].(string); ok && s != "" {
		return s
	}
	return def
}

// Target is one resource a provisioner made.
type Target struct {
	Config Config
	Kind   string
	ID     string
}

// Seed is a cloud-init seed.
type Seed struct {
	UserData string
	MetaData string
}

// CreateRequest is a resource to make.
type CreateRequest struct {
	Config      Config
	Token       [16]byte
	Kind        string
	Name        string
	Labels      map[string]string
	Arguments   api.Values
	Spec        string
	Environment map[string][]byte
	Seed        *Seed
}

// Endpoint is where a resource is reached.
type Endpoint struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	Port     uint64 `json:"port"`
	Protocol string `json:"protocol"` // tcp or udp
	Hint     string `json:"hint,omitempty"`
}

// Provisioned is where a resource stands after some work.
type Provisioned struct {
	ID      string
	State   string
	Address string
	// Endpoints nil: unchanged; else the whole list.
	Endpoints []Endpoint
}

// Detail is a labelled value for people.
type Detail struct{ Label, Value string }

// Status is what a resource is doing, as the engine says.
type Status struct {
	Provisioned
	Details []Detail
}

// Listed is a resource the engine holds.
type Listed struct {
	ID, Kind, Name, State string
	Labels                map[string]string
}

// Health is whether a provisioner can be used now.
type Health struct {
	State   string
	Message string
	Details []Detail
	Choices map[string][]any
}

// Kind is one kind of thing a provisioner makes.
type Kind struct {
	Kind         string
	Label        string
	Description  string
	Arguments    []provision.Argument
	Capabilities []string
	Spec         *Spec
}

// Has reports whether the kind has a capability.
func (k Kind) Has(c string) bool {
	for _, x := range k.Capabilities {
		if x == c {
			return true
		}
	}
	return false
}

// Spec is the specification a kind takes as text.
type Spec struct{ Format, Label, Example string }

// SecretDecl is a secret a provisioner needs.
type SecretDecl struct {
	Name, Label, Description string
	Required                 bool
}

// Description is what a provisioner is.
type Description struct {
	Type        string
	Label       string
	Description string
	Version     string
	Settings    []provision.Argument
	Secrets     []SecretDecl
	Kinds       []Kind
}

// Kind finds a kind.
func (d Description) Kind(name string) (Kind, bool) {
	for _, k := range d.Kinds {
		if k.Kind == name {
			return k, true
		}
	}
	return Kind{}, false
}

// Problem is one thing wrong with an input.
type Problem struct {
	Path    []string
	Message string
	Code    string
}

// PlanStep is one step of a plan.
type PlanStep struct{ Action, What, Detail string }

// Plan is what making or changing a resource would do.
type Plan struct {
	Ready    bool
	Problems []Problem
	Steps    []PlanStep
}

// PlanRequest is what making or changing a resource would do.
type PlanRequest struct {
	Config    Config
	Kind      string
	Name      string
	Arguments api.Values
	Spec      string
	ID        string
}

// BootstrapRequest is first contact with a new machine through its
// engine.
type BootstrapRequest struct {
	Target Target
	// Binary is the rookery binary to push, or nil: the provisioner pushes
	// the binary it runs as (a node's rookeryd is the same program).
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

// Provisioner makes and looks after things on one engine. Methods that
// a kind does not support return ErrUnsupported.
type Provisioner interface {
	Describe() Description
	Check(ctx context.Context, c Config) Health
	Plan(ctx context.Context, r PlanRequest) (Plan, error)
	Create(ctx context.Context, r CreateRequest, ev Events) (Provisioned, error)
	// Destroy destroys a resource; one that is gone already is a
	// success.
	Destroy(ctx context.Context, t Target, ev Events) (Provisioned, error)
	SetPower(ctx context.Context, t Target, running bool, ev Events) (Provisioned, error)
	Status(ctx context.Context, t Target) (Status, error)
	List(ctx context.Context, c Config, labels map[string]string) ([]Listed, error)
	// Logs writes a resource's last lines, then what follows while
	// follow, to line.
	Logs(ctx context.Context, t Target, tail int, follow bool, line func(string)) error
	// Exec runs a command; out gets its output, stream 1 or 2.
	Exec(ctx context.Context, t Target, cmd []string, stdin []byte, out func(stream int, b []byte)) (int, error)
	Bootstrap(ctx context.Context, r BootstrapRequest, ev Events) (Provisioned, error)
}

// Errors of a provisioner, which the facet sends as core codes.
var (
	ErrUnsupported = errors.New("not supported by this kind")
)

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

// NotFound is a resource the engine does not have.
func NotFound(id string) *Error {
	return &Error{Code: 5, Reason: "resource", Message: "the engine has no " + id}
}

// Precondition is a state that is missing.
func Precondition(reason, fix, format string, args ...any) *Error {
	return &Error{Code: 9, Reason: reason, Fix: fix, Message: fmt.Sprintf(format, args...)}
}

// Unavailable is an engine that does not answer.
func Unavailable(format string, args ...any) *Error {
	return &Error{Code: 14, Reason: "provisioner.unreachable", Message: fmt.Sprintf(format, args...)}
}

// Arguments are a kind's arguments with their defaults filled in, and the
// problems with the given ones.
func Arguments(k Kind, given api.Values) (api.Values, []Problem) {
	out := api.Values{}
	var probs []Problem
	known := map[string]bool{}
	for _, a := range k.Arguments {
		known[a.Name] = true
		v, ok := given[a.Name]
		if !ok || v == nil || v == "" {
			if a.Required && a.Default == nil {
				probs = append(probs, Problem{Path: []string{"arguments", a.Name}, Message: k.Kind + " needs " + a.Name, Code: "required"})
				continue
			}
			if a.Default != nil {
				out[a.Name] = a.Default
			}
			continue
		}
		if msg := checkValue(a, v); msg != "" {
			probs = append(probs, Problem{Path: []string{"arguments", a.Name}, Message: msg})
			continue
		}
		out[a.Name] = v
	}
	var unknown []string
	for name := range given {
		if !known[name] {
			unknown = append(unknown, name)
		}
	}
	sort.Strings(unknown)
	for _, name := range unknown {
		probs = append(probs, Problem{Path: []string{"arguments", name}, Message: k.Kind + " takes no argument " + name, Code: "unknown"})
	}
	return out, probs
}

func checkValue(a provision.Argument, v any) string {
	switch a.Kind {
	case "boolean":
		if _, ok := v.(bool); !ok {
			return a.Name + " is true or false"
		}
	case "number":
		switch v.(type) {
		case int64, float64, int, uint64:
		default:
			return a.Name + " is a number"
		}
	case "list":
		if _, ok := v.([]any); !ok {
			return a.Name + " is a list of text"
		}
	case "choice":
		for _, c := range a.Choices {
			if c == v {
				return ""
			}
		}
		var cs []string
		for _, c := range a.Choices {
			cs = append(cs, fmt.Sprint(c))
		}
		return a.Name + " is " + strings.Join(cs, ", ") + " only"
	default:
		if _, ok := v.(string); !ok {
			return a.Name + " is text"
		}
	}
	return ""
}

// Text is an argument's value as text.
func Text(v api.Values, name string) string {
	switch x := v[name].(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

// Bool is an argument's value as a boolean.
func Bool(v api.Values, name string) bool { b, _ := v[name].(bool); return b }
