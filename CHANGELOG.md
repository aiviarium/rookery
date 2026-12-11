# Changelog

Notable changes, newest first. A release's notes on GitHub list every pull request.

## Unreleased

Rookery is rewritten in Go on Sparrow and Nebula. There is no migration from
the earlier releases: install a new server and enrol the hosts again.

- The language Rookery's definitions are written in is Sparrow, in `.spar` files, as of
  Sparrow `c6e35c7`: a plugin's definition is `plugin.spar`, the plugin kinds are
  `rookery/plugin/package.spar`, interface sources are `index.spar`, and the spec and docs
  are `.spar.md`. Heron is the layer on it that checks specs and builds the docs. There is
  no fallback to `plugin.heron`.
- Issues (`rookery.issues`), code sources (`rookery.sources`), version control
  (`rookery.vcs`, with the git checkouts on a host), forges (`rookery.forges`),
  the language-server relay (`Lsp` of `rookery.host`) and the status a program
  in a terminal reports (`Session.agent`, `ROOKERY_STATUS_SOCKET`) are gone,
  and with them the entities, notifications and workflow setting they kept.
  `rookery.host` 1.24.0 retires their ids and stays a compatible successor of
  1.22.0: `Session.agent` and `TerminalSend.force` stay in their slots, never set
  and ignored, until the next major version, and `Terminals.interrupt` presses
  ctrl+c unless told otherwise. `rookery.users` 1.2.0 likewise keeps `User.groups`,
  always empty. 1.23.0 and 1.1.0 dropped them, which a hub that knew the earlier
  versions refused as incompatible, quarantining the facets. A server's
  database drops their tables in migration 0007 (Postgres) and 0008 (SQLite).
  The forge plugins stay: they install a command line.
