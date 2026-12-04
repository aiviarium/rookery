package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.server@1: the server itself: the version of the rookery
// program it runs, and the newest release its release source offers.
func serverDef(b *Builder) {
	check := b.Struct(128, "ReleaseCheck", "What the last look at the release source found.",
		F("source", String, "Where releases come from, such as github.com/aiviarium/rookery."),
		O("latest", String, "The version of the newest release, such as 0.9.0. Absent before the first check, and when the last check failed."),
		O("notes", String, "A link to that release's notes."),
		O("checkedAt", Time, "When the source was last read."),
		O("problem", String, "Why the last check failed, when it did."),
		F("newer", Bool, "Whether latest is newer than the version the server runs. A version that is not a release, such as dev, is never behind."))
	info := b.Struct(129, "ServerInfo", "The server and what is newer than it.",
		F("version", String, "The version of the rookery program the server runs, such as 0.9.0, or dev."),
		F("os", String, "The operating system it runs on, such as linux."),
		F("arch", String, "Its architecture, such as amd64 or arm64."),
		F("release", check, "The newest release its release source offers. Checked on a schedule, and on request."),
		F("autoUpgrade", Bool, "Whether the server upgrades itself to a newer release when it finds one. Off unless an admin turns it on."))
	b.Service(0, "Server", "The server itself.").
		Method(0, "status", Unit, info, "The version the server runs, and what the last release check found.", idem).
		Method(1, "checkRelease", Unit, info, "Reads the release source now, and answers what it found.", manage, errs(unavailable)).
		Method(2, "setAutoUpgrade", Bool, info, "Turns upgrading the server by itself on or off.", manage)
}
