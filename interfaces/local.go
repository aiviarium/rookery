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
	nestReq := b.Struct(129, "NestRequest", "This server as a nest host of its own.",
		F("name", String, "The host's name."),
		F("features", List(String), "Plugin features for its profile, as plugin/feature."))
	nest := b.Struct(130, "Nest", "This server's own host, and how its rookeryd reaches the hub.",
		F("id", HostId, "The host's id; its node is host.<hex>."),
		F("hub", String, "The hub's base URL on the mesh."),
		F("pin", Bytes, "The SHA-256 of the hub certificate's public key."),
		F("credential", Bytes, "The host's hub link credential."))
	b.Service(0, "Local", "This server's own state.").
		Method(0, "status", Unit, st, "This server's state.", idem).
		Method(1, "enrolNest", nestReq, nest,
			"Adds this server as a nest host: a host with a hub link and a profile, and no certificate of its own, since its rookeryd uses the server's Nebula.",
			errs(invalid, exists, precondition))
}
