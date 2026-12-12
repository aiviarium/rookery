// Package hosts is the facet rookery.hosts (interface rookery.hosts@1):
// the hosts Rookery keeps, from the store, with each host's state as the
// hub reports its node. It serves list, get, getByName, invite, update,
// watch and remove (manage.go), and apply and rollout, which run as jobs
// (apply.go).
package hosts

import (
	"context"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hostassets"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/machine/seed"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Name is the facet's name.
const Name = "rookery.hosts"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build, Jobs: Jobs}

// NodeID is the hub node of a host: host. and the 32 hex digits of its id.
func NodeID(id [16]byte) string { return "host." + hex.EncodeToString(id[:]) }

type hostsFacet struct {
	d facet.Deps
	t *sval.Types
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	h := &hostsFacet{d: d, t: sval.New(conform.Facet(interfaces.Hosts, Name))}
	f, err := conform.Bind(interfaces.Hosts, Name, map[string]session.Handler{
		"Hosts.list":      session.HandlerFunc(h.list),
		"Hosts.get":       session.HandlerFunc(h.get),
		"Hosts.getByName": session.HandlerFunc(h.getByName),
		"Hosts.invite":    session.HandlerFunc(h.invite),
		"Hosts.update":    session.HandlerFunc(h.update),
		"Hosts.remove":    session.HandlerFunc(h.remove),
		"Hosts.watch":     session.HandlerFunc(h.watch),
		"Hosts.sshKey":    session.HandlerFunc(h.sshKey),
		"Hosts.probe":     session.HandlerFunc(h.probe),
		"Hosts.add":       session.HandlerFunc(h.addOverSSH),
		"Hosts.runAction": session.HandlerFunc(h.runAction),
		"Actions.apply":   session.HandlerFunc(h.applyHost),
		"Actions.rollout": session.HandlerFunc(h.rollout),

		"Actions.updateRookeryd": session.HandlerFunc(h.updateRookeryd),
	})
	if err != nil {
		return nil, err
	}
	// It brings the module for VS Code (rookery.hosts.host_clients.vscode_module).
	hostassets.AnnotateHosts(&f.Def)
	return f, nil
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
	aq := rk.HostQuery{Text: sval.String(q, "text"), Limit: int(sval.Uint(q, "limit"))}
	if after, ok := q["after"].([]byte); ok {
		aq.After = string(after)
	}
	for _, t := range sval.List(q, "types") {
		aq.Types = append(aq.Types, rk.HostType(h.t.EnumName(t)))
	}
	aq.Labels = sval.StringMap(q["labels"])
	var states []string
	for _, s := range sval.List(q, "states") {
		states = append(states, h.t.EnumName(s))
	}
	caller := h.d.Caller(ctx, call)
	if space, ok := q["space"].(value.UUID); ok {
		only, err := h.d.LinkedIDs(ctx, caller, space, "host")
		if errors.Is(err, rk.ErrNotFound) {
			return nil, h.t.NotFound("space", hex.EncodeToString(space[:]))
		}
		if err != nil {
			return nil, err
		}
		aq.Only = only
	}
	page, err := h.d.State.Hosts().List(ctx, aq)
	if err != nil {
		return nil, err
	}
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
	x, err := h.d.State.Hosts().Get(ctx, id)
	if errors.Is(err, rk.ErrNotFound) {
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
	x, err := h.d.State.Hosts().GetByName(ctx, name)
	if errors.Is(err, rk.ErrNotFound) {
		return nil, h.t.NotFound("host", name)
	}
	if err != nil {
		return nil, err
	}
	return h.info(ctx, x, h.d.Caller(ctx, call)), nil
}

// state is pending until the host's node has been seen at the hub.
func (h *hostsFacet) state(x rk.Host) string {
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

func (h *hostsFacet) level(ctx context.Context, x rk.Host, c rk.Actor) rk.Level {
	return h.d.HostLevel(ctx, x.ID, c)
}

// Resource is a host's resource for grants: host://<32 hex digits>.
func Resource(id [16]byte) string { return facet.HostResource(id) }

func (h *hostsFacet) info(ctx context.Context, x rk.Host, c rk.Actor) value.Struct {
	return h.t.MustStruct("HostInfo", h.infoFields(ctx, x, c))
}

// infoFields are a host's HostInfo, as fields.
func (h *hostsFacet) infoFields(ctx context.Context, x rk.Host, c rk.Actor) map[string]any {
	labels := map[string]any{}
	for k, v := range x.Labels {
		labels[k] = v
	}
	level := h.level(ctx, x, c)
	ps := profiles.Store{P: h.d.State}
	typ, rev := string(x.Type), x.ProfileRevision
	if rec, err := ps.Current(ctx, x); err == nil && rec.Revision > 0 {
		typ, rev = rec.Profile.Type, rec.Revision
	}
	f := map[string]any{
		"id":              value.UUID(x.ID),
		"name":            x.Name,
		"facet":           NodeID(x.ID),
		"filesFacet":      NodeID(x.ID) + ".files",
		"type":            h.t.Enum("HostType." + typ),
		"state":           h.t.Enum("HostState." + h.state(x)),
		"labels":          labels,
		"behind":          false,
		"profileRevision": rev,
		"sessions":        uint64(0),
		"createdAt":       x.CreatedAt,
		"level":           h.t.Enum("Level." + level.String()),
		"uri":             Resource(x.ID),
	}
	seen := x.LastSeenAt
	if h.d.Nodes != nil {
		if _, at, ok := h.d.Nodes.Node(NodeID(x.ID)); ok && !at.IsZero() {
			seen = &at
		}
		if qs := h.d.Nodes.Quarantined(NodeID(x.ID)); len(qs) > 0 {
			list := make([]any, 0, len(qs))
			for _, q := range qs {
				list = append(list, h.t.MustStruct("QuarantinedFacet", map[string]any{"facet": q.Facet, "reason": q.Reason}))
			}
			f["quarantined"] = list
		}
	}
	if seen != nil {
		f["lastSeenAt"] = *seen
	}
	h.agentFields(x, f)
	h.capabilityFields(ctx, x, h.state(x), level, f)
	// A space the caller may not view is left out, and a failure to read them leaves the record whole.
	if spaces, err := h.d.SpacesOf(ctx, c, Resource(x.ID)); err == nil && len(spaces) > 0 {
		ids := make([]any, len(spaces))
		for i, id := range spaces {
			ids[i] = value.UUID(id)
		}
		f["spaces"] = ids
	}
	if a, err := ps.Applied(ctx, x.ID); err == nil && a != nil {
		f["applied"] = h.t.MustStruct("AppliedInfo", map[string]any{"revision": a.Revision, "at": a.At, "ok": a.OK, "job": value.UUID(a.Job)})
	}
	return f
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
	if h.d.Single {
		if page, err := h.d.State.Hosts().List(ctx, rk.HostQuery{Limit: 1}); err != nil {
			return nil, err
		} else if len(page.Hosts) > 0 {
			return nil, h.single()
		}
	}
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := h.t.Fields("HostInviteRequest", in)
	if err != nil {
		return nil, err
	}
	binaryURL, sum, agent := sval.String(r, "binaryUrl"), sval.String(r, "sha256"), sval.String(r, "agent")
	if binaryURL != "" || sum != "" || agent != "" {
		// Checked before a host is added: a first-boot document that fetches
		// rookery from another address.
		if _, err := seed.UserData(seed.Options{BinaryURL: binaryURL, SHA256: sum, Invite: "x", Name: sval.String(r, "name"), Agent: agent}); err != nil {
			return nil, h.t.Invalid([]string{"binaryUrl"}, err.Error())
		}
	}
	life := InviteLife
	if ms := sval.Uint(r, "expiresInMs"); ms > 0 {
		life = time.Duration(ms) * time.Millisecond
	}
	if life > MaxInviteLife {
		return nil, h.t.Invalid([]string{"expiresInMs"}, "a host invite works for a day at most")
	}
	if h.d.EdgeURL == "" && !h.d.Single {
		return nil, h.noEdge()
	}
	c := h.d.Caller(ctx, call)
	dr, err := h.draft(r, c.Principal)
	if err != nil {
		return nil, err
	}
	x, err := h.add(ctx, dr)
	if err != nil {
		return nil, err
	}
	inv, exp, err := HostInvite(ctx, h.d, x, life)
	if err != nil {
		_ = h.d.State.Hosts().Remove(ctx, x.ID)
		return nil, h.t.Error(status.Unavailable, err.Error(), "unavailable", "Unavailable", map[string]any{"message": err.Error()})
	}
	if !c.Local && strings.HasPrefix(c.Principal, "user:") {
		_ = h.d.State.Access().SetOwner(ctx, Resource(x.ID), c.Principal)
	}
	h.audit(ctx, c, "host.invite", x, rk.Values{"type": string(x.Type)})
	token := inv.String()
	// The invite is named by its host: the hub's token has no id of its
	// own, and removing the pending host is how an invite is withdrawn.
	iv := h.t.MustStruct("Invite", map[string]any{"id": value.UUID(x.ID), "kind": h.t.Enum("InviteKind.host"), "token": token,
		"expiresAt": exp, "uses": uint64(1)})
	out := map[string]any{"host": h.info(ctx, x, c), "invite": iv}
	if h.d.Single {
		// Only the machine itself, where Rookery is, reaches the hub
		// (rookery.topology.single_machine_hosts).
		return h.t.Struct("HostInvited", out)
	}
	if binaryURL != "" {
		if ud, err := seed.UserData(seed.Options{BinaryURL: binaryURL, SHA256: sum, Invite: token, Name: x.Name, Agent: agent}); err == nil {
			out["cloudInit"] = ud
		}
	} else if ud, err := seed.HostUserData(x.Name, token); err == nil {
		out["cloudInit"] = ud
	}
	if line, err := seed.JoinScript(token); err == nil {
		out["joinScript"] = line
	}
	return h.t.Struct("HostInvited", out)
}

// draft reads a host to add from a HostInviteRequest or a
// HostAddRequest.
func (h *hostsFacet) draft(r map[string]any, by string) (Draft, error) {
	d := Draft{Name: sval.String(r, "name"), Type: rk.HostType(h.t.EnumName(r["type"])), Labels: sval.StringMap(r["labels"]), By: by}
	for _, v := range sval.List(r, "features") {
		if f, _ := v.(string); f != "" {
			d.Features = append(d.Features, f)
		}
	}
	for i, v := range sval.List(r, "featureUses") {
		fu, err := h.t.Fields("FeatureUse", v)
		if err != nil {
			return d, err
		}
		cfg, err := sval.ValuesIn(h.t, fu["config"])
		if err != nil {
			return d, h.t.Invalid([]string{"featureUses", strconv.Itoa(i), "config"}, err.Error())
		}
		if f := sval.String(fu, "feature"); f != "" {
			d.Uses = append(d.Uses, provision.FeatureUse{Feature: f, Config: cfg})
		}
	}
	return d, nil
}

// add is Add with its problems as call errors.
func (h *hostsFacet) add(ctx context.Context, dr Draft) (rk.Host, error) {
	x, err := Add(ctx, h.d, dr)
	var p *Problem
	if errors.As(err, &p) {
		if p.Code == status.AlreadyExists {
			return x, &session.Error{Code: status.AlreadyExists, Message: p.Message}
		}
		return x, h.t.Invalid(p.Path, p.Message)
	}
	return x, err
}

// Draft is a host to add.
type Draft struct {
	Name     string
	Type     rk.HostType
	Features []string
	// Uses are features with their config, after Features.
	Uses   []provision.FeatureUse
	Labels map[string]string
	// By is who adds it, for the profile's revision.
	By string
}

// Problem is why a draft is refused: InvalidArgument at Path, or
// AlreadyExists for a name in use.
type Problem struct {
	Code    status.Code
	Path    []string
	Message string
}

func (p *Problem) Error() string { return p.Message }

// Add adds a host, pending, with a profile of its features when it names
// any: what Hosts.invite and the local socket's Local.enrolNest share.
func Add(ctx context.Context, d facet.Deps, x Draft) (rk.Host, error) {
	name := strings.TrimSpace(x.Name)
	if !validName(name) {
		return rk.Host{}, &Problem{status.InvalidArgument, []string{"name"}, "a host's name is 1 to 63 letters, digits and -, starting with a letter or digit"}
	}
	switch x.Type {
	case rk.HostManaged, rk.HostNest, rk.HostWorkstation:
	default:
		return rk.Host{}, &Problem{status.InvalidArgument, []string{"type"}, "a host is managed, nest or workstation"}
	}
	exists := &Problem{Code: status.AlreadyExists, Message: "a host named " + name + " exists"}
	if _, err := d.State.Hosts().GetByName(ctx, name); err == nil {
		return rk.Host{}, exists
	}
	var features []provision.FeatureUse
	for _, f := range x.Features {
		features = append(features, provision.FeatureUse{Feature: f})
	}
	features = append(features, x.Uses...)
	draft := provision.Profile{Type: string(x.Type), Features: features}
	if len(features) > 0 {
		cat, _, err := d.Catalogue(ctx)
		if err != nil {
			return rk.Host{}, err
		}
		if probs := provision.Check(draft, cat); len(probs) > 0 {
			return rk.Host{}, &Problem{status.InvalidArgument, probs[0].Path, probs[0].Message}
		}
	}
	h, err := d.State.Hosts().Create(ctx, rk.Host{Name: name, Type: x.Type, Labels: x.Labels})
	if errors.Is(err, rk.ErrExists) {
		return rk.Host{}, exists
	}
	if err != nil {
		return rk.Host{}, err
	}
	if len(features) > 0 {
		if _, err := (profiles.Store{P: d.State}).Put(ctx, h, 0, draft, x.By); err != nil {
			_ = d.State.Hosts().Remove(ctx, h.ID)
			return rk.Host{}, err
		}
	}
	return h, nil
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

// single refuses a second host on a single machine, whose hub listens on
// loopback: the machine itself is its one host (rookery.topology.single_machine_hosts).
func (h *hostsFacet) single() error {
	const msg = "this is a single-machine install, whose hub listens on loopback only: more hosts need a server install"
	return h.t.Error(status.FailedPrecondition, msg, "precondition", "Precondition",
		map[string]any{"reason": "hosts.single_machine", "message": msg, "fix": "install a server with `rookery server install`"})
}

// noEdge refuses to invite a host to a server without an edge.
func (h *hostsFacet) noEdge() error {
	return h.t.Error(status.FailedPrecondition, errNoEdge.Error(), "precondition", "Precondition",
		map[string]any{"reason": "hosts.no_edge", "message": errNoEdge.Error(), "fix": "set the edge address with `rookery server edge ADDRESS`"})
}

// Forget removes a host with everything Rookery keeps for it: its
// certificates (revoked), its hub link, its grants and its profile. A
// host not there is no error. The link goes after the host record: the
// hub controller takes a hub node that has a host but no link for one the
// hub enrolled, so a link removed first is made again while the host
// is still there, and then stays.
func Forget(ctx context.Context, d facet.Deps, id [16]byte, by string) error {
	x, err := d.State.Hosts().Get(ctx, id)
	switch {
	case err == nil:
		if err := (profiles.Store{P: d.State}).Forget(ctx, x); err != nil {
			return err
		}
		_ = d.State.Access().Forget(ctx, Resource(id))
		if err := d.ForgetLinks(ctx, Resource(id)); err != nil {
			return err
		}
		if err := d.State.Hosts().Remove(ctx, id); err != nil && !errors.Is(err, rk.ErrNotFound) {
			return err
		}
	case !errors.Is(err, rk.ErrNotFound):
		return err
	}
	if err := d.State.HubLinks().Remove(ctx, NodeID(id)); err != nil && !errors.Is(err, rk.ErrNotFound) {
		return err
	}
	return nil
}
