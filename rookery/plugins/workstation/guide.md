# Workstation

This plugin comes with Rookery and sets up what people and an agent work
with on a workstation.

| Feature | What it installs |
| --- | --- |
| `workstation/desktop` | One XFCE session on display :1 as the agent, in TigerVNC with noVNC beside it, which the console's Remote desktop tab draws through the hub, and a guide for agents |
| `workstation/remote-desktop` | xrdp on 127.0.0.1:3389 with an XFCE session per login as the agent, which `rookery desktop HOST` opens in a native RDP client through the hub |
| `workstation/toolchains` | Node.js and the toolchains of the chosen categories, through mise and Ubuntu's packages, and Chrome |
| `workstation/applications` | LibreOffice, GIMP, Firefox, the command line programs the agent works with and Python tools for documents |

`workstation/desktop` declares its VNC (5901) and noVNC (6080) ports and
`workstation/remote-desktop` its RDP port (3389): people with use on the
host reach them with `rookery forward HOST PORT`, through the hub, and
nothing else on the host listens for them beyond the loopback.

Each feature's config is in its `plugin.ts`, with a label and a default for
every field; `rookery plugin check` prints them.

## Memory limits

The role's `agentMemoryHigh` and `agentMemoryMax` settings (85% and 92% of the
host's memory by default) limit everything the agent runs together, through a
drop-in of its `user-UID.slice`. When memory runs out, the kernel ends
processes in that slice first; rookeryd and SSH keep `OOMScoreAdjust=-900`
and the host stays reachable. `systemctl status user-UID.slice` and
`journalctl -k | grep -i oom` say why a process was ended. The `zram` setting
adds compressed swap to a host that has none.
