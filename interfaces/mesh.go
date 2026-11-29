package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.mesh@1: Rookery as the mesh's certificate authority. Invites let
// a machine join before anyone can sign in, renewals keep certificates
// short-lived, and revocation is the emergency brake.
//
// join is the one method meant for callers that have no identity yet:
// Rookery grants use on it to *, and the invite in the request is the
// capability. renew takes the identity from the call: a host renews as
// node:host.<id>, a person as user:<sub>, and Rookery fills in the address
// and groups from its own records, never from the request.
func meshDef(b *Builder) {
	invitesLib(b)
	personInvite := b.Struct(128, "PersonInvite", "An invite for a person's machine.",
		O("name", String, "Who it is for, for the list."),
		O("expiresInMs", Uint, "How long it works. A day by default and at most."),
		O("uses", Uint, "How many machines may join with it. 1 by default."))
	inviteInfo := b.Struct(129, "InviteInfo", "An invite, without its token.",
		F("id", UUID, "Its id."),
		F("kind", inviteKind, "Who it is for."),
		F("label", String, "Who it is for, by name, or the host it adds."),
		O("host", HostId, "The host, for a host invite."),
		F("createdAt", Time, "When it was made."),
		F("createdBy", Principal, "Who made it."),
		F("expiresAt", Time, "When it stops working."),
		F("uses", Uint, "How many times it can still be used."))
	joinReq := b.Struct(130, "JoinRequest", "Joining the mesh with an invite.",
		F("invite", String, "The invite's token."),
		F("publicKey", Bytes, "The Nebula public key the machine made. Its private key never leaves it."),
		O("hostname", String, "The machine's hostname, for the record."))
	lighthouse := b.Struct(131, "Lighthouse", "A Nebula lighthouse.",
		F("overlay", String, "Its overlay address."),
		F("public", List(String), "Where it is reached from outside, as host:port."))
	hubAccess := b.Struct(132, "HubAccess", "How to reach the hub over the mesh.",
		F("url", String, "Its WebTransport URL."),
		O("webSocketUrl", String, "Its WebSocket URL, the fallback."),
		F("pin", Bytes, "The SHA-256 of the hub's SubjectPublicKeyInfo."))
	joinedHost := b.Struct(133, "JoinedHost", "What a host gets on joining.",
		F("id", HostId, "Its id. Its node is host.<32 hex digits>."),
		F("credential", Bytes, "Its link credential for the hub, presented as [\"link\", credential]. A secret."))
	identity := b.Struct(134, "Identity", "Where people sign in.",
		F("issuer", String, "The OIDC issuer URL."),
		F("clientId", String, "The client ID for PKCE sign-in."))
	certificate := b.Struct(135, "Certificate", "A Nebula certificate Rookery signed.",
		F("certificate", Bytes, "The certificate."),
		F("caCertificates", List(Bytes), "The CAs to trust."),
		F("fingerprint", Bytes, "Its fingerprint."),
		F("address", String, "The overlay address it names."),
		F("groups", List(String), "The groups it names."),
		F("notAfter", Time, "When it expires."))
	joined := b.Struct(136, "Joined", "Everything a machine needs on the mesh.",
		F("certificate", certificate, "Its certificate."),
		F("lighthouses", List(lighthouse), "The lighthouses."),
		F("hub", hubAccess, "The hub."),
		F("tlsCa", Bytes, "The CA of TLS on the mesh, as PEM, to trust for the sign-in pages."),
		O("host", joinedHost, "For a host invite: its id and hub credential."),
		O("identity", identity, "For a person's invite: where to sign in."),
		O("names", Map(String, String), "The mesh's stable names, such as hub.mesh.internal, and their overlay addresses, for /etc/hosts or a resolver in the process. Rookery hands them out because the lighthouse's DNS serves only one name per host."))
	renewReq := b.Struct(137, "RenewRequest", "A new certificate for the caller.",
		F("publicKey", Bytes, "The new Nebula public key the caller made."),
		O("current", Bytes, "The fingerprint of the certificate being renewed. A person's machine names it, since a person may have several; the first renewal after joining claims the machine's certificate for the caller."))
	caRole := b.Enum(138, "CaRole", "Which CA.",
		E(128, "online", "Held by Rookery. Signs host, node, machine and user certificates."),
		E(129, "offline", "Held by the owner. Signs hub, rookery, lighthouse and ops certificates."))
	caInfo := b.Struct(139, "CaInfo", "A CA the mesh trusts.",
		F("fingerprint", Bytes, "Its fingerprint."),
		F("name", String, "Its name."),
		F("role", caRole, "Which CA it is."),
		F("notBefore", Time, "When it starts being valid."),
		F("notAfter", Time, "When it expires."),
		F("groups", List(String), "The groups it may sign."),
		F("networks", List(String), "The networks it may sign addresses in."),
		F("signing", Bool, "Whether Rookery signs with it now. False for a CA on its way in or out."))
	caStatus := b.Struct(140, "CaStatus", "The mesh's certificate authority.",
		F("network", String, "The overlay network, such as 10.42.0.0/16."),
		F("cas", List(caInfo), "The CAs every machine trusts."),
		F("issued", Uint, "How many certificates are valid now."),
		F("revoked", Uint, "How many are on the blocklist."))
	revokeTarget := b.Union(141, "RevokeTarget", "What to revoke.",
		V("certificate", Bytes, "One certificate, by fingerprint."),
		V("host", HostId, "Every certificate of a host."),
		V("principal", Principal, "Every certificate of a person."))
	revokeReq := b.Struct(142, "RevokeRequest", "A revocation.",
		F("target", revokeTarget, "What to revoke."),
		O("reason", String, "Why, for the record."))
	revocation := b.Struct(143, "Revocation", "A certificate on the blocklist.",
		F("fingerprint", Bytes, "The certificate."),
		O("host", HostId, "Its host."),
		O("principal", Principal, "Its person."),
		F("at", Time, "When it was revoked."),
		F("by", Principal, "Who revoked it."),
		O("reason", String, "Why."),
		F("notAfter", Time, "When the certificate expires anyway, after which the entry is dropped."))
	certInfo := b.Struct(144, "CertificateInfo", "A certificate Rookery signed.",
		F("fingerprint", Bytes, "Its fingerprint."),
		O("host", HostId, "Its host."),
		O("principal", Principal, "Its person."),
		F("address", String, "Its overlay address."),
		F("groups", List(String), "Its groups."),
		F("notBefore", Time, "When it was signed."),
		F("notAfter", Time, "When it expires."),
		F("revoked", Bool, "Whether it is on the blocklist."))
	certQuery := b.Struct(145, "CertificateQuery", "Which certificates, newest first.",
		O("host", HostId, "Only this host's."),
		O("principal", Principal, "Only this person's."),
		F("expired", Bool, "Also those that expired."),
		pageLimit, pageAfter)
	certPage := b.Struct(146, "CertificatePage", "A page of certificates.",
		F("certificates", List(certInfo), "The certificates."),
		pageNext)
	b.Service(0, "Invites", "One-time invites to join the mesh.").
		Method(0, "invite", personInvite, invite, "Makes an invite for a person's machine. Hosts get theirs from rookery.hosts.", manage, errs(invalid)).
		Method(1, "list", Unit, List(inviteInfo), "The invites that still work.", manage, idem).
		Method(2, "revoke", UUID, Unit, "Ends an invite that was not used up.", manage, idem)
	b.Service(1, "Join", "Getting onto the mesh and staying on it.").
		Method(10, "join", joinReq, joined, "Redeems an invite: signs a certificate for the caller's public key and says how to reach the hub.", errs(denied, invalid, exhausted)).
		Method(11, "renew", renewReq, certificate, "Signs a new certificate for the calling host or person, whose address and groups Rookery knows.", errs(denied, invalid, exhausted))
	b.Service(2, "Ca", "The certificate authority.").
		Method(20, "status", Unit, caStatus, "The CAs, the overlay network and how many certificates are valid.", idem).
		Method(21, "rotate", Unit, JobRef, "Rotates the online CA: adds a new one, re-issues every certificate, then drops the old one, as a job.", manage, errs(precondition)).
		Method(22, "certificates", certQuery, certPage, "The certificates Rookery signed.", manage, idem).
		Method(23, "revoke", revokeReq, List(revocation), "Puts certificates on the blocklist, which goes to every host at once.", manage, errs(notFound)).
		Method(24, "revocations", Unit, List(revocation), "The blocklist.", manage, idem)
}
