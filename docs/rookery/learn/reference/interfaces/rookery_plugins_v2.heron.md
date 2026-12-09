# rookery.plugins@2 {#rookery_plugins_v2}

<!-- A copy of the interface document in interfaces/; do not edit by hand. -->

Plugin sources pinned by commit, which follow a ref or published releases, reviewing plugins evaluated in the sandbox, installing and upgrading them as reviewed, and the installed plugins with their stored definitions.

- Version: 2.1.0
- Implemented by: rookery.plugins on node rookery
- Hash: `0191fbd8cb2eac482514d6ed6933aab1e334356cf2be4179d1d9d0e05f0dd81e1d`
- Vectors: vectors/rookery.plugins@2.json

Every method needs `use` on the facet unless it says `manage`. Errors are core status codes. Their details are the core library's ErrorDetail (type 82), which conform.Facet adds to every facet.

## Service 0: Sources {#rookery_plugins_v2_service_0_sources}

Plugin sources.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 0 | `list` | unit | list&lt;[PluginSource](#rookery_plugins_v2_pluginsource)> | use |  | The plugin sources, with the commit each is pinned to and any newer one seen. (idempotent) |
| 1 | `add` | [AddSource](#rookery_plugins_v2_addsource) | [SourceAdded](#rookery_plugins_v2_sourceadded) | manage | invalid_argument, already_exists | Adds a source and reads it, as a job. |
| 2 | `remove` | [SourceId](#rookery_plugins_v2_sourceid) | unit | manage | failed_precondition | Removes a source no installed plugin comes from. (idempotent) |
| 3 | `check` | [CheckUpdates](#rookery_plugins_v2_checkupdates) | [JobRef](#rookery_plugins_v2_jobref) | manage |  | Reads sources again for newer commits, as a job. Installs nothing. |
| 4 | `accept` | [AcceptUpdate](#rookery_plugins_v2_acceptupdate) | [JobRef](#rookery_plugins_v2_jobref) | manage | invalid_argument, not_found, failed_precondition | Moves a source to a newer commit and updates its installed plugins as reviewed, as a job. Refused while a profile's values of a changed feature no longer fit and the plugin brings no migrate. |
| 5 | `trust` | [TrustKeys](#rookery_plugins_v2_trustkeys) | [PluginSource](#rookery_plugins_v2_pluginsource) | manage | invalid_argument, not_found, failed_precondition | Replaces the keys a source trusts. Installed plugins stay; the keys hold for every install and accept after. (idempotent) |

## Service 1: Plugins {#rookery_plugins_v2_service_1_plugins}

Installed plugins.

| ID | Method | Input | Output | Level | Errors | |
|---|---|---|---|---|---|---|
| 10 | `list` | unit | list&lt;[PluginInfo](#rookery_plugins_v2_plugininfo)> | use |  | The installed plugins. (idempotent) |
| 11 | `get` | [PluginId](#rookery_plugins_v2_pluginid) | [PluginInfo](#rookery_plugins_v2_plugininfo) | use | not_found | One installed plugin. (idempotent) |
| 12 | `install` | [InstallPlugins](#rookery_plugins_v2_installplugins) | [JobRef](#rookery_plugins_v2_jobref) | manage | invalid_argument, not_found, already_exists | Installs reviewed plugins from a source at its commit, as a job. |
| 13 | `uninstall` | [PluginId](#rookery_plugins_v2_pluginid) | [JobRef](#rookery_plugins_v2_jobref) | manage | not_found, failed_precondition | Removes a plugin and its grants, and fails its waiting jobs, as a job. Refused while a profile lists one of its features. |
| 14 | `setEnabled` | [SetEnabled](#rookery_plugins_v2_setenabled) | [PluginInfo](#rookery_plugins_v2_plugininfo) | manage | not_found | Turns a plugin on or off. (idempotent) |
| 15 | `review` | [ReviewPlugins](#rookery_plugins_v2_reviewplugins) | list&lt;[PluginReview](#rookery_plugins_v2_pluginreview)> | manage | invalid_argument, not_found | Evaluates plugins of a source in the sandbox and shows what installing them would accept. Installs nothing. |

## Types {#rookery_plugins_v2_types}

### Principal {#rookery_plugins_v2_principal}

alias 64. Who acts or is granted: user:&lt;sub>, group:&lt;id> or node:&lt;id>, and * for everyone in a grant (core 10.4).

Encoded as string.

### Uri {#rookery_plugins_v2_uri}

alias 65. A resource or an entity, as scheme://id, such as host://&lt;32 hex digits> or notes.note://&lt;id>.

Encoded as string.

### JobId {#rookery_plugins_v2_jobid}

alias 69. A job's id, a UUIDv7.

Encoded as uuid.

### Level {#rookery_plugins_v2_level}

enum 76. A level on a resource. Each includes the ones before it.

| Sigil | Value | |
|---|---|---|
| 64 | `view` | See it and its state. |
| 65 | `use` | Work with it: open sessions, read and write its data. |
| 66 | `manage` | Change it, act on it as root, and grant levels on it. |

### JobRef {#rookery_plugins_v2_jobref}

struct 78. A job that a method started. Follow it with rookery.jobs Jobs.watch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [JobId](#rookery_plugins_v2_jobid) | The job's id. |
| 1 | `kind` | string | What the job does, such as apply or resource.create. |
| 2 | `subject` | [Uri](#rookery_plugins_v2_uri), optional | What the job works on, such as host://&lt;hex>. |

### Problem {#rookery_plugins_v2_problem}

struct 81. One thing wrong with an input.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `path` | list&lt;string> | Where it is, as field names and list indexes from the input's root, such as &#91;"ops", "3", "values", "title"&#93;. |
| 1 | `message` | string | What is wrong, and what to change. |
| 2 | `code` | string, optional | A stable code for programs, such as required or too_long. |

### ErrorDetail {#rookery_plugins_v2_errordetail}

union 82. The typed details of an error. It travels in Error.details as the dynamic value &#91;82, detail&#93;.

| Tag | Variant | Type | |
|---|---|---|---|
| 0 | `problems` | list&lt;[Problem](#rookery_plugins_v2_problem)> | invalid_argument: what is wrong with the input. |
| 1 | `precondition` | [Precondition](#rookery_plugins_v2_precondition) | failed_precondition: the state that is missing, and how to get there. |
| 2 | `conflict` | [Conflict](#rookery_plugins_v2_conflict) | aborted or already_exists: what the input conflicts with. |
| 3 | `missing` | [Missing](#rookery_plugins_v2_missing) | not_found: what was not found. |
| 4 | `denied` | [Denied](#rookery_plugins_v2_denied) | permission_denied: the level that is needed. |
| 5 | `retry` | [Retry](#rookery_plugins_v2_retry) | resource_exhausted or unavailable: when to try again. |

### Precondition {#rookery_plugins_v2_precondition}

struct 83. A state that a call needs and that is not there.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `reason` | string | A stable dotted code, such as host.offline or provisioner.holds_resources. |
| 1 | `message` | string | What is wrong, for a person. |
| 2 | `fix` | string, optional | What to do next: a command, or the method to call. |

### Conflict {#rookery_plugins_v2_conflict}

struct 84. What an input conflicts with.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `revision` | uint, optional | The revision that is current now. |
| 1 | `holder` | [Principal](#rookery_plugins_v2_principal), optional | Who holds the lock or lease. |
| 2 | `existing` | string, optional | The id or name of what already exists. |

### Missing {#rookery_plugins_v2_missing}

struct 85. What was not found.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kind` | string | What kind of thing, such as host or job. |
| 1 | `id` | string | The id or name that was asked for. |

### Denied {#rookery_plugins_v2_denied}

struct 86. The level a call needs.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `resource` | [Uri](#rookery_plugins_v2_uri), optional | The resource it needs it on. |
| 1 | `need` | [Level](#rookery_plugins_v2_level) | The level it needs. |

### Retry {#rookery_plugins_v2_retry}

struct 87. When a call may be tried again.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `afterMs` | uint | Milliseconds to wait first. |

### Failure {#rookery_plugins_v2_failure}

struct 88. An error as data, for results that report failures, such as a job's or one item of a batch.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `status` | uint | A core status code (core 8). |
| 1 | `message` | string | What went wrong. |
| 2 | `detail` | [ErrorDetail](#rookery_plugins_v2_errordetail), optional | Typed details. |

### PluginId {#rookery_plugins_v2_pluginid}

alias 98. A plugin's id, such as incus: lowercase letters, digits and -.

Encoded as string.

### SourceId {#rookery_plugins_v2_sourceid}

alias 128. A plugin source's id, a UUIDv7.

Encoded as uuid.

### SourceKind {#rookery_plugins_v2_sourcekind}

enum 129. Where a source's plugins come from.

| Sigil | Value | |
|---|---|---|
| 128 | `builtin` | Built into this release of Rookery. |
| 129 | `folder` | A folder on the server's machine. |
| 130 | `git` | A git repository. |
| 135 | `dev` | A local plugin folder loaded in development. |

### PluginSource {#rookery_plugins_v2_pluginsource}

struct 130. A place plugins are installed from, pinned to a commit.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [SourceId](#rookery_plugins_v2_sourceid) | Its id. |
| 1 | `kind` | [SourceKind](#rookery_plugins_v2_sourcekind) | What it is. |
| 2 | `location` | string | Its folder, or its repository's URL. |
| 3 | `ref` | string, optional | The branch or tag it follows. |
| 4 | `commit` | string | The commit its plugins are installed from. |
| 5 | `latest` | string, optional | The newest commit seen on ref, when it differs from commit. |
| 6 | `checkedAt` | timestamp, optional | When ref was last read. |
| 7 | `plugins` | list&lt;[PluginId](#rookery_plugins_v2_pluginid)> | The plugins it holds at commit. |
| 8 | `problem` | [Failure](#rookery_plugins_v2_failure), optional | Why it could not be read. |
| 9 | `keys` | list&lt;string>, optional | The public keys it trusts, as ed25519:&lt;base64> or mldsa65-ed25519:&lt;base64>, or the short form of a hybrid key, mldsa65-ed25519:sha256:&lt;hex>. When there are any, only plugins one of them signed install from it. |
| 10 | `releases` | bool, optional | Whether it follows the newest published release, which is not a pre-release, instead of a ref. |
| 11 | `releaseUrl` | string, optional | The mirror of the release files it reads releases from. Absent: GitHub's releases of its repository. |
| 12 | `version` | string, optional | The release commit is, for a source that follows releases. |
| 13 | `latestVersion` | string, optional | The release latest is, when it is newer than version. |

### AddSource {#rookery_plugins_v2_addsource}

struct 131. A source to add.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `kind` | [SourceKind](#rookery_plugins_v2_sourcekind) | folder or git. |
| 1 | `location` | string | The folder, or the repository's URL. |
| 2 | `ref` | string, optional | The branch or tag to follow. The repository's default branch by default. |
| 3 | `keys` | list&lt;string>, optional | The public keys to trust, as ed25519:&lt;base64> or mldsa65-ed25519:&lt;base64>, or the short form of a hybrid key, mldsa65-ed25519:sha256:&lt;hex>. When there are any, only plugins one of them signed install from it. |
| 4 | `releases` | bool, optional | Follow the newest published release instead of a ref: a git source only, and not with ref. Its plugins' tasks get the release's version, the address of its files and their SHA-256 (capability plugin-releases). |
| 5 | `releaseUrl` | string, optional | A mirror of the release files, laid out as &lt;url>/latest, a file holding the newest tag, and &lt;url>/&lt;tag>/&lt;file>. Default for a https://github.com/OWNER/NAME repository: its GitHub releases. |

### SourceAdded {#rookery_plugins_v2_sourceadded}

struct 132. A source being read.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `source` | [SourceId](#rookery_plugins_v2_sourceid) | Its id. |
| 1 | `job` | [JobRef](#rookery_plugins_v2_jobref) | The job that reads it. |

### CheckUpdates {#rookery_plugins_v2_checkupdates}

struct 133. Which sources to read again.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `source` | [SourceId](#rookery_plugins_v2_sourceid), optional | Only this one. Absent: every source. |

### AcceptUpdate {#rookery_plugins_v2_acceptupdate}

struct 134. A commit to move a source to, with its installed plugins as reviewed there.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `source` | [SourceId](#rookery_plugins_v2_sourceid) | The source. |
| 1 | `commit` | string | The commit, which check found. |
| 2 | `plugins` | list&lt;[AcceptedPlugin](#rookery_plugins_v2_acceptedplugin)> | Every plugin installed from the source that the commit holds, each with the digest of its review at the commit. |

### PluginState {#rookery_plugins_v2_pluginstate}

enum 135. Whether a plugin runs.

| Sigil | Value | |
|---|---|---|
| 131 | `active` | Installed and running. |
| 132 | `disabled` | Installed and turned off. |
| 133 | `failed` | Installed, but it could not start; see problem. |
| 134 | `installing` | Being installed or updated. |

### PluginInfo {#rookery_plugins_v2_plugininfo}

struct 136. An installed plugin: its manifest's identity and permissions, and the definition stored when it was accepted.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | [PluginId](#rookery_plugins_v2_pluginid) | Its id. |
| 1 | `label` | string | Its name for people. |
| 2 | `description` | string, optional | What it does. |
| 3 | `version` | string | Its version. |
| 4 | `source` | [SourceId](#rookery_plugins_v2_sourceid) | Where it came from. |
| 5 | `commit` | string | The source's commit it was installed from. |
| 6 | `state` | [PluginState](#rookery_plugins_v2_pluginstate) | Whether it runs. |
| 7 | `problem` | [Failure](#rookery_plugins_v2_failure), optional | Why it does not. |
| 8 | `permissions` | list&lt;string> | What its manifest lets it do, such as machines:apply. |
| 9 | `definition` | [PluginDefinition](#rookery_plugins_v2_plugindefinition) | What it contributes, as evaluated and accepted at install. |
| 10 | `facets` | list&lt;string> | The facets its server half publishes. |
| 11 | `installedAt` | timestamp | When it was installed. |
| 12 | `updatedAt` | timestamp | When it last changed. |
| 13 | `release` | string, optional | The source's release it was installed from, when the source follows releases. |
| 14 | `restarts` | uint, optional | How often its server half ended by itself in the last ten minutes and was started again. Past five it fails. Absent: none. |

### InstallPlugins {#rookery_plugins_v2_installplugins}

struct 137. Plugins to install from a source, as reviewed.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `source` | [SourceId](#rookery_plugins_v2_sourceid) | The source. |
| 1 | `plugins` | list&lt;[AcceptedPlugin](#rookery_plugins_v2_acceptedplugin)> | The plugins, each with the digest of its review. |

### SetEnabled {#rookery_plugins_v2_setenabled}

struct 138. Turning a plugin on or off.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `plugin` | [PluginId](#rookery_plugins_v2_pluginid) | The plugin. |
| 1 | `enabled` | bool | On or off. |

### AcceptedPlugin {#rookery_plugins_v2_acceptedplugin}

struct 139. A plugin as someone reviewed it.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `plugin` | [PluginId](#rookery_plugins_v2_pluginid) | The plugin. |
| 1 | `digest` | bytes | The digest its review showed. The install fails when the plugin evaluates to anything else. |

### ReviewPlugins {#rookery_plugins_v2_reviewplugins}

struct 140. Plugins of a source to evaluate, before installing or upgrading them.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `source` | [SourceId](#rookery_plugins_v2_sourceid) | The source. |
| 1 | `commit` | string, optional | The commit to evaluate them at: the source's, or the newer one check found. |
| 2 | `plugins` | list&lt;[PluginId](#rookery_plugins_v2_pluginid)> | The plugins, by id. |

### PluginReview {#rookery_plugins_v2_pluginreview}

struct 144. What installing a plugin would accept: its manifest and its evaluated contributions together.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `plugin` | [PluginId](#rookery_plugins_v2_pluginid) | The plugin. |
| 1 | `label` | string | Its name for people. |
| 2 | `description` | string, optional | What it does. |
| 3 | `version` | string | Its version. |
| 4 | `license` | string, optional | Its license, as an SPDX expression. |
| 5 | `permissions` | list&lt;string> | What its manifest lets it do. |
| 6 | `requires` | map&lt;string, string> | The version ranges it needs: rookery for Rookery's plugin API, and other plugins by id. |
| 7 | `definition` | [PluginDefinition](#rookery_plugins_v2_plugindefinition) | What it contributes. |
| 8 | `digest` | bytes | The digest to accept it by, of its manifest, its definition and its files. |
| 9 | `signer` | string, optional | The key whose signature of the digest its plugin.sig holds, as ed25519:&lt;base64> or the short form of a hybrid key, mldsa65-ed25519:sha256:&lt;hex>, when that signature is good. |
| 10 | `installed` | string, optional | The version installed now, for an upgrade. |
| 11 | `refused` | string, optional | Why it cannot be installed now, such as a profile whose values of a feature no longer fit its config. |
| 12 | `capabilities` | list&lt;string>, optional | Rookery capabilities it needs, such as plugin-sources. |

### TrustKeys {#rookery_plugins_v2_trustkeys}

struct 145. The keys a source trusts.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `source` | [SourceId](#rookery_plugins_v2_sourceid) | The source. |
| 1 | `keys` | list&lt;string> | The public keys, as ed25519:&lt;base64>, mldsa65-ed25519:&lt;base64> or mldsa65-ed25519:sha256:&lt;hex>. None: any plugin someone reviewed installs, signed or not. |

### HostType {#rookery_plugins_v2_hosttype}

enum 560. What Rookery does with a host. Readers handle values they don't know.

| Sigil | Value | |
|---|---|---|
| 560 | `managed` | rookeryd and box: sessions, files, units, logs, actions and secrets. |
| 561 | `nest` | Also applying, roll-outs and plugin features, such as engines that host machines. |
| 562 | `workstation` | The whole profile: accounts, the desktop and what plugins install. |

### PluginDefinition {#rookery_plugins_v2_plugindefinition}

struct 576. What a plugin contributes, as its plugin.ts evaluates in the sandbox.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `features` | list&lt;[FeatureDefinition](#rookery_plugins_v2_featuredefinition)> | The host features it brings. |
| 1 | `collections` | list&lt;bytes> | Removed. |
| 2 | `webhooks` | list&lt;bytes> | Removed. |
| 3 | `types` | bytes | Removed. |
| 4 | `migrates` | bool | Whether plugin.ts exports migrate, which carries a feature's config values from an earlier version to this one. |
| 5 | `settings` | string | Removed. |
| 6 | `connections` | list&lt;bytes> | Removed. |
| 7 | `schedules` | list&lt;bytes> | Removed. |
| 8 | `spaceKinds` | list&lt;bytes> | Removed. |
| 9 | `migratesData` | bool | Removed. |
| 10 | `interfaces` | list&lt;[InterfaceDocument](#rookery_plugins_v2_interfacedocument)>, optional | Sparrow interface documents that its features' services implement. They go to a host with each feature that has a service, and the host's node brings them to the hub, so the hub accepts the services' implements claims. |

### FeatureDefinition {#rookery_plugins_v2_featuredefinition}

struct 577. A host feature: what an apply installs and runs on a host that lists it, and the actions it brings.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `id` | string | Its id within the plugin, such as engine: lowercase letters, digits, - and _. |
| 1 | `label` | string | Its name for people. |
| 2 | `description` | string, optional | What it does. |
| 3 | `hostTypes` | list&lt;[HostType](#rookery_plugins_v2_hosttype)> | The host types a profile may list it on. |
| 4 | `requires` | list&lt;string> | Features a profile lists before it, as plugin/feature. |
| 5 | `packages` | list&lt;string> | Ubuntu packages the apply installs. |
| 6 | `tasks` | string, optional | The Ansible tasks the apply runs, a file in the plugin's folder. |
| 7 | `script` | string, optional | The script its actions run, a file in the plugin's folder, with the action's name as its first argument. |
| 8 | `units` | list&lt;string> | The systemd units it runs. |
| 9 | `guide` | string, optional | A guide for agents the apply installs, a file or a Jinja template in the plugin's folder. |
| 10 | `offers` | list&lt;[Offer](#rookery_plugins_v2_offer)> | The provisioner types a nest offers once the feature is applied. |
| 11 | `facet` | bytes | Its Sparrow facet document: the struct type Config, which a profile's value of the feature is, and its actions as methods of the service Actions. Fields carry rookery.ui.* annotations; methods rookery.ui.label, rookery.confirm, rookery.account and rookery.extends. |
| 12 | `ports` | list&lt;[PortDefinition](#rookery_plugins_v2_portdefinition)>, optional | The ports on the host's loopback its services listen on, which callers with use on the host may reach through Network.connect. |
| 13 | `recommended` | list&lt;[HostType](#rookery_plugins_v2_hosttype)>, optional | The host types it is on by default for, in a new profile: some of hostTypes. |
| 14 | `terminalProfiles` | list&lt;string> | Removed. |
| 15 | `service` | [ServiceDefinition](#rookery_plugins_v2_servicedefinition), optional | A program rookeryd keeps running on a host where the feature is applied. It speaks Sparrow on its standard input and output, and rookeryd publishes its facets under the host's node. |

### Offer {#rookery_plugins_v2_offer}

struct 578. A provisioner type a feature offers.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `type` | string | Its name within the plugin, such as vm: the provisioner type is plugin/type. |
| 1 | `label` | string | Its name for people. |
| 2 | `description` | string, optional | What it makes. |

### PortDefinition {#rookery_plugins_v2_portdefinition}

struct 587. A port on the host's loopback a feature's service listens on.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `port` | uint | The port, from 1 to 65535. |
| 1 | `name` | string | Its name within the feature, such as rdp: lowercase letters, digits and -. |
| 2 | `label` | string | Its name for people. |
| 3 | `protocol` | string, optional | What it speaks, for clients to pick a program: rdp, vnc, http or tcp. tcp when absent. |

### ServiceDefinition {#rookery_plugins_v2_servicedefinition}

struct 588. A feature's service: a program rookeryd starts as an account, restarts when it ends, and stops when the feature is no longer applied. It is the Sparrow client on its standard input and output.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `command` | list&lt;string> | The program and its arguments. The program is an absolute path, or a name looked up on the account's PATH. |
| 1 | `account` | string, optional | The account it runs as: agent (the default) or root. |
| 2 | `facets` | list&lt;string> | The facets of its Hello that rookeryd publishes, by name: lowercase letters, digits, - and _. Each is published as host.&lt;id>.svc.&lt;plugin>.&lt;feature>.&lt;name>, and calls reach it with the caller's principal, groups and context as the hub set them. |

### InterfaceDocument {#rookery_plugins_v2_interfacedocument}

struct 589. A Sparrow interface document a plugin brings.

| Tag | Field | Type | |
|---|---|---|---|
| 0 | `file` | string | Its file in the plugin's folder: the document in Sparrow's canonical CBOR encoding. |
| 1 | `document` | bytes, optional | The document, read from file when the plugin is evaluated. |
