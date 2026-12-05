package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.plugins@1: plugin sources and the plugins installed from them.
// A source is a folder or a git repository, recorded by the commit Rookery
// read; a newer commit is installed only when someone accepts it.
// Plugins' own methods are not here: a plugin's host half publishes its
// facets as rookery.p.<plugin>, and callers call those directly.
func pluginsDef(b *Builder) {
	pluginDefinitionLib(b)
	sourceId := b.Alias(128, "SourceId", "A plugin source's id, a UUIDv7.", UUID)
	sourceKind := b.Enum(129, "SourceKind", "Where a source's plugins come from.",
		E(128, "builtin", "Built into this release of Rookery."),
		E(129, "folder", "A folder on the server's machine."),
		E(130, "git", "A git repository."),
		E(135, "dev", "A local plugin folder loaded in development."))
	source := b.Struct(130, "PluginSource", "A place plugins are installed from, pinned to a commit.",
		F("id", sourceId, "Its id."),
		F("kind", sourceKind, "What it is."),
		F("location", String, "Its folder, or its repository's URL."),
		O("ref", String, "The branch or tag it follows."),
		F("commit", String, "The commit its plugins are installed from."),
		O("latest", String, "The newest commit seen on ref, when it differs from commit."),
		O("checkedAt", Time, "When ref was last read."),
		F("plugins", List(PluginId), "The plugins it holds at commit."),
		O("problem", Failure, "Why it could not be read."),
		O("keys", List(String), "The public keys it trusts, as ed25519:<base64>. When there are any, only plugins one of them signed install from it."))
	addSource := b.Struct(131, "AddSource", "A source to add.",
		F("kind", sourceKind, "folder or git."),
		F("location", String, "The folder, or the repository's URL."),
		O("ref", String, "The branch or tag to follow. The repository's default branch by default."),
		O("keys", List(String), "The public keys to trust, as ed25519:<base64>. When there are any, only plugins one of them signed install from it."))
	sourceAdded := b.Struct(132, "SourceAdded", "A source being read.",
		F("source", sourceId, "Its id."),
		F("job", JobRef, "The job that reads it."))
	checkUpdates := b.Struct(133, "CheckUpdates", "Which sources to read again.",
		O("source", sourceId, "Only this one. Absent: every source."))
	accept := b.Struct(134, "AcceptUpdate", "A commit to move a source to, with its installed plugins as reviewed there.",
		F("source", sourceId, "The source."),
		F("commit", String, "The commit, which check found."),
		F("plugins", List(Named(139)), "Every plugin installed from the source that the commit holds, each with the digest of its review at the commit."))
	state := b.Enum(135, "PluginState", "Whether a plugin runs.",
		E(131, "active", "Installed and running."),
		E(132, "disabled", "Installed and turned off."),
		E(133, "failed", "Installed, but it could not start; see problem."),
		E(134, "installing", "Being installed or updated."))
	plugin := b.Struct(136, "PluginInfo", "An installed plugin: its manifest's identity and permissions, and the definition stored when it was accepted.",
		F("id", PluginId, "Its id."),
		F("label", String, "Its name for people."),
		O("description", String, "What it does."),
		F("version", String, "Its version."),
		F("source", sourceId, "Where it came from."),
		F("commit", String, "The source's commit it was installed from."),
		F("state", state, "Whether it runs."),
		O("problem", Failure, "Why it does not."),
		F("permissions", List(String), "What its manifest lets it do, such as machines:apply."),
		F("definition", pluginDefinition, "What it contributes, as evaluated and accepted at install."),
		F("facets", List(String), "The facets its server half publishes."),
		F("installedAt", Time, "When it was installed."),
		F("updatedAt", Time, "When it last changed."))
	accepted := b.Struct(139, "AcceptedPlugin", "A plugin as someone reviewed it.",
		F("plugin", PluginId, "The plugin."),
		F("digest", Bytes, "The digest its review showed. The install fails when the plugin evaluates to anything else."))
	install := b.Struct(137, "InstallPlugins", "Plugins to install from a source, as reviewed.",
		F("source", sourceId, "The source."),
		F("plugins", List(accepted), "The plugins, each with the digest of its review."))
	setEnabled := b.Struct(138, "SetEnabled", "Turning a plugin on or off.",
		F("plugin", PluginId, "The plugin."),
		F("enabled", Bool, "On or off."))
	reviewIn := b.Struct(140, "ReviewPlugins", "Plugins of a source to evaluate, before installing or upgrading them.",
		F("source", sourceId, "The source."),
		O("commit", String, "The commit to evaluate them at: the source's, or the newer one check found."),
		F("plugins", List(PluginId), "The plugins, by id."))
	review := b.Struct(144, "PluginReview", "What installing a plugin would accept: its manifest and its evaluated contributions together.",
		F("plugin", PluginId, "The plugin."),
		F("label", String, "Its name for people."),
		O("description", String, "What it does."),
		F("version", String, "Its version."),
		O("license", String, "Its license, as an SPDX expression."),
		F("permissions", List(String), "What its manifest lets it do."),
		F("requires", Map(String, String), "The version ranges it needs: rookery for Rookery's plugin API, and other plugins by id."),
		F("definition", pluginDefinition, "What it contributes."),
		F("digest", Bytes, "The digest to accept it by, of its manifest, its definition and its files."),
		O("signer", String, "The key whose signature of the digest its plugin.sig holds, as ed25519:<base64>, when that signature is good."),
		O("installed", String, "The version installed now, for an upgrade."),
		O("refused", String, "Why it cannot be installed now, such as a profile whose values of a feature no longer fit its config."),
		O("capabilities", List(String), "Rookery capabilities it needs, such as plugin-sources."))
	trust := b.Struct(145, "TrustKeys", "The keys a source trusts.",
		F("source", sourceId, "The source."),
		F("keys", List(String), "The public keys, as ed25519:<base64>. None: any plugin someone reviewed installs, signed or not."))
	delivery := b.Struct(141, "Delivery", "One delivery of a webhook.",
		F("at", Time, "When it came."),
		F("status", Uint, "The HTTP status it was answered with."))
	webhook := b.Struct(142, "Webhook", "A webhook a plugin declares, served on the control host's /hooks listener.",
		F("plugin", PluginId, "The plugin."),
		F("name", String, "Its name."),
		F("path", String, "Its path, /hooks/<plugin>/<name>."),
		F("ready", Bool, "Whether it takes deliveries: the listener is on and the secret is set."),
		F("hasSecret", Bool, "Whether its secret is set."),
		F("deliveries", List(delivery), "Its last deliveries, newest first."))
	webhookSecret := b.Struct(143, "WebhookSecret", "The secret a webhook checks deliveries with.",
		F("plugin", PluginId, "The plugin."),
		F("name", String, "The webhook."),
		F("secret", Bytes, "The secret."))
	b.Service(0, "Sources", "Plugin sources.").
		Method(0, "list", Unit, List(source), "The plugin sources, with the commit each is pinned to and any newer one seen.", idem).
		Method(1, "add", addSource, sourceAdded, "Adds a source and reads it, as a job.", manage, errs(invalid, exists)).
		Method(2, "remove", sourceId, Unit, "Removes a source no installed plugin comes from.", manage, idem, errs(precondition)).
		Method(3, "check", checkUpdates, JobRef, "Reads sources again for newer commits, as a job. Installs nothing.", manage).
		Method(4, "accept", accept, JobRef, "Moves a source to a newer commit and updates its installed plugins as reviewed, as a job. Refused while a profile's values of a changed feature no longer fit and the plugin brings no migrate.", manage, errs(notFound, precondition, invalid)).
		Method(5, "trust", trust, source, "Replaces the keys a source trusts. Installed plugins stay; the keys hold for every install and accept after.", manage, idem, errs(notFound, invalid, precondition))
	b.Service(1, "Plugins", "Installed plugins.").
		Method(10, "list", Unit, List(plugin), "The installed plugins.", idem).
		Method(11, "get", PluginId, plugin, "One installed plugin.", idem, errs(notFound)).
		Method(12, "install", install, JobRef, "Installs reviewed plugins from a source at its commit, as a job.", manage, errs(notFound, exists, invalid)).
		Method(13, "uninstall", PluginId, JobRef, "Removes a plugin and its grants, as a job. Its data stays unless purged with rookery.data. Refused while a profile lists one of its features.", manage, errs(notFound, precondition)).
		Method(14, "setEnabled", setEnabled, plugin, "Turns a plugin on or off.", manage, idem, errs(notFound)).
		Method(15, "review", reviewIn, List(review), "Evaluates plugins of a source in the sandbox and shows what installing them would accept. Installs nothing.", manage, errs(notFound, invalid))
	b.Service(2, "Webhooks", "Webhooks plugins declare.").
		Method(20, "list", Unit, List(webhook), "The webhooks, whether each is ready, and their last deliveries.", manage, idem).
		Method(21, "setSecret", webhookSecret, Unit, "Sets the secret a webhook checks its deliveries with.", manage, idem, errs(notFound))
}
