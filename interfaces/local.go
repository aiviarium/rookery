package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.local@1: what only the local socket publishes, for the CLI on
// the server itself (`rookery server status` and `doctor`, the install).
func localDef(b *Builder) {
	st := b.Struct(128, "Status", "How this rookery serve is.",
		F("leader", Bool, "Whether it holds the leader lock."),
		F("linked", Bool, "Whether it holds the hub link."),
		F("revision", Uint, "The revision of the hub's document it last committed or saw."),
		F("commits", Uint, "How many documents it committed since it started leading."),
		F("version", String, "Its version."),
		O("leaderSince", Time, "When it started leading."))
	b.Service(0, "Local", "This server's own state.").
		Method(0, "status", Unit, st, "This server's state.", idem)
}
