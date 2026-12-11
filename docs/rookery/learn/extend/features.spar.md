# Features and tasks {#features}

Host features are what a plugin installs on a host, each named `plugin/feature`. Profiles list them in the order they apply, and on each apply the role on the host runs them one after another. A plugin with features needs the permission `machines:apply`.

## Declaring a feature {#declaring_a_feature}

```
import("git+https://github.com/aiviarium/rookery//rookery/plugin@v2")

docker: plugin(name = "Docker", version = "0.10.0", permissions = [machines_apply]) {
  /// The Docker engine on a nest, for Rookery's machines.
  engine: feature(
    label = "Docker engine",
    host_types = [nest],
    packages = ["docker.io"],
    tasks = "tasks/engine.yml",
    script = "scripts/docker.sh",
    units = ["docker"],
    guide = "guide.md",
  ) {
    Config: type {
      /// Install Sysbox beside Docker.
      @label("Sysbox")
      sysbox: Bool = false
    }

    /// An Ubuntu container with systemd. It joins as a host.
    container: offer(label = "Docker container")

    /// The engine's version, runtimes and containers.
    status: action(label = "Docker", account = root, role = status, result = status)
  }
}
```

| Field | Meaning |
| --- | --- |
| `label` | What `rookery profile features` and a view show |
| `host_types` | The host types it is for: `nest`, `workstation` or both. The default is `workstation` |
| `recommended` | The host types it is on by default for in a new profile |
| `requires` | Other features it needs before it, as `plugin/feature` of this plugin or one it requires |
| `packages` | Ubuntu packages the role installs before the tasks |
| `tasks` | An Ansible tasks file in the plugin, run after the packages |
| `script` | A script in the plugin that the feature's actions run |
| `guide` | A Markdown file, installed for agents as `/etc/rookery/guides/<plugin>-<feature>.md` |
| `units` | The systemd units whose state rookeryd reports once it is applied |
| `Config` | The values a profile gives the feature, a record type |
| `offer` nodes | Provisioner types it can offer on a nest |
| `daemon` node | A program rookeryd keeps running while the feature is applied, whose Sparrow facets it publishes. See [Host services](#learn.extend.services) |
| `action` nodes | What people can run on a host with the feature |

The feature's id is its node's name, `engine`, and its description is the node's doc comment.

## Config {#config}

`Config` is a record type whose members are the language's types, such as `String`, `Bool`, `Int` and `List(String)`, each optional or not. Its annotations say how the CLI and a renderer show a member; Rookery writes them into the feature facet as Sparrow's descriptions:

| Annotation | Meaning |
| --- | --- |
| `@label("...")` | The field's name |
| `@choices(...)` | The values a string can take. A reference to an action of the same feature instead names the action whose output lines are the choices, offered once the feature is applied; before that the field is free text |
| `@group("...")` | The group a member is shown in |
| A doc comment | What the field is for |
| `= value` | The value a profile gets when it gives none. A field without one, and not optional, is required |

Rookery writes the label as `sparrow.title`, the doc comment as `sparrow.doc` and a multi-line field as the `multiline` format of `sparrow.constraints`. The default, the choices and the group have no word in Sparrow's descriptions, so they stay `rookery.ui.default`, `rookery.ui.choices` and `rookery.ui.group`.

A profile sets them as `docker/engine:sysbox=true`. The tasks read them as `rookery_<plugin>_<name>`, here `rookery_docker_sysbox`, with `-` in the plugin's id written as `_`. Every field has a value: the profile's or its default.

### Secrets {#secret_fields}

A secret is declared, not marked in a field: a `secret` node of the feature, with a label and optionally the file and mode it is written with. The hub seals its value with its own key, as it does other sealed values. A read of the profile, its revisions and a check answer only the names of the secrets that have a value (`FeatureUse.secrets`), never a value. A write sets a secret by giving it text, clears it with empty text, and keeps it when the field is left out; a profile that drops the feature forgets its secrets. The value reaches the host only in the apply's request, into the task variable `rookery_<plugin>_<name>` like any field. It is not in `ROOKERY_CONFIG`, in the host's records, in `Feature.state`, or in a job's log or result. A task that uses it sets `no_log: true`, writes it to a file only the account that needs it can read, and never puts it in a command line.

`rookery profile set HOST --feature plugin/feature --secret plugin/feature:field` reads the value from standard input, a line for each `--secret`, or asks for it without echo at a terminal. It is refused on the command line, where the shell's history and the process list would keep it. `--clear-secret plugin/feature:field` removes it, and `rookery profile show` lists the secrets that are set as `field=(set)`.

## The feature's facet and actions {#the_features_facet_and_actions}

Once an apply that lists the feature succeeds, the host publishes the facet `host.<id>.f2.<plugin>.<feature>`, such as `host.<id>.f2.docker.engine`. It implements `rookery.feature@1`, whose `Feature.state` answers the config the feature was applied with (without its secrets), its units, the plugin's version and the apply. The facet's other methods are the feature's actions, in the service `Actions`; they are those of the host's last good apply, and come back when rookeryd restarts. The facet's definition holds nothing of the host, so every host with the same version of the feature shares it.

Each action runs the feature's script as the agent account or, with `account = root`, as root; a root action needs manage on the host. The arguments are the action's name, then its parameters in their order: text as it is, a bool as `true` or `false`, a number in decimal, a list as its items one a line, an absent optional parameter as an empty argument. The script's output, stdout and stderr, streams back as lines; with `terminal = true` it runs on a terminal and its bytes stream back. A script that exits with anything but 0 fails the call after its output. `confirm` asks a question before it runs, and `role` says what the action is to a client, such as `status` for the feature's state. The Ansible role installs the script as `/usr/local/lib/rookery/features/<plugin>-<feature>`.

```sh title="scripts/backup.sh"
case $1 in
  restore) id=$2; restic restore "$id" --target / ;;
esac
```

## Tasks {#tasks}

The tasks run on the host as root, with `ansible-playbook -c local`. They are ordinary Ansible tasks, included by the role once the feature's packages are in. Write them so a second run doesn't change anything.

Variables the tasks can use:

| Variable | Holds |
| --- | --- |
| `rookery_type` | The host's type |
| `rookery_user`, `rookery_home` | The account the features install for, and its home: the agent on a workstation, the agent account sessions run as on any other host that has one, else `root` |
| `rookery_plugin_dir` | The plugin's folder inside the bundle, for files and templates |
| `rookery_plugin_source_kind` | Where the plugin's code was accepted from: `git`, `folder` or `builtin` |
| `rookery_plugin_source_location` | The repository's URL, the folder's path on the server, or `rookery` |
| `rookery_plugin_source_commit` | The commit an admin accepted. For a folder it is `sha256:` and the hash of its files. A built-in plugin has none |
| `rookery_plugin_source_version` | For a source that follows releases, the version of the accepted release, else `""` |
| `rookery_plugin_source_release` | For a source that follows releases, the address of the release's files, with a `/` at its end, else `""` |
| `rookery_plugin_source_sha256` | For a source that follows releases, each of the release's files by name, with its SHA-256 in hex from the release's `SHA256SUMS`, else an empty map |
| `rookery_<plugin>_<field>` | The feature's config |
| `rookery_agent`, `rookery_operator` | The accounts, on a workstation |
| `rookery_etc` | `/etc/rookery` |

### Deploying the plugin's own code {#deploying_the_plugins_own_code}

A feature's config holds installation choices only. It never holds a commit, a version, a branch or a credential. The code the tasks deploy is the plugin's, at the commit an admin accepted for its source (`Sources.check`, then `Sources.accept`). A host moves to a newer commit with the next apply.

A plugin with its service in its source's git repository fetches that commit:

```yaml title="tasks/agent.yml"
- name: Fetch the service at the accepted commit
  ansible.builtin.git:
    repo: "{{ rookery_plugin_source_location }}"
    dest: /opt/example-agent
    version: "{{ rookery_plugin_source_commit }}"
  when: rookery_plugin_source_kind == 'git'
```

A plugin whose source follows releases can fetch the release's binary instead, and check it against the release's sums. The three release variables need the capability `plugin-releases` in the `requires` of the plugin node, so an older Rookery refuses the plugin instead of running its tasks without them:

```yaml title="tasks/agent.yml"
- name: Fetch the service of the accepted release
  ansible.builtin.get_url:
    url: "{{ rookery_plugin_source_release }}example-agent-linux-amd64"
    dest: /usr/local/bin/example-agent
    mode: "0755"
    checksum: "sha256:{{ rookery_plugin_source_sha256['example-agent-linux-amd64'] }}"
  when: rookery_plugin_source_release != ''
```

| Source | What the tasks get |
| --- | --- |
| `git` | The URL and the accepted commit, to fetch from the host. A private repository needs a deploy key on the host, which the feature's tasks set up. A source that follows releases also gives the release's version, address and sums |
| `folder` | The path on the server, which a host cannot read, and a hash of the folder's files. Put what the tasks need in the plugin's folder and read it from `rookery_plugin_dir` |
| `builtin` | `rookery`, and no commit: the files are those of the release, in `rookery_plugin_dir` |

The variables are set for each feature, so they hold the source of that feature's plugin. A new accepted commit changes the bundle. A host then shows as out of date even when the plugin's folder is the same.

The log of every task goes back to Rookery as the apply's log. `rookery apply HOST --tag T` runs only the tasks with a tag.

## Offering provisioners {#offering_provisioners}

A nest's feature can make machines. Declare each provisioner type as an `offer` node of the feature, with its label. After an apply that succeeds, rookeryd checks the engine of each type it has, and publishes a facet `host.<id>.prov.<plugin>.<type>` for those that answer. Rookery registers each as a provisioner named `<host>-<plugin>-<type>`.

This version has engines only for Incus and Docker, the ones built into Rookery. A provisioner for another engine is a Sparrow node of its own, `ext.<id>`, with a facet of the interface `rookery.provisioner@1`.

## Guides for agents {#guides_for_agents}

A feature's guide is installed for agents on the host. Write it for an agent that has never seen the machine. Say what is installed and which commands to use. It is an Ansible template, so it can use the feature's config.
