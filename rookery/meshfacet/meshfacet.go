// Package meshfacet is the facet rookery.mesh (interface rookery.mesh@1):
// the mesh's certificate authority, package authority, on Sparrow. Join is
// the one method a caller with no identity reaches (the hub grants use on
// it to everyone, and names such callers anon:public): the invite in
// the request is the capability. Everything else acts for the caller the
// hub named.
package meshfacet

import (
	"context"
	"encoding/hex"
	"errors"
	"github.com/aiviarium/sparrow/go/hub"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Name is the facet's name.
const Name = "rookery.mesh"

// Anonymous is the principal the hub gives a caller that presented no
// credential: a machine joining over its invite's certificate.
const Anonymous = hub.AnonymousPrincipal

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

type meshFacet struct {
	d facet.Deps
	t *sval.Types
}

// Build makes the facet. Without an authority (a server with no mesh) its
// methods answer unavailable.
func Build(d facet.Deps) (*node.Facet, error) {
	m := &meshFacet{d: d, t: sval.New(conform.Facet(interfaces.Mesh, Name))}
	h := map[string]session.Handler{
		"Invites.invite":  m.guard(m.invite),
		"Invites.list":    m.guard(m.listInvites),
		"Invites.revoke":  m.guard(m.revokeInvite),
		"Join.join":       m.guard(m.join),
		"Join.renew":      m.guard(m.renew),
		"Ca.status":       m.guard(m.status),
		"Ca.certificates": m.guard(m.certificates),
		"Ca.revoke":       m.guard(m.revoke),
		"Ca.revocations":  m.guard(m.revocations),
	}
	return conform.Bind(interfaces.Mesh, Name, h)
}

type handler func(ctx context.Context, a *authority.Authority, c rk.Actor, in any) (any, error)

// guard finds the authority, refuses anonymous callers everywhere but
// Join.join, and turns the authority's refusals into status codes.
func (m *meshFacet) guard(h handler) session.Handler {
	return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
		var a *authority.Authority
		if m.d.Mesh != nil {
			a = m.d.Mesh()
		}
		if a == nil {
			return nil, &session.Error{Code: status.Unavailable, Message: "this Rookery has no mesh yet"}
		}
		c := rk.Actor{Principal: "local", Local: true}
		if m.d.Caller != nil {
			c = m.d.Caller(ctx, call)
		}
		if c.Principal == Anonymous && call.Method().Name != "join" {
			return nil, &session.Error{Code: status.PermissionDenied, Message: "sign in first; only joining works without an identity"}
		}
		in, err := call.Input()
		if err != nil {
			return nil, err
		}
		out, err := h(ctx, a, c, in)
		return out, m.refusal(err)
	})
}

func (m *meshFacet) refusal(err error) error {
	if err == nil {
		return nil
	}
	var e *authority.Error
	if !errors.As(err, &e) {
		return err
	}
	switch e.Kind {
	case authority.Invalid:
		return m.t.Invalid(nil, e.Msg)
	case authority.Denied:
		return &session.Error{Code: status.PermissionDenied, Message: e.Msg}
	case authority.Exhausted:
		return &session.Error{Code: status.ResourceExhausted, Message: e.Msg}
	case authority.NotFound:
		return &session.Error{Code: status.NotFound, Message: e.Msg}
	case authority.Precondition:
		return &session.Error{Code: status.FailedPrecondition, Message: e.Msg}
	}
	return err
}

func (m *meshFacet) invite(ctx context.Context, a *authority.Authority, c rk.Actor, in any) (any, error) {
	f, err := m.t.Fields("PersonInvite", in)
	if err != nil {
		return nil, err
	}
	r := authority.InviteRequest{Kind: "person", Label: sval.String(f, "name"), Uses: int(sval.Uint(f, "uses")), By: c.Principal,
		Life: time.Duration(sval.Uint(f, "expiresInMs")) * time.Millisecond}
	inv, err := a.NewInvite(ctx, r)
	if err != nil {
		return nil, err
	}
	return m.inviteValue(inv), nil
}

func (m *meshFacet) inviteValue(inv *authority.Invite) value.Struct {
	return m.t.MustStruct("Invite", map[string]any{"id": value.UUID(inv.ID), "kind": m.t.Enum("InviteKind." + inv.Kind),
		"token": inv.Token, "expiresAt": inv.ExpiresAt, "uses": uint64(inv.Uses)})
}

