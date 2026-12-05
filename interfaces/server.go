package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.server@1: the server itself: the version of the rookery
// program it runs, and the newest release its release source offers.
func serverDef(b *Builder) {
	blocker := b.Struct(134, "ReleaseBlocker", "Why an upgrade to a release would be refused without force: an installed plugin that would stop working on it, or a release whose manifest is missing, so nothing can be checked.",
		F("message", String, "What would break and what to do, in a sentence for people."),
		O("plugin", String, "The installed plugin's id. Absent when the release's manifest is missing."),
		O("version", String, "The installed plugin's version."))
	check := b.Struct(128, "ReleaseCheck", "What the last look at the release source found.",
		F("source", String, "Where releases come from, such as github.com/aiviarium/rookery."),
		O("latest", String, "The version of the newest release, such as 0.9.0. Absent before the first check, and when the last check failed."),
		O("notes", String, "A link to that release's notes."),
		O("checkedAt", Time, "When the source was last read."),
		O("problem", String, "Why the last check failed, when it did."),
		F("newer", Bool, "Whether latest is newer than the version the server runs. A version that is not a release, such as dev, is never behind."),
		O("blockers", List(blocker), "When latest is newer: what refuses an upgrade to it without force. Checked against the installed plugins whenever the server answers, from the release manifest read when the release was checked."))
	upgradeState := b.Enum(130, "UpgradeState", "How the last upgrade of the server is. Readers treat values they don't know as failed.",
		E(128, "running", "It is being made ready: the release is fetched and checked."),
		E(129, "restarting", "The new program is in place and the server restarts on it. It rolls back if the new one does not come up."),
		E(130, "done", "The server runs the release."),
		E(131, "rolledBack", "The new program did not come up healthy, and the server runs the one before again."),
		E(132, "failed", "It stopped before anything was replaced, or it could not roll back: the message says what to do."))
	upgrade := b.Struct(131, "Upgrade", "The last upgrade of the server, which goes on across the restart it makes.",
		F("id", String, "Its id, which names it in the upgrade unit's log."),
		F("state", upgradeState, "How it is."),
		F("from", String, "The version the server ran before."),
		F("to", String, "The version it moved, or tried to move, to."),
		F("at", Time, "When the state last changed."),
		O("message", String, "What went wrong, or what happened last."),
		O("job", JobId, "The job that asked for it, when a call did."))
	upgradeRequest := b.Struct(132, "UpgradeRequest", "Which release to upgrade to.",
		O("version", String, "A release's version, such as 0.9.1 or v0.9.1. Without one, the newest release, which has to be newer than the version that runs. A version is taken even when it is older: that is how to go back."),
		O("force", Bool, "Upgrade even when the release has blockers: installed plugins that would stop working on it, or no manifest to check them against."))
	info := b.Struct(129, "ServerInfo", "The server and what is newer than it.",
		F("version", String, "The version of the rookery program the server runs, such as 0.9.0, or dev."),
		F("os", String, "The operating system it runs on, such as linux."),
		F("arch", String, "Its architecture, such as amd64 or arm64."),
		F("release", check, "The newest release its release source offers. Checked on a schedule, and on request."),
		F("autoUpgrade", Bool, "Whether the server upgrades itself to a newer release when it finds one. Off unless an admin turns it on."),
		O("upgrade", upgrade, "The last upgrade of the server. Absent when no upgrade ran."),
		O("canUpgrade", Bool, "Whether the server has what an upgrade needs: the upgrade unit that the install of this release puts in place. Absent or false on a server installed by an earlier release, until `rookery server install` runs on it once."))
	backup := b.Struct(133, "ServerBackup", "A backup of the server, as a byte stream.",
		F("name", String, "The archive's name, such as rookery-backup-20260102T150405Z.tar.gz."),
		F("sha256", Bytes, "The SHA-256 of the archive."),
		F("size", Uint, "Its size in bytes."),
		F("data", ByteStream(), "The tar.gz archive: manifest.json, which lists each file with its SHA-256 and what the archive leaves out, and the files."))
	problem := b.Struct(135, "ServerProblem", "A warning or error rookery serve logged.",
		F("at", Time, "When it was logged."),
		F("level", String, "warn or error."),
		F("message", String, "What it logged."),
		F("attrs", Map(String, String), "Its attributes, such as host or err. Those whose name says they may hold a secret, such as token, password or key, read [redacted]."))
	b.Service(0, "Server", "The server itself.").
		Method(0, "status", Unit, info, "The version the server runs, and what the last release check found.", idem).
		Method(1, "checkRelease", Unit, info, "Reads the release source now, and answers what it found.", manage, errs(unavailable)).
		Method(2, "setAutoUpgrade", Bool, info, "Turns upgrading the server by itself on or off.", manage).
		Method(3, "upgrade", upgradeRequest, JobRef, "Upgrades the server to a release: fetches it, checks it against the release's SHA256SUMS, replaces the program keeping the one before, restarts the units and rolls back if the new program does not come up healthy. The job streams its log until the server restarts, which ends it; status then answers how the upgrade came out. Hosts follow the server's version as they link. Before it starts, it checks every installed plugin's requires against the release's manifest, and refuses with failed_precondition, naming each blocker, unless force is set.", manage, errs(precondition, invalid, unavailable)).
		Method(4, "backup", Unit, backup, "A backup of the server as a byte stream: a consistent copy of Rookery's state, the mesh's CA certificates and the files its sealed values need. It holds secrets: keep it as safely as the offline CA. Admins only. Check it against its sha256.", manage, errs(unavailable)).
		Method(5, "problems", Unit, List(problem), "The last warnings and errors rookery serve logged since it started, newest first, at most 200. Admins only.", manage, idem)
}
