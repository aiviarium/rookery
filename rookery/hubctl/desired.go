package hubctl

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/rk"
)

// RookeryNode is the node ID of `rookery serve`.
const RookeryNode = "rookery"

// ReleaseFacet offers the server's program, which hosts update their
// rookeryd to.
const ReleaseFacet = "rookery.release"

// SecretPrefix starts the name of every hub secret Rookery stores, so it
// can tell its own (and remove those no document refers to) from others.
const SecretPrefix = "rk-"

// BuiltinGrants are the grants every document carries, besides those in
// the store. node:rookery administers the hub; the roles of the identity
// provider's Rookery project become groups (group:admin, group:ops,
// group:member) at the hub.
var BuiltinGrants = []rk.Grant{
	{Principal: "node:rookery", Facet: "sparrow.hub.admin", Level: "manage"},
	{Principal: "node:rookery", Facet: "host.*", Level: "manage"},
	{Principal: "group:admin", Facet: "rookery.*", Level: "manage"},
	{Principal: "group:admin", Facet: "host.*", Level: "manage"},
	// Admins adopt programs that ask to become nodes, and mint tokens
	// that let them in without asking.
	{Principal: "group:admin", Facet: "sparrow.hub.enroll", Level: "manage"},
	{Principal: "group:ops", Facet: "rookery.*", Level: "use"},
	{Principal: "group:ops", Facet: "host.*", Level: "manage"},
	// Members list and read hosts (Hosts.list and get are use methods);
	// Rookery checks their level on each host.
	{Principal: "group:member", Facet: "rookery.hosts", Level: "use"},
	// Members make machines with the provisioners of the hosts they were
	// granted use on, and see only those and their own machines.
	{Principal: "group:member", Facet: "rookery.provisioners", Level: "use"},
	{Principal: "group:member", Facet: "rookery.machines", Level: "use"},
	// Members run services on the hosts they were granted manage on, and
	// see only those.
	{Principal: "group:member", Facet: "rookery.services", Level: "use"},
	// Plugins' facets (rookery.p.<plugin>) are for everyone signed in;
	// their methods of level admin are marked manage.
	{Principal: "group:member", Facet: "rookery.p.*", Level: "use"},
	// The console's views hold only what the caller may view, and the
	// facet ships the console's web module.
	{Principal: "group:member", Facet: "rookery.console", Level: "use"},
	// Platform facets: each enforces per-resource access, ownership,
	// caller namespace or admin gates on its own methods. Admin-only
	// and ops-only facets (audit, plugins, profiles, release) stay out.
	{Principal: "group:member", Facet: "rookery.access", Level: "use"},
	{Principal: "group:member", Facet: "rookery.blobs", Level: "use"},
	{Principal: "group:member", Facet: "rookery.connections", Level: "use"},
	{Principal: "group:member", Facet: "rookery.data", Level: "use"},
	{Principal: "group:member", Facet: "rookery.documents", Level: "use"},
	{Principal: "group:member", Facet: "rookery.entities", Level: "use"},
	{Principal: "group:member", Facet: "rookery.events", Level: "use"},
	{Principal: "group:member", Facet: "rookery.issues", Level: "use"},
	{Principal: "group:member", Facet: "rookery.jobs", Level: "use"},
	{Principal: "group:member", Facet: "rookery.messages", Level: "use"},
	{Principal: "group:member", Facet: "rookery.notify", Level: "use"},
	{Principal: "group:member", Facet: "rookery.schedules", Level: "use"},
	{Principal: "group:member", Facet: "rookery.secrets", Level: "use"},
	{Principal: "group:member", Facet: "rookery.settings", Level: "use"},
	{Principal: "group:member", Facet: "rookery.sources", Level: "use"},
	{Principal: "group:member", Facet: "rookery.spaces", Level: "use"},
	{Principal: "group:member", Facet: "rookery.storage", Level: "use"},
	{Principal: "group:member", Facet: "rookery.topics", Level: "use"},
	{Principal: "group:member", Facet: "rookery.users", Level: "use"},
	// Joining the mesh works before anyone signs in: the invite is the
	// capability, and the facet lets an anonymous caller only join.
	{Principal: "*", Facet: "rookery.mesh", Level: "use"},
}

