# Updating the host daemon {#updates}

Every host, machines included, runs the server's own build, updated from the server and
never over SSH.

<rule id="release_offered" refs="system.server">
<must>offer through `rookery.release` its own program for each system it has a build of, by SHA-256, granting `use` on it to every host's node</must>
</rule>

<rule id="self_update" refs="system.host_daemon">
<when>asked to update itself</when>
<must>fetch the server's program, check its size, its SHA-256 and that it runs, replace its own program with it and restart after answering</must>
<rationale>only the node `rookery` may publish `rookery.*`, so the program is what the server offers, as an apply's bundle is</rationale>
</rule>

<rule id="build_reported" refs="system.host_daemon">
<must>report its build, its program's SHA-256, in its status, so builds of one version tell apart</must>
</rule>

<rule id="auto_update" refs="system.server">
<must>read each host's build as it links and every 10 minutes, show whether it is behind, and queue one update per build for a host that is behind unless automatic updates are off</must>
</rule>

<rule id="update_batches" refs="system.server">
<must>update hosts four at a time, waiting until each is back on the new build</must>
</rule>

<rule id="program_download" refs="system.server">
<must>stream the program it holds for a system, with its SHA-256 and size first, to a caller with `use` on `rookery.release`, and answer a system it holds no program for as not found</must>
<then>a machine fetches the server's own build and checks it before running it</then>
</rule>

<rule id="auto_update_switch" refs="system.server">
<must>turn automatic host updates on or off when `rookery.release` is called to `setAutoUpdate`, which needs `manage`, keep the choice across restarts, and report it with the release</must>
</rule>

<rule id="rookery_release_release_methods" refs="system.server">
<must>offer each `Release` method of `rookery.release` as its declaration gives it: `current` at `use` answers the version and the programs the server offers; `download` at `use` answers the program for one system as a byte stream</must>
</rule>
