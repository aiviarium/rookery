# Plugins {#plugins}

Plugins add host features and provisioners, and they bring client halves for the console. Each is a folder with a `plugin.heron` definition, written in Heron. They come from *sources*. A source is one of three kinds:

| Kind | What it is | Its commit |
| --- | --- | --- |
| `builtin` | The plugins that come with this release of Rookery | The SHA-256 of their files. It moves with Rookery's releases |
| `folder` | A folder on the server | The SHA-256 of its files |
| `git` | A git repository, following a branch or tag | The git commit |

Rookery reads a source at one commit and keeps a snapshot of its plugins in its storage. Every apply builds its bundles from that snapshot. A newer commit is installed only when someone accepts it.

## Sources {#sources}

```bash
rookery plugin source list
rookery plugin source add git https://github.com/example/rookery-plugins --ref main
rookery plugin source add folder /srv/rookery-plugins
rookery plugin source add git https://github.com/example/signed --trust mldsa65-ed25519:sha256:...   # install only plugins this key signed
rookery plugin source add git https://github.com/example/tools --releases           # follow its published releases
rookery plugin source add git https://git.example/tools.git --releases --release-url https://mirror.example/tools
rookery plugin source trust SOURCE KEY...     # change the keys; none to trust any reviewed plugin
rookery plugin source check                   # look for newer commits; installs nothing
rookery plugin source accept SOURCE COMMIT    # review it, move to it and update its plugins
rookery plugin source remove SOURCE
```

A source is named by its id, as `plugin source list` prints it, or `builtin`. Rookery finds plugin folders up to four levels below a source's root, takes each folder that holds a `plugin.heron` as a plugin, and knows it by the id of its `plugin` node: the node's name, with `_` read as `-`. A git source is pinned to the commit `git ls-remote` gives, and fetched at depth 1.

### Following releases {#following_releases}

A git source added with `--releases` follows the repository's published releases instead of a ref. For a `https://github.com/OWNER/NAME` repository that is GitHub's latest release. Any other repository needs `--release-url`, a mirror that holds a file `latest` with the newest tag and, for each tag, a folder of that name with the release's files. The source takes the commit of the newest tag that isn't a pre-release, and keeps the release's version and its `SHA256SUMS` with it.

- `plugin source list` shows the version a source is at, and a newer one when a check found it. `plugin source accept SOURCE VERSION` takes that version.
- A release without `SHA256SUMS` yet is the source's problem, and the source stays where it is until a later check finds the release complete.
- A release whose plugins' `version` is not the tag's version is refused, so the plugin's files and the release's binaries are always one version.
- A plugin installed from such a source gets the release's address and sums in its tasks, to fetch the release's binaries and check them ([Features](#learn.extend.features)).

A source can't set both `--releases` and `--ref`.

A folder source is read by `rookery serve`, which runs as the `rookery` account and can't see `/home`. Put the folder somewhere like `/srv`, readable by that account.

## Installing {#installing}

```bash
rookery plugin list
rookery plugin review SOURCE my-plugin         # what installing it would accept
rookery plugin install SOURCE my-plugin other-plugin
rookery plugin disable my-plugin
rookery plugin enable my-plugin
rookery plugin uninstall my-plugin
```

Installing starts with a review. Rookery evaluates each plugin's definition, its `plugin.heron`, in its own process with Heron's library and shows it with the metadata the definition declares: the permissions the plugin asks for, the plugins and the version of Rookery it requires, and the features it brings. `plugin install` prints the review and asks before it goes on; `--yes` skips the question. It then installs, as a job, exactly what the review showed: a plugin that evaluates to anything else is refused.

The review also says who signed the plugin. An author signs a plugin's digest, which covers its evaluated definition and its files, into `plugin.sig` ([Sign it](#learn.extend.plugins.sign_it)). A source that trusts keys installs only plugins signed by one of them. Without keys, the review is what you trust.

Rookery keeps one record of each installed plugin, with the definition it was accepted with. Its features show up in `rookery profile features`, and an apply copies its folder into the bundle. A client half is a prebuilt module the hub serves to the console, and it is built nowhere on the server.

Accepting a newer commit reviews the installed plugins again. When a profile's values of a feature no longer fit the new version's config, Rookery refuses the upgrade unless the plugin's definition has a migration step for them, which carries the values over. A plugin can't be uninstalled while a profile lists one of its features. Uninstalling removes the grants the plugin had.

With several Rookery servers, a plugin's client half is served only by the one that installed it.

## From a new server to a plugin of your own {#from_a_new_server_to_a_plugin_of_your_own}

Each step is a call of `rookery.plugins`, so a client does all of it from anywhere, and none needs a shell on the server. A git source needs nothing on the server but the network, which is what a third-party plugin usually is.

| Step | Command | Call |
| --- | --- | --- |
| Sign in as an admin | `rookery login` | |
| Add the source, pinned to its commit | `rookery plugin source add git URL --trust KEY` | `Sources.add` |
| Look for newer commits | `rookery plugin source check` | `Sources.check`, a job |
| Review a commit and move the source to it | `rookery plugin source accept SOURCE COMMIT` | `Plugins.review`, then `Sources.accept`, a job |
| Review the plugin and install it | `rookery plugin install SOURCE PLUGIN` | `Plugins.review`, then `Plugins.install`, a job |
| Put its features in a host's profile | `rookery profile set HOST` | `Profiles.put` |
| Apply the profile | `rookery apply HOST` | `Hosts.apply`, a job |

The plugin's tasks and scripts run the code of the commit you accepted: its feature tasks get that commit as `rookery_plugin_source_commit`, as [Features](#learn.extend.features) describes.

## The built-in plugins {#the_built_in_plugins}

The built-in plugins are there without installing them, at the commit of this release. Installing a plugin of the same id from another source takes its place.

| Plugin | Features |
| --- | --- |
| `workstation` | `desktop`, `toolchains`, `applications` |
| `host` | `physical`, `cockpit` |
| `docker` | `engine`, which offers `docker/container` |
| `incus` | `server`, which offers `incus/container` and `incus/vm` |
| `github` | `cli` |
| `backup` | `restic` |
| `unity` | `cli`, `editor` |

See [Profiles and applying](#learn.use.profiles.the_built_in_features) for what each installs.

## Writing one {#writing_one}

A definition declares the plugin's metadata, features, actions, secrets, ports, offers and services, and the migrations of its features' values. It is evaluated before anything is installed, and the server keeps the version it accepted.

To write a plugin, see [Writing plugins](#learn.extend.plugins).
