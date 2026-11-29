// Package hosts is the facet rookery.hosts (interface rookery.hosts@1):
// the hosts Rookery keeps, from the store, with each host's state as the
// hub reports its node. It serves list, get, getByName and invite; the
// rest of the interface answers unimplemented until its phase.
package hosts

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/sval"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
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
		"Hosts.invite":    session.HandlerFunc(h.invite),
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
		info := h.info(ctx, x, caller)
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
	return h.info(ctx, x, h.d.Caller(ctx, call)), nil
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
	return h.info(ctx, x, h.d.Caller(ctx, call)), nil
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

// level is the caller's level on a host: manage on the local socket and
// for administrators and ops (whose groups the hub forwards), else the
// grants on host://<hex>, and at least view for whoever reaches the
// facet.
func (h *hostsFacet) level(ctx context.Context, x api.Host, c facet.Caller) api.Level {
	if c.Local {
		return api.LevelManage
	}
	for _, g := range c.Groups {
		if g == "group:admin" || g == "group:ops" {
			return api.LevelManage
		}
	}
	l, err := h.d.Platform.Access().Level(ctx, c.Principal, Resource(x.ID))
	if err != nil || l < api.LevelView {
		return api.LevelView
	}
	return l
}

// Resource is a host's resource for grants: host://<32 hex digits>.
func Resource(id [16]byte) string { return "host://" + hex.EncodeToString(id[:]) }

func (h *hostsFacet) info(ctx context.Context, x api.Host, c facet.Caller) value.Struct {
	labels := map[string]any{}
	for k, v := range x.Labels {
		labels[k] = v
	}
	level := "Level." + h.level(ctx, x, c).String()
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

// InviteLife bounds a host invite: an hour by default, a day at most.
const (
	InviteLife    = time.Hour
	MaxInviteLife = 24 * time.Hour
)

// invite adds a host, pending, with a one-time invite for rookery host
// join. Its hub link comes when it joins.
func (h *hostsFacet) invite(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := h.t.Fields("HostInviteRequest", in)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(sval.String(r, "name"))
	if !validName(name) {
		return nil, h.t.Invalid([]string{"name"}, "a host's name is 1 to 63 letters, digits and -, starting with a letter or digit")
	}
	typ := api.HostType(h.t.EnumName(r["type"]))
	switch typ {
	case api.HostManaged, api.HostNode, api.HostWorkstation:
	default:
		return nil, h.t.Invalid([]string{"type"}, "a host is managed, node or workstation")
	}
	life := InviteLife
	if ms := sval.Uint(r, "expiresInMs"); ms > 0 {
		life = time.Duration(ms) * time.Millisecond
	}
	if life > MaxInviteLife {
		return nil, h.t.Invalid([]string{"expiresInMs"}, "a host invite works for a day at most")
	}
	var mesh *authority.Authority
	if h.d.Mesh != nil {
		mesh = h.d.Mesh()
	}
	if mesh == nil {
		return nil, h.t.Error(status.FailedPrecondition, "this server has no mesh to invite hosts to", "precondition", "Precondition",
			map[string]any{"reason": "hosts.no_mesh", "message": "this server has no mesh to invite hosts to"})
	}
	if _, err := h.d.Platform.Hosts().GetByName(ctx, name); err == nil {
		return nil, &session.Error{Code: status.AlreadyExists, Message: "a host named " + name + " exists"}
	}
	x, err := h.d.Platform.Hosts().Create(ctx, api.Host{Name: name, Type: typ, Labels: sval.StringMap(r["labels"])})
	if errors.Is(err, api.ErrExists) {
		return nil, &session.Error{Code: status.AlreadyExists, Message: "a host named " + name + " exists"}
	}
	if err != nil {
		return nil, err
	}
	c := h.d.Caller(ctx, call)
	id := x.ID
	inv, err := mesh.NewInvite(ctx, authority.InviteRequest{Kind: "host", Label: name, Host: &id, Life: life, By: c.Principal})
	if err != nil {
		_ = h.d.Platform.Hosts().Remove(ctx, x.ID)
		return nil, err
	}
	if !c.Local && strings.HasPrefix(c.Principal, "user:") {
		_ = h.d.Platform.Access().SetOwner(ctx, Resource(x.ID), c.Principal)
	}
	iv := h.t.MustStruct("Invite", map[string]any{"id": value.UUID(inv.ID), "kind": h.t.Enum("InviteKind.host"), "token": inv.Token,
		"expiresAt": inv.ExpiresAt, "uses": uint64(inv.Uses)})
	return h.t.Struct("HostInvited", map[string]any{"host": h.info(ctx, x, c), "invite": iv})
}

func validName(s string) bool {
	if s == "" || len(s) > 63 || s[0] == '-' {
		return false
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-'
		if !ok {
			return false
		}
	}
	return true
}