// RoleLevel is the level a caller's groups give everywhere under a facet
// name, such as host.<hex> or rookery.provisioners: the highest of the
// blanket grants in BuiltinGrants (those on a prefix, name.*) that match
// it. Rookery's own checks on hosts, provisioners and machines start
// from it, so a role's levels are written down once, here.
func RoleLevel(groups []string, facet string) rk.Level {
	l := rk.LevelNone
	for _, g := range BuiltinGrants {
		prefix, blanket := strings.CutSuffix(g.Facet, "*")
		if !blanket || prefix == "" || !strings.HasPrefix(facet, prefix) || !slices.Contains(groups, g.Principal) {
			continue
		}
		if gl, ok := rk.ParseLevel(g.Level); ok && gl > l {
			l = gl
		}
	}
	return l
}

// Desired computes the hub's document from the platform's state: a node
// for every hub link, the grants, and the interfaces Rookery's facets
// implement, with the earlier ones that nodes claim. It is a pure function
// of the state and the claims, so the same input always gives the same
// document, and an unchanged document is never committed.
func Desired(ctx context.Context, p rk.State, claimed Claims) (*admin.Config, error) {
	links, err := p.HubLinks().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("hub links: %w", err)
	}
	stored, err := p.Grants().List(ctx)
	if err != nil {
		return nil, fmt.Errorf("grants: %w", err)
	}
	cfg := admin.EmptyConfig()
	for _, l := range links {
		cfg.Nodes[l.Node] = &admin.NodeConfig{Link: admin.DialIn(l.SecretName)}
	}
	if _, ok := cfg.Nodes[RookeryNode]; !ok {
		return nil, errors.New("there is no hub link for node rookery")
	}
	hostGrants, err := HostGrants(ctx, p, links)
	if err != nil {
		return nil, err
	}
	gs, err := grants(append(append(append([]rk.Grant{}, BuiltinGrants...), stored...), hostGrants...))
	if err != nil {
		return nil, err
	}
	cfg.Extensions = map[string][]byte{
		hub.PolicyExtension:     hub.EncodeGrants(gs),
		hub.InterfacesExtension: InterfaceList(claimed),
	}
	return cfg, nil
}

// HostGrants are the hub grants of each host's node, from the grants on
// host://<hex>: the host's facet and its services' facets
// (host.<hex>.svc.…), at the level granted, and manage for its owner.
func HostGrants(ctx context.Context, p rk.State, links []rk.HubLink) ([]rk.Grant, error) {
	var out []rk.Grant
	for _, l := range links {
		hexID, ok := strings.CutPrefix(l.Node, "host.")
		if !ok {
			continue
		}
		// Each host fetches the server's program to update its rookeryd.
		out = append(out, rk.Grant{Principal: "node:" + l.Node, Facet: ReleaseFacet, Level: "use"})
		rg, err := p.Access().Grants(ctx, "host://"+hexID)
		if errors.Is(err, rk.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("grants of %s: %w", l.Node, err)
		}
		add := func(principal string, level rk.Level) {
			if principal == "" || level == rk.LevelNone {
				return
			}
			out = append(out, rk.Grant{Principal: principal, Facet: l.Node, Level: level.String()},
				rk.Grant{Principal: principal, Facet: l.Node + ".*", Level: level.String()})
		}
		if rg.Owner != "" {
			add(rg.Owner, rk.LevelManage)
		}
		for _, g := range append(append([]rk.ResourceGrant{}, rg.Grants...), rg.Inherited...) {
			add(g.Principal, g.Level)
		}
	}
	return out, nil
}

// grants merges grants to the highest level per principal and facet, in
// a stable order.
func grants(in []rk.Grant) ([]hub.Grant, error) {
	best := map[[2]string]hub.Level{}
	for _, g := range in {
		l, err := hub.ParseLevel(g.Level)
		if err != nil {
			return nil, fmt.Errorf("grant of %s on %s: %w", g.Principal, g.Facet, err)
		}
		k := [2]string{g.Principal, g.Facet}
		if l > best[k] {
			best[k] = l
		}
	}
	out := make([]hub.Grant, 0, len(best))
	for k, l := range best {
		out = append(out, hub.Grant{Principal: k[0], Facet: k[1], Level: l})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Principal != out[j].Principal {
			return out[i].Principal < out[j].Principal
		}
		return out[i].Facet < out[j].Facet
	})
	return out, nil
}

// Claims are the interface hashes that facets of nodes claim (implements),
// as keys: the hashes a node's facet implements, verified or quarantined.
type Claims map[string]struct{}

