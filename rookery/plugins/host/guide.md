# Host

This plugin comes with Rookery and sets up what a host on its own hardware
needs, and Cockpit.

## The feature `host/physical`

Firmware, smartmontools and nvme-cli. On a laptop, found from the chassis
type or a battery or as `laptop` says, the lid only switches the panel off,
NetworkManager runs Wi-Fi and XFCE gets power defaults. A workstation also
gets a graphical login for its operator. In a virtual machine or a container
it changes nothing.

| Config | Default | Meaning |
| --- | --- | --- |
| `laptop` | `auto` | `auto`, `yes` or `no` |
| `lid_suspends_on_battery` | `false` | A laptop on battery suspends when its lid closes |
| `login` | `true` | A workstation's operator logs in on the machine's screen |

## The feature `host/cockpit`

Cockpit on port 9090 over the mesh. `packages` lists Cockpit's packages; one
this Ubuntu lacks is named and skipped.
