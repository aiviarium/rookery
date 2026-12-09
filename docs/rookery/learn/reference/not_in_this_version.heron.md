# Not in this version {#not_in_this_version}

## The server {#the_server}

- **Upgrades check a release's sums, not a signature.** `rookery server upgrade` checks the program against the release's `SHA256SUMS`, which come from the same source as the program.
- **Ubuntu 24.04 only** for the server. Hosts take Ubuntu 24.04 or later.
- **About 300 hosts** per hub. Past that the hub needs changes in Sparrow.

## Clients {#clients}

- **No `rookery host remove`** command. `Hosts.remove` exists, and `rookery machine delete` removes a machine and its host.
- **No detach key** in `rookery session attach`. End the `rookery` process, and the session keeps running.

## Plugins {#plugins}

- **Provisioners only for Incus and Docker.** A nest serves provisioner facets for the engines built into Rookery, and a plugin can't add another engine.
- **Uninstalling a plugin removes its grants.**
- **With several Rookery servers**, a plugin's client half is served only by the server that installed it.

## Machines {#machines}

- **The machine image is not published.** Build `rookery-machine` with `make machine-images`, or start from a plain Ubuntu image, which is slower.
