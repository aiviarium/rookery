package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.profiles@1: a host's profile is what an apply makes of it: its
// type, its plugin features and their arguments, and the role's settings.
// Profiles have revisions, and a change names the revision it was read at.
func profilesDef(b *Builder) {
	hostTypesLib(b)
	featureUse := b.Struct(128, "FeatureUse", "A plugin feature a profile applies.",
		F("feature", String, "The feature, as plugin/feature."),
		F("arguments", ValueMap, "The values of its arguments."))
	profile := b.Struct(129, "Profile", "A host's profile at one revision.",
		F("host", HostId, "The host."),
		F("revision", Uint, "Its revision. The first is 1."),
		F("type", hostType, "What Rookery does with the host."),
		F("features", List(featureUse), "The plugin features, in the order they apply."),
		F("settings", ValueMap, "The values of the role's settings, as the catalogue declares them."),
		F("updatedAt", Time, "When this revision was made."),
		F("updatedBy", Principal, "Who made it."))
	draft := b.Struct(130, "ProfileDraft", "A profile to check or store.",
		F("type", hostType, "What Rookery does with the host."),
		F("features", List(featureUse), "The plugin features."),
		F("settings", ValueMap, "The role's settings."))
	put := b.Struct(131, "PutProfile", "A new revision of a host's profile.",
		F("host", HostId, "The host."),
		F("base", Uint, "The revision the change was made from. A stale one fails with aborted."),
		F("profile", draft, "The profile."))
	check := b.Struct(132, "CheckProfile", "A profile to check against a host.",
		O("host", HostId, "The host it is for, when there is one."),
		F("profile", draft, "The profile."))
	revision := b.Struct(133, "ProfileRevision", "One revision of a profile.",
		F("revision", Uint, "Its number."),
		F("at", Time, "When it was made."),
		F("by", Principal, "Who made it."))
	at := b.Struct(134, "ProfileAt", "A profile at a revision.",
		F("host", HostId, "The host."),
		F("revision", Uint, "The revision."))
	historyReq := b.Struct(135, "HistoryRequest", "Revisions of a profile, newest first.",
		F("host", HostId, "The host."),
		O("before", Uint, "Only revisions before this one."),
		O("limit", Uint, "At most this many."))
	typeInfo := b.Struct(136, "TypeInfo", "A host type.",
		F("type", hostType, "The type."),
		F("label", String, "Its name for people."),
		F("description", String, "What it means."))
	featureInfo := b.Struct(137, "FeatureInfo", "A plugin feature a profile can list.",
		F("feature", String, "Its id, as plugin/feature."),
		F("plugin", PluginId, "Its plugin."),
		F("label", String, "Its name for people."),
		O("description", String, "What it installs."),
		F("arguments", List(Argument), "What it takes."),
		F("types", List(hostType), "The host types it applies to."),
		F("requires", List(String), "Features it needs before it."),
		F("offers", List(String), "Provisioner types it offers once applied on a node."))
	catalogue := b.Struct(138, "Catalogue", "What a profile can hold.",
		F("types", List(typeInfo), "The host types."),
		F("settings", List(Argument), "The role's settings."),
		F("features", List(featureInfo), "The features of the installed plugins."))
	b.Service(0, "Profiles", "Hosts' profiles and what they can hold.").
		Method(0, "get", HostId, profile, "A host's current profile. Needs view on it.", idem, errs(notFound)).
		Method(1, "getRevision", at, profile, "A host's profile at an earlier revision.", idem, errs(notFound)).
		Method(2, "put", put, profile, "Stores a new revision of a host's profile. Needs manage on it. Apply it with rookery.hosts.", errs(notFound, aborted, invalid, denied)).
		Method(3, "check", check, List(Problem), "What is wrong with a profile; an empty list means it is valid.", idem).
		Method(4, "history", historyReq, List(revision), "The revisions of a host's profile, newest first.", idem, errs(notFound)).
		Method(5, "catalogue", Unit, catalogue, "The host types, the role's settings and the installed plugins' features.", idem)
}
