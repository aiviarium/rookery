# Writing plugins {#plugins}

A plugin is a folder with a `plugin.heron` at its root, its definition, and the files the definition names. The definition is Heron, written in Rookery's plugin kinds: it declares the plugin's metadata, its features with their configuration, actions, secrets, ports, offers and services, and the migrations that carry a feature's values to a newer version. Everything else is optional:

| Part | What it does | Page |
| --- | --- | --- |
| Host features | What an apply installs on a host, the config a profile gives it, and its actions | [Features and tasks](#learn.extend.features) |
| Provisioners | Machine types a nest offers once a feature is applied | [Features and tasks](#learn.extend.features.offering_provisioners) |
| Data and settings | What a plugin no longer declares, and the values a client keeps | [Data and settings](#learn.extend.data) |
| A client half | A web module that the console loads | [Client halves](#learn.extend.client_halves) |

## The layout {#the_layout}

The plugins that come with Rookery are in the repository under `rookery/plugins/<id>/`. A plugin of your own uses the same layout:

```text
my-plugin/
├── plugin.heron
├── guide.md
├── tasks/
│   └── cli.yml
├── scripts/
│   └── hello.sh
└── client.js
```

A source holds one or more plugin folders, found up to four levels below its root, and Rookery takes each folder with a `plugin.heron` at its root as a plugin.

## The plugin node {#the_plugin_node}

```
import("git+https://github.com/aiviarium/rookery//rookery/plugin@v1")

/// A greeting on every workstation.
hello: plugin(
  name = "Hello",
  version = "0.1.0",
  icon = "message-circle",
  license = "MIT",
  requires = Requires(rookery = "^1.6.0"),
  permissions = [machines_apply],
)
```

| Field | Meaning |
| --- | --- |
| `name`, `version` | What people see, and a semantic version such as `1.2.0` |
| `icon` | A Lucide icon name, such as `container`, for clients to draw |
| `license` | An SPDX expression |
| `requires.rookery` | The versions of Rookery's plugin API it works with, such as `^1.6.0` |
| `requires.capabilities` | Optional Rookery capabilities it needs, such as `plugin-sources` for `rookery_plugin_source_*`, or `plugin-releases` for the release variables of a source that follows releases |
| `requires.plugins` | Other plugins it needs, by id, with a version range each |
| `catalogue`, `interfaces` | The files of its package catalogue and its interface documents |
| `client` | Its client half, a prebuilt ES module |
| `permissions` | What it may do, below |

The plugin's id is its node's name, `hello`, with each `_` read as `-`. The node's doc comment is its description.

## Permissions {#permissions}

| Permission | Lets the plugin |
| --- | --- |
| `machines:apply` | Bring host features, which run as root on the hosts whose profiles list them |

A review refuses a definition that brings something its permissions don't cover: features need `machines:apply`.

Permissions bound a plugin that behaves. The review of its source, and the commit Rookery pins it to, guard against one that doesn't.

## The definition {#the_definition}

The kinds are Rookery's Heron package, `rookery/plugin`, at the version of Rookery's plugin API. Import it as the example above does. The release carries the same package, so `heron` checks a definition against the kinds the server reads.

A plugin node holds its features and its migration steps. A feature holds its `Config` record type, its actions, secrets, ports, offers and at most one service:

```
hello: plugin(
  name = "Hello",
  version = "0.1.0",
  license = "MIT",
  requires = Requires(rookery = "^1.6.0"),
  permissions = [machines_apply],
) {
  /// The greeting command, its settings and its actions.
  command: feature(
    label = "Hello CLI",
    packages = ["hello"],
    tasks = "tasks/cli.yml",
    script = "scripts/hello.sh",
    guide = "guide.md",
  ) {
    Config: type {
      /// The word it greets with.
      @label("Greeting")
      greeting: String = "Hello"
    }

    /// Says hello.
    greet: action(label = "Greet", confirm = "Say hello?")

    /// A token the command reads.
    token: secret(label = "Token", file = "~/.config/hello/token")
  }
}
```

Each member of `Config` is a profile key, named as written. Its doc comment is the field's help, `@label` names it, `@choices` gives its values or an action that answers them, `@group` puts it in a group, and a default set with `=` is what a profile gets when it gives none. An action's parameters are its input, in order.

A migration step changes one feature's stored values. `rename`, `drop` and `setDefault` name top-level keys, and `scripted` names a task of the definition. Each may give `before`, the version from which it no longer applies:

```
old_keys: drop(command, keys = ["ref", "terminals"])
kept: rename(command, from = "max_notes", to = "keep", before = "1.3.0")
```

## Review and evaluation {#review_and_evaluation}

```bash
rookery plugin check ./my-plugin
rookery plugin review SOURCE hello
```

Rookery checks and evaluates a definition in the server's own process with Heron's library, without starting a program. The evaluation gets only the plugin's folder, the plugin kinds and the standard packages they import. A definition therefore can't import another package, reach the network, read a file outside its folder, or run a program. Links in the folder that lead outside it are refused, and a run stops after 10 seconds or the library's step budget.

`plugin check` does it on your machine, against the same kinds the release carries. `plugin review` does it on the server and shows the metadata, requirements and permissions with what the definition brings, and a digest of the evaluated definition and every file in the plugin's folder.

## Install it {#install_it}

Put the plugin in a folder the `rookery` account on the server can read, add it as a source, and install it:

```bash
rookery plugin source add folder /srv/plugins
rookery plugin install SOURCE hello
rookery profile set dev-1 --keep --feature hello/command
rookery apply dev-1
```

`plugin install` shows the review and installs exactly what it showed: it evaluates the definition again and refuses one whose digest differs. Rookery stores that definition with the plugin's version, source and commit. Profiles, the console and every apply read the stored definition, never the source's `plugin.heron` again.

## Sign it {#sign_it}

A signature says the plugin is the one its author released. Make a key once, keep its file private, and sign the plugin after each change:

```bash
rookery plugin key new ~/.config/rookery/plugins.key    # prints the public key, mldsa65-ed25519:...
rookery plugin sign ./my-plugin --key ~/.config/rookery/plugins.key
```

`plugin sign` evaluates the plugin as `plugin check` does and writes `plugin.sig` into its folder: the public key and a signature of the digest. New keys are `mldsa65-ed25519`, a post-quantum ML-DSA-65 signature together with an Ed25519 one, valid only when both hold; `plugin key new --type ed25519` makes an Ed25519 key, which sources still accept. The public key of a composite key is long, so a source may trust it by its short form, `mldsa65-ed25519:sha256:` and the SHA-256 of the key, which `plugin key new` prints too. Commit `plugin.sig` with the plugin. The digest covers the evaluated definition, so sign with the same release of Rookery the servers run, and again after an upgrade that changes it.

Publish the public key where the people who install your plugins can check it. They add the source with `--trust KEY`, or set its keys later with `rookery plugin source trust SOURCE KEY...`. A source that trusts keys installs only plugins one of them signed; review says why it refuses any other, and the install checks again. A source with no keys installs any plugin someone reviewed, signed or not. The built-in plugins come with Rookery and aren't signed.

## Upgrade it {#upgrade_it}

After a change, `rookery plugin source check` sees the source's new commit, and `rookery plugin source accept SOURCE COMMIT` reviews the plugins installed from it at that commit and takes them. A git source is pinned to the commit it was read at.

A new version may change a feature's config. Rookery checks every profile that lists a feature of the plugin against the new definition. Values that no longer fit go through the definition's migration steps; without one, the upgrade is refused. Rookery applies the steps in order and stores the result as a new revision of each profile, by `plugin:<id>`.

## Uninstall it {#uninstall_it}

`rookery plugin uninstall` is refused while a profile lists one of the plugin's features. Uninstalling removes the plugin's record, grants and published interface documents, and fails its waiting jobs.
