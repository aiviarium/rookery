package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.hosts@1: the hosts Rookery keeps, by id, with what it knows of
// each without asking the host. The data path (sessions, files, logs) goes
// to the host's own facet; this facet is for listing, naming, enrolling,
// removing, applying and roll-outs. Rookery checks the caller's level on
// host://<id> for every host-specific call; methods marked manage need
// manage on the facet, which only administrators hold.
func hostsDef(b *Builder) {
	hostTypesLib(b)
	invitesLib(b)
	hostState := b.Enum(128, "HostState", "Whether a host is there. Readers treat values they don't know as offline.",
		E(128, "pending", "Invited, not joined yet."),
		E(129, "online", "Its rookeryd is connected to the hub."),
		E(130, "offline", "Its rookeryd is not connected."))
	appliedInfo := b.Struct(129, "AppliedInfo", "The last apply of a host.",
		F("revision", Uint, "The profile revision applied."),
		F("at", Time, "When it ended."),
		F("ok", Bool, "Whether it succeeded."),
		O("job", JobId, "Its job."))
	quarantinedFacet := b.Struct(150, "QuarantinedFacet", "A facet of the host the hub quarantined rather than admitting, and why.",
		F("facet", String, "The quarantined facet's name."),
		F("reason", String, "Why the hub quarantined it."))
	hostInfo := b.Struct(130, "HostInfo", "A host as Rookery knows it.",
		F("id", HostId, "Its id."),
		F("name", String, "Its name, unique in the installation. It can change; the id cannot."),
		F("facet", String, "Its facet, host.<32 hex digits>."),
		F("type", hostType, "What Rookery does with it."),
		F("state", hostState, "Whether it is there."),
		F("labels", Labels, "Its labels."),
		O("address", String, "Its overlay address."),
		O("version", String, "The version of its rookeryd."),
		F("behind", Bool, "Whether its rookeryd is another build than the one the server offers for its system (rookery.release)."),
		F("profileRevision", Uint, "Its profile's current revision."),
		O("applied", appliedInfo, "Its last apply."),
		O("machine", MachineId, "The machine it is, when a provisioner made it."),
		F("sessions", Uint, "How many sessions run on it, by anyone."),
		O("lastSeenAt", Time, "When it was last connected."),
		F("createdAt", Time, "When it was added."),
		F("level", LevelT, "The caller's level on it."),
		O("problem", Precondition, "What is wrong with it, with what to do."),
		O("build", Bytes, "The SHA-256 of its rookeryd's program, once Rookery has read it."),
		O("arch", String, "Its architecture, such as amd64, once Rookery has read it."),
		O("quarantined", List(quarantinedFacet), "Facets of the host the hub quarantined rather than admitting, each with why."))
	hostQuery := b.Struct(131, "HostQuery", "Which hosts.",
		O("text", String, "Only those whose name contains this."),
		F("types", List(hostType), "Only these types. Empty: all."),
		F("states", List(hostState), "Only these states. Empty: all."),
		F("labels", Labels, "Only those with all these labels."),
		pageLimit, pageAfter)
	hostPage := b.Struct(132, "HostPage", "A page of hosts, by name.",
		F("hosts", List(hostInfo), "The hosts the caller may view."),
		pageNext)
	hostUpdate := b.Struct(133, "HostUpdate", "Changes to a host's record. Absent fields stay.",
		F("id", HostId, "The host."),
		O("name", String, "A new name."),
		O("labels", Labels, "New labels, replacing the old."))
	removeHost := b.Struct(134, "RemoveHost", "A host to remove.",
		F("id", HostId, "The host."),
		F("destroyMachine", Bool, "Also destroy its machine, when a provisioner made it."))
	featureUse := b.Struct(149, "FeatureUse", "A plugin feature for a new host's profile, as rookery.profiles has it.",
		F("feature", String, "The feature, as plugin/feature."),
		F("config", ValueMap, "Its config: a value of the feature's Config, by field name. A field left out takes its rookery.ui.default."))
	hostInvite := b.Struct(135, "HostInviteRequest", "A host to add, which joins with an invite.",
		F("name", String, "Its name."),
		F("type", hostType, "What Rookery does with it."),
		F("features", List(String), "Plugin features for its profile, as plugin/feature."),
		F("labels", Labels, "Its labels."),
		O("expiresInMs", Uint, "How long the invite works. An hour by default, a day at most."),
		O("featureUses", List(featureUse), "Plugin features with their config, after features, in this order."))
	hostInvited := b.Struct(136, "HostInvited", "A host added, waiting to join.",
		F("host", hostInfo, "The host, pending."),
		F("invite", invite, "The invite for rookery host join."),
		O("cloudInit", String, "A #cloud-config user-data document that installs Rookery and joins with the invite, for a new VM at a cloud provider or any image that runs cloud-init. A secret: it holds the invite."),
		O("joinScript", String, "A shell line that installs Rookery on any Linux machine and joins with the invite, run as root or with sudo. A secret: it holds the invite."))
	watchReq := b.Struct(137, "WatchHosts", "Which hosts to watch.",
		F("ids", List(HostId), "These hosts. Empty: every host the caller may view."))
	hostEvent := b.Union(138, "HostEvent", "A change to a host.",
		V("changed", hostInfo, "A host is new or changed; this is how it is now."),
		V("removed", HostId, "A host was removed, or the caller may no longer view it."),
		V("synced", Unit, "Every host as it was when the call started has been sent."))
	sshKey := b.Struct(144, "ServerSshKey", "The SSH key the server logs in to hosts with, made the first time it is asked for.",
		F("publicKey", String, "Its public half, an authorized_keys line to put on a host."),
		F("fingerprint", String, "Its SHA256 fingerprint."))
	sshTarget := b.Struct(145, "SshTarget", "A host's SSH server, as the server reaches it.",
		F("address", String, "Its name or address, with :port or not."),
		O("port", Uint, "Its port; 22, or the one in address, by default."))
	sshHostKey := b.Struct(146, "SshHostKey", "A host's SSH host key, as the server sees it, for someone to confirm.",
		F("address", String, "Where it was read: host:port."),
		F("algorithm", String, "Its type, such as ssh-ed25519."),
		F("fingerprint", String, "Its SHA256 fingerprint, as ssh-keygen -l shows it."),
		F("known", Bool, "Whether the server recorded this key for the address already."),
		F("changed", Bool, "Whether the server recorded another key for the address: logging in is refused until that record goes."),
		F("knownHostsFile", String, "Where the server records host keys."))
	hostAdd := b.Struct(147, "HostAddRequest", "A host to enrol over SSH from the server: the server logs in, copies rookery over and runs rookery host join with a one-time invite.",
		F("name", String, "Its name."),
		F("type", hostType, "What Rookery does with it."),
		F("features", List(String), "Plugin features for its profile, as plugin/feature."),
		F("labels", Labels, "Its labels."),
		O("featureUses", List(featureUse), "Plugin features with their config, after features, in this order."),
		F("target", sshTarget, "Its SSH server."),
		O("user", String, "Who to log in as; root by default. Another account needs sudo without a password, and becomes the agent account."),
		O("password", Bytes, "A password to log in with once, when the server's key is not on the host yet. It is used for this enrolment only, then forgotten: never stored, logged or passed on a command line. The server's key is installed with it."),
		F("hostKey", String, "The SHA256 fingerprint of the host key the caller confirmed, from probe. A host whose key the server has not recorded must answer with it."),
		O("agent", String, "The account sessions and files act as; by default the SSH user, or agent for root."))
	hostAdded := b.Struct(148, "HostAdded", "A host being enrolled over SSH.",
		F("host", hostInfo, "The host, pending until it joins."),
		F("job", JobRef, "The job that enrols it, applies it when its profile applies, and waits until it is online."))
	b.Service(0, "Hosts", "The hosts and their records.").
		Method(0, "list", hostQuery, hostPage, "The hosts the caller may view, by name.", idem).
		Method(1, "get", HostId, hostInfo, "One host.", idem, errs(notFound)).
		Method(2, "getByName", String, hostInfo, "One host by its name.", idem, errs(notFound)).
		Method(3, "update", hostUpdate, hostInfo, "Renames a host or changes its labels. Needs manage on it.", errs(notFound, denied, exists, invalid)).
		Method(4, "remove", removeHost, JobRef, "Removes a host with its grants, its certificate and its hub link, as a job. Needs manage on it.", errs(notFound, denied)).
		Method(5, "invite", hostInvite, hostInvited, "Adds a host, pending, with a one-time invite it joins with.", manage, errs(invalid, exists)).
		Method(6, "watch", watchReq, Stream(hostEvent), "The hosts as they are, then every change, until the caller ends the call.").
		Method(7, "sshKey", Unit, sshKey, "The server's SSH key, for a host's authorized_keys before add.", manage, errs(precondition)).
		Method(8, "probe", sshTarget, sshHostKey, "Reads a host's SSH host key without logging in, for the caller to confirm before add.", manage, errs(invalid, precondition)).
		Method(9, "add", hostAdd, hostAdded, "Adds a host, pending, and enrols it over SSH from the server, as a job. A host that does not join is removed again.", manage, errs(invalid, exists, precondition))

	applyReq := b.Struct(141, "ApplyRequest", "An apply of a host's profile.",
		F("host", HostId, "The host."),
		F("check", Bool, "Only report what would change."),
		F("tags", List(String), "Only these tags. Empty: all."))
	rolloutReq := b.Struct(142, "RolloutRequest", "Applying many hosts.",
		F("hosts", List(HostId), "These hosts. Empty: every host that can be applied."),
		F("types", List(hostType), "Only hosts of these types. Empty: all."),
		F("batch", Uint, "How many hosts at a time. 0: one."),
		F("stopOnFailure", Bool, "Stop at the first host that fails."))
	updateReq := b.Struct(143, "RookerydUpdateRequest", "Updating hosts' rookeryd to the server's build.",
		F("hosts", List(HostId), "These hosts. Empty: every online host the caller manages that is behind."),
		F("force", Bool, "Replace it even on hosts that run the server's build."))
	b.Service(1, "Actions", "Applying hosts and updating their rookeryd.").
		Method(22, "apply", applyReq, JobRef, "Builds the host's bundle and applies it on the host, as a job. Needs manage on it.", errs(notFound, precondition, denied)).
		Method(23, "rollout", rolloutReq, JobRef, "Applies many hosts, a batch at a time, as one job.", manage, errs(invalid)).
		Method(24, "updateRookeryd", updateReq, JobRef, "Updates the rookeryd of hosts to the server's build (Host.updateRookeryd), a few at a time, as one job. Needs manage on each host.", errs(notFound, denied, precondition))
}
