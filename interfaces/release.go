package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.release@1: the rookery program the server runs, which hosts
// fetch to update their rookeryd (Host.updateRookeryd). Rookery grants
// use on it to each host's node; the facet is node rookery's, so a host
// that reaches it through the hub it pins gets the server's own build.
func releaseDef(b *Builder) {
	build := b.Struct(128, "Build", "The program for one system.",
		F("os", String, "The operating system, such as linux."),
		F("arch", String, "The architecture, such as amd64 or arm64."),
		F("sha256", Bytes, "The SHA-256 of the program."),
		F("size", Uint, "Its size in bytes."))
	release := b.Struct(129, "Release", "What the server offers.",
		F("version", String, "The version of the server's rookery, such as 0.9.0, or dev."),
		F("builds", List(build), "The programs it holds, one per system. Its own system's always; others when they are installed beside it."),
		F("autoUpdate", Bool, "Whether hosts are updated to it as they link."))
	download := b.Struct(130, "DownloadRequest", "The program for a system.",
		F("os", String, "The operating system, such as linux."),
		F("arch", String, "The architecture, such as amd64."))
	file := b.Struct(131, "Download", "A program, as a byte stream.",
		F("build", build, "Which program it is."),
		F("data", ByteStream(), "Its bytes."))
	b.Service(0, "Release", "The server's rookery program.").
		Method(0, "current", Unit, release, "The version and the programs the server offers.", idem).
		Method(1, "download", download, file, "The program for one system as a byte stream. Check it against its sha256 before running it.", idem, errs(notFound)).
		Method(2, "setAutoUpdate", Bool, release, "Turns updating hosts as they link on or off.", manage)
}
