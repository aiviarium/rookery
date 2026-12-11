# Hosts {#hosts}

A host is a machine with rookeryd on it. rookeryd runs as root and dials in to the hub over its link as node `host.<id>`. It serves everything below. Ubuntu 24.04 or later is what Rookery applies profiles to. A `managed` host needs only Linux with systemd.

## Host types {#host_types}

| Type | Means |
| --- | --- |
| `workstation` | A machine people and an agent work on. An apply puts its whole profile on it: their accounts, their tools, the desktop and the plugin features |
| `managed` | Rookery reaches it, with sessions, a terminal, files, units, logs and actions, but changes nothing on it. An apply doesn't touch it |
| `nest` | It hosts machines. Incus or Docker run here, from its plugin features, and Rookery makes machines on it. It has no desktop or people's accounts |

A machine Rookery makes is usually a workstation or managed. Only an Incus virtual machine makes sense as a nest, since it has a kernel of its own; a container can't usefully host machines, so the console doesn't offer a nest for one.

`--type` sets it at enrolment, and `rookery profile set HOST --type T` changes it later. See [Profiles and applying](#learn.use.profiles).

## Enrolling {#enrolling}

Each way of enrolling ends in `rookery host join` on the machine, with a one-time invite. It installs rookeryd with its link credential, and the host shows up in `rookery host list`.

### Over SSH {#over_ssh}

```bash
rookery host add dev-1 root@198.51.100.20 --type workstation --feature github/cli
```

Rookery logs in with its own key from `~/.config/rookery/ssh/`, your SSH agent's keys, or `--key FILE`. With `--password-stdin` it reads a password to log in with once, and installs its own key. It records the host key the first time and refuses a changed one. Then it copies this program over and runs `rookery host join` there, with the invite on standard input and `sudo -n` when the user isn't root.

| Flag | Does |
| --- | --- |
| `--type T`, `--feature F`, `--label K=V` | The host's type, profile features and labels |
| `--agent NAME` | The account sessions and files act as. The default is the SSH user, or `agent` when that is root |
| `--port N` | SSH's port, 22 by default |
| `--binary FILE` | The program to copy, when yours is not Linux for the host's architecture |

### From the host's shell {#from_the_hosts_shell}

When Rookery can't reach the machine over SSH, such as a laptop behind NAT, make an invite and take it there. `rookery host invite` prints the line to run:

```bash
rookery host invite garage-laptop --type workstation --expires 4h
```

Then on the machine, as root:

```bash
curl -fsSL https://github.com/aiviarium/rookery/releases/latest/download/install.sh | sudo sh -s -- host INVITE
# or, with the program already there:
sudo rookery host join INVITE
```

An invite lasts an hour by default and a day at most, and works once. `-` in place of the invite reads it from standard input. `--name` sets the host's name, which is its hostname by default.

### From a cloud provider {#from_a_cloud_provider}

For a new VM at a provider that takes cloud-init user data, print a `#cloud-config` and paste it into the provider's user data field:

```bash
rookery host invite web-3 --type nest --cloud-init > user-data.yml
```

On first boot it sets the hostname and runs the installer with the invite, as the command above does. It holds the invite, so keep it private and boot the VM before the invite expires. The console's Add a host offers the same document.

### A blank machine {#a_blank_machine}

Install Ubuntu Server or Debian from its own installer, then run the line above on it. In an Ubuntu autoinstall, put the keys of the `--cloud-init` document under `autoinstall.user-data`, and the installed system joins on its first boot.

[Cloud-init seeds](#learn.deploy.cloud) bring an invite to the machine for you. Machines made by a [provisioner](#learn.use.machines) are enrolled through their engine.

## Finding hosts {#finding_hosts}

```bash
rookery host list                 # name, type, state, last seen, labels
rookery host list --name dev --json
rookery host status dev-1         # who it is and how it is doing
```

A host is named by its name or by its node name, `host.<id>`. See [Names and ids](#learn.reference.ids).

A space holds hosts by link, so a project carries its infrastructure. `Spaces.link` of `rookery.spaces` takes the space and the host's address, `host://<id>`, with a label if you like, and needs manage on the space. A link gives nobody a level on the host. `Hosts.list` with a `space` lists the hosts linked to it, and each host's record has the `spaces` it is in that you may view. Removing a host drops its links.

## Running commands {#running_commands}

```bash
rookery exec dev-1 -- df -h /
rookery exec dev-1 --as root --cwd /etc -- ls
```

`exec` runs a command to its end and returns its exit code, within `--timeout`, a minute by default. Piped standard input goes to the command. `--as` runs it as another account, which needs `manage` on the host.

## Terminals and sessions {#terminals_and_sessions}

Sessions are terminals and processes that keep running on the host while you are away.

| Kind | Where it lives | Across a restart or an update of rookeryd |
| --- | --- | --- |
| Terminal | The account's terminal holder, a process rookeryd starts as its own systemd unit, `rookery-terminals-ACCOUNT` | Keeps running, with its screen and scrollback |
| Process | rookeryd's memory | Ends |

A terminal holder runs the program it started from until its last terminal is removed. Then rookeryd starts one of its own build. Stopping a holder's unit ends its terminals.

```bash
rookery session open dev-1 --terminal --title build   # prints the session's id
rookery session attach dev-1 ID
rookery session list dev-1
rookery session screen dev-1 ID                        # what the terminal shows now
rookery session write dev-1 ID 'make test'
rookery session output dev-1 ID
rookery session close dev-1 ID
```

`open` without `--terminal` starts a process, given after the host: `rookery session open dev-1 -- make build`. `--as root` opens one as another account. `attach --read-only` only watches. `attach` has no detach key yet. End the `rookery` process, and the session keeps running. Attaching to a terminal draws its screen as it is, full-screen programs included, then follows it.

Templates start a terminal as a role, such as a reviewer agent. Each is a file in `/etc/rookery/templates.d/NAME.json` on the host:

```json
{"description": "Reviews the branch", "command": ["my-agent"], "instructions": "Review the changes on this branch."}
```

Once the program has drawn its screen and stopped writing for 2 seconds, rookeryd types its instructions and the task in as one message.

## Files {#files}

```bash
rookery file put dev-1 ./build.tar.gz build.tar.gz
rookery file get dev-1 notes.md ./notes.md
rookery file ls dev-1 .
rookery file mv dev-1 old new
rookery file rm dev-1 old --recursive
```

Files act as the agent account, inside the host's file roots, which are the agent's home by default. Relative paths start there. `put` replaces a file only with `--overwrite`.

## Units and logs {#units_and_logs}

```bash
rookery unit list dev-1
rookery unit show dev-1 docker
rookery unit restart dev-1 docker
rookery logs dev-1 --unit rookeryd -n 100 --follow
```

## Updates and reboots {#updates_and_reboots}

```bash
rookery host upgrade dev-1
rookery host reboot dev-1
```

`host upgrade` upgrades the host's packages with apt, as root, and shows the output. It runs as a session on the host, so it goes on if you stop watching. `host reboot` refuses while sessions run, unless you give `--force`. Both need `manage` on the host.

## Updating rookeryd {#updating_rookeryd}

Every host, machines included, runs the server's own build of rookeryd. When a host links with another build, the server updates it: the host fetches the program through the hub, checks its SHA-256, puts it in place of `/usr/local/bin/rookery` and restarts through systemd. `rookery host list` shows each host's version and whether it is out of date.

```bash
rookery host update dev-1      # one host, or several
rookery host update --all      # every online host you manage that is out of date
rookery host auto-update off   # stop updating hosts as they link; on turns it back on
```

`host update` runs as a job and waits until each host is back on the new build. It needs `manage` on each host. The server offers its own program for its own architecture; for hosts of another, put that build on the server as `/usr/lib/rookery/release/rookery-linux-ARCH` (such as `rookery-linux-arm64`). A host whose rookeryd is older than this command gets the program through a root process on the host instead, the same way.

## On the host itself {#on_the_host_itself}

Programs on the host talk to rookeryd with [`box`](#learn.reference.box), over its socket `/run/rookeryd/rookeryd.sock`. See [On the host](#learn.reference.on_the_host) for rookeryd's files.
