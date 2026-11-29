package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.console@1: a sketch. Views composed for the console from several
// facets in one call, so a page needs one round trip. Each answer only
// holds what the caller may view. More views come as the console needs
// them; none holds data another interface does not also give.
func consoleDef(b *Builder) {
	hostState := b.Enum(128, "HostState", "How a host is, in short.",
		E(128, "online", "Connected and well."),
		E(129, "degraded", "Connected, with problems."),
		E(130, "offline", "Not connected."),
		E(131, "pending", "Not enrolled yet."))
	summary := b.Struct(129, "HostSummary", "A host, in short.",
		F("id", HostId, "Its id."),
		F("name", String, "Its name."),
		F("state", hostState, "How it is."),
		O("lastSeenAt", Time, "When it last spoke."))
	unit := b.Struct(130, "UnitSummary", "A unit on a host, in short.",
		F("name", String, "Its name."),
		F("active", Bool, "Whether it runs."),
		F("failed", Bool, "Whether it failed."))
	page := b.Struct(131, "HostPage", "What a host's page shows.",
		F("host", summary, "The host."),
		O("resource", ResourceId, "The resource it runs on, when a provisioner made it."),
		F("units", List(unit), "Its units with problems first, as far as known."),
		F("jobs", List(JobRef), "Jobs running on it now."),
		F("messages", Uint, "Messages it kept that are not done."),
		F("actions", List(ActionInfo), "Actions the caller may run on it."),
		F("level", LevelT, "The caller's level on it."))
	overview := b.Struct(132, "Overview", "What the console's start page shows.",
		F("hosts", List(summary), "Hosts with problems first, at most 50."),
		F("hostCounts", Map(String, Uint), "How many hosts are in each state."),
		F("running", List(JobRef), "Jobs running now that the caller may see."),
		F("failed", List(JobRef), "Jobs that failed in the last day."),
		F("unread", Uint, "The caller's unread notifications."))
	b.Service(0, "Console", "Views for the console.").
		Method(0, "hostPage", HostId, page, "Everything a host's page shows, in one call.", idem, errs(notFound)).
		Method(1, "overview", Unit, overview, "Everything the start page shows, in one call.", idem)
}
