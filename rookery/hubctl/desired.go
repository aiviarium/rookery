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
	"github.com/aiviarium/sparrow/go/adminiface"
	"github.com/aiviarium/sparrow/go/names"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/rk"
)

// SliceID is Rookery's slice of the hub's document: its nodes and the
// grants on its facets (Scope), which node rookery controls through the
// slice facet SliceFacet. Everything else in the hub's document is the
// hub administrator's, but for HubGrants.
const SliceID = "rookery"

// SliceFacet is the facet node rookery commits its slice through.
const SliceFacet = adminiface.SliceFacetPrefix + SliceID

// Scope is the slice's scope.
var Scope = []string{"rookery.*", "host.*"}

// RookeryNode is the node ID of `rookery serve`.
const RookeryNode = "rookery"

// ReleaseFacet offers the server's program, which hosts update their
// rookeryd to.
const ReleaseFacet = "rookery.release"

// SecretPrefix starts the name of every hub secret Rookery stores, so it
// can tell its own (and remove those no document refers to) from others.
const SecretPrefix = "rk-"

// Roles of the identity provider's Rookery project: they become groups
// at the hub, group:<role>@<issuer ID>.
const (
	RoleAdmin  = "admin"
	RoleOps    = "ops"
	RoleMember = "member"
)

// BuiltinGrants are the grants every slice document carries, besides those
// in the store. node:rookery manages the hosts; the roles of the identity
// provider's Rookery project become groups at the hub, named for the
// issuer (names.IssuerGroup). With no issuer (issuerID is empty: sign-in
// is off) no group exists and the grants for groups are left out.
func BuiltinGrants(issuerID string) []rk.Grant {
	out := []rk.Grant{
		{Principal: "node:rookery", Facet: "host.*", Level: "manage"},
	}
	if issuerID == "" {
		return out
	}
	g := func(role string) string { return names.IssuerGroup(issuerID, role) }
	out = append(out, []rk.Grant{
		{Principal: g(RoleAdmin), Facet: "rookery.*", Level: "manage"},
		{Principal: g(RoleAdmin), Facet: "host.*", Level: "manage"},
		{Principal: g(RoleOps), Facet: "rookery.*", Level: "use"},
		{Principal: g(RoleOps), Facet: "host.*", Level: "manage"},
		// Members list and read hosts (Hosts.list and get are use methods);
		// Rookery checks their level on each host.
		{Principal: g(RoleMember), Facet: "rookery.hosts", Level: "use"},
		// Members make machines with the provisioners of the hosts they were
		// granted use on, and see only those and their own machines.
		{Principal: g(RoleMember), Facet: "rookery.provisioners", Level: "use"},
		{Principal: g(RoleMember), Facet: "rookery.machines", Level: "use"},
		// Members run services on the hosts they were granted manage on, and
		// see only those.
		{Principal: g(RoleMember), Facet: "rookery.services", Level: "use"},
		// Rookery's own facets that members use: each enforces per-resource
		// access, ownership or admin gates on its own methods.
		{Principal: g(RoleMember), Facet: "rookery.access", Level: "use"},
		{Principal: g(RoleMember), Facet: "rookery.jobs", Level: "use"},
		{Principal: g(RoleMember), Facet: "rookery.secrets", Level: "use"},
		// A person's own credentials are use methods of the accounts; the
		// methods on other accounts are manage.
		{Principal: g(RoleMember), Facet: "rookery.accounts", Level: "use"},
	}...)
	// The platform's facets check each person's level on what they touch.
	for _, f := range PlatformFacets {
		out = append(out, rk.Grant{Principal: g(RoleMember), Facet: f, Level: "use"})
	}
	return out
}

// PlatformFacets are the platform's facets of node rookery, which every
// member uses.
var PlatformFacets = []string{"rookery.apps", "rookery.blobs", "rookery.data", "rookery.directory", "rookery.documents", "rookery.documents.files", "rookery.entities",
	"rookery.events", "rookery.groups", "rookery.messages", "rookery.notify", "rookery.settings", "rookery.spaces", "rookery.storage", "rookery.users"}

// RoleLevel is the level a caller's groups give everywhere under a facet
// name, such as host.<hex> or rookery.provisioners: the highest of the
// blanket grants in BuiltinGrants (those on a prefix, name.*) that match
// it. Rookery's own checks on hosts, provisioners and machines start
// from it, so a role's levels are written down once, here. A group counts
// for the issuer it names.
func RoleLevel(groups []string, facet string) rk.Level {
	l := rk.LevelNone
	for _, grp := range groups {
		issuer, ok := names.IssuerOf(grp)
		if !ok {
			continue
		}
		for _, g := range BuiltinGrants(issuer) {
			prefix, blanket := strings.CutSuffix(g.Facet, "*")
			if !blanket || prefix == "" || !strings.HasPrefix(facet, prefix) || g.Principal != grp {
				continue
			}
			if gl, ok := rk.ParseLevel(g.Level); ok && gl > l {
				l = gl
			}
		}
	}
	return l
}

// AdministratorGrants are the grants of the one administrator where nobody
// signs in (Options.Administrator): manage on everything of Rookery's.
func AdministratorGrants(principal string) []rk.Grant {
	if principal == "" {
		return nil
	}
	return []rk.Grant{
		{Principal: principal, Facet: "rookery.*", Level: "manage"},
		{Principal: principal, Facet: "host.*", Level: "manage"},
	}
}

