package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// The extension host's pipe session with rookery serve (platform/exthost
// and host/): the host serves rookery.ext, Go serves rookery.exthost and
// the platform's facets. Who a call acts for travels in the call's
// rookery.token metadata, never in its input.
var (
	// Ext is what rookery serve asks of its extension host.
	Ext = defineInternal("rookery.ext", "1.0.0", "the extension host, on its pipe session with rookery serve",
		"Starting and stopping plugins' server halves, running one attempt of a job, and a migration's transform step.",
		extDef)
	// ExtHost is what the extension host tells rookery serve.
	ExtHost = defineInternal("rookery.exthost", "1.0.0", "rookery serve, on the extension host's pipe session",
		"Logs, a job's progress and log, a worker that ended, and the job kinds a plugin's server half handles.",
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
	transform := b.Struct(131, "Transform", "A transform step of a plugin's migration.",
		F("plugin", PluginId, "The plugin."),
		F("dir", String, "Its folder."),
		F("name", String, "The step, migrations/<name>.ts."),
		F("migration", String, "The migration it belongs to."),
		F("token", String, "The plugin's token for the step's calls."))
	state := b.Struct(132, "PluginState", "A plugin the host runs.",
		F("plugin", PluginId, "The plugin."),
		F("facets", List(String), "The facets it publishes."))
	b.Service(0, "Ext", "The extension host.").
		Method(0, "activate", activate, activated, "Starts a plugin's server half, or starts it again, and answers once its facets are published.", errs(invalid)).
		Method(1, "deactivate", PluginId, Unit, "Stops a plugin's server half, after its cleanup.", idem).
		Method(2, "job", job, ValueT, "Runs one attempt of a job and answers its result.", errs(notFound)).
		Method(3, "transform", transform, Unit, "Runs a migration's transform step in a worker of its own.", errs(invalid)).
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
	b.Service(0, "ExtHost", "What the extension host tells rookery serve. The token in a call's metadata names the plugin, or the job for jobProgress and jobLog.").
		Method(0, "log", entry, Unit, "Writes a line to rookery serve's log.", Notification()).
		Method(1, "jobProgress", Progress, Unit, "Says how far the job of the call's token is.", errs(denied)).
		Method(2, "jobLog", line, Unit, "Writes a line to the log of the job of the call's token.", errs(denied)).
		Method(3, "exited", exited, Unit, "Says a plugin's worker ended by itself.", Notification()).
		Method(4, "handle", kind, Unit, "Runs the jobs of a kind in the server half of the token's plugin, from now until it stops. The kind is under the plugin's own id.", errs(invalid, denied)).
		Method(5, "unhandle", String, Unit, "Stops running the jobs of a kind the token's plugin handles. Its queued jobs wait.", idem, errs(denied))
}