func (m *meshFacet) listInvites(ctx context.Context, a *authority.Authority, _ rk.Actor, _ any) (any, error) {
	list, err := a.Invites(ctx)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, inv := range list {
		f := map[string]any{"id": value.UUID(inv.ID), "kind": m.t.Enum("InviteKind." + inv.Kind), "label": inv.Label,
			"createdAt": inv.CreatedAt, "createdBy": inv.CreatedBy, "expiresAt": inv.ExpiresAt, "uses": uint64(inv.Uses)}
		if inv.Host != nil {
			f["host"] = value.UUID(*inv.Host)
		}
		out = append(out, m.t.MustStruct("InviteInfo", f))
	}
	return out, nil
}

func (m *meshFacet) revokeInvite(ctx context.Context, a *authority.Authority, c rk.Actor, in any) (any, error) {
	id, ok := in.(value.UUID)
	if !ok {
		return nil, m.t.Invalid(nil, "an invite's id is a UUID")
	}
	return nil, a.RevokeInvite(ctx, id, c.Principal)
}

func (m *meshFacet) join(ctx context.Context, a *authority.Authority, _ rk.Actor, in any) (any, error) {
	f, err := m.t.Fields("JoinRequest", in)
	if err != nil {
		return nil, err
	}
	pub, _ := f["publicKey"].([]byte)
	j, err := a.Join(ctx, authority.JoinRequest{Token: sval.String(f, "invite"), PublicKey: pub, Hostname: sval.String(f, "hostname")})
	if err != nil {
		return nil, err
	}
	lhs := []any{}
	for _, l := range j.Lighthouses {
		pub := []any{}
		for _, p := range l.Public {
			pub = append(pub, p)
		}
		lhs = append(lhs, m.t.MustStruct("Lighthouse", map[string]any{"overlay": l.Overlay, "public": pub}))
	}
	hub := map[string]any{"url": j.Hub.URL, "pin": j.Hub.Pin}
	if j.Hub.WebSocketURL != "" {
		hub["webSocketUrl"] = j.Hub.WebSocketURL
	}
	names := map[string]any{}
	for k, v := range j.Names {
		names[k] = v
	}
	out := map[string]any{"certificate": m.certificate(j.Issued), "lighthouses": lhs, "hub": m.t.MustStruct("HubAccess", hub),
		"tlsCa": j.TLSCA, "names": names}
	if j.TLSCA == nil {
		out["tlsCa"] = []byte{}
	}
	if j.Host != nil {
		out["host"] = m.t.MustStruct("JoinedHost", map[string]any{"id": value.UUID(*j.Host), "credential": j.Credential})
	}
	if j.Identity != nil {
		out["identity"] = m.t.MustStruct("Identity", map[string]any{"issuer": j.Identity.Issuer, "clientId": j.Identity.ClientID})
	}
	return m.t.Struct("Joined", out)
}

func (m *meshFacet) certificate(iss *authority.Issued) value.Struct {
	cas := []any{}
	for _, c := range iss.CAs {
		cas = append(cas, pki.MustPEM(c))
	}
	groups := []any{}
	for _, g := range iss.Record.Groups {
		groups = append(groups, g)
	}
	fp, _ := hex.DecodeString(iss.Record.Fingerprint)
	return m.t.MustStruct("Certificate", map[string]any{"certificate": iss.PEM, "caCertificates": cas, "fingerprint": fp,
		"address": iss.Address.String(), "groups": groups, "notAfter": iss.Record.NotAfter})
}

func (m *meshFacet) renew(ctx context.Context, a *authority.Authority, c rk.Actor, in any) (any, error) {
	if c.Local {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "the local socket has no certificate to renew"}
	}
	f, err := m.t.Fields("RenewRequest", in)
	if err != nil {
		return nil, err
	}
	pub, _ := f["publicKey"].([]byte)
	cur, _ := f["current"].([]byte)
	iss, err := a.Renew(ctx, authority.RenewRequest{Principal: c.Principal, PublicKey: pub, Current: hex.EncodeToString(cur)})
	if err != nil {
		return nil, err
	}
	return m.certificate(iss), nil
}

func (m *meshFacet) status(ctx context.Context, a *authority.Authority, _ rk.Actor, _ any) (any, error) {
	st, err := a.Status(ctx)
	if err != nil {
		return nil, err
	}
	cas := []any{}
	for i, c := range a.CAs() {
		role := "CaRole.online"
		if i == 1 {
			role = "CaRole.offline"
		}
		fp, _ := hex.DecodeString(pki.Fingerprint(c))
		groups, nets := []any{}, []any{}
		for _, g := range c.Groups() {
			groups = append(groups, g)
		}
		for _, n := range c.Networks() {
			nets = append(nets, n.String())
		}
		cas = append(cas, m.t.MustStruct("CaInfo", map[string]any{"fingerprint": fp, "name": c.Name(), "role": m.t.Enum(role),
			"notBefore": c.NotBefore(), "notAfter": c.NotAfter(), "groups": groups, "networks": nets, "signing": i == 0}))
	}
	return m.t.Struct("CaStatus", map[string]any{"network": a.Config().Network.String(), "cas": cas,
		"issued": uint64(st.Issued), "revoked": uint64(st.Revoked)})
}

