package machine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
)

// CallTimeout bounds the calls of a provisioner that answer at once.
const CallTimeout = 30 * time.Second

// Client calls a provisioner's facet through the hub.
type Client struct {
	N     *node.Node
	Facet string
	t     *sval.Types
}

// NewClient is a client of the facet.
func NewClient(n *node.Node, facet string) *Client {
	return &Client{N: n, Facet: facet, t: sval.New(conform.Facet(interfaces.Provisioner, facet))}
}

func (c *Client) call(ctx context.Context, method string, in any) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	return c.N.Call(ctx, c.Facet, "Provisioner."+method, in)
}

// Describe says what the provisioner is.
func (c *Client) Describe(ctx context.Context) (About, error) {
	v, err := c.call(ctx, "describe", nil)
	if err != nil {
		return About{}, err
	}
	m, err := c.t.Fields("About", v)
	if err != nil {
		return About{}, err
	}
	return About{Label: sval.String(m, "label"), Description: sval.String(m, "description"), Version: sval.String(m, "version")}, nil
}

// Check asks whether the provisioner can be used.
func (c *Client) Check(ctx context.Context) (Health, error) {
	v, err := c.call(ctx, "check", nil)
	if err != nil {
		return Health{}, err
	}
	return HealthIn(c.t, v)
}

// Definition is the facet's definition as the hub gives it, or nil when
// the hub does not have the facet.
func (c *Client) Definition() *schema.Facet {
	s := c.N.Session()
	if s == nil {
		return nil
	}
	return s.PeerFacet(c.Facet)
}

func (c *Client) target(t Target) value.Struct {
	return c.t.MustStruct("Target", map[string]any{"id": t.ID})
}

// stream runs a method whose answer is ProvisionEvent items.
func (c *Client) stream(ctx context.Context, method string, in any, ev Events, write func(cc *session.ClientCall) error) (Provisioned, error) {
	cc, err := c.N.Open(ctx, c.Facet, "Provisioner."+method, in, bulk.CallOptions())
	if err != nil {
		return Provisioned{}, err
	}
	var sent chan error
	if write != nil {
		sent = make(chan error, 1)
		go func() { sent <- write(cc) }()
	}
	var done *Provisioned
	for {
		v, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Provisioned{}, err
		}
		name, x := c.t.Variant("ProvisionEvent", v)
		switch name {
		case "log":
			li, _ := c.t.Fields("LogItem", x)
			ev.Log(c.t.EnumName(li["level"]), sval.String(li, "text"))
		case "progress":
			pm, _ := c.t.Fields("Progress", x)
			ev.Progress(sval.Uint(pm, "done"), sval.Uint(pm, "total"), sval.String(pm, "note"))
		case "done":
			p, err := ProvisionedIn(c.t, x)
			if err != nil {
				return Provisioned{}, err
			}
			done = &p
		}
	}
	if err := cc.Wait(ctx); err != nil {
		return Provisioned{}, err
	}
	if sent != nil {
		// The provisioner may not read a binary its machine has already.
		select {
		case <-sent:
		case <-time.After(time.Second):
		}
	}
	if done == nil {
		return Provisioned{}, &session.Error{Code: status.DataLoss, Message: c.Facet + " ended " + method + " without a result"}
	}
	return *done, nil
}

// ProvisionedIn reads a Provisioned value.
func ProvisionedIn(t *sval.Types, v any) (Provisioned, error) {
	m, err := t.Fields("Provisioned", v)
	if err != nil {
		return Provisioned{}, err
	}
	p := Provisioned{ID: sval.String(m, "id"), State: t.EnumName(m["state"]), Address: sval.String(m, "address")}
	if l, ok := m["endpoints"].([]any); ok {
		p.Endpoints = EndpointsIn(t, l)
	}
	return p, nil
}

// Arguments converts arguments by name to a value of the facet's
// createMachine arguments struct, checking each against its field's type.
func Arguments(def *schema.Facet, args api.Values) (value.Struct, error) {
	st := ArgumentsOf(def)
	if st == nil {
		return nil, &Error{Code: 9, Reason: "provisioner.no_machines", Message: def.Name + " makes no machines: it has no " + CreateMethod}
	}
	args, err := plainArguments(st, args)
	if err != nil {
		return nil, err
	}
	v, err := sval.StructFromPlain(def, st, args, "")
	if err != nil {
		return nil, Invalid([]string{"arguments"}, "%v", err)
	}
	return v, nil
}

// plainArguments reads text given for number fields, as the CLI gives
// key=value: a size such as 4GiB for a bytes field, else a number.
func plainArguments(st *schema.TypeDef, args api.Values) (api.Values, error) {
	out := make(api.Values, len(args))
	for k, v := range args {
		out[k] = v
	}
	for _, fd := range st.Fields {
		s, ok := out[fd.Name].(string)
		if !ok {
			continue
		}
		t := fd.Type
		for t.Kind == schema.RefOptional && t.Elem != nil {
			t = *t.Elem
		}
		if t.Kind != schema.RefNamed || (t.ID != schema.TypeUint && t.ID != schema.TypeInt && t.ID != schema.TypeFloat64) {
			continue
		}
		path := []string{"arguments", fd.Name}
		if strings.TrimSpace(s) == "" {
			delete(out, fd.Name)
			continue
		}
		if plugindef.AnnotationText(fd.Annotations, "rookery.ui.kind") == "bytes" {
			n, err := ParseSize(s)
			if err != nil {
				return nil, Invalid(path, "%v", err)
			}
			out[fd.Name] = uint64(n)
			continue
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return nil, Invalid(path, "%q is not a number", s)
		}
		switch t.ID {
		case schema.TypeUint:
			if n < 0 || n != float64(uint64(n)) {
				return nil, Invalid(path, "%q is not a whole number", s)
			}
			out[fd.Name] = uint64(n)
		case schema.TypeInt:
			if n != float64(int64(n)) {
				return nil, Invalid(path, "%q is not a whole number", s)
			}
			out[fd.Name] = int64(n)
		default:
			out[fd.Name] = n
		}
	}
	return out, nil
}