- Groups are a primitive of their own, in the new facet `rookery.groups` (`list`, `get`, `members`, `of`, `create`, `delete`, `add_member`, `remove_member`). A member is a person, a guest from a peer hub, another group or a group the identity provider holds, and groups nest up to 16 levels, so a grant to a group reaches everyone in the groups inside it. Every access check, for a space, a row, an entity or a facet, counts the call's whole principal set: the groups the hub forwards for the caller and the groups of Rookery's that hold them or the caller, so a grant to a Rookery group reaches the people of a provider's group nested in it. `rookery.users` 1.1.0 lost its `Groups` service and the `groups` field of `User`; ask `rookery.groups` `of`. The team kind of space is gone: a team is a group, granted on the spaces it shares. Spaces that have the kind keep it. Migration 0008 (Postgres) and 0009 (SQLite) keep every membership.
- A space links to things by address, so a project carries its infrastructure: `link`, `unlink` and `links` of `rookery.spaces` 1.3.0 take the space and an address such as `host://<id>` or `machine://<id>`, with a label, and need manage on the space. A link gives nobody a level on the thing. `Hosts.list` and `Machines.list` take a `space`, and a host's and a machine's record show the `spaces` they are in (`rookery.hosts` 1.10.0, `rookery.machines` 1.4.0). Removing a host or destroying a machine drops its links. Migration 0009 (Postgres) and 0010 (SQLite) add the table.
- A server install keeps its state in Postgres: the install makes Ubuntu's `postgresql` package serve the role and database `rookery` over its Unix socket with peer authentication, so there is no password to keep, a Docker project runs the official `postgres` image beside the server with its password in a file of the volume `etc`, and `--database URL` uses your own Postgres, its password read from standard input. A backup of a server on Postgres holds `pg_dump`'s custom-format dump, and its manifest names the database's kind and schema version; a restore loads it in one transaction. An upgrade keeps a dump of the database before it replaces anything and loads it again when it rolls back. `rookery server uninstall --purge` drops the database the install made, and no more. The server image carries Postgres's client programs. A single-machine install keeps SQLite
- The hub offers a view of its own for `rookery.hosts`, `rookery.machines` and `rookery.jobs`, written with `view(...)` in their Sparrow sources: a list of the items with the action each item takes, and a page for one. Every facet describes its types, fields and methods by `sparrow.doc`, taken from the doc comments, so a renderer draws forms from the schema alone
- `rookery serve` with no server configuration runs a single machine on the local hub `sparrow hub` starts with none: it finds the hub by Sparrow's `running.json`, takes it over with the administrator's key, keeps SQLite, blobs and its sealing key in `~/.local/state/rookery`, counts the key's holder as its one administrator and publishes no `rookery.accounts`. The machine itself is the one host: `rookery host invite` and `host add` are refused. The CLI reaches that hub with the key when no hub is configured.
- Rookery has no browser frontend of its own and ships no JavaScript or TypeScript. The web console, the web build, the dev hub, the plugins' client halves and the server-half records (plugin API 2.0.0, `rookery.plugins` 2.10.0, `rookery.server` 1.12.0), the `@aiviarium/rookery-api` and platform client packages and the generator's TypeScript output are gone, with the `js` lane of `scripts/check` and its CI job. Things to do on a person's behalf are Sparrow calls, and people reach them through the CLI, the bridges and views drawn from descriptions.
- `rookery.documents` 2.0.0: a document holds content of any media type, such as Markdown, HTML, a PDF or an image, kept as blobs of the blob size limit, with metadata, a preview and a search text. Content is read and written as text of at most 1 MiB or as a byte stream, and `read_text` answers text content. Writers give the preview and search text, and Rookery derives them for text content; a worker gives them later for other content with `describe`, at the revision it read. Edits still name the revision they read, and versions keep their bytes without copying them. The event `rookery.documents.changed` tells workers when content changes. Mentions and backlinks come from `text/markdown` content only. A server that kept documents in rows moves them into blobs as Markdown when it starts, with their revisions and versions. The live editing replica, `rookery.topics` and the durable topic tables are gone; the platform links goldmark to read Markdown and `golang.org/x/net/html` to read HTML.
- Rookery migrates nothing from an earlier release: install a new server. The identity-stack move (`rookery server migrate-identity`, `Server.migrate_identity`, `Server.status`'s `identity_stack`), the mesh leftovers on servers, hosts and people, the turn-over of an earlier Docker project (`rookery server upgrader`) and the Postgres moves of the issues and messages tables are gone, and so is the `mesh` bind of a service's port (`rookery.services` 1.3.0). `server.json` has no field that an earlier release wrote and this one does not read: one that holds `mesh`, `zitadel`, `hooks`, `plugins` or `databaseUrlFile` is refused as an unknown field, and an archive that holds the mesh's files or an identity database is refused by a restore.
- A Docker install is one container of `ghcr.io/aiviarium/rookery`: its `rookery` service runs `rookery server run`, which keeps the hub and `rookery serve` running as parts, restarts one that stops with a growing pause, and stops the container when one keeps failing. No container gets the Docker socket. The server's own upgrade (`Server.upgrade`) runs in the container, keeping the release's programs in the `state` volume, and the container runs the newer of those and the image's. `rookery server upgrade --docker DIR --image [--to VERSION]` moves the project's image, `rookery server uninstall --docker DIR [--purge [--yes]]` removes it, and `rookery server status --docker DIR` shows the parts and their restarts and the image. The upgrade from an earlier release turns its project, with the services edge, hub, serve, setup and upgrader, into the one service on the same volumes.
- A plugin's definition is `plugin.spar`, written in the plugin kinds (`git+https://github.com/aiviarium/rookery//rookery/plugin@v1`), which the release carries. The server and `rookery plugin check` read it in process with Sparrow's language core, without Bun: plugin API 1.6.0, `rookery.plugins` 2.8.0, whose reviews add the definition's `warnings` and `migrations`. Migrations are `rename`, `drop`, `setDefault` and `scripted` steps. A plugin still written as `plugin.ts` and `plugin.json` is listed and refused as `plugins.definition_format`. Every built-in plugin is rewritten in Sparrow, and Unity's editor modules are a list to choose from.
- Rookery runs no plugin code on the server, and no longer needs Bun. The extension host, server halves, the `plugins.serverRuntime` setting, the bubblewrap jail and `@rookery/sdk` are gone, and releases no longer carry `rookery-sdk-X.Y.Z.tgz`. `rookery server install` no longer installs Bun or takes `--bun`.
- `box desktop` and `box mcp` are back in Go, with more tools: screenshots of a window or region, with a labelled grid and a scale, double click, drag, move, holding keys, `windows` and `focus`, `wait_change`, and the accessibility tree (`tree`, `click_element`) through a helper the workstation's desktop feature installs.
- A feature's service may declare `uses`, the hub interfaces it calls: rookeryd offers it the hub facets that implement them, under their own names, and passes the calls on as the host's node. Plugin API 1.5.0, capability `service-uses`.
- `rookery plugin source set SOURCE --releases [--release-url URL] | --ref REF` (`Sources.set`, `rookery.plugins` 2.2.0) switches a git source between a ref and its releases in place, then accepts the commit it finds: its plugins, their features and config stay installed throughout, and running it again picks up where it stopped.
- The interface reference is on the documentation site, one page for each interface, generated from `interfaces/docs/` so the gen lane fails when they drift; the `docs` field of `interfaces/vectors/index.json` is gone.
- The command reference is a page of the guide, rendered from the release's `cli.json`; `docs/cli.md` and `rookery help --markdown` are gone.
- The `deps/sparrow` submodule is gone.
- `rookery help --json` writes the command reference as data, and releases carry it as `cli.json`, listed in `SHA256SUMS`, for the documentation site to render.
- The hub is a plain `sparrow hub` of the Sparrow release Rookery is built with, installed as `/usr/lib/rookery/sparrow` by `rookery server install` and `server refresh` (so an upgrade switches existing servers), its config written from the server's hub section by `rookery hub-config` before each start. `--sparrow FILE` installs it on a server that cannot reach GitHub. `rookery hub` and `endpoints.json` are gone; the hub writes `addrs.json`, readable by root and the rookery account only.
- Releases carry `SHA256SUMS.sig`, a hybrid ML-DSA-65 and Ed25519 signature of `SHA256SUMS`. `rookery update`, the server upgrade and `install.sh` (with openssl 3.5 or newer) refuse a bad signature and warn about a missing one.
- `rookery.accounts` 1.2.0 serves the accounts of the built-in issuer (list, invite, deactivate, reactivate, remove, reset, change a role, unlock a paused account), for administrators, and each signed-in person's own credentials (list, remove, add by a link). `rookery user` calls it. Under another issuer every method answers `unavailable`. `first_admin`, on the local socket only, makes a new first-administrator invite while no administrator is active; `rookery server first-admin` prints its link to the operator's terminal, and it is refused while an administrator is active. The server no longer makes that invite again by itself.
- The built-in issuer is Sparrow's sign-in module, which `rookery serve` embeds on Rookery's own SQLite state, with passwords and passkeys, invites and device sign-in. `rookery server install` sets up no login container or reverse proxy, and `--images` and `--postgres-port` are gone: serve serves the sign-in over HTTPS itself, and gets Let's Encrypt certificates for an edge by HTTP-01 on the edge's port 80, keeping the hub's own key so its pin stays. The first administrator signs in with an invite link that the install prints. A backup holds no identity database; a restore refuses an archive of an earlier build that does. `rookery server install --no-passwords` turns passwords off at the issuer, which then signs people in with passkeys only; it is kept in server.json. A server of an earlier build keeps trusting the identity stack it runs, which stays running, and answers the accounts methods with `unavailable`. Rookery declares the roles `admin`, `ops` and `member` to the sign-in module.
- One program, `rookery`, is the CLI, the hub, `rookery serve`, rookeryd, box
  and the mesh daemon, for Linux, and the CLI for macOS and Windows.
- Every call goes through a Sparrow hub. The JSON-RPC API, `/ws`, `/rpc` and
  rookeryd's HTTP API are gone.
- Rookery runs its own Nebula mesh and is its certificate authority, with an
  offline CA for the infrastructure. No other VPN is needed.
- People sign in at the issuer `rookery serve` runs, and nowhere else: the
  options of another OpenID provider are gone. Local accounts and one-time links are gone; `rookery mesh
  invite` makes the first credential of a machine.
- `rookery server install`, here or over SSH as `root@ADDRESS`, replaces the
  `rookery-server` recipe and the server's container. `rookery host add` and
  `rookery host join` enrol hosts; after enrolment no SSH is used.
- Hosts apply their profiles with Ansible locally, from a bundle Rookery
  streams to them. Incus and Docker provisioners are built in, and machines
  join as hosts through the engines' APIs.
- Plugin sources are folders and git repositories pinned by commit, which
  replace the packaged plugins and their registries.
- A git plugin source can follow its repository's published releases
  (`plugin source add --releases`, GitHub or a mirror) instead of a ref. Its
  plugins' tasks get the accepted release's address and `SHA256SUMS` as
  `rookery_plugin_source_release` and `rookery_plugin_source_sha256`, under
  the new capability `plugin-releases`.
- `rookery desktop` opens the RDP session of a host's workstation in a
  native client.
- Rookery keeps no shared data services of its own beyond grants, jobs,
  secrets and the audit log. The data, documents, issues, messages, settings,
  storage, people and their other services, which `rookery serve` had stopped
  running, are gone from its code and its interfaces, and `release.json` lists
  only what Rookery serves. `rookery user`, whose service no server ran, is
  gone.
- Rookery is a slice controller of its hub: it commits its nodes and the
  grants on its facets to the slice `rookery` (scope `rookery.*` and
  `host.*`, facet `sparrow.hub.slice.rookery`) and leaves the rest of the
  hub's document to the hub administrator, but for its slice and two grants
  it puts there as the bootstrap administrator. A hub that Rookery
  controlled whole before moves to the slice at the next start.
- Any Linux machine joins with the line `rookery host invite` prints, or with
  the `#cloud-config` that `--cloud-init` prints for its first boot. The
  release assets are `rookery-<os>-<arch>` with `SHA256SUMS`.
- rookeryd runs terminals itself, on a headless emulator in Go, and they outlive
  rookeryd: each account's terminals live in a terminal holder that a restart
  or an update of rookeryd leaves running. A viewer that attaches gets the
  screen drawn as it is, full-screen programs included. The outside terminal
  core rookeryd installed is gone, with `Terminals.connect` and
  `Terminals.update`.
- `Terminals.interrupt` takes a `key`. Rookery no longer reads a screen to find
  a program's state: `rookery/term/tui`, the profiles, `Terminals.tree`,
  `locate`, `waitFor`, `act`, `select` and `profiles`, and the feature field
  `terminalProfiles` are gone (a plugin that still declares it loads), and so
  is the guess from a program's name and output. Hosts delete
  `/etc/rookery/tui.d` on their next apply.
- Clients keep their own values in `rookery.settings` under `client.` keys
  they pick: JSON at user, space and member scope, which Rookery declares
  nothing for and doesn't read.
- Each release publishes `release.json`, its release manifest: the interfaces,
  plugin API and capabilities it provides and the interfaces its command line
  requires. `rookery version --json` prints the same. The release also has
  `webdev-linux-amd64` for clients' CI, and `SHA256SUMS` covers every file.
- The command line checks the server it connects to, and says when one of them
  has to be updated, before a command fails on a method it doesn't know.
  `rookery update [--to VERSION]` replaces the command line with a release,
  checked against its `SHA256SUMS`.
- An upgrade of the server checks the installed plugins against the target
  release's `release.json` first, and refuses one that would stop a plugin from
  working, or a release without a manifest, unless forced (`rookery server
  upgrade --force`, `UpgradeRequest.force`). `ReleaseCheck.blockers` and
  `rookery server status` show them beforehand, and the server never upgrades
  by itself past one.
