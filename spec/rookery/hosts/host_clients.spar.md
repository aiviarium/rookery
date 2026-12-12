# Clients of a host {#host_clients}

A person reaches a host from a stock Sparrow client: a shell's views, an API explorer, VS Code. Where a client can run code that a facet brings, the facets of hosts bring what makes the host usable there, as [code assets](#sparrow.views.code) that clients run once the person approves them. They are the host's desktop and terminal in a frame, and a module for VS Code. They make the same calls of the facets as every other client, and nothing in them works only in one client.

<rule id="host_views" refs="system.host_daemon">
<must>give the facet of each host the views that `rookery.host` authors, its main view, `session`, `path`, `desktop` and `terminal`, in place of the one the hub derives, the last two each embedding the web asset of its name, which the facet's manifest lists</must>
<then>a client that runs no code draws the fallback of each: the host's `ports` for `desktop`, and its terminal sessions for `terminal`</then>
<rationale>the facet `host.<id>` is the interface's with another name, and a facet carries the views of its interface's tree only under that interface's own name, so the host adds them to its own definition, whole</rationale>
</rule>

<rule id="assets_served" refs="system.hub">
<must>write the code assets of the facets of hosts and their manifests into the `assets` folder of the hub's directory whenever it writes the hub's configuration, and name that folder as the hub's `assetsDir`</must>
<then>the hub serves each asset by the hash of its content to the callers who see the facet, and no host or person uploads code</then>
<rationale>the manifest a host's facet names is the one of the build that wrote it, so a host whose build the server has never held gets the fallbacks of its views until it is updated</rationale>
</rule>

<rule id="assets_kept" refs="system.server">
<must>name each file it writes there by the hash of its content, and leave the files of earlier builds where they are</must>
<then>a host that has not been updated to the server's build yet still gets the assets that its facet's manifest names, and a build's files never replace those of another</then>
<rationale>the hub finds an asset by the hash of its content, and a server upgrade comes before the hosts' updates</rationale>
</rule>

<rule id="assets_served_single" refs="system.server">
<while>it runs as a [single-machine install](#topology.shape.single_machine)</while>
<must>write those files at each start into the folder that `hub.json` of the local hub names as its `assetsDir`, naming the `assets` folder of the hub's directory there first where it names none, and change nothing else in the file</must>
<then>the hub serves the assets from its next start, the server says so in its log where it added the folder to a hub that is running, and where `assetsDir` is a relative path, which only the hub knows the base of, it writes nothing and says so</then>
<rationale>`hub.json` is Sparrow's own file, read once when `sparrow hub` starts, so the server adds the one line the assets need</rationale>
</rule>

<rule id="desktop_asset" refs="system.client">
<must>bring as the web asset `desktop` a viewer that draws the shared desktop with noVNC, over `Network.connect` to the port the host declares with the protocol `vnc`</must>
<then>it scales to its frame, leaves the shared desktop's size alone, takes the colours of the client's theme, passes the clipboard both ways and has a button that connects again</then>
</rule>

<rule id="desktop_password" refs="system.client">
<must>answer the VNC server's challenge in the `desktop` asset with the password in the agent's `~/.config/tigervnc/password`, which it reads through `Files.read`</must>
<then>it asks the person for the password where the file isn't there, and says so where the host declares no `vnc` port</then>
</rule>

<rule id="terminal_asset" refs="system.client">
<must>bring as the web asset `terminal` a terminal that draws a session of the host with xterm.js over `Sessions.attach`, sends what the person types and the size of its frame, and opens a session with `Sessions.open` as the agent account where the client has not shown one that still runs</must>
<then>where the program ends, it says so and offers a new terminal</then>
</rule>

<rule id="vscode_module" refs="system.client">
<must>bring from `rookery.hosts` a module for VS Code that shares one registration of each command across hubs. Use the hub and `HostId` of the selected entry or open host record, and ask which host only where the person has chosen none. Check a selected host with `get` and use the facet it names if it is online and the caller has at least `use`. Never substitute another host for one that went away</must>
<then>it opens a terminal of a host in the terminal panel, new or one that runs, over `Sessions.attach`, and opens the `desktop` view of a host. Keep its record available when it goes offline, without live commands</then>
</rule>

<rule id="vscode_capabilities" refs="system.client">
<must>leave a command out when the host reports its capability as unavailable</must>
<then>the embedded terminal and the list of sessions stay available in ordinary views whether or not the native module runs</then>
</rule>

<rule id="vscode_forwards" refs="system.client">
<must>forward a port of a host from the VS Code module to `127.0.0.1` through `Network.connect`, list the ports it forwards, stop one, and open a web port in the browser</must>
<then>while it forwards ports, a status bar item counts them and opens the list for that hub. Stopping the last removes the indicator</then>
</rule>

<rule id="vscode_files" refs="system.client">
<must>add a host's files to the VS Code workspace on request as the folder `sparrow://<hub>/host.<id>.files<home>`, which the Sparrow extension's file system serves from the host's `sparrow.files` facet, and keep no file system of its own</must>
<then>the agent's home opens in the explorer and is edited in place, as any other folder of a facet</then>
</rule>

<rule id="built_from_pins" refs="system.server">
<must>build each asset with the Go toolchain alone, from the sources in `rookery/hostassets/src` and from `@novnc/novnc`, `@xterm/xterm` and `@xterm/addon-fit` at the exact versions pinned with the integrity of their tarballs, bundling the libraries unmodified with their licence texts and the notices in their files</must>
<then>the files it builds are committed, and the checks fail where a build differs from them or a tarball differs from its pin</then>
<rationale>the libraries are pinned because the generated files are committed, and a registry that serves other bytes under a version must fail the build, not change them</rationale>
</rule>

<rule id="assets_notices" refs="system.server">
<must>list in `THIRD_PARTY_NOTICES.md` each library an asset bundles, with its licence and where its source is</must>
<then>for noVNC, whose files are under the MPL-2.0, it says that they are bundled unmodified</then>
</rule>

<rule id="assets_tested_as_messages" refs="system.server">
<must>test each asset as the messages it sends and takes, with a bridge that checks every call against the schema of the facet it is made on, and with no browser</must>
</rule>

<rule id="calls_named_as_clients_resolve" refs="system.server">
<must>name each method an asset calls as `Service.method`, or as the bare method where one method of the facet it is made on has that name, so that every client resolves it to the same method</must>
<then>the check that reads the sources fails on a name that two services of the facet share</then>
</rule>