// HubGrants are the grants Rookery needs in the hub's document, outside its
// scope: node rookery controls its slice, and admins adopt programs that
// ask to become nodes and mint tokens that let them in without asking.
func HubGrants(issuerID string) []admin.Grant {
	out := []admin.Grant{{Principal: "node:" + RookeryNode, Target: SliceFacet, Level: admin.LevelManage}}
	if issuerID != "" {
		out = append(out, admin.Grant{Principal: names.IssuerGroup(issuerID, RoleAdmin), Target: "sparrow.hub.enroll", Level: admin.LevelManage})
	}
	return out
}

// Hosted are the protocols the hub hosts besides Sparrow, all of them
// (rookery.clients.bridges.hosted_protocols).
var Hosted = []admin.Protocol{admin.HTTP, admin.JSONRPC, admin.GRPC, admin.GRPCWeb, admin.Connect}

// HubDocument is have, the hub's document, with Rookery's part: its slice,
// every hosted protocol and HubGrants, the grants of an issuer other than issuerID that Rookery
// put there before gone, and without the nodes and grants in the slice's
// scope, which the whole document Rookery committed before held. It is
// nil when have needs no change.
func HubDocument(have *admin.Config, issuerID string) *admin.Config {
	want := have.Clone()
	if want.Slices == nil {
		want.Slices = map[string]*admin.Slice{}
	}
	want.Slices[SliceID] = &admin.Slice{Scope: slices.Clone(Scope)}
	if want.Host == nil {
		want.Host = &admin.Hosting{}
	}
	want.Host.Protocols = slices.Clone(Hosted)
	for id := range want.Nodes {
		if names.InScope(Scope, id) {
			delete(want.Nodes, id)
		}
	}
	ours := HubGrants(issuerID)
	want.Grants = slices.DeleteFunc(want.Grants, func(g admin.Grant) bool {
		return names.TargetInScope(Scope, g.Target) || (g.Principal == "node:"+RookeryNode && g.Target == "sparrow.hub.admin") ||
			(g.Target == "sparrow.hub.enroll" && strings.HasPrefix(g.Principal, "group:"+RoleAdmin+"@") && !slices.Contains(ours, g))
	})
	for _, g := range ours {
		if !slices.Contains(want.Grants, g) {
			want.Grants = append(want.Grants, g)
		}
	}
	if want.Equal(have) {
		return nil
	}
	return want
}

// Desired computes Rookery's slice document from the platform's state: a node
// for every hub link, the grants (issuerID is the identity provider's, which
// names its groups, and administrator the one principal that administers
// where nobody signs in). Interface documents are not in it: each node brings
// those of its facets (sparrow.interfaceDocuments). It is a pure function
// of the state, so the same input always gives the same document, and an
// unchanged document is never committed.
func Desired(ctx context.Context, p rk.State, issuerID, administrator string) (*admin.Config, error) {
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
	named, err := NamedGrants(ctx, p)
	if err != nil {
		return nil, err
	}
	gs, err := grants(slices.Concat(BuiltinGrants(issuerID), AdministratorGrants(administrator), stored, hostGrants, named))
	if err != nil {
		return nil, err
	}
	// The slice grants only on its own facets; a stored grant outside them
	// (an administrator's from before the slice) stays out.
	cfg.Grants = slices.DeleteFunc(gs, func(g admin.Grant) bool { return !names.TargetInScope(Scope, g.Target) })
	return cfg, nil
}

// NamedGrants are the hub grants of the guests and programs that grants on
// resources name (rookery.hub.ownership.guests_and_programs): a guest and
// its peer use the facets a guest calls, and a program the platform's
// facets. Each of those facets checks what its caller may touch.
func NamedGrants(ctx context.Context, p rk.State) ([]rk.Grant, error) {
	var out []rk.Grant
	guests, err := p.Access().Named(ctx, "peer:")
	if err != nil {
		return nil, fmt.Errorf("the guests grants name: %w", err)
	}
	for _, g := range guests {
		hub, _, ok := api.GuestOf(g)
		if !ok {
			continue
		}
		for _, f := range api.GuestFacets() {
			out = append(out, rk.Grant{Principal: g, Facet: f, Level: "use"}, rk.Grant{Principal: "node:" + hub, Facet: f, Level: "use"})
		}
	}
	keys, err := p.Access().Named(ctx, "key:")
	if err != nil {
		return nil, fmt.Errorf("the programs grants name: %w", err)
	}
	for _, k := range keys {
		for _, f := range PlatformFacets {
			out = append(out, rk.Grant{Principal: k, Facet: f, Level: "use"})
		}
	}
	return out, nil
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
			// host.<hex>.* covers host.<hex> itself.
			out = append(out, rk.Grant{Principal: principal, Facet: l.Node + ".*", Level: level.String()})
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
func grants(in []rk.Grant) ([]admin.Grant, error) {
	best := map[[2]string]admin.Level{}
	for _, g := range in {
		l, err := admin.ParseLevel(g.Level)
		if err != nil {
			return nil, fmt.Errorf("grant of %s on %s: %w", g.Principal, g.Facet, err)
		}
		k := [2]string{g.Principal, g.Facet}
		if l > best[k] {
			best[k] = l
		}
	}
	out := make([]admin.Grant, 0, len(best))
	for k, l := range best {
		out = append(out, admin.Grant{Principal: k[0], Target: k[1], Level: l})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Principal != out[j].Principal {
			return out[i].Principal < out[j].Principal
		}
		return out[i].Target < out[j].Target
	})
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
