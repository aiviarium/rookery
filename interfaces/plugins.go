package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.plugins@2: plugin sources and the plugins installed from them.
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
		O("keys", List(String), "The public keys it trusts, as ed25519:<base64> or mldsa65-ed25519:<base64>, or the short form of a hybrid key, mldsa65-ed25519:sha256:<hex>. When there are any, only plugins one of them signed install from it."),
		O("releases", Bool, "Whether it follows the newest published release, which is not a pre-release, instead of a ref."),
		O("releaseUrl", String, "The mirror of the release files it reads releases from. Absent: GitHub's releases of its repository."),
		O("version", String, "The release commit is, for a source that follows releases."),
		O("latestVersion", String, "The release latest is, when it is newer than version."))
	addSource := b.Struct(131, "AddSource", "A source to add.",
		F("kind", sourceKind, "folder or git."),
		F("location", String, "The folder, or the repository's URL."),
		O("ref", String, "The branch or tag to follow. The repository's default branch by default."),
		O("keys", List(String), "The public keys to trust, as ed25519:<base64> or mldsa65-ed25519:<base64>, or the short form of a hybrid key, mldsa65-ed25519:sha256:<hex>. When there are any, only plugins one of them signed install from it."),
		O("releases", Bool, "Follow the newest published release instead of a ref: a git source only, and not with ref. Its plugins' tasks get the release's version, the address of its files and their SHA-256 (capability plugin-releases)."),
		O("releaseUrl", String, "A mirror of the release files, laid out as <url>/latest, a file holding the newest tag, and <url>/<tag>/<file>. Default for a https://github.com/OWNER/NAME repository: its GitHub releases."))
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
		F("updatedAt", Time, "When it last changed."),
		O("release", String, "The source's release it was installed from, when the source follows releases."),
		O("restarts", Uint, "How often its server half ended by itself in the last ten minutes and was started again. Past five it fails. Absent: none."))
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
		O("signer", String, "The key whose signature of the digest its plugin.sig holds, as ed25519:<base64> or the short form of a hybrid key, mldsa65-ed25519:sha256:<hex>, when that signature is good."),
		O("installed", String, "The version installed now, for an upgrade."),
		O("refused", String, "Why it cannot be installed now, such as a profile whose values of a feature no longer fit its config."),
		O("capabilities", List(String), "Rookery capabilities it needs, such as plugin-sources."))
	trust := b.Struct(145, "TrustKeys", "The keys a source trusts.",
		F("source", sourceId, "The source."),
		F("keys", List(String), "The public keys, as ed25519:<base64>, mldsa65-ed25519:<base64> or mldsa65-ed25519:sha256:<hex>. None: any plugin someone reviewed installs, signed or not."))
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
		Method(13, "uninstall", PluginId, JobRef, "Removes a plugin and its grants, and fails its waiting jobs, as a job. Refused while a profile lists one of its features.", manage, errs(notFound, precondition)).
		Method(14, "setEnabled", setEnabled, plugin, "Turns a plugin on or off.", manage, idem, errs(notFound)).
		Method(15, "review", reviewIn, List(review), "Evaluates plugins of a source in the sandbox and shows what installing them would accept. Installs nothing.", manage, errs(notFound, invalid))
	// Webhooks are gone: nothing used them.
	b.Retire(SpaceService, 2)
	b.Retire(SpaceMethod, 20, 21)
	b.Retire(SpaceType, 141, 142, 143)
	retirePlatformParts(b)
}
