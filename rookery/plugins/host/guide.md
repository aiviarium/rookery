# Host

This plugin comes with Rookery and sets up what a host on its own hardware
needs, and Cockpit.

## The feature `host/physical`

Firmware, smartmontools and nvme-cli. On a laptop, found from the chassis
type or a battery or as `laptop` says, the lid only switches the panel off,
NetworkManager runs Wi-Fi and XFCE gets power defaults. A workstation also
gets a graphical login for its operator. In a virtual machine or a container
it does nothing.

| Config | Default | Meaning |
| --- | --- | --- |
| `laptop` | `auto` | `auto`, `yes` or `no` |
| `lid_suspends_on_battery` | `false` | A laptop on battery suspends when its lid closes |
| `login` | `true` | A workstation's operator logs in on the machine's screen |

## The feature `host/cockpit`

Cockpit on port 9090 over the mesh. `packages` lists Cockpit's packages; one
this Ubuntu lacks is named and skipped.

## The feature `host/storage`

On every host type by default. It makes the folders `/etc/rookery/storage.d` and
`/etc/rookery/cleanup.d`, and has two actions that run as root, so that they work
when the agent is over its disk quota.

`storage` prints one line per place, as `LABEL`, `BYTES` and `PATH` separated by tabs.
The places are:

- the agent's home and `/srv/agent`;
- the journal and the apt cache;
- `/tmp` and `/var/tmp`;
- the ten largest `target` and `node_modules` folders.

Then it prints what each executable in `storage.d` prints. A line that starts with
`#` is a note.

`cleanup` does these steps in order:

1. `apt-get clean`.
2. Trim the journal to 7 days.
3. Remove files in `/tmp` and `/var/tmp` that are older than 3 days and that no process holds.
4. Run each executable in `cleanup.d`.

With `targets`, it also deletes `target` folders that hold a `CACHEDIR.TAG`. It never deletes
projects or volumes.

A feature that keeps a cache adds an executable to either folder. It gets
`ROOKERY_AGENT` and `ROOKERY_AGENT_HOME`, and runs a command that touches the agent's
files as the agent, with `runuser -u "$ROOKERY_AGENT" --`, so ownership stays right.
`ROOKERY_CLEANUP_TARGETS` is `1` in `cleanup.d` when `targets` was asked for.
