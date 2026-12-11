# Profiles and applying {#profiles}

A host's profile says what Rookery puts on it. It has the host's type, the plugin features in the order they apply, and the role's settings. Rookery keeps profiles in numbered revisions. A host with no stored profile has revision 0, made from its type.

## Show and change a profile {#show_and_change_a_profile}

```bash
rookery profile show dev-1
rookery profile features
rookery profile set dev-1 --type workstation --feature workstation/desktop --feature docker/engine:sysbox=true
rookery profile set dev-1 --keep --feature github/cli --setting timezone=Europe/Berlin
```

`profile features` lists every feature the installed plugins offer, which host types it is for, its config fields and the provisioners it offers. A feature is `plugin/feature`, and the config fields it sets follow a colon: `incus/server:pool_driver=btrfs,pool_source=/srv/incus`.

`profile set` stores a new revision. Without `--keep`, the features and settings you give replace the old ones. With it, they are added. Changing a profile changes nothing on the host until it is applied.

A feature's secret fields, such as an API key, are not given as `name=value`: `--secret plugin/feature:field` reads the value from standard input or asks for it at a terminal, and `--clear-secret plugin/feature:field` removes it. A write that does not name a secret keeps it. `profile show` says which secrets are set, never their values, and the hub hands them to the host only while an apply runs.

A client that is not the command line sets one feature's config with `set` of the facet `rookery.featureconfig`, which takes it as a variant of the union `FeatureConfig`, named for the feature, such as `dockerEngine`, and typed as the feature's own config, so that a form can be drawn from it. It stores a new revision from the host's current profile with that one feature replaced. The facet follows the plugins: it changes when one is installed, upgraded, turned on or off or removed, so a client reads its schema again to see the features there are.

## Settings {#settings}

The role's own settings, given with `--setting NAME=VALUE`:

| Setting | Default | For |
| --- | --- | --- |
| `timezone` | `Etc/UTC` | Every type |
| `securityUpdates` | `true` | Every type. Ubuntu's security updates every day, without rebooting |
| `packages` | | Every type. More Ubuntu packages |
| `agent` | `agent` | Workstations. The account the agent and sessions run as |
| `operator` | `ops` | Workstations. The account people log in as, with sudo |
| `agentPrivileges` | `full` | Workstations. The agent's rights as root, `full`, `limited` or `none` |
| `operatorKeys` | | Workstations. SSH public keys for the operator, one a line |

## The built-in features {#the_built_in_features}

| Feature | For | Installs |
| --- | --- | --- |
| `workstation/desktop` | workstation | An XFCE session on display :1 for the agent, which people watch through VNC |
| `workstation/toolchains` | workstation | Language toolchains for the agent, through mise and Ubuntu's packages |
| `workstation/applications` | workstation | Office, graphics and document programs, Firefox, and Python tools for documents |
| `host/physical` | nest, workstation | Firmware and disk health tools, and on a laptop, power and the lid. It changes nothing in a VM or a container |
| `host/cockpit` | nest, workstation | The Cockpit web console on port 9090, for the operator |
| `docker/engine` | nest | The Docker engine. The nest then offers the provisioner `docker/container` |
| `incus/server` | nest | Incus with a bridge and a storage pool. The nest then offers `incus/container` and `incus/vm` |
| `github/cli` | workstation | `gh`, with git set up to use its sign-in |
| `backup/restic` | workstation | Nightly restic snapshots of the home and `/srv/agent` |
| `unity/cli`, `unity/editor` | workstation | The Unity CLI and an editor |

`rookery profile features` shows each feature's config fields, such as `workstation/desktop:software_rendering=true` or `host/physical:laptop=yes`.

## Applying {#applying}

```bash
rookery apply dev-1
rookery apply dev-1 --check            # only report what would change
rookery apply dev-1 --tag docker       # only the tasks with this tag
rookery apply dev-1 --no-follow        # print the job's id and return
rookery job watch ID
```

An apply is a job. Rookery builds a bundle for this one apply. It has the role and the variables, and the profile's plugins at the commits their sources are pinned to. It streams the bundle to the host through the hub. rookeryd unpacks it into a private folder and runs `ansible-playbook -c local`, and the log comes back as the job's log. When the host has no Ansible, rookeryd installs `ansible-core` with apt.

The server doesn't use SSH for this, and your machine doesn't need Ansible. The role checks the host first. It needs Ubuntu 24.04 or later, on amd64 or arm64.

rookeryd keeps a record of each apply in `/var/lib/rookeryd/record.json`: the revision, the bundle's SHA-256 and whether it succeeded. An apply that succeeds also records the type and the features, and on a nest the provisioners its features offer, which the role reports at its end. `rookery host status` shows it. A run that fails keeps the type and features of the one before.

A feature's argument `NAME` becomes the Ansible variable `rookery_<plugin>_<name>`, and a setting becomes `rookery_<setting in snake case>`.

## Rolling out to many hosts {#rolling_out_to_many_hosts}

```bash
rookery rollout                          # every host that is applied
rookery rollout --type nest --batch 4
rookery rollout --host dev-1 --host dev-2 --stop-on-failure
```

A roll-out applies its hosts in batches of up to 4, each as a child job. `--stop-on-failure` stops after the first batch with a host that failed.
