// Package hosts is the facet rookery.hosts (interface rookery.hosts@1):
// the hosts Rookery keeps, from the store, with each host's state as the
// hub reports its node. Phase 1 serves list, get and getByName; the rest
// of the interface answers unimplemented until its phase.
package hosts

import (
	"context"
	"encoding/hex"
	"errors"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/sval"
)

// Name is the facet's name.
const Name = "rookery.hosts"

func init() { facet.Register(facet.Module{Name: Name, Build: Build}) }

// NodeID is the hub node of a host: host. and the 32 hex digits of its id.
func NodeID(id [16]byte) string { return "host." + hex.EncodeToString(id[:]) }

type hostsFacet struct {
	d facet.Deps
	t *sval.Types
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	h := &hostsFacet{d: d, t: sval.New(conform.Facet(interfaces.Hosts, Name))}
	return conform.Bind(interfaces.Hosts, Name, map[string]session.Handler{
		"Hosts.list":      session.HandlerFunc(h.list),
		"Hosts.get":       session.HandlerFunc(h.get),
		"Hosts.getByName": session.HandlerFunc(h.getByName),
	})
}

func (h *hostsFacet) list(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	q, err := h.t.Fields("HostQuery", in)
	if err != nil {
		return nil, err
	}
	aq := api.HostQuery{Text: sval.String(q, "text"), Limit: int(sval.Uint(q, "limit"))}
	if after, ok := q["after"].([]byte); ok {
		aq.After = string(after)
	}
	for _, t := range sval.List(q, "types") {
		aq.Types = append(aq.Types, api.HostType(h.t.EnumName(t)))
	}
	aq.Labels = sval.StringMap(q["labels"])
	var states []string
	for _, s := range sval.List(q, "states") {
		states = append(states, h.t.EnumName(s))
	}
	page, err := h.d.Platform.Hosts().List(ctx, aq)
	if err != nil {
		return nil, err
	}
	caller := h.d.Caller(ctx, call)
	hosts := []any{}
	for _, x := range page.Hosts {
		info := h.info(x, caller)
		if len(states) > 0 && !contains(states, h.state(x)) {
			continue
		}
		hosts = append(hosts, info)
	}
	out := map[string]any{"hosts": hosts}
	if page.Next != "" {
		out["next"] = []byte(page.Next)
	}
	return h.t.Struct("HostPage", out)
}

func (h *hostsFacet) get(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	id, ok := in.(value.UUID)
	if !ok {
		return nil, h.t.Invalid(nil, "a host id is a UUID")
	}
	x, err := h.d.Platform.Hosts().Get(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return nil, h.t.NotFound("host", hex.EncodeToString(id[:]))
	}
	if err != nil {
		return nil, err
	}
	return h.info(x, h.d.Caller(ctx, call)), nil
}

func (h *hostsFacet) getByName(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	name, _ := in.(string)
	x, err := h.d.Platform.Hosts().GetByName(ctx, name)
	if errors.Is(err, api.ErrNotFound) {
		return nil, h.t.NotFound("host", name)
	}
	if err != nil {
		return nil, err
	}
	return h.info(x, h.d.Caller(ctx, call)), nil
}

// state is pending until the host's node has been seen at the hub.
func (h *hostsFacet) state(x api.Host) string {
	if h.d.Nodes != nil {
		if st, _, ok := h.d.Nodes.Node(NodeID(x.ID)); ok {
			if st == "connected" {
				return "online"
			}
			return "offline"
		}
	}
	if x.LastSeenAt != nil {
		return "offline"
	}
	return "pending"
}

func (h *hostsFacet) info(x api.Host, c facet.Caller) value.Struct {
	labels := map[string]any{}
	for k, v := range x.Labels {
		labels[k] = v
	}
	// The hub gated the facet; record-level grants come with rookery.access
	// (phase 2b). Until then a caller who reaches the facet views every
	// host, and the local socket manages them.
	level := "Level.view"
	if c.Local {
		level = "Level.manage"
	}
	f := map[string]any{
		"id":              value.UUID(x.ID),
		"name":            x.Name,
		"facet":           NodeID(x.ID),
		"type":            h.t.Enum("HostType." + string(x.Type)),
		"state":           h.t.Enum("HostState." + h.state(x)),
		"labels":          labels,
		"behind":          false,
		"profileRevision": x.ProfileRevision,
		"sessions":        uint64(0),
		"createdAt":       x.CreatedAt,
		"level":           h.t.Enum(level),
	}
	seen := x.LastSeenAt
	if h.d.Nodes != nil {
		if _, at, ok := h.d.Nodes.Node(NodeID(x.ID)); ok && !at.IsZero() {
			seen = &at
		}
	}
	if seen != nil {
		f["lastSeenAt"] = *seen
	}
	return h.t.MustStruct("HostInfo", f)
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
