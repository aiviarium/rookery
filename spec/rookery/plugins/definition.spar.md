# Definitions {#definitions}

A plugin's definition is a Sparrow tree: `plugin.spar` at the root of the plugin's folder and the
`.spar` files it includes, written in the [plugin kinds](#plugins.definitions.plugin_kinds). It
declares the plugin's metadata, its features with their configuration, actions, secrets, ports,
offers and services, and the migrations that carry a feature's values to a newer version. The
server checks and evaluates it in its own process with Sparrow's language core, and none of its code runs
then. A scripted migration is the only code a definition holds, and it runs at an upgrade with
only the values it carries.

A plugin is trusted as far as its source is. An operator trusts a source by the keys it signs
with, or by accepting its commits, and a hostile source already counts as a compromise. So
evaluating a definition has no sandbox around it beyond what Sparrow's language core closes off.

<term id="plugin_kinds" aliases={["plugin kinds"]}>
Rookery's Sparrow package of the kinds a definition is written in, `rookery/plugin`, at the version
of Rookery's plugin API. A definition imports it as
`git+https://github.com/aiviarium/rookery//rookery/plugin@v2`, so an author's `heron` installs the
same package the server carries.
</term>

## The format {#format}

| Kind                     | Stands in                         | Declares                                                                                                     |
| ------------------------ | --------------------------------- | ------------------------------------------------------------------------------------------------------------ |
| `plugin`                 | the root of `plugin.spar`, once  | The plugin: its `name`, `version`, `icon`, `license`, `requires` and `permissions`, and the files of its `catalogue` and `interfaces` |
| `feature`                | a plugin                          | A host feature: its `label`, `host_types`, `recommended`, `requires`, `packages`, `tasks`, `script`, `units` and `guide`, and its record type `Config` |
| `action`                 | a feature                         | An action, whose parameters are its input: its `label`, `account`, `confirm`, `result`, `role`, `hidden`, `group`, `terminal` and `job` |
| `secret`                 | a feature                         | A declared secret: its `label`, and the `file` and `mode` it's written with                                 |
| `port`                   | a feature                         | A port on the host's loopback: its number, `label` and `protocol`                                            |
| `offer`                  | a feature                         | A provisioner type the feature offers: its `label`                                                           |
| `daemon`                 | a feature, at most once           | Its [feature service](#applying.features.feature_service): its `command`, `account`, `facets` and `uses`      |
| `rename`, `drop`, `setDefault` | a plugin                    | A declarative [migration step](#plugins.definitions.migrations.migration_step) of one feature                |
| `scripted`               | a plugin                          | A [migration step](#plugins.definitions.migrations.migration_step) that calls a task of the definition       |

<rule id="definition_file" refs="system.server">
<must>read a plugin's definition from `plugin.spar` at the root of its folder, with the `.spar` files of that folder it includes, and take a folder of a source as a plugin when it holds that file or an earlier format's `plugin.ts` or `plugin.json`</must>
</rule>

<rule id="one_plugin_node" refs="system.server">
<must>take the one `plugin` node at the root of `plugin.spar` as the plugin, and refuse a definition with none or more than one</must>
</rule>

<rule id="kinds_carried" refs="system.server">
<must>carry the plugin kinds of its plugin API in the release, and resolve a definition's import of them to that copy</must>
</rule>

<rule id="kinds_published" refs="system.server">
<must>publish the plugin kinds of each release that changes the plugin API from Rookery's repository, tagged `rookery/plugin/v` and the plugin API's version, so the import a definition writes resolves for an author's `heron`</must>
</rule>

<rule id="kinds_major" refs="system.server">
<when>a definition imports a major version of the plugin kinds that the release doesn't carry</when>
<must>refuse the plugin, naming the major version it imports and the one the release carries</must>
</rule>

<rule id="ids_from_names" refs="system.server">
<must>take the id of a plugin, a feature or a port from its node's name with each `_` read as `-`, and refuse a name whose id is over 40 characters</must>
<example>`remote_desktop: feature(…)` declares the feature `remote-desktop`</example>
</rule>

<rule id="names_as_written" refs="system.server">
<must>take a secret's name and an offer's type from its node's name as written</must>
</rule>

<rule id="action_names" refs="system.server">
<must>name an action's method by its node's name in lower camel case, and read the role `sign_in` as `signIn`</must>
</rule>

<rule id="doc_comments" refs="system.server">
<must>take the description of a plugin, a feature and an offer, and the help of an action, a secret and a member of a `Config`, from its node's doc comment</must>
</rule>

<rule id="kind_defaults" refs="system.server">
<must>take a feature without `host_types` as one for workstations, and an action or a feature service without `account` as one the agent account runs</must>
</rule>

<rule id="permission_values" refs="system.server">
<must>read a plugin's `permissions` as `machines_apply`, which is the permission `machines:apply`</must>
</rule>

<rule id="config_type" refs="system.server">
<must>take a feature's configuration type from the record type `Config` in its body, and an action's input from its parameters in order</must>
<then>a feature without `Config` and an action without parameters take an empty struct</then>
</rule>

<rule id="config_keys" refs="system.server">
<must>key a feature's values by the names of its `Config` members as written</must>
<then>the keys a profile stores are the names its definition gives</then>
</rule>

<rule id="sparrow_types" refs="system.server">
<must>map a `Config` and an action's parameters to Sparrow structs as the language maps a record type to Sparrow's schema, and refuse a member whose type Sparrow can't hold</must>
</rule>

<rule id="member_annotations" refs="system.server">
<must>carry a member's doc comment as `sparrow.doc`, the plugin kinds' annotation `label` on it as `sparrow.title`, and a secret's password format and a text's multiline format as `sparrow.constraints`, as every facet describes itself (rookery.clients.views.forms_from_types)</must>
</rule>

<rule id="member_rookery_annotations" refs="system.server">
<must>carry what Sparrow's description annotations have no word for as `rookery.ui.default`, `rookery.ui.choices`, `rookery.ui.group`, `rookery.ui.packages`, `rookery.ui.kind` and, on a role's settings, `rookery.hostTypes`: a member's default, the values or action it chooses from, the group it sits in, the sources of a package selection, how a form takes a number or a size, and the host types that take it</must>
</rule>

<rule id="choices_values" refs="system.server">
<must>let a member's `choices` give a list of values or name an action of the same feature, whose output lines are the values</must>
</rule>

<rule id="packages_member" refs="system.server">
<must>take a `Config` member of the plugin kinds' type `Packages`, with the annotation `packages` giving its sources, its defaults and its groups, as a package selection</must>
</rule>

<rule id="feature_facet" refs="system.server">
<must>build each feature's facet document, `<plugin>.<feature>` at the plugin's version, from its `Config` struct and a service `Actions` with one method for each of its actions</must>
</rule>

<rule id="action_annotations" refs="system.server">
<must>annotate an action's method with `sparrow.title` and `rookery.account`, and with `rookery.confirm`, `rookery.ui.result`, `rookery.role`, `rookery.job`, `rookery.ui.hidden` and `rookery.ui.group` where the action gives them</must>
</rule>

<rule id="action_levels" refs="system.server">
<must>give an action's method the level `manage` when root runs it, and `use` otherwise</must>
</rule>

<example id="definition_example" @display="A definition">

A plugin with one feature, its configuration, two actions, a secret, a service and two
migration steps:

```sparrow
import("git+https://github.com/aiviarium/rookery//rookery/plugin@v2")

/// A notes service on a host, kept running beside its command line.
notes: plugin(
  name = "Notes",
  version = "1.4.0",
  icon = "notebook",
  license = "MIT OR Apache-2.0",
  requires = Requires(rookery = "^2.0.0"),
  permissions = [machines_apply],
  interfaces = ["interfaces/acme.notes.cbor"],
) {
  /// The notes service, started and followed through one Sparrow facet.
  server: feature(
    label = "Notes server",
    host_types = [workstation, nest],
    packages = ["ca-certificates"],
    tasks = "tasks/server.yml",
    script = "scripts/notes.sh",
    guide = "guide.md",
  ) {
    Config: type {
      /// How many notes it keeps. 0 keeps every note.
      @label("Notes kept")
      keep: Int = 0

      /// The folder it stores notes in.
      @label("Folder")
      @choices(folders)
      folder?: String
    }

    /// The service's version and how many notes it holds.
    status: action(label = "Notes server", account = root, role = status, result = status)

    /// The folders the service may store notes in.
    folders: action(label = "Folders", hidden = true)

    /// Removes notes older than the given number of days.
    prune(days: Int = 30): action(label = "Prune notes", job = true, confirm = "Remove old notes?")

    /// A token for the notes API, written where the service reads it.
    token: secret(label = "API token", file = "~/.config/notes/token")

    run: daemon(command = ["/usr/local/lib/notes/notes", "serve", "--stdio"], facets = ["notes"])
  }

  old_keys: drop(server, keys = ["ref", "terminals"])
  kept: rename(server, from = "max_notes", to = "keep", before = "1.3.0")
}
```

</example>

## Evaluation {#evaluation}

<rule id="evaluated_in_process" refs="system.server">
<must>check and evaluate a definition in the server's own process with Sparrow's language core, without starting a program</must>
</rule>

<rule id="evaluation_closed" refs="system.server">
<must>give an evaluation only the plugin's folder, the plugin kinds and the standard packages they import, so that a definition can't import another package or reach the network, a file outside its folder, a program or the environment</must>
</rule>

<rule id="declarations_only" refs="system.server">
<must>evaluate a definition's declarations without calling any of its tasks, when it reads a source as when it reviews a plugin</must>
</rule>

<rule id="evaluation_bounded" refs="system.server">
<must>stop an evaluation after 10 seconds or once it exceeds the library's step budget, and refuse the plugin, saying which ran out</must>
</rule>

<rule id="folder_links" refs="system.server">
<must>refuse a link in the plugin's folder that resolves outside it, before any of its files is read</must>
</rule>

<rule id="definition_errors" refs="system.server">
<if>a definition has an error</if>
<must>refuse the plugin as `plugins.invalid`, and show in its review at most 20 of the errors, each with its file, line and message</must>
</rule>

<rule id="definition_warnings" refs="system.server">
<should>show a definition's warnings in its review without refusing the plugin</should>
</rule>

<rule id="requires_before_errors" refs="system.server">
<when>a definition has an error, and its `plugin` node's `requires` reads and names a plugin API range or a capability the release lacks</when>
<must>refuse the plugin for that unmet requirement rather than for the errors</must>
<then>a plugin written for a newer Rookery says so, instead of listing kinds this release doesn't know</then>
</rule>

## Configuration scope {#config_scope}

<rule id="config_chooses" refs="actors.plugin_author">
<must>keep a feature's configuration to choices of what the feature installs and how it's set up</must>
</rule>

<rule id="config_no_version" refs="actors.plugin_author">
<must_not>declare a configuration member for a commit, a tag or a version of what a feature installs</must_not>
<instead>let the plugin's source decide its own version, and install a third-party tool at its latest release</instead>
</rule>

<rule id="config_no_program_list" refs="actors.plugin_author">
<must_not>declare a configuration member that takes a hand-written list of programs</must_not>
<instead>declare a package selection with the plugin's defaults</instead>
</rule>

<rule id="config_no_credential" refs="actors.plugin_author">
<must_not>declare a configuration member for a credential or an API key</must_not>
<instead>declare a secret, or leave it to the tool's own sign-in</instead>
</rule>

<rule id="config_scope_flagged" refs="system.server">
<should>mark in a plugin's review, as a warning, each `Config` member named `version`, `commit`, `tag` or `ref`, or ending in `_version`, `_token`, `_key` or `_password`</should>
<rationale>a warning keeps a plugin that names such a member for another reason installable, while a reviewer still sees it</rationale>
</rule>

## Migrations {#migrations}

<term id="migration_step" aliases={["migration step"]}>
A node of a plugin, for one of its features, that changes that feature's stored values on their
way to the plugin's newer version. A declarative step names top-level keys of the values, and a
scripted step names a task of the definition. Either may give `before`, the version from which it
no longer applies.
</term>

<rule id="steps_in_order" refs="system.server">
<when>a feature's values are carried to a newer version of its plugin</when>
<must>apply that feature's migration steps in the order the definition writes them</must>
</rule>

<rule id="steps_before" refs="system.server">
<must>apply a migration step with `before` only to values from a version older than `before`, or from a version it doesn't know</must>
</rule>

<rule id="rename_step" refs="system.server">
<must>move the value of a `rename` step's `from` key to its `to` key, and drop `from` without moving it when `to` already has a value</must>
<then>a value without the `from` key is left as it is</then>
</rule>

<rule id="drop_step" refs="system.server">
<must>remove each key a `drop` step names, and pass over a key the values lack</must>
</rule>

<rule id="set_default_step" refs="system.server">
<must>set a `setDefault` step's key to its value when the values lack that key</must>
</rule>

<rule id="scripted_step" refs="system.server">
<must>call the task a `scripted` step names with the feature's id, the version the values come from or `""` when it's unknown, and the values, and take the map it returns as the new values</must>
</rule>

<rule id="scripted_signature" refs="system.server">
<must>refuse a definition whose `scripted` step names a node that isn't a task taking `feature: String`, `from: String` and `config: Map(String, Any)` and returning a map</must>
</rule>

<rule id="scripted_closed" refs="system.server">
<must>run a scripted step as Sparrow's language core runs a task, without any grant, the environment or the clock, and stop it after 10 seconds</must>
</rule>

<rule id="scripted_failure" refs="system.server">
<if>a scripted step throws or runs out of time</if>
<must>refuse the upgrade for each profile it was carrying, with the error, as for values that still don't fit</must>
</rule>

<rule id="migrations_reviewed" refs="system.server">
<must>show a plugin's migration steps in its review, each declarative step in words with its feature, and each scripted step with its feature and its task</must>
</rule>

<rule id="migrates_flag" refs="system.server">
<must>mark a definition as one that migrates when it has a migration step</must>
</rule>

## Views {#views}

A plugin offers people no code and no files of its own to draw it. Its feature facets get the
view the hub derives from what the definition describes, and its feature services' facets carry
the views their interface sources author, or build them as they run.

<rule id="no_client_half" refs="system.server">
<must>publish nothing of a plugin for clients to load, and take a definition in the [plugin kinds](#plugins.definitions.plugin_kinds) 2.0, whose `plugin` has no `client`, as the only format</must>
<then>a definition that names `client` doesn't evaluate, and its review says why</then>
</rule>

<rule id="feature_descriptions" refs="system.host_daemon">
<must>describe a feature facet from its definition with Sparrow's description annotations: a node's `label` as `sparrow.title`, its doc comment as `sparrow.doc`, the plugin's `icon` as `sparrow.icon` of the facet, and a secret's member with `sparrow.constraints` of the format `password`</must>
<then>the view the hub derives for a feature facet labels every action and field as the definition does</then>
</rule>

<rule id="service_views" refs="system.server">
<must>publish the interface documents a plugin's `interfaces` names with the `sparrow.views` annotations their trees compile, so a feature service's facet that claims one carries its authored views, and let a feature service's facet that implements `sparrow.views` build its views itself</must>
</rule>
