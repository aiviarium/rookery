package facets

import (
	"context"
	"encoding/hex"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/platform/api"
)

type eventsFacet struct{ base }

func buildEvents(d Deps) (*node.Facet, error) {
	f := &eventsFacet{newBase(d, interfaces.Events, "rookery.events")}
	return f.bind(interfaces.Events, "rookery.events", map[string]handler{
		"Events.publish":   f.publish,
		"Events.subscribe": f.subscribe,
	})
}

// SpaceURI is a space's resource.
func SpaceURI(id [16]byte) string { return "space://" + hex.EncodeToString(id[:]) }

func (f *eventsFacet) publish(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "EventPublish")
	if err != nil {
		return nil, err
	}
	e := api.Event{Name: sval.String(in, "name"), Source: c.Principal, At: time.Now().UTC()}
	if err := c.own("event", e.Name); err != nil {
		return nil, err
	}
	if e.Payload, err = f.valueIn(in["payload"]); err != nil {
		return nil, err
	}
	switch name, v := f.t.Variant("Audience", in["audience"]); name {
	case "everyone":
	case "principals":
		l, _ := v.([]any)
		e.Audience.Principals = strings_(l)
		if len(e.Audience.Principals) == 0 {
			return nil, invalid("an audience of principals names at least one")
		}
	case "space":
		id, ok := uuidIn(v)
		if !ok {
			return nil, invalid("a space id is a UUID")
		}
		e.Audience.Space = SpaceURI(id)
	default:
		return nil, invalid("an event has an audience")
	}
	delivered, dropped := f.d.Platform.Events().Publish(ctx, e)
	return f.mustStruct("Delivered", map[string]any{"delivered": uint64(delivered), "dropped": uint64(dropped)}), nil
}

func (f *eventsFacet) subscribe(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "EventSubscribe")
	if err != nil {
		return nil, err
	}
	names := strings_(sval.List(in, "names"))
	if len(names) == 0 {
		return nil, invalid("subscribe to at least one name")
	}
	for _, n := range names {
		if n == "" {
			return nil, invalid("an empty name")
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for e := range f.d.Platform.Events().Subscribe(ctx, c.Actor, names) {
		out := f.mustStruct("Event", map[string]any{"name": e.Name, "at": e.At, "source": e.Source, "payload": f.valueOut(e.Payload)})
		if err := call.Send(ctx, out); err != nil {
			return nil, err
		}
	}
	return nil, ctx.Err()
}
