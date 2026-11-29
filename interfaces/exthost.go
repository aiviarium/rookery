package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// The extension host's pipe session with rookery serve (platform/exthost
// and host/): the host serves rookery.ext, Go serves rookery.exthost and
// the platform's facets. Who a call acts for travels in the call's
// rookery.token metadata, never in its input.
var (
	// Ext is what rookery serve asks of its extension host.
	Ext = defineInternal("rookery.ext", "1.0.0", "the extension host, on its pipe session with rookery serve",
		"Starting and stopping plugins' server halves, running one attempt of a job, and an upgrade's migrateData.",
		extDef)
	// ExtHost is what the extension host tells rookery serve.
	ExtHost = defineInternal("rookery.exthost", "1.0.0", "rookery serve, on the extension host's pipe session",
		"Logs, a job's progress and log, a worker that ended, the job kinds a plugin's server half handles, and collection changes during an upgrade.",
		extHostDef)
)

func extDef(b *Builder) {
	activate := b.Struct(128, "Activate", "A plugin to start.",
		F("plugin", PluginId, "The plugin."),
		F("dir", String, "Its folder."),
		F("manifest", String, "Its plugin.json, as JSON."),
		F("token", String, "The plugin's own token, for the calls it makes serving no one."))
	activated := b.Struct(129, "Activated", "A plugin that started.",
		F("facets", List(String), "The facets its server half publishes on the pipe session."))
	job := b.Struct(130, "JobCall", "One attempt of a job of a kind the plugin handles.",
		F("plugin", PluginId, "The plugin."),
		F("kind", String, "The job's kind."),
		F("id", JobId, "The job."),
		F("attempt", Uint, "Its attempt, from 1."),
		F("maxAttempts", Uint, "How many attempts it gets."),
		O("subject", Uri, "What it works on."),
		F("params", ValueMap, "Its parameters."),
		F("token", String, "The attempt's token: its progress and log go to the job."))
	migrate := b.Struct(131, "MigrateData", "An upgrade's run of plugin.ts's migrateData.",
		F("plugin", PluginId, "The plugin."),
		F("dir", String, "Its folder, at the new version."),
		F("entry", String, "Its definition, relative to the folder."),
		F("from", String, "The version it upgrades from."),
		F("token", String, "The plugin's token for the run's calls."))
	state := b.Struct(132, "PluginState", "A plugin the host runs.",
		F("plugin", PluginId, "The plugin."),
		F("facets", List(String), "The facets it publishes."))
	b.Service(0, "Ext", "The extension host.").
		Method(0, "activate", activate, activated, "Starts a plugin's server half, or starts it again, and answers once its facets are published.", errs(invalid)).
		Method(1, "deactivate", PluginId, Unit, "Stops a plugin's server half, after its cleanup.", idem).
		Method(2, "job", job, ValueT, "Runs one attempt of a job and answers its result.", errs(notFound)).
		Method(3, "migrateData", migrate, Unit, "Runs plugin.ts's migrateData in a worker of its own.", errs(invalid)).
		Method(4, "status", Unit, List(state), "The plugins the host runs.", idem)
}

func extHostDef(b *Builder) {
	entry := b.Struct(128, "LogEntry", "A line of a plugin's log, or the host's.",
		F("plugin", String, "The plugin, or empty for the host itself."),
		F("level", LogLevel, "How much it matters."),
		F("message", String, "The line."))
	line := b.Struct(129, "JobLine", "A line of a job's log.",
		F("level", LogLevel, "How much it matters."),
		F("text", String, "The line."))
	exited := b.Struct(130, "Exited", "A plugin's worker that ended without being stopped.",
		F("plugin", PluginId, "The plugin."),
		F("message", String, "Why, as far as the host knows."))
	kind := b.Struct(131, "JobKind", "A kind of job a plugin's server half runs.",
		F("kind", String, "The kind: the plugin's id, a dot and a name, such as notes.reindex."),
		O("maxAttempts", Uint, "How many attempts a job of the kind gets, by default. 3 when absent."),
		O("timeoutMs", Uint, "How long one attempt may run. An hour when absent, at most a day."))
	alter := b.Struct(132, "AlterCollection", "A change to one of the plugin's collections that its new definition cannot make by growing.",
		F("op", String, "renameField, dropField, renameCollection, dropCollection or purgeTrash."),
		F("collection", String, "The collection; for renameCollection, its old name."),
		O("from", String, "renameField: the field's old name."),
		O("to", String, "renameField, renameCollection: the new name."),
		O("field", String, "dropField: the field."))
	b.Service(0, "ExtHost", "What the extension host tells rookery serve. The token in a call's metadata names the plugin, or the job for jobProgress and jobLog.").
		Method(0, "log", entry, Unit, "Writes a line to rookery serve's log.", Notification()).
		Method(1, "jobProgress", Progress, Unit, "Says how far the job of the call's token is.", errs(denied)).
		Method(2, "jobLog", line, Unit, "Writes a line to the log of the job of the call's token.", errs(denied)).
		Method(3, "exited", exited, Unit, "Says a plugin's worker ended by itself.", Notification()).
		Method(4, "handle", kind, Unit, "Runs the jobs of a kind in the server half of the token's plugin, from now until it stops. The kind is under the plugin's own id.", errs(invalid, denied)).
		Method(5, "unhandle", String, Unit, "Stops running the jobs of a kind the token's plugin handles. Its queued jobs wait.", idem, errs(denied)).
		Method(6, "alter", alter, Unit, "Changes a collection of the token's plugin, during its migrateData only.", errs(invalid, denied, notFound))
}

// Plugin is the sandbox that evaluates a plugin's plugin.ts: a Bun worker
// with no network, files, processes or environment, run once per call by
// platform/plugins (one method per run: its name in argv, the encoded
// input on stdin, the encoded output on stdout).
var Plugin = defineInternal("rookery.plugin", "1.0.0", "the plugin sandbox, one run of bun per call",
	"Evaluating a plugin's definition, and carrying a feature's config values from an earlier version with the plugin's migrate.",
	pluginDef)

func pluginDef(b *Builder) {
	pluginDefinitionLib(b)
	evaluate := b.Struct(128, "Evaluate", "A plugin's definition to evaluate.",
		F("plugin", PluginId, "The plugin's id, which names its features' facets."),
		F("version", String, "Its version, the version of its features' facets."),
		F("dir", String, "The plugin's folder."),
		F("entry", String, "Its definition, relative to the folder: entry.definition of plugin.json."))
	migrate := b.Struct(129, "Migrate", "A feature's config value to carry to this version.",
		F("dir", String, "The plugin's folder, at the new version."),
		F("entry", String, "Its definition."),
		F("feature", String, "The feature's id within the plugin."),
		F("from", String, "The plugin's version the value was written for."),
		F("config", ValueMap, "The value."))
	b.Service(0, "Sandbox", "The plugin sandbox.").
		Method(0, "evaluate", evaluate, pluginDefinition, "Evaluates plugin.ts and answers its definition.", errs(invalid)).
		Method(1, "migrate", migrate, ValueMap, "Calls plugin.ts's migrate on a feature's config value and answers the new value.", errs(invalid, precondition))
}
