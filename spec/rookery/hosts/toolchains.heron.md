# Build caches of the toolchains {#toolchains}

A workstation's toolchains come with the caches that let parallel builds of one account reuse each other's work.

<rule id="build_caches_default" refs="system.host_daemon">
<when>the feature `workstation/toolchains` is applied with its field `build_caches`, which defaults to true</when>
<must>install the compiler caches of the chosen categories where Ubuntu has them, `sccache` and `ccache` for `native`, and set up what uses them for the [agent account](#hosts.hosts.agent_account): `sccache` as cargo's `rustc-wrapper` with its cache capped at 20 GiB, cargo's `debug = "line-tables-only"` for the dev profile, and Gradle's build cache, configuration cache and a 10 minute daemon timeout for `jvm`; and set up nothing of this when the field is false</must>
</rule>

<rule id="build_caches_no_overwrite" refs="system.host_daemon">
<must>write each config of the build caches only when the agent account has no such file, and never change a file that exists</must>
</rule>

<rule id="build_caches_storage" refs="system.host_daemon">
<must>list the folders of `sccache` and `ccache` in the drop-in the toolchains add to `/etc/rookery/storage.d`, and empty them in the one they add to `/etc/rookery/cleanup.d`, when the build caches are on</must>
</rule>