func (m *meshFacet) certificates(ctx context.Context, a *authority.Authority, _ rk.Actor, in any) (any, error) {
	f, err := m.t.Fields("CertificateQuery", in)
	if err != nil {
		return nil, err
	}
	q := rk.MeshCertQuery{Principal: sval.String(f, "principal"), Limit: int(sval.Uint(f, "limit"))}
	if e, ok := f["expired"].(bool); ok {
		q.Expired = e
	}
	if h, ok := f["host"].(value.UUID); ok {
		q.Owner = &rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: hex.EncodeToString(h[:])}
	}
	if after, ok := f["after"].([]byte); ok {
		q.After = string(after)
	}
	page, err := a.Certificates(ctx, q)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, c := range page.Certificates {
		out = append(out, m.certInfo(c))
	}
	res := map[string]any{"certificates": out}
	if page.Next != "" {
		res["next"] = []byte(page.Next)
	}
	return m.t.Struct("CertificatePage", res)
}

func (m *meshFacet) certInfo(c rk.MeshCertificate) value.Struct {
	fp, _ := hex.DecodeString(c.Fingerprint)
	groups := []any{}
	for _, g := range c.Groups {
		groups = append(groups, g)
	}
	f := map[string]any{"fingerprint": fp, "address": c.Address.String(), "groups": groups, "notBefore": c.NotBefore,
		"notAfter": c.NotAfter, "revoked": c.RevokedAt != nil}
	if h, ok := hostOf(c.Owner); ok {
		f["host"] = value.UUID(h)
	}
	if c.Principal != "" && !strings.HasPrefix(c.Principal, "node:") {
		f["principal"] = c.Principal
	}
	return m.t.MustStruct("CertificateInfo", f)
}

func hostOf(o rk.MeshOwner) ([16]byte, bool) {
	var id [16]byte
	if o.Kind != rk.MeshOwnerHost {
		return id, false
	}
	b, err := hex.DecodeString(o.ID)
	if err != nil || len(b) != 16 {
		return id, false
	}
	copy(id[:], b)
	return id, true
}

func (m *meshFacet) revoke(ctx context.Context, a *authority.Authority, c rk.Actor, in any) (any, error) {
	f, err := m.t.Fields("RevokeRequest", in)
	if err != nil {
		return nil, err
	}
	u, ok := f["target"].(value.Union)
	if !ok {
		return nil, m.t.Invalid([]string{"target"}, "say what to revoke")
	}
	var t authority.Target
	switch m.variant("RevokeTarget", u.Tag) {
	case "certificate":
		b, _ := u.Value.([]byte)
		t.Fingerprint = hex.EncodeToString(b)
	case "host":
		h, _ := u.Value.(value.UUID)
		id := [16]byte(h)
		t.Host = &id
	case "principal":
		t.Principal, _ = u.Value.(string)
	default:
		return nil, m.t.Invalid([]string{"target"}, "unknown target")
	}
	by := c.Principal
	rs, err := a.Revoke(ctx, t, by, sval.String(f, "reason"))
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, r := range rs {
		out = append(out, m.revocation(r))
	}
	return out, nil
}

func (m *meshFacet) variant(typ string, tag uint64) string {
	for _, td := range m.t.Facet().Types {
		if td.Name != typ {
			continue
		}
		for _, f := range td.Fields {
			if f.Tag == tag {
				return f.Name
			}
		}
	}
	return ""
}

func (m *meshFacet) revocation(c rk.MeshCertificate) value.Struct {
	fp, _ := hex.DecodeString(c.Fingerprint)
	f := map[string]any{"fingerprint": fp, "by": c.RevokedBy, "notAfter": c.NotAfter}
	if c.RevokedAt != nil {
		f["at"] = *c.RevokedAt
	}
	if h, ok := hostOf(c.Owner); ok {
		f["host"] = value.UUID(h)
	}
	if strings.HasPrefix(c.Principal, "user:") {
		f["principal"] = c.Principal
	}
	if c.Reason != "" {
		f["reason"] = c.Reason
	}
	return m.t.MustStruct("Revocation", f)
}

func (m *meshFacet) revocations(ctx context.Context, a *authority.Authority, _ rk.Actor, _ any) (any, error) {
	rs, err := a.Revocations(ctx)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, r := range rs {
		out = append(out, m.revocation(r))
	}
	return out, nil
}
