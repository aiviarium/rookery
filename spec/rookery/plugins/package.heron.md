# The package {#package}

<term id="plugin">
A folder with its [definition](#plugins.definitions), `plugin.heron`, the tasks, scripts, files
and guides its features name, and optionally its interface documents, its package catalogue and a
client module.
</term>

<term id="definition">
What evaluating a plugin's definition gives: its metadata, its features, its interface documents
and whether it migrates its features' config values, as Sparrow types and documents.
</term>

| Permission     | Allows                                                     |
| -------------- | ---------------------------------------------------------- |
| `machines:apply` | Features that are applied to hosts                       |

<rule id="metadata_checked" refs="system.server">
<must>take a plugin's metadata from its `plugin` node: an id of lowercase letters, digits and `-` that starts with a letter, a `name`, a semantic `version`, and optionally a description, an `icon`, a `license`, `requires` and `permissions`</must>
</rule>

<rule id="requires_names" refs="system.server">
<must>let a plugin's `requires` name a `rookery` plugin API range, Rookery capabilities such as `plugin-sources` for `rookery_plugin_source_*`, and other plugins by id, each with a version range</must>
</rule>

<rule id="plugin_icon" refs="system.server">
<must>let a plugin's `icon` name a Lucide icon, such as `container` or `hard-drive`, and carry it in the plugin's information for clients to draw</must>
</rule>

<rule id="requires_supported_rookery" refs="system.server">
<when>a plugin requires a Rookery plugin API range this release is outside of or a capability this release lacks</when>
<must>still list the plugin when checking sources, mark its review as refused with the unmet version or capability and fail any install or upgrade with that reason</must>
</rule>

<rule id="definition_within_permissions" refs="system.server">
<must>check a [definition](#plugins.package.definition) against the plugin's permissions, so features need `machines:apply`</must>
</rule>

<rule id="secrets_apart" refs="system.server">
<must>refuse a plugin whose feature config marks a field secret, and take a feature's secrets only from its declared secrets, each with a name, a label and optionally a file and mode</must>
</rule>

<rule id="permissions_in_words" refs="system.server">
<must>describe every permission in plain words wherever a plugin is reviewed</must>
</rule>

<rule id="typed_contributions" refs="system.server">
<must>take every configuration, action input and setting a plugin contributes as a Sparrow type, and check values by encoding them with it</must>
</rule>

<rule id="interface_documents" refs="system.server">
<must>read any Sparrow interface documents listed in a [definition](#plugins.package.definition) from files inside the plugin's folder during evaluation so they are reviewed with it, allow at most 16 documents per plugin and at most 256 KiB per document, refuse duplicate name-and-version pairs, and refuse any interface named `rookery`, `sparrow` or starting with `rookery.` or `sparrow.`</must>
</rule>

<rule id="digest" refs="system.server">
<must>review a plugin as a digest over its evaluated definition and every file of its folder but its signature</must>
</rule>

<rule id="signatures" refs="system.server">
<while>a source has trusted keys</while>
<must>install from it only plugins whose digest one of those keys signed, with Ed25519 or with Sparrow's composite `mldsa65-ed25519` ([composite signatures](#sparrow.security.composite))</must>
</rule>

<rule id="signature_file" refs="system.server">
<must>read `plugin.sig` as one line, the signer's public key, written as a source trusts it, and the base64 of its signature: for an Ed25519 key, of `rookery plugin digest`, a zero byte and the digest; for an `mldsa65-ed25519` key, a composite signature of the digest with the context `rookery plugin digest`</must>
</rule>

<rule id="key_text" refs="system.server">
<must>write a public key as `ed25519:` and the base64 of its 32 bytes, or `mldsa65-ed25519:` and the base64 of its 1984 bytes, and take in a source's trusted keys either of those or the short form `mldsa65-ed25519:sha256:` and the lowercase hex SHA-256 of the 1984-byte key</must>
<then>a trusted key matches only a signer of its own type</then>
</rule>

<rule id="unknown_key_type" refs="system.server">
<must>treat a plugin whose `plugin.sig` names a key type it doesn't know as unsigned</must>
<then>a source that trusts keys refuses it</then>
</rule>

<rule id="new_signing_keys" refs="system.command_line">
<should>make new signing keys of type `mldsa65-ed25519`</should>
<rationale>an author's key lives for years and is published, long enough for a quantum computer to forge an Ed25519 signature while sources still trust it</rationale>
</rule>

<rule id="sources_pinned" refs="system.server">
<must>record a source, a folder, a git repository or a release address, by the commit read, and install a newer commit only when someone accepts it, whether the source follows a ref or follows releases</must>
</rule>

<rule id="source_upload" refs="system.server">
<when>a client gives a folder plugin source's content to `Sources.upload`, through `rookery.plugins`, as a tar.gz archive</when>
<must>create a folder source named by the call when it names none, or replace the content of a folder source that an upload made when it names one, keep the archive unpacked under the server's data folder at `plugin-sources/<source id>/<the archive's SHA-256>/`, take that folder as the source's, and refuse with a failed precondition a source that is not a folder or that an upload did not make</must>
<then>a source is one an upload made when its folder is under that folder, and reading and pinning it are as for any folder source</then>
</rule>

<rule id="source_upload_limits" refs="system.server">
<must>refuse whole an uploaded archive that is over 64 MB, unpacks to more than 256 MB or holds more than 20000 files and folders, and refuse one that holds a link, a device or a name that leaves its folder</must>
<then>an archive is unpacked into a temporary folder beside its destination and that folder renamed into place, and its digest is the SHA-256 of the archive's bytes</then>
</rule>

<rule id="source_upload_review" refs="system.server">
<must>install nothing from an upload: read the source as a job, show its content as the newer commit, and move to it only when someone accepts it as `accept` does for any source</must>
</rule>

<rule id="source_upload_cleanup" refs="system.server">
<must>delete an uploaded source's folder when the source is removed, and after an accept keep the source's last two content folders and delete the older ones</must>
</rule>

<rule id="sources_follow_releases" refs="system.server">
<when>a git source is added with `releases` on, through `rookery.plugins`</when>
<must>read the newest published release that is not a pre-release instead of a ref: for a `https://github.com/OWNER/NAME` repository the latest release of GitHub, and for a source given a release address a mirror that holds a file `latest/latest` (or, in an older mirror, `latest`) with the tag and, for each tag, a folder of that name with the release's files; take the commit of that tag (the commit a peeled annotated tag points at, when it is one), and keep with the candidate the release's version, the tag as `latest` with its `latestVersion` when it is newer than the one accepted, and the release's `SHA256SUMS`</must>
<then>a newer release is only seen by a check and installed when someone accepts it, as with any other source</then>
</rule>

<rule id="release_sources" refs="system.server">
<when>a source of kind `release` is added through `rookery.plugins`, its location an http or https release address</when>
<must>follow its releases from that address as a mirror, as `sources_follow_releases` reads one, without a repository: take the plugins from the release's `rookery-plugin.tar.gz`, checked against its SHA-256 in the release's `SHA256SUMS` and unpacked within the limits of an uploaded archive, and record as the commit the SHA-256 of their content, as for a folder; refuse such a source given a ref or a release address</must>
<then>a release's plugins are read when the source is checked and kept with the candidate, so accepting it installs what was read and a release without the archive in its `SHA256SUMS` is the source's problem</then>
<rationale>a release mirror such as a package registry needs no git access, so a private repository's plugins install anonymously</rationale>
</rule>

<rule id="releases_not_with_ref" refs="system.server">
<must>refuse a source that sets both `releases` and a ref, and a source that follows releases and is neither a GitHub repository nor given a release address, saying that a source that follows releases needs a GitHub repository or a release address</must>
</rule>

<rule id="release_complete" refs="system.server">
<must>report as the source's problem a release that has no `SHA256SUMS` yet, saying so, and keep the commit the source had</must>
<rationale>GitHub names a release the latest only once its publishing has finished, and a mirror may be ahead of its files</rationale>
</rule>

<rule id="release_matches_plugin" refs="system.server">
<must>refuse a commit of a source that follows releases whose plugin's `version` is not the tag's version</must>
<then>the plugin's files and the release's binaries are one version</then>
</rule>

<rule id="accept_records_release" refs="system.server">
<must>record with the commit it accepts or installs from a source that follows releases the release's version and sums, show the version in the source's and the plugin's information, and store snapshots by commit as for any source</must>
</rule>

<rule id="plugin_releases_variables" refs="system.server">
<must>give the tasks of a plugin installed from a git source three variables besides `rookery_plugin_source_*`: `rookery_plugin_source_version`, the release's version, `rookery_plugin_source_release`, the address of the release's files with a `/` at its end, and `rookery_plugin_source_sha256`, a map from each file's name to its SHA-256 in hex from the recorded sums, and give them as `""` and an empty map for every other source</must>
</rule>

<rule id="plugin_releases_capability" refs="system.server">
<must>offer the capability `plugin-releases` for those variables, so that a plugin can require it</must>
<then>an older Rookery refuses a plugin that needs a release, with the reason, as it does for any capability it lacks</then>
</rule>

<rule id="config_names_no_version" refs="system.server">
<must>decide the commit, the tag and the version of a plugin only through its source, and take none of them from a profile's configuration</must>
</rule>

<rule id="builtins_follow_binary" refs="system.server">
<must>keep the built-in plugins following the program that carries them, with no release of their own</must>
</rule>

<rule id="builtins_trusted" refs="system.server">
<must>ship its built-in plugins with the release and trust their definitions as part of it, without a review or a signature</must>
</rule>
