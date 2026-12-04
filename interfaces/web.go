package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.web@1: the web build the hub serves in a browser, kept in
// versions and switched atomically. It comes from a web source, which an
// admin checks and accepts as with plugin sources, or from an upload.
func webDef(b *Builder) {
	source := b.Struct(128, "WebSource", "Where a web build is fetched from.",
		F("url", String, "The address of a tar.gz archive of the build, with an index.html at its top, or in the one folder that holds everything. https, or http with a checksum."),
		O("sha256", String, "The archive's SHA-256 in hex. A fetch that does not match is refused."),
		O("sha256Url", String, "The address of a file that holds the SHA-256, either the bare hex or a line of sha256sum's output. Used when sha256 is not given. Default: the url with .sha256 added, when that exists."))
	version := b.Struct(129, "WebVersion", "A build the server keeps.",
		F("id", String, "Its id: the first twelve hex digits of its digest."),
		F("digest", String, "The SHA-256 of its archive, in hex."),
		F("size", Uint, "The archive's size in bytes."),
		F("files", Uint, "How many files it holds."),
		F("bytes", Uint, "Their size together."),
		F("at", Time, "When it was unpacked."),
		O("by", Principal, "Who put it there."),
		O("origin", String, "Where it came from: the source's address, or upload."))
	candidate := b.Struct(130, "WebCandidate", "What the last check fetched from the source and nobody accepted yet.",
		F("digest", String, "Its SHA-256 in hex."),
		F("size", Uint, "Its size in bytes."),
		F("checkedAt", Time, "When it was fetched."),
		F("verified", Bool, "Whether it matched a checksum the source gives. A candidate that is not verified is only what the address answered: accept it only if you know its digest."),
		F("current", Bool, "Whether it is the build the hub serves already."))
	info := b.Struct(131, "WebInfo", "The web build and where it comes from.",
		O("source", source, "The web source, when one is set."),
		O("candidate", candidate, "What the last check fetched, until it is accepted or another check replaces it."),
		O("current", String, "The id of the version the hub serves. Absent before the first."),
		F("versions", List(version), "The versions the server keeps, the newest first."),
		O("webDir", String, "The folder that server.json's hub.webDir names. When it is set the hub serves that folder, and the versions here are kept but not served."))
	upload := b.Struct(132, "WebUpload", "A web build to put on the hub.",
		O("sha256", String, "The archive's SHA-256 in hex, checked when it has arrived."),
		O("size", Uint, "Its size in bytes, when known, so one over the limit is refused before it is sent."),
		F("data", ByteStream(), "The tar.gz archive of the build."))
	accept := b.Struct(133, "WebAccept", "A candidate to accept.",
		F("digest", String, "The candidate's digest, as the last check showed it."))
	use := b.Struct(134, "WebUse", "A kept version to serve.",
		F("id", String, "Its id."))
	b.Service(0, "Web", "The web build.").
		Method(0, "status", Unit, info, "The source, the candidate, the version the hub serves and the ones the server keeps.", idem).
		Method(1, "setSource", source, info, "Sets the web source, replacing the one there. Fetches nothing: check does.", manage, errs(invalid)).
		Method(2, "removeSource", Unit, info, "Removes the web source and its candidate. The versions stay.", manage, idem).
		Method(3, "check", Unit, info, "Fetches the source's archive, checks it against the source's checksum and keeps it as the candidate. It serves nothing yet.", manage, errs(precondition, unavailable, dataLoss, exhausted)).
		Method(4, "accept", accept, info, "Unpacks the candidate with that digest as a new version and switches the hub to it, in one step.", manage, errs(notFound, precondition, invalid)).
		Method(5, "upload", upload, info, "Unpacks an archive from a byte stream as a new version and switches the hub to it. The upload is the admin's acceptance.", manage, errs(invalid, exhausted, dataLoss)).
		Method(6, "use", use, info, "Switches the hub to a version the server keeps, such as the one before.", manage, idem, errs(notFound))
}
