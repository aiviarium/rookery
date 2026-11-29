package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.hosts@1: the hosts Rookery keeps, by id, with what it knows of
// each without asking the host. The data path (sessions, files, logs) goes
// to the host's own facet; this facet is for listing, naming, enrolling,
// actions, applying and roll-outs. Rookery checks the caller's level on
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
	hostInfo := b.Struct(130, "HostInfo", "A host as Rookery knows it.",
		F("id", HostId, "Its id."),
		F("name", String, "Its name, unique in the installation. It can change; the id cannot."),
		F("facet", String, "Its facet, host.<32 hex digits>."),
		F("type", hostType, "What Rookery does with it."),
		F("state", hostState, "Whether it is there."),
		F("labels", Labels, "Its labels."),
		O("address", String, "Its overlay address."),
		O("version", String, "The version of its rookeryd."),
		F("behind", Bool, "Whether its rookeryd is older than Rookery."),
		F("profileRevision", Uint, "Its profile's current revision."),
		O("applied", appliedInfo, "Its last apply."),
		O("resource", ResourceId, "The resource whose machine it is, when a provisioner made it."),
		F("sessions", Uint, "How many sessions run on it, by anyone."),
		O("lastSeenAt", Time, "When it was last connected."),
		F("createdAt", Time, "When it was added."),
		F("level", LevelT, "The caller's level on it."),
		O("problem", Precondition, "What is wrong with it, with what to do."))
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
	hostInvite := b.Struct(135, "HostInviteRequest", "A host to add, which joins with an invite.",
		F("name", String, "Its name."),
		F("type", hostType, "What Rookery does with it."),
		F("features", List(String), "Plugin features for its profile, as plugin/feature."),
		F("labels", Labels, "Its labels."),
		O("expiresInMs", Uint, "How long the invite works. An hour by default, a day at most."))
	hostInvited := b.Struct(136, "HostInvited", "A host added, waiting to join.",
		F("host", hostInfo, "The host, pending."),
		F("invite", invite, "The invite for rookery host join."))
	watchReq := b.Struct(137, "WatchHosts", "Which hosts to watch.",
		F("ids", List(HostId), "These hosts. Empty: every host the caller may view."))
	hostEvent := b.Union(138, "HostEvent", "A change to a host.",
		V("changed", hostInfo, "A host is new or changed; this is how it is now."),
		V("removed", HostId, "A host was removed, or the caller may no longer view it."),
		V("synced", Unit, "Every host as it was when the call started has been sent."))
	credential := b.Struct(139, "Credential", "A password Rookery made for an account on a host.",
		F("account", String, "The account."),
		F("password", String, "The password."))
	b.Service(0, "Hosts", "The hosts and their records.").
		Method(0, "list", hostQuery, hostPage, "The hosts the caller may view, by name.", idem).
		Method(1, "get", HostId, hostInfo, "One host.", idem, errs(notFound)).
		Method(2, "getByName", String, hostInfo, "One host by its name.", idem, errs(notFound)).
		Method(3, "update", hostUpdate, hostInfo, "Renames a host or changes its labels. Needs manage on it.", errs(notFound, denied, exists, invalid)).
		Method(4, "remove", removeHost, JobRef, "Removes a host with its grants, its certificate and its hub link, as a job. Needs manage on it.", errs(notFound, denied)).
		Method(5, "invite", hostInvite, hostInvited, "Adds a host, pending, with a one-time invite it joins with.", manage, errs(invalid, exists)).
		Method(6, "watch", watchReq, Stream(hostEvent), "The hosts as they are, then every change, until the caller ends the call.").
		Method(7, "credentials", HostId, List(credential), "The passwords Rookery made for a host's accounts. Needs manage on it.", idem, errs(notFound, denied))

	actReq := b.Struct(140, "ActRequest", "An action to run on a host.",
		F("host", HostId, "The host."),
		F("action", String, "The action, as actions gives it."),
		F("arguments", ValueMap, "Its arguments."))
	applyReq := b.Struct(141, "ApplyRequest", "An apply of a host's profile.",
		F("host", HostId, "The host."),
		F("check", Bool, "Only report what would change."),
		F("tags", List(String), "Only these tags. Empty: all."))
	rolloutReq := b.Struct(142, "RolloutRequest", "Applying many hosts.",
		F("hosts", List(HostId), "These hosts. Empty: every host that can be applied."),
		F("types", List(hostType), "Only hosts of these types. Empty: all."),
		F("batch", Uint, "How many hosts at a time. 0: one."),
		F("stopOnFailure", Bool, "Stop at the first host that fails."))
	b.Service(1, "Actions", "What can be done to a host, and applying it.").
		Method(20, "actions", HostId, List(ActionInfo), "Rookery's actions of a host and its controller's, each with its level and whether it can run now.", idem, errs(notFound)).
		Method(21, "act", actReq, ActionResult, "Runs an action of a host: one that changes something as a job, one that only reads at once.", errs(notFound, invalid, precondition, denied)).
		Method(22, "apply", applyReq, JobRef, "Builds the host's bundle and applies it on the host, as a job. Needs manage on it.", errs(notFound, precondition, denied)).
		Method(23, "rollout", rolloutReq, JobRef, "Applies many hosts, a batch at a time, as one job.", manage, errs(invalid))

	message := b.Struct(143, "HostMessage", "A message a host kept on its channel, as Rookery holds it.",
		F("id", UUID, "Its id."),
		F("host", HostId, "The host."),
		F("topic", String, "Its topic."),
		F("at", Time, "When it was published."),
		F("payload", ValueT, "What it says."),
		F("done", Bool, "Whether someone marked it done."))
	messageQuery := b.Struct(144, "MessageQuery", "Which messages, newest first.",
		O("host", HostId, "Only this host's."),
		O("topic", String, "Only topics that start with this."),
		O("done", Bool, "Only done, or only open ones."),
		pageLimit, pageAfter)
	messagePage := b.Struct(145, "MessagePage", "A page of messages, newest first.",
		F("messages", List(message), "The messages of hosts the caller may view."),
		pageNext)
	messageDone := b.Struct(146, "MessageDone", "Marking a message.",
		F("id", UUID, "The message."),
		F("done", Bool, "Done, or open again."))
	b.Service(2, "Messages", "What hosts kept on their channels.").
		Method(30, "list", messageQuery, messagePage, "Messages of the hosts the caller may view, newest first.", idem).
		Method(31, "setDone", messageDone, Unit, "Marks a message done, or open again. Needs manage on its host.", idem, errs(notFound, denied))

	registryKind := b.Enum(147, "RegistryKind", "What a registry serves.",
		E(131, "docker", "Container images."),
		E(132, "npm", "npm packages."),
		E(133, "pypi", "Python packages."),
		E(134, "maven", "Maven artifacts."))
	registry := b.Struct(148, "Registry", "A registry that hosts get a login for, and a mirror of.",
		F("name", String, "Its name."),
		F("kind", registryKind, "What it serves."),
		F("url", String, "Its address."),
		O("username", String, "The user name of its login."),
		F("hasPassword", Bool, "Whether a password is stored."),
		F("mirror", Bool, "Whether hosts use it as the mirror of its kind's public registry."))
	saveRegistry := b.Struct(149, "SaveRegistry", "A registry to add or change.",
		F("name", String, "Its name."),
		F("kind", registryKind, "What it serves."),
		F("url", String, "Its address."),
		O("username", String, "The user name."),
		O("password", Bytes, "The password or token. Absent: keep the stored one."),
		F("mirror", Bool, "Use it as a mirror."))
	registryChecked := b.Struct(150, "RegistryChecked", "Whether a registry takes its login.",
		F("ok", Bool, "Whether it does."),
		F("message", String, "What it answered."))
	b.Service(3, "Registries", "Registries whose logins Rookery sends to hosts.").
		Method(40, "list", Unit, List(registry), "The registries, without passwords.", idem).
		Method(41, "save", saveRegistry, registry, "Adds a registry or changes one. Hosts get it with their next secrets action or apply.", manage, errs(invalid)).
		Method(42, "remove", String, Unit, "Removes a registry with its login.", manage, idem).
		Method(43, "check", String, registryChecked, "Whether a registry answers and takes its login.", manage, errs(notFound))
}
