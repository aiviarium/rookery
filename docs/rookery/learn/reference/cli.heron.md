# Command line {#cli}

<!-- A copy of rookery help --json; do not edit by hand. -->

Every rookery command with its arguments and flags, as the program's own help gives them. `rookery help` lists the commands, and `rookery COMMAND --help` prints a command's flags. A flag takes one dash or two, and comes after the command's words. HOST is a host's name, or its node name `host.&lt;id>`. On the server, `rookery --local COMMAND` runs any command over rookery serve's local socket, as root or the rookery account, instead of through the hub.

## Signing in {#cli_signing_in}

### `rookery login` {#cli_rookery_login}

Sign in to the hub through its identity provider.

```text
rookery login [--hub URL --pin PIN [--ca FILE]] [--device]
```

| Flag | Meaning |
| --- | --- |
| `--ca VALUE` | the CA file of the identity provider's certificate, when the system does not trust it |
| `--device` | sign in on another device with a code, for SSH sessions and machines with no browser |
| `--hub VALUE` | the hub's address, https://HOST:PORT (default: the one configured, or this server's) |
| `--no-browser` | print the sign-in URL and do not open a browser |
| `--pin VALUE` | the hub certificate's pin, as `rookery server install` printed it |
| `--redirect-port N` | the loopback port of the sign-in redirect (default 47999) |

### `rookery logout` {#cli_rookery_logout}

Forget this machine's sign-in.

```text
rookery logout
```

## Hosts {#cli_hosts}

### `rookery host list` {#cli_rookery_host_list}

List the hosts.

```text
rookery host list [--json] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--name VALUE` | only hosts whose name contains this |

### `rookery host invite` {#cli_rookery_host_invite}

Add a host that joins with a one-time invite.

```text
rookery host invite NAME [--type T] [--feature F] [--label K=V] [--cloud-init] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--cloud-init` | print a #cloud-config for a cloud provider's user data, which installs Rookery and joins |
| `--expires DURATION` | how long the invite works (a day at most) (default 1h0m0s) |
| `--feature VALUE` | a plugin feature for its profile, such as docker/engine (repeatable) |
| `--json` | print JSON |
| `--label VALUE` | a label, key=value (repeatable) |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--type VALUE` | managed, nest or workstation (default "managed") |

### `rookery host add` {#cli_rookery_host_add}

Enrol a host over SSH, once.

```text
rookery host add NAME [USER@]ADDRESS [--key F] [--password-stdin]
```

| Flag | Meaning |
| --- | --- |
| `--agent VALUE` | the host's agent account (default: the SSH user, or agent for root) |
| `--binary VALUE` | the rookery binary for the host (default: this one) |
| `--feature VALUE` | a plugin feature for its profile, such as docker/engine (repeatable) |
| `--key VALUE` | an SSH key to log in with the first time, besides Rookery's own and ssh-agent's |
| `--label VALUE` | a label, key=value (repeatable) |
| `--password-stdin` | read a password from standard input to log in with once; Rookery's key is installed with it |
| `--port N` | SSH port (default 22) |
| `--type VALUE` | managed, nest or workstation (default "managed") |

### `rookery host join` {#cli_rookery_host_join}

Enrol this host with an invite (as root on the host).

```text
rookery host join INVITE|- [--agent NAME]
```

| Flag | Meaning |
| --- | --- |
| `--agent VALUE` | the account sessions and files act as (default agent) |
| `--name VALUE` | the host's name (default its hostname) |
| `--single VALUE` | enrol into DIR as this user, without system services (development) |

### `rookery host rehome` {#cli_rookery_host_rehome}

Point this host at another hub (as root on the host; no invite).

```text
rookery host rehome --hub URL
```

| Flag | Meaning |
| --- | --- |
| `--hub VALUE` | the hub's base URL, such as https://hub.example.com:7443 |

### `rookery host status` {#cli_rookery_host_status}

Who a host is and how it is doing.

```text
rookery host status HOST [--json]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |

### `rookery host update` {#cli_rookery_host_update}

Update hosts' rookeryd to the server's build, as a job.

```text
rookery host update HOST...|--all [--force] [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--all` | every online host you manage that is behind |
| `--force` | replace rookeryd even where it runs the server's build |
| `--no-follow` | print the job and return without following it |

### `rookery host auto-update` {#cli_rookery_host_auto_update}

Whether hosts' rookeryd is updated as they link (on unless turned off).

```text
rookery host auto-update [on|off]
```

### `rookery host upgrade` {#cli_rookery_host_upgrade}

Upgrade a host's packages and show the output.

```text
rookery host upgrade HOST
```

### `rookery host reboot` {#cli_rookery_host_reboot}

Reboot a host.

```text
rookery host reboot HOST [--force]
```

| Flag | Meaning |
| --- | --- |
| `--force` | reboot although sessions run |

### `rookery host remove` {#cli_rookery_host_remove}

Remove a host, and with --destroy-machine the machine it runs on.

```text
rookery host remove HOST [--destroy-machine]
```

| Flag | Meaning |
| --- | --- |
| `--destroy-machine` | also destroy the machine a provisioner made for it |
| `--no-follow` | print the job and return without following it |

## Profiles and applying {#cli_profiles_and_applying}

### `rookery apply` {#cli_rookery_apply}

Apply a host's profile and follow the job.