// Add notes a claimed hash.
func (c Claims) Add(hash []byte) {
	if len(hash) > 0 {
		c[string(hash)] = struct{}{}
	}
}

// Equal reports whether two sets hold the same hashes.
func (c Claims) Equal(o Claims) bool {
	if len(c) != len(o) {
		return false
	}
	for k := range c {
		if _, ok := o[k]; !ok {
			return false
		}
	}
	return true
}

// InterfaceList is the value of ref.interfaces: every interface document
// in interfaces/, so the hub checks the implements claims of Rookery's
// facets and of hosts' (core 10.3), and those earlier documents of the
// interfaces hosts implement (interfaces.Previous) that a node's facet
// claims, so a host whose rookeryd predates an additive change still
// links and can be updated. A host that claims an earlier document the
// hub does not hold is quarantined first; the controller sees the claim
// and adds the document at its next reconcile. Only claimed documents go
// in, as every earlier document together would outgrow a message.
func InterfaceList(claimed Claims) []byte {
	prev, err := interfaces.Previous()
	if err != nil {
		panic(fmt.Sprintf("the earlier interface documents: %v", err))
	}
	b, err := publishedList(interfaces.All(), prev, claimed)
	if err != nil {
		panic(err.Error())
	}
	return b
}

// publishedList encodes the current documents and those of prev whose
// hash is claimed.
func publishedList(all []*interfaces.Def, prev []*schema.Interface, claimed Claims) ([]byte, error) {
	var docs [][]byte
	for _, d := range all {
		enc, err := d.Interface().CanonicalBytes()
		if err != nil {
			return nil, fmt.Errorf("interface %s: %w", d.ID(), err)
		}
		docs = append(docs, enc)
	}
	for _, p := range prev {
		h, err := p.Hash()
		if err != nil {
			return nil, fmt.Errorf("interface %s %s: %w", p.Name, p.Version, err)
		}
		if _, ok := claimed[string(h)]; !ok {
			continue
		}
		enc, err := p.CanonicalBytes()
		if err != nil {
			return nil, fmt.Errorf("interface %s %s: %w", p.Name, p.Version, err)
		}
		docs = append(docs, enc)
	}
	b := cbor.AppendArrayHead(nil, len(docs))
	for _, enc := range docs {
		b = cbor.AppendBytes(b, enc)
	}
	return b, nil
}

// MergeInterfaces adds the documents of the CBOR list more to the list
// base (both of the form of ref.interfaces), leaving out each one base
// holds already. More comes from plugins, which never bring rookery.* or
// sparrow.* (plugindef checks it when a plugin is evaluated).
func MergeInterfaces(base, more []byte) ([]byte, error) {
	var docs [][]byte
	seen := map[string]bool{}
	for _, l := range [][]byte{base, more} {
		if len(l) == 0 {
			continue
		}
		d := cbor.NewDecoder(l)
		n, err := d.ArrayHead()
		if err != nil {
			return nil, err
		}
		for range n {
			b, err := d.Bytes()
			if err != nil {
				return nil, err
			}
			if !seen[string(b)] {
				seen[string(b)] = true
				docs = append(docs, b)
			}
		}
	}
	out := cbor.AppendArrayHead(nil, len(docs))
	for _, b := range docs {
		out = cbor.AppendBytes(out, b)
	}
	return out, nil
}

// EnsureLink returns a node's hub link, making one with a new credential
// when there is none.
func EnsureLink(ctx context.Context, p rk.State, nodeID string) (rk.HubLink, error) {
	l, err := p.HubLinks().Get(ctx, nodeID)
	if err == nil {
		return l, nil
	}
	if !errors.Is(err, rk.ErrNotFound) {
		return l, err
	}
	l = NewLink(nodeID)
	if err := p.HubLinks().Put(ctx, l); err != nil {
		return l, err
	}
	return l, nil
}

// NewLink makes a link with a new random credential and secret name.
func NewLink(nodeID string) rk.HubLink {
	cred := make([]byte, 32)
	name := make([]byte, 6)
	if _, err := rand.Read(cred); err != nil {
		panic(err)
	}
	_, _ = rand.Read(name)
	return rk.HubLink{Node: nodeID, SecretName: SecretPrefix + hex.EncodeToString(name), Credential: []byte(hex.EncodeToString(cred))}
}
