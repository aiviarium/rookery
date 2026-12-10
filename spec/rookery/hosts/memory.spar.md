# Memory pressure {#memory}

A host that runs out of memory must stay reachable: the kernel ends the agent's work first,
and the daemon and SSH last.

<rule id="oom_protected_services" refs="system.host_daemon">
<must>run rookeryd's unit and the SSH server's unit with `OOMScoreAdjust=-900`, so the kernel's out-of-memory killer ends them after the agent's work</must>
<rationale>a host whose daemon and SSH are gone is unreachable, and only a reboot brings it back</rationale>
</rule>

<rule id="agent_slice_limits" refs="system.host_daemon">
<when>a workstation is applied</when>
<must>limit all of the [agent account](#hosts.hosts.agent_account)'s work, its desktop, user units and terminals, with one drop-in of its `user-UID.slice`, which sets `MemoryHigh=` and `MemoryMax=` from the role's `agentMemoryHigh` and `agentMemoryMax` settings</must>
<then>the kernel ends processes inside that slice before it looks at the rest of the host</then>
</rule>

<rule id="holder_in_agent_slice" refs="system.host_daemon">
<when>it starts the terminal holder of an account other than root</when>
<must>start it in that account's `user-UID.slice`</must>
<then>a terminal's programs count against the same limit as the account's desktop</then>
</rule>

<rule id="memory_settings" refs="system.server">
<must>offer the role settings `agentMemoryHigh`, default `85%`, and `agentMemoryMax`, default `92%`, for a workstation, each a percentage of the host's memory or a size systemd accepts, and the setting `zram`, default `auto`, one of `auto`, `on` or `off`, for every applied host type</must>
</rule>

<rule id="zram_swap" refs="system.host_daemon">
<when>the `zram` setting is `on`, or `auto` and the host has no swap, and the host is not a container</when>
<must>install `systemd-zram-generator`, write `/etc/systemd/zram-generator.conf` with a device of half the memory up to 8192 MiB compressed with zstd, and start the device</must>
</rule>

<rule id="zram_off" refs="system.host_daemon">
<when>the `zram` setting is `off`</when>
<must>remove `/etc/systemd/zram-generator.conf` and leave a running device alone</must>
</rule>

<rule id="guide_memory_limits" refs="system.host_daemon">
<when>the workstation's desktop feature is applied</when>
<must>tell the agent in its guide about the slice, the two limits, that the kernel ends processes inside the agent's slice first, and where to look for why: `systemctl status user-UID.slice` and `journalctl -k`</must>
</rule>