```text
rookery apply HOST [--check] [--tag T] [--no-follow] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--check` | only report what would change |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--no-follow` | print the job and return without following it |
| `--tag VALUE` | only the tasks with this tag (repeatable) |

### `rookery host apply` {#cli_rookery_host_apply}

The same as apply.

```text
rookery host apply HOST [--check] [--tag T] [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--check` | only report what would change |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--no-follow` | print the job and return without following it |
| `--tag VALUE` | only the tasks with this tag (repeatable) |

### `rookery rollout` {#cli_rookery_rollout}

Apply many hosts, a batch at a time.

```text
rookery rollout [--host H] [--type T] [--batch N] [--stop-on-failure] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--batch N` | how many hosts at a time, up to 4 (default 1) |
| `--host VALUE` | only this host (repeatable); none: every host that is applied |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--no-follow` | print the job and return without following it |
| `--stop-on-failure` | stop at the first batch with a host that fails |
| `--type VALUE` | only hosts of this type, nest or workstation (repeatable) |

### `rookery profile show` {#cli_rookery_profile_show}

A host's profile.

```text
rookery profile show HOST [--revision N] [--json] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--revision N` | the profile as it was at this revision, instead of the current one |

### `rookery profile history` {#cli_rookery_profile_history}

The revisions of a host's profile, newest first.

```text
rookery profile history HOST [--limit N] [--json] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |
| `--limit N` | at most this many revisions (100 by default) |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

### `rookery profile restore` {#cli_rookery_profile_restore}

Store a new revision that restores an earlier one.

```text
rookery profile restore HOST REVISION [--local]
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

### `rookery profile set` {#cli_rookery_profile_set}

Store a new revision of a host's profile.

```text
rookery profile set HOST [--type T] [--feature F[:K=V,..]] [--setting K=V] [--secret F:NAME] [--clear-secret F:NAME] [--keep] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--clear-secret VALUE` | forget a declared secret, plugin/feature:name (repeatable) |
| `--feature VALUE` | a plugin feature, plugin/feature[:name=value,...] (repeatable, in the order they apply) |
| `--json` | print the profile stored as JSON |
| `--keep` | keep the features and settings the profile has, and add these |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--secret VALUE` | set a declared secret, plugin/feature:name; its value is read from standard input (a line each) or asked for (repeatable) |
| `--setting VALUE` | a setting of the role, name=value (repeatable) |
| `--type VALUE` | managed, nest or workstation (default: as it is) |

### `rookery profile features` {#cli_rookery_profile_features}

The features a profile can hold.

```text
rookery profile features [--json] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

## Provisioners and machines {#cli_provisioners_and_machines}

### `rookery provisioner list` {#cli_rookery_provisioner_list}

The provisioners nests offer, and how many machines each holds.

```text
rookery provisioner list [--json]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |

### `rookery provisioner check` {#cli_rookery_provisioner_check}

Ask the engine whether the provisioner can be used.

```text
rookery provisioner check PROVISIONER
```

### `rookery machine list` {#cli_rookery_machine_list}

The machines provisioners made.

```text
rookery machine list [--json]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |

### `rookery machine create` {#cli_rookery_machine_create}

Make a machine that joins as a host and is applied.

```text
rookery machine create NAME --provisioner P [K=V...] [--type T] [--feature F]
```

| Flag | Meaning |
| --- | --- |
| `--feature VALUE` | a plugin feature for the host's profile, such as docker/engine (repeatable) |
| `--label VALUE` | a label of the host, key=value (repeatable) |
| `--no-follow` | print the job and return without following it |
| `--no-host` | make the machine only, without a host that joins |
| `--provisioner VALUE` | the provisioner: its facet, or its type when one nest offers it (`rookery provisioner list`) |
| `--type VALUE` | the host it becomes: managed, nest or workstation (default "managed") |

### `rookery machine delete` {#cli_rookery_machine_delete}

Destroy a machine and remove its host.

```text
rookery machine delete NAME [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--no-follow` | print the job and return without following it |

### `rookery machine retry` {#cli_rookery_machine_retry}

Repeat the failed work of a failed machine: make it again from where it stopped, or remove it again.

```text
rookery machine retry NAME [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--no-follow` | print the job and return without following it |

### `rookery machine start` {#cli_rookery_machine_start}

Start a machine.

```text
rookery machine start NAME
```

| Flag | Meaning |
| --- | --- |
| `--no-follow` | print the job and return without following it |

### `rookery machine stop` {#cli_rookery_machine_stop}

Stop a machine.

```text
rookery machine stop NAME
```

| Flag | Meaning |
| --- | --- |
| `--no-follow` | print the job and return without following it |

### `rookery machine exec` {#cli_rookery_machine_exec}

Run a command in a machine through its engine.

```text
rookery machine exec NAME -- COMMAND...
```

### `rookery machine logs` {#cli_rookery_machine_logs}

A machine's console or log.

```text
rookery machine logs NAME [-n N] [--follow]
```

| Flag | Meaning |
| --- | --- |
| `--follow` | go on with what follows |
| `--n N` | start with this many of the last lines (default 50) |

### `rookery machine seed` {#cli_rookery_machine_seed}

A cloud-init seed that joins a machine made elsewhere.

```text
rookery machine seed NAME --binary-url URL --sha256 HEX [--out FILE]
```

| Flag | Meaning |
| --- | --- |
| `--agent VALUE` | the account sessions act as (default agent) |
| `--binary-url VALUE` | where the machine downloads rookery, such as a release asset (https) |
| `--feature VALUE` | a plugin feature for the host's profile (repeatable) |
| `--label VALUE` | a label of the host, key=value (repeatable) |
| `--out VALUE` | write the user-data to this file (mode 0600) instead of standard output |
| `--sha256 VALUE` | the binary's SHA-256, as hex |
| `--type VALUE` | the host it becomes: managed, nest or workstation (default "managed") |

### `rookery service list` {#cli_rookery_service_list}

The services on hosts' Docker engines.

```text
rookery service list [--host H] [--json]
```

| Flag | Meaning |
| --- | --- |
| `--host VALUE` | only this host's |
| `--json` | print JSON |

### `rookery service show` {#cli_rookery_service_show}

A service, its containers and its latest spec.

```text
rookery service show SERVICE [--host H] [--json]
```

| Flag | Meaning |
| --- | --- |
| `--host VALUE` | the host, when several have a service of that name |
| `--json` | print JSON |

### `rookery service create` {#cli_rookery_service_create}

Make a service at revision 1.

```text
rookery service create NAME --host H (--image IMAGE [...] | --file SPEC) [--deploy]
```

| Flag | Meaning |
| --- | --- |
| `--deploy` | deploy it at once and follow the job |
| `--env VALUE` | a variable, NAME=VALUE (repeatable) |
| `--file VALUE` | read the spec from this file, YAML or JSON, as `rookery service show` prints it (- for standard input) |
| `--host VALUE` | the host it runs on, which needs docker/engine |
| `--image VALUE` | the image, such as nginx:1.27 |
| `--mount VALUE` | VOLUME:/target, /host/path:/target or tmpfs:/target, with :ro to mount read-only (repeatable) |
| `--port VALUE` | publish a port: [local:\|public:]HOST:CONTAINER[/udp], on the mesh address unless local or public (repeatable) |
| `--restart VALUE` | no, onFailure, unlessStopped (the default) or always |
| `--secret VALUE` | a variable from a secret of rookery.services, NAME=SECRET (repeatable) |

### `rookery service edit` {#cli_rookery_service_edit}

Save a new revision of a service's spec, in EDITOR without flags.

```text
rookery service edit SERVICE [--file SPEC | --image IMAGE ...] [--deploy]
```

| Flag | Meaning |
| --- | --- |
| `--deploy` | deploy the new revision and follow the job |
| `--env VALUE` | a variable, NAME=VALUE (repeatable) |
| `--file VALUE` | read the spec from this file, YAML or JSON, as `rookery service show` prints it (- for standard input) |
| `--host VALUE` | the host, when several have a service of that name |
| `--image VALUE` | the image, such as nginx:1.27 |
| `--mount VALUE` | VOLUME:/target, /host/path:/target or tmpfs:/target, with :ro to mount read-only (repeatable) |
| `--note VALUE` | what changed, for the revision's history |
| `--port VALUE` | publish a port: [local:\|public:]HOST:CONTAINER[/udp], on the mesh address unless local or public (repeatable) |
| `--restart VALUE` | no, onFailure, unlessStopped (the default) or always |
| `--secret VALUE` | a variable from a secret of rookery.services, NAME=SECRET (repeatable) |

### `rookery service deploy` {#cli_rookery_service_deploy}

Deploy a revision of a service, as a job.

```text
rookery service deploy SERVICE [--revision N] [--pull] [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--host VALUE` | the host, when several have a service of that name |
| `--no-follow` | print the job and return without following it |
| `--pull` | pull the image even when the host has it |
| `--revision N` | the revision (default the latest) |

### `rookery service rollback` {#cli_rookery_service_rollback}

Deploy an earlier revision.

```text
rookery service rollback SERVICE [--revision N] [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--host VALUE` | the host, when several have a service of that name |
| `--no-follow` | print the job and return without following it |
| `--revision N` | the revision (default the one before the deployed one) |

### `rookery service revisions` {#cli_rookery_service_revisions}

A service's revisions, newest first.

```text
rookery service revisions SERVICE [--json]
```

| Flag | Meaning |
| --- | --- |
| `--host VALUE` | the host, when several have a service of that name |
| `--json` | print JSON, with each revision's spec |

### `rookery service start` {#cli_rookery_service_start}

Start a service's containers.

```text
rookery service start SERVICE [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--host VALUE` | the host, when several have a service of that name |
| `--no-follow` | print the job and return without following it |

### `rookery service stop` {#cli_rookery_service_stop}

Stop a service's containers.

```text
rookery service stop SERVICE [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--host VALUE` | the host, when several have a service of that name |
| `--no-follow` | print the job and return without following it |

### `rookery service restart` {#cli_rookery_service_restart}

Restart a service's containers.

```text
rookery service restart SERVICE [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--host VALUE` | the host, when several have a service of that name |
| `--no-follow` | print the job and return without following it |

### `rookery service logs` {#cli_rookery_service_logs}

A service's container logs.

```text
rookery service logs SERVICE [-n N] [--follow]
```

| Flag | Meaning |
| --- | --- |
| `--follow` | then each new line, until interrupted |
| `--host VALUE` | the host, when several have a service of that name |
| `--n N` | the last this many lines (default 100) |

### `rookery service remove` {#cli_rookery_service_remove}

Take a service down and forget it.

```text
rookery service remove SERVICE [--keep-volumes | --delete-volumes] [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--delete-volumes` | remove the named volumes it mounts that no other service mounts |
| `--host VALUE` | the host, when several have a service of that name |
| `--keep-volumes` | keep every named volume it mounts |
| `--no-follow` | print the job and return without following it |

### `rookery service secret` {#cli_rookery_service_secret}

Set a secret services take in their environment, from standard input.

```text
rookery service secret NAME < VALUE
```

### `rookery volume list` {#cli_rookery_volume_list}

The volumes on a host's Docker engine.

```text
rookery volume list --host H [--all] [--sizes] [--json]
```

| Flag | Meaning |
| --- | --- |
| `--all` | every volume of the engine, not only Rookery's |
| `--host VALUE` | the host |
| `--json` | print JSON |
| `--sizes` | measure how much each holds |

### `rookery volume create` {#cli_rookery_volume_create}

Make a volume labelled as Rookery's.

```text
rookery volume create NAME --host H [--owner UID:GID] [--no-keep]
```

| Flag | Meaning |
| --- | --- |
| `--host VALUE` | the host |
| `--label VALUE` | a label, key=value (repeatable) |
| `--no-keep` | remove it with the last service that mounts it |
| `--owner VALUE` | uid:gid to give its root folder, for images that do not run as root |

### `rookery volume remove` {#cli_rookery_volume_remove}

Remove a volume nothing mounts.

```text
rookery volume remove NAME --host H
```

| Flag | Meaning |
| --- | --- |
| `--host VALUE` | the host |

### `rookery volume prune` {#cli_rookery_volume_prune}

Remove Rookery's volumes that nothing mounts.

```text
rookery volume prune --host H [--dry-run] [--json]
```

| Flag | Meaning |
| --- | --- |
| `--dry-run` | only say which would go |
| `--host VALUE` | the host |
| `--json` | print JSON |

## Jobs {#cli_jobs}

### `rookery job watch` {#cli_rookery_job_watch}

Follow a job's log until it ends.

```text
rookery job watch ID [--local]
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

### `rookery health` {#cli_rookery_health}

What is wrong with the server, its hosts and plugins, causes first; --bundle writes a redacted diagnostics bundle.

```text
rookery health [--json] [--bundle FILE]
```

| Flag | Meaning |
| --- | --- |
| `--bundle VALUE` | also write a diagnostics bundle to this file, with secrets redacted |
| `--json` | print JSON |

## Plugins {#cli_plugins}

### `rookery plugin list` {#cli_rookery_plugin_list}

The plugins, built in and installed, and whether they run.

```text
rookery plugin list [--json]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |

### `rookery plugin check` {#cli_rookery_plugin_check}

Check a plugin's manifest, evaluate its definition and print what it contributes.

```text
rookery plugin check DIR [--json]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |

### `rookery plugin key new` {#cli_rookery_plugin_key_new}

Make a key to sign plugins with, and print its public key.

```text
rookery plugin key new FILE
```

| Flag | Meaning |
| --- | --- |
| `--type VALUE` | the key type: mldsa65-ed25519 (post-quantum and classical) or ed25519 (default "mldsa65-ed25519") |

### `rookery plugin sign` {#cli_rookery_plugin_sign}

Evaluate a plugin and sign its digest into DIR/plugin.sig.

```text
rookery plugin sign DIR --key FILE
```

| Flag | Meaning |
| --- | --- |
| `--key VALUE` | the signing key, made by rookery plugin key new |

### `rookery plugin review` {#cli_rookery_plugin_review}

What installing plugins of a source would accept.

```text
rookery plugin review SOURCE PLUGIN... [--commit C] [--json]
```

| Flag | Meaning |
| --- | --- |
| `--commit VALUE` | review at this commit, which check found, instead of the source's |
| `--json` | print JSON |

### `rookery plugin install` {#cli_rookery_plugin_install}

Review plugins of a source and install them at its commit.

```text
rookery plugin install SOURCE/PLUGIN... | SOURCE PLUGIN... [--yes] [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--no-follow` | print the job and return without following it |
| `--yes` | install without asking, after printing the review |

### `rookery plugin search` {#cli_rookery_plugin_search}

A source's plugins, with whether each is installed.

```text
rookery plugin search SOURCE [TEXT] [--installed|--available] [--limit N]
```

| Flag | Meaning |
| --- | --- |
| `--available` | only the plugins not installed from the source |
| `--installed` | only the plugins installed from the source |
| `--limit N` | stop after this many plugins |

### `rookery plugin uninstall` {#cli_rookery_plugin_uninstall}

Remove a plugin.

```text
rookery plugin uninstall PLUGIN [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--no-follow` | print the job and return without following it |

### `rookery plugin enable` {#cli_rookery_plugin_enable}

Turn a plugin on.

```text
rookery plugin enable PLUGIN
```

### `rookery plugin disable` {#cli_rookery_plugin_disable}

Turn a plugin off.

```text
rookery plugin disable PLUGIN
```

### `rookery plugin source list` {#cli_rookery_plugin_source_list}

The plugin sources and the commits they are pinned to.

```text
rookery plugin source list [--json]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |

### `rookery web status` {#cli_rookery_web_status}

The web build the hub serves, its source and the versions kept.

```text
rookery web status [--json]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |

### `rookery web source set` {#cli_rookery_web_source_set}

Set where the web build is fetched from.

```text
rookery web source set URL [--sha256 HEX] [--sha256-url URL]
```

| Flag | Meaning |
| --- | --- |
| `--sha256 VALUE` | the archive's SHA-256 in hex: a fetch that does not match is refused |
| `--sha256-url VALUE` | the address of a file with the SHA-256 (default: the archive's address with .sha256 added, when that exists) |

### `rookery web source remove` {#cli_rookery_web_source_remove}

Remove the web source.

```text
rookery web source remove
```

### `rookery web check` {#cli_rookery_web_check}

Fetch the web source's archive and keep it as the candidate.

```text
rookery web check [--json]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |

### `rookery web accept` {#cli_rookery_web_accept}

Unpack the candidate as a new version and serve it.

```text
rookery web accept DIGEST | --yes
```

| Flag | Meaning |
| --- | --- |
| `--yes` | accept the candidate the last check fetched, without naming its digest |

### `rookery web upload` {#cli_rookery_web_upload}

Unpack a tar.gz archive from here as a new version and serve it.

```text
rookery web upload FILE|- [--sha256 HEX]
```

| Flag | Meaning |
| --- | --- |
| `--sha256 VALUE` | the archive's SHA-256 in hex, checked when it has arrived |

### `rookery web use` {#cli_rookery_web_use}

Serve a version the server keeps, such as the one before.

```text
rookery web use VERSION
```

### `rookery user list` {#cli_rookery_user_list}

The issuer's accounts, with their state.

```text
rookery user list [--json] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

### `rookery user invite` {#cli_rookery_user_invite}

Add a person at the issuer.

```text
rookery user invite EMAIL --name NAME [--mail]
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--mail` | have the identity provider email the invitation, which needs mail (SMTP) set up there; without it a one-time link is printed to pass on |
| `--name VALUE` | their name (required) |

### `rookery user deactivate` {#cli_rookery_user_deactivate}

Stop an account from signing in.

```text
rookery user deactivate ACCOUNT
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

### `rookery user reactivate` {#cli_rookery_user_reactivate}

Let a deactivated account sign in again.

```text
rookery user reactivate ACCOUNT
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

### `rookery user remove` {#cli_rookery_user_remove}

Remove an account from the issuer.

```text
rookery user remove ACCOUNT
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

### `rookery user reset` {#cli_rookery_user_reset}

Start a password reset, and print the link or have it mailed.

```text
rookery user reset ACCOUNT [--mail]
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--mail` | have the identity provider email the link, which needs mail (SMTP) set up there; without it the link is printed to pass on |

### `rookery plugin source add` {#cli_rookery_plugin_source_add}

Add a plugin source and read it.

```text
rookery plugin source add folder|git LOCATION [--ref REF | --releases [--release-url URL]] [--trust KEY]...
```

| Flag | Meaning |
| --- | --- |
| `--no-follow` | print the job and return without following it |
| `--ref VALUE` | the branch or tag to follow (git) |
| `--release-url VALUE` | with --releases, a mirror of the release files: URL/latest holds the newest tag, URL/TAG/FILE the files |
| `--releases` | follow the newest published release instead of a ref (git): GitHub's releases of the repository, or --release-url |
| `--trust VALUE` | install only plugins signed by this public key, ed25519:&lt;base64>, mldsa65-ed25519:&lt;base64> or mldsa65-ed25519:sha256:&lt;hex> (repeatable) |

### `rookery plugin source upload` {#cli_rookery_plugin_source_upload}

Upload a folder's files as a plugin source, or a folder source an upload made, and read it.

```text
rookery plugin source upload NAME|SOURCE PATH
```

| Flag | Meaning |
| --- | --- |
| `--no-follow` | print the job and return without following it |

### `rookery plugin source trust` {#cli_rookery_plugin_source_trust}

Set the keys a source's plugins must be signed by; none to trust any reviewed plugin.

```text
rookery plugin source trust SOURCE [KEY...]
```

### `rookery plugin source set` {#cli_rookery_plugin_source_set}

Switch a git source between a ref and its releases in place, keeping its plugins' features and config.

```text
rookery plugin source set SOURCE --releases [--release-url URL] | --ref REF
```

| Flag | Meaning |
| --- | --- |
| `--ref VALUE` | follow this branch or tag |
| `--release-url VALUE` | with --releases, a mirror of the release files: URL/latest holds the newest tag, URL/TAG/FILE the files |
| `--releases` | follow the newest published release: GitHub's releases of the repository, or --release-url |
| `--yes` | accept the commit it finds without asking, after printing the reviews |

### `rookery plugin source check` {#cli_rookery_plugin_source_check}

Look for newer commits; installs nothing.

```text
rookery plugin source check [SOURCE]
```

| Flag | Meaning |
| --- | --- |
| `--no-follow` | print the job and return without following it |

### `rookery plugin source accept` {#cli_rookery_plugin_source_accept}

Review a newer commit or release, move the source to it and update its plugins.

```text
rookery plugin source accept SOURCE COMMIT|VERSION [--yes]
```

| Flag | Meaning |
| --- | --- |
| `--no-follow` | print the job and return without following it |
| `--yes` | accept without asking, after printing the reviews |

### `rookery plugin source remove` {#cli_rookery_plugin_source_remove}

Remove a source no plugin is installed from.

```text
rookery plugin source remove SOURCE
```

### `rookery run` {#cli_rookery_run}

Call an action of a feature on a host.

```text
rookery run HOST PLUGIN/FEATURE.ACTION [K=V...] [--json]
```

| Flag | Meaning |
| --- | --- |
| `--detach` | print the job and return without following it |
| `--json` | print the output as JSON |

## On a host, through the hub {#cli_on_a_host_through_the_hub}

### `rookery exec` {#cli_rookery_exec}

Run a command on a host to its end.

```text
rookery exec HOST [--as ACCOUNT] -- COMMAND...
```

| Flag | Meaning |
| --- | --- |
| `--as VALUE` | run as another account, such as root (needs manage on the host) |
| `--cwd VALUE` | the folder to run in |
| `--timeout DURATION` | at most this long (an hour at most) (default 1m0s) |

### `rookery session` {#cli_rookery_session}

Terminals and processes on a host.

```text
rookery session list|open|attach|screen|write|output|close HOST ...
```

| Flag | Meaning |
| --- | --- |
| `--ansi` | screen: keep colours |
| `--as VALUE` | open: as another account, such as root |
| `--read-only` | attach: only watch |
| `--terminal` | open: a terminal (default a process) |
| `--title VALUE` | open: a title |

### `rookery file` {#cli_rookery_file}

Files on a host.

```text
rookery file put|get|ls|rm|mv HOST ...
```

| Flag | Meaning |
| --- | --- |
| `--overwrite` | put: replace a file that exists |
| `--recursive` | rm: also a folder with what it holds |

### `rookery forward` {#cli_rookery_forward}

Reach a port a host's features declare, from this machine through the hub; without a port, list them.

```text
rookery forward HOST [PORT|NAME] [--listen ADDR]
```

| Flag | Meaning |
| --- | --- |
| `--listen VALUE` | the local address, or a port on 127.0.0.1 (default "127.0.0.1:0") |

### `rookery desktop` {#cli_rookery_desktop}

Open a host's remote desktop in this system's RDP client, through the hub.

```text
rookery desktop HOST [--listen ADDR] [--print]
```

| Flag | Meaning |
| --- | --- |
| `--listen VALUE` | the local address, or a port on 127.0.0.1 (default "127.0.0.1:0") |
| `--print` | only forward, and print how to connect; start no client |

### `rookery unit` {#cli_rookery_unit}

A host's systemd units.

```text
rookery unit list|show|start|stop|restart|... HOST [UNIT]
```

### `rookery logs` {#cli_rookery_logs}

A host's journal.

```text
rookery logs HOST [--unit U] [-n N] [--follow]
```

| Flag | Meaning |
| --- | --- |
| `--follow` | then each new entry, until interrupted |
| `--n N` | the last N entries (default 50) |
| `--unit VALUE` | only this unit's entries |

## On the host itself {#cli_on_the_host_itself}

### `rookery hostd` {#cli_rookery_hostd}

Run rookeryd, the host's node (the rookeryd unit runs this).

```text
rookery hostd [--single DIR]
```

| Flag | Meaning |
| --- | --- |
| `--single VALUE` | run from DIR as this user, every account mapped to it (development) |

### `rookery terminals-holder` {#cli_rookery_terminals_holder}

Keep an account's terminals for rookeryd, which starts this.

```text
rookery terminals-holder --dir DIR [--build SHA256]
```

| Flag | Meaning |
| --- | --- |
| `--build VALUE` | the SHA-256 of the program, in hex, as rookeryd knows it |
| `--dir VALUE` | the holder's folder, for its socket and the files put beside terminals |

### `rookery box` {#cli_rookery_box}

On a host: reach rookeryd over its socket, queue heavy commands, open URLs, and use the desktop and its MCP tools.

```text
rookery box status|exec|run|queue|open|desktop|mcp
```

## The server {#cli_the_server}

### `rookery server install` {#cli_rookery_server_install}

Install a Rookery server, here or over SSH.

```text
rookery server install [root@ADDRESS] [--plan] [--yes] [...]
```

| Flag | Meaning |
| --- | --- |
| `--address VALUE` | this server's public address, where machines reach its lighthouse (default: the address of the default route) |
| `--admin-email VALUE` | the email address of the first admin, who gets an invite to the sign-in rookery serve serves |
| `--binary VALUE` | over SSH: the rookery binary for the server (default: this one) |
| `--device` | over SSH: sign in with a code on another device |
| `--dir VALUE` | with --docker: the project folder (default ~/.rookery/docker) |
| `--docker` | run the server as a Docker Compose project of published images, on any machine with Docker (Linux, or macOS and Windows with Docker Desktop) |
| `--docker-stage VALUE` | with --inside-docker: the stage: files, config or finish |
| `--domain VALUE` | name the hub hub.DOMAIN and the identity provider id.DOMAIN (default: names on sslip.io for the edge's address) |
| `--edge-address VALUE` | the address the client edge (the hub and the sign-in) listens on, such as a Tailscale address (default: --address); Let's Encrypt certifies a public one, Rookery's CA any other |
| `--hub-name VALUE` | the hub's name on the edge (default hub.DOMAIN) |
| `--hub-port N` | the hub's port, TCP and UDP (default 7443) |
| `--identity-name VALUE` | the sign-in's name on the edge, which may be behind a proxy such as Cloudflare's (default id.DOMAIN) |
| `--identity-port N` | the sign-in's HTTPS port (default 443) |
| `--inside-docker` | run the setup inside the server's own container (used by --docker) |
| `--local-host` | with --docker: add a host container beside the server, which joins it by itself |
| `--nest` | make this server a nest of its own, which makes machines with Incus and Docker here; a server that is one stays one |
| `--nest-feature VALUE` | with --nest: a plugin feature of the nest's profile, repeatable (default incus/server and docker/engine) |
| `--nest-name VALUE` | with --nest: the server's host name in Rookery (default: its host name) |
| `--no-browser` | over SSH: print the sign-in URL and do not open a browser |
| `--no-firewall-confirm VALUE` | leave the firewall to `rookery server firewall confirm` from a new SSH connection; it reverts otherwise |
| `--no-login` | over SSH: sign in here later |
| `--no-passwords` | turn passwords off at the built-in issuer, so that only passkeys sign in (--no-passwords=false turns them on again) |
| `--oidc-audience VALUE` | with --oidc-issuer: the audience the hub expects (default: the client ID) |
| `--oidc-client VALUE` | with --oidc-issuer: the client ID of Rookery's CLI app there |
| `--oidc-issuer VALUE` | use this OpenID provider instead of the sign-in rookery serve serves |
| `--plan` | print what would be done, and change nothing |
| `--private` | put the edge on a private address (--edge-address), such as a LAN, WireGuard or Tailscale one, and nothing on a public address |
| `--relay` | pair with a relay (rookery relay install), whose link is read from standard input or asked for without echo: the relay's public address becomes the edge, and nothing is open here but SSH |
| `--sparrow VALUE` | install the hub's sparrow program from this file (the Sparrow release's sparrow-linux-ARCH) instead of downloading it |
| `--ssh-key VALUE` | over SSH: the private key (default: ssh's) |
| `--ssh-option VALUE` | over SSH: an ssh -o option, repeatable |
| `--yes` | take the defaults and ask nothing |

### `rookery server firewall` {#cli_rookery_server_firewall}

Keep or remove the host firewall the install applied.

```text
rookery server firewall confirm|revert
```

### `rookery server status` {#cli_rookery_server_status}

What runs on this server and what is unhealthy; from another machine, its version and the newest release.

```text
rookery server status [--json]
```

| Flag | Meaning |
| --- | --- |
| `--docker VALUE` | the Docker project folder whose services and server status to show |
| `--json` | print JSON |

### `rookery server check` {#cli_rookery_server_check}

Look for a newer release now.

```text
rookery server check [--local]
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

### `rookery server upgrade` {#cli_rookery_server_upgrade}

Upgrade the server to a release, through the hub from here, or on the server as root.

```text
rookery server upgrade [--to VERSION] [--force] [--via-hub] [--no-follow]
```

| Flag | Meaning |
| --- | --- |
| `--force` | upgrade even when installed plugins would stop working on the release, or it has no manifest to check them against |
| `--no-follow` | do not stream the job's log; wait for the server to say how the upgrade came out |
| `--no-web` | do not take the client web build from the web source along |
| `--to VALUE` | a release's version, such as 0.9.1 (default: the newest, which has to be newer than the one that runs) |
| `--via-hub` | on the server as root too, ask the server to upgrade itself through the hub, as from another machine |

### `rookery server upgrade-apply` {#cli_rookery_server_upgrade_apply}

The upgrade rookery serve asked for (the rookery-upgrade unit runs this).

```text
rookery server upgrade-apply
```

### `rookery server upgrader` {#cli_rookery_server_upgrader}

Watch a Docker project for the server's upgrade request and recreate its services.

```text
rookery server upgrader --project DIR
```

| Flag | Meaning |
| --- | --- |
| `--poll DURATION` | how often to look for a request (default 2s) |
| `--project VALUE` | the Compose project folder |

### `rookery server refresh` {#cli_rookery_server_refresh}

Bring the units and the hub's program in step with this program, after an upgrade replaced it.

```text
rookery server refresh
```

### `rookery server backup` {#cli_rookery_server_backup}

Write a backup of the server (its state and the keys that open it); it holds secrets.

```text
rookery server backup [--out FILE] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--docker VALUE` | back up the Docker project in this folder, inside its serve service, and copy the archive out |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--out VALUE` | the file to write the backup to (a .tar.gz); it must not exist (default: the server's backups folder, with --local) |

### `rookery server backup upload` {#cli_rookery_server_backup_upload}

Keep a local backup archive in the server's backups folder.

```text
rookery server backup upload FILE [--local]
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

### `rookery server backup list` {#cli_rookery_server_backup_list}

List the backups in the server's backups folder, newest first.

```text
rookery server backup list [--json] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print JSON |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

### `rookery server restore` {#cli_rookery_server_restore}

Restore a backup on this server (root on the server); it checks every file first and puts the old files back if the server does not come up.

```text
rookery server restore ARCHIVE [--force] [--keep-address]
```

| Flag | Meaning |
| --- | --- |
| `--compose VALUE` | restore inside the Docker project this Compose file describes (used by --docker) |
| `--config VALUE` | server.json (default "/etc/rookery/server.json") |
| `--docker VALUE` | restore into the Docker project in this folder, inside its serve service |
| `--force` | restore even when this install holds hosts or users |
| `--keep-address` | keep this machine's address fields from server.json, for a server moved to a new address |

### `rookery server restore-here` {#cli_rookery_server_restore_here}

Restore a backup from the server's backups folder, keeping this machine's address.

```text
rookery server restore-here NAME [--no-follow] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--no-follow` | do not stream the job's log; wait for the server to say how it came out |

### `rookery server first-admin` {#cli_rookery_server_first_admin}

Make the invite for the first administrator while none is active, on the server's local socket (root or the rookery account), and print its link.

```text
rookery server first-admin
```

### `rookery server migrate-identity` {#cli_rookery_server_migrate_identity}

Move the people of an earlier release's identity stack into the built-in issuer, keeping their subjects; with --remove-stack, remove the stopped stack.

```text
rookery server migrate-identity [--remove-stack [--yes]] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--remove-stack` | remove the stopped stack's containers and volumes, which an earlier run kept |
| `--yes` | with --remove-stack, do not ask first |

### `rookery server move` {#cli_rookery_server_move}

Tell every connected host the server's new hub address, with the current one as fallback.

```text
rookery server move --to URL [--local]
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--to VALUE` | the new hub's base URL, such as https://hub.example.com:7443 |

### `rookery server edge` {#cli_rookery_server_edge}

Set the edge address, where people and hosts reach the hub, and serve the edge there.

```text
rookery server edge ADDRESS [--no-follow] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |
| `--no-follow` | print the job and return |

### `rookery relay install` {#cli_rookery_relay_install}

Install a relay, here or over SSH, which carries a server's edge from its public address, and print its relay link.

```text
rookery relay install [root@ADDRESS] [--address ADDRESS] [--link-port PORT] [--hub-port PORT]
```

| Flag | Meaning |
| --- | --- |
| `--address VALUE` | the relay's public address, which clients reach (default: the address of the default route, or the SSH target's) |
| `--binary VALUE` | over SSH: the rookery binary for the relay's machine (default: this one) |
| `--hub-port N` | the hub's port, TCP and UDP, which the relay forwards besides 80 and 443 (default 7443) |
| `--link-port N` | the port, UDP and TCP, the server's link comes to (default 7445) |
| `--ssh-key VALUE` | over SSH: the private key (default: ssh's) |
| `--ssh-option VALUE` | over SSH: an ssh -o option, repeatable |

### `rookery relay token` {#cli_rookery_relay_token}

Print a new relay link with a fresh pairing token, on the relay's machine.

```text
rookery relay token [--dir DIR]
```

| Flag | Meaning |
| --- | --- |
| `--dir VALUE` | the relay's folder (default "/var/lib/rookery-relay") |

### `rookery relay serve` {#cli_rookery_relay_serve}

Run the relay (the rookery-relay unit runs this).

```text
rookery relay serve [--dir DIR]
```

| Flag | Meaning |
| --- | --- |
| `--dir VALUE` | the relay's folder: its key, state and config (default "/var/lib/rookery-relay") |

### `rookery relay link` {#cli_rookery_relay_link}

Keep the server's link to its relay up (the rookery-relay-link unit runs this).

```text
rookery relay link [--hub-port PORT]
```

| Flag | Meaning |
| --- | --- |
| `--data-dir VALUE` | the server's data folder, where the link's status goes (default "/var/lib/rookery") |
| `--hub-port N` | the hub's port, TCP and UDP (default 7443) |
| `--pairing VALUE` | the server's pairing with its relay (default "/etc/rookery/relay.json") |

### `rookery server auto-upgrade` {#cli_rookery_server_auto_upgrade}

Whether the server upgrades itself to a newer release (off unless turned on).

```text
rookery server auto-upgrade [on|off] [--local]
```

| Flag | Meaning |
| --- | --- |
| `--local` | use the local socket on the server (root or the rookery account), not the hub |

### `rookery server doctor` {#cli_rookery_server_doctor}

Check this server and say how to fix each problem.

```text
rookery server doctor
```

## Services the units run {#cli_services_the_units_run}

### `rookery hub-config` {#cli_rookery_hub_config}

Write the sparrow hub's config from the server's hub section (the rookery-hub unit runs this before the hub).

```text
rookery hub-config --config FILE
```

| Flag | Meaning |
| --- | --- |
| `--config VALUE` | the server's config file, whose hub section the sparrow hub's config comes from (default "/etc/rookery/server.json") |

### `rookery serve` {#cli_rookery_serve}

Run rookery serve, node rookery (the rookery-serve unit runs this).

```text
rookery serve --config FILE
```

| Flag | Meaning |
| --- | --- |
| `--config VALUE` | the server's config file (default "/etc/rookery/server.json") |

### `rookery update` {#cli_rookery_update}

Replace this program with the newest release, or the one named, checked against its SHA256SUMS.

```text
rookery update [--to VERSION] [--release-url URL]
```

| Flag | Meaning |
| --- | --- |
| `--release-url VALUE` | a mirror of the releases: a folder with a file latest and a folder per tag (default: GitHub) |
| `--to VALUE` | a release's version, such as 0.9.1; an older one too (default: the newest release) |

## Other {#cli_other}

### `rookery version` {#cli_rookery_version}

Print the version (also rookery --version); --json prints the release manifest.

```text
rookery version [--json]
```

| Flag | Meaning |
| --- | --- |
| `--json` | print the release manifest, release.json: what this program provides and requires |