// Create makes a machine with createMachine.
func (c *Client) Create(ctx context.Context, r CreateRequest, ev Events) (Provisioned, error) {
	def := c.Definition()
	if def == nil {
		return Provisioned{}, Unavailable("%s is not at the hub", c.Facet)
	}
	args, err := Arguments(def, r.Arguments)
	if err != nil {
		return Provisioned{}, err
	}
	labels := map[string]any{}
	for k, v := range r.Labels {
		labels[k] = v
	}
	in, err := sval.New(def).Struct("CreateMachine", map[string]any{"token": value.UUID(r.Token), "name": r.Name, "labels": labels, ArgumentsField: args})
	if err != nil {
		return Provisioned{}, err
	}
	return c.stream(ctx, CreateMethod, in, ev, nil)
}

// Destroy destroys a machine.
func (c *Client) Destroy(ctx context.Context, t Target, ev Events) (Provisioned, error) {
	return c.stream(ctx, "destroy", c.target(t), ev, nil)
}

// SetPower starts or stops a machine.
func (c *Client) SetPower(ctx context.Context, t Target, running bool, ev Events) (Provisioned, error) {
	st := map[bool]string{true: "PowerState.running", false: "PowerState.stopped"}[running]
	return c.stream(ctx, "setPower", c.t.MustStruct("PowerRequest", map[string]any{"target": c.target(t), "state": c.t.Enum(st)}), ev, nil)
}

// Status is what a machine is doing.
func (c *Client) Status(ctx context.Context, t Target) (Status, error) {
	v, err := c.call(ctx, "status", c.target(t))
	if err != nil {
		return Status{}, err
	}
	m, err := c.t.Fields("MachineStatus", v)
	if err != nil {
		return Status{}, err
	}
	s := Status{Provisioned: Provisioned{ID: sval.String(m, "id"), State: c.t.EnumName(m["state"]), Address: sval.String(m, "address")},
		Details: detailsIn(c.t, sval.List(m, "details"))}
	if l, ok := m["endpoints"].([]any); ok {
		s.Endpoints = EndpointsIn(c.t, l)
	}
	return s, nil
}

// Logs streams a machine's log to line until it ends or ctx does.
func (c *Client) Logs(ctx context.Context, t Target, tail int, follow bool, line func(string)) error {
	cc, err := c.N.Open(ctx, c.Facet, "Provisioner.logs", c.t.MustStruct("LogsRequest", map[string]any{"target": c.target(t),
		"tail": uint64(max(tail, 0)), "follow": follow}), nil)
	if err != nil {
		return err
	}
	for {
		v, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			return cc.Wait(ctx)
		}
		if err != nil {
			return err
		}
		li, _ := c.t.Fields("LogItem", v)
		line(sval.String(li, "text"))
	}
}

// Exec runs a command in a machine.
func (c *Client) Exec(ctx context.Context, t Target, cmd []string, stdin []byte, out func(int, []byte)) (int, error) {
	m := map[string]any{"target": c.target(t), "command": strsAny(cmd)}
	if stdin != nil {
		m["stdin"] = stdin
	}
	cc, err := c.N.Open(ctx, c.Facet, "Provisioner.exec", c.t.MustStruct("ExecRequest", m), bulk.CallOptions())
	if err != nil {
		return -1, err
	}
	code := -1
	for {
		v, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return -1, err
		}
		name, x := c.t.Variant("ExecEvent", v)
		switch name {
		case "stdout", "stderr":
			b, _ := x.([]byte)
			out(map[string]int{"stdout": 1, "stderr": 2}[name], b)
		case "exit":
			if n, ok := x.(int64); ok {
				code = int(n)
			}
		}
	}
	if err := cc.Wait(ctx); err != nil {
		return -1, err
	}
	if code < 0 {
		return -1, fmt.Errorf("%s ended exec without an exit status", c.Facet)
	}
	return code, nil
}

// Bootstrap pushes the binary into a machine and joins it. With bin nil
// the node pushes its own.
func (c *Client) Bootstrap(ctx context.Context, r BootstrapRequest, bin []byte, ev Events) (Provisioned, error) {
	m := map[string]any{"target": c.target(r.Target), "sha256": r.SHA256, "invite": r.Invite, "join": strsAny(r.Join)}
	if m["sha256"] == nil {
		m["sha256"] = []byte{}
	}
	var write func(cc *session.ClientCall) error
	if bin != nil {
		m["binary"] = value.Token(1)
		write = func(cc *session.ClientCall) error { return cc.Writer(ctx, 1).WriteAll(bin) }
	}
	in, err := c.t.Struct("BootstrapRequest", m)
	if err != nil {
		return Provisioned{}, err
	}
	return c.stream(ctx, "bootstrap", in, ev, write)
}
